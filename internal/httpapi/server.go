package httpapi

import (
	"io/fs"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jsaigou/forge-voice-studio/internal/aligner"
	"github.com/jsaigou/forge-voice-studio/internal/batch"
	"github.com/jsaigou/forge-voice-studio/internal/config"
	"github.com/jsaigou/forge-voice-studio/internal/job"
	"github.com/jsaigou/forge-voice-studio/internal/project"
	"github.com/jsaigou/forge-voice-studio/internal/provider"
	"github.com/jsaigou/forge-voice-studio/internal/render"
	"github.com/jsaigou/forge-voice-studio/internal/samples"
	"github.com/jsaigou/forge-voice-studio/internal/style"
	"github.com/jsaigou/forge-voice-studio/internal/voice"
	"github.com/jsaigou/forge-voice-studio/web"
)

type Server struct {
	live       *config.Live
	retryMu    sync.Mutex
	retried    map[string]time.Time
	samples    *samples.Store
	pack       samples.Pack
	shared     sharedRun
	registry   *voice.Registry
	provider   provider.Provider
	jobs       *job.Queue
	projects   *project.Store
	aligner    *aligner.Aligner
	render     *render.Processor
	batch      *batch.Processor
	styleStore *style.Store
	hc         *http.Client
	health     *HealthChecker
}

func New(live *config.Live, reg *voice.Registry, p provider.Provider, jq *job.Queue, ps *project.Store, al *aligner.Aligner, rp *render.Processor) *Server {
	cfg := live.Get()
	styles, err := style.OpenStore(cfg.DataDir)
	if err != nil {
		log.Fatalf("style settings: %v", err) // the operator's settings are never replaced by empty ones
	}
	sampleStore, err := samples.Open(cfg.DataDir)
	if err != nil {
		log.Fatalf("%v", err)
	}
	pack, err := samples.LoadPack(cfg.DataDir)
	if err != nil {
		log.Printf("voice-studio: %v; the built-in preview lines are used", err)
	}
	hc := NewHealthChecker(p, live)
	s := &Server{
		live:       live,
		registry:   reg,
		provider:   p,
		jobs:       jq,
		projects:   ps,
		aligner:    al,
		render:     rp,
		batch:      batch.NewProcessor(cfg.DataDir, p),
		styleStore: styles,
		hc:         &http.Client{Timeout: 10 * time.Second},
		health:     hc,
		samples:    sampleStore,
		pack:       pack,
	}
	hc.onUsable = func(node string) {
		s.retryPending(node)
		s.retryShared(node)
	}
	hc.Start(10 * time.Second)
	s.batch.SetStyler(s.mergedStyle, s.parseForBatch)
	jq.SetOnComplete(func(jobID, audioPath, input, voice, format string) {
		if strings.TrimSpace(input) != "" {
			al.AlignJob(jobID, audioPath, input)
		}
	})
	return s
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/readiness", s.handleReadiness)
	mux.HandleFunc("GET /api/engines", s.handleEngines)
	mux.HandleFunc("GET /api/engines/status", s.handleEngineStatus)
	mux.HandleFunc("GET /api/voices", s.handleListVoices)
	mux.HandleFunc("POST /api/voices", s.handleCreateVoice)
	mux.HandleFunc("GET /api/voices/{id}/sample", s.handleGetSample)
	mux.HandleFunc("POST /api/voices/{id}/sample", s.handleMakeSample)
	mux.HandleFunc("PUT /api/voices/{id}/rights-note", s.handleSetRightsNote)
	mux.HandleFunc("GET /api/voices/{id}", s.handleGetVoice)
	mux.HandleFunc("POST /api/voices/{id}/preview", s.handlePreviewVoice)
	mux.HandleFunc("DELETE /api/voices/{id}", s.handleDeleteVoice)
	mux.HandleFunc("POST /api/voices/{id}/deploy", s.handleDeployVoice)

	mux.HandleFunc("GET /api/samples/settings", s.handleSampleSettings)
	mux.HandleFunc("PUT /api/samples/settings", s.handleApplySampleSettings)
	mux.HandleFunc("POST /api/samples/preview", s.handlePreviewSampleSettings)
	mux.HandleFunc("GET /api/samples/status", s.handleSampleStatus)
	mux.HandleFunc("GET /api/config", s.handleGetConfig)
	mux.HandleFunc("PUT /api/config", s.handlePutConfig)
	mux.HandleFunc("POST /api/generate", s.handleGenerate)
	mux.HandleFunc("GET /api/jobs", s.handleListJobs)
	mux.HandleFunc("GET /api/jobs/{id}", s.handleGetJob)
	mux.HandleFunc("GET /api/jobs/{id}/audio", s.handleJobAudio)
	mux.HandleFunc("DELETE /api/jobs/{id}", s.handleDeleteJob)
	mux.HandleFunc("GET /api/jobs/events", s.handleJobEvents)

	mux.HandleFunc("POST /api/batch", s.handleBatchSubmit)
	mux.HandleFunc("GET /api/batch/{id}", s.handleBatchStatus)
	mux.HandleFunc("GET /api/batch/{id}/audio", s.handleBatchAudio)
	mux.HandleFunc("DELETE /api/batch/{id}", s.handleBatchDelete)

	mux.HandleFunc("POST /api/voices/{id}/backup", s.handleBackup)
	mux.HandleFunc("GET /api/voices/{id}/backup", s.handleDownloadBackup)
	mux.HandleFunc("POST /api/voices/{id}/restore", s.handleRestore)
	mux.HandleFunc("PATCH /api/voices/{id}", s.handleRename)

	mux.HandleFunc("GET /api/style/vocabulary", s.handleStyleVocabulary)
	mux.HandleFunc("POST /api/style/parse", s.handleStyleParse)
	mux.HandleFunc("POST /api/style/preview", s.handleStylePreview)
	mux.HandleFunc("GET /api/style/defaults", s.handleStyleDefaultsGet)
	mux.HandleFunc("PUT /api/style/defaults", s.handleStyleDefaultsPut)
	mux.HandleFunc("GET /api/voices/{id}/style", s.handleVoiceStyleGet)
	mux.HandleFunc("PUT /api/voices/{id}/style", s.handleVoiceStylePut)

	mux.HandleFunc("GET /api/projects", s.handleListProjects)
	mux.HandleFunc("POST /api/projects", s.handleCreateProject)
	mux.HandleFunc("GET /api/projects/{id}", s.handleGetProject)
	mux.HandleFunc("PATCH /api/projects/{id}", s.handleUpdateProject)
	mux.HandleFunc("DELETE /api/projects/{id}", s.handleDeleteProject)
	mux.HandleFunc("POST /api/projects/{id}/clips", s.handleAddClip)
	mux.HandleFunc("POST /api/projects/{id}/render", s.handleRender)

	mux.HandleFunc("GET /api/render/{id}", s.handleRenderStatus)
	mux.HandleFunc("GET /api/render/{id}/audio", s.handleRenderAudio)

	mux.HandleFunc("POST /api/align", s.handleAlign)

	mux.HandleFunc("POST /api/sync", s.handleSync)

	mux.Handle("/", s.static())
	return s.withHeaders(s.guard(mux))
}

func (s *Server) static() http.Handler {
	sub, err := fs.Sub(web.Assets, "assets")
	if err != nil {
		log.Fatalf("embed sub: %v", err)
	}
	fsrv := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			if _, err := fs.Stat(sub, strings.TrimPrefix(r.URL.Path, "/")); err != nil {
				r.URL.Path = "/"
			}
		}
		fsrv.ServeHTTP(w, r)
	})
}

func (s *Server) withHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		} else {
			w.Header().Set("Content-Security-Policy",
				"default-src 'self'; "+
					"style-src 'self' https://fonts.googleapis.com; "+
					"font-src 'self' https://fonts.gstatic.com; "+
					"media-src 'self' data: blob:; "+
					"img-src 'self' data:; "+
					"connect-src 'self'; "+
					"frame-ancestors 'none'")
		}
		h.ServeHTTP(w, r)
	})
}

func (s *Server) cfg() config.Config { return s.live.Get() }

func (s *Server) nodeOrDefault(node string) string {
	cfg := s.cfg()
	if node == "" {
		return cfg.DefaultNode
	}
	if _, ok := cfg.Node(node); ok {
		return node
	}
	return cfg.DefaultNode
}

func (s *Server) usableNodes() []config.Node {
	cfg := s.cfg()
	return cfg.UsableNodes()
}
