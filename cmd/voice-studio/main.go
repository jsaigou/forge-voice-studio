package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jsaigou/forge-voice-studio/internal/aligner"
	"github.com/jsaigou/forge-voice-studio/internal/config"
	"github.com/jsaigou/forge-voice-studio/internal/httpapi"
	"github.com/jsaigou/forge-voice-studio/internal/job"
	"github.com/jsaigou/forge-voice-studio/internal/project"
	"github.com/jsaigou/forge-voice-studio/internal/provider"
	"github.com/jsaigou/forge-voice-studio/internal/provider/mock"
	"github.com/jsaigou/forge-voice-studio/internal/provider/qwen"
	"github.com/jsaigou/forge-voice-studio/internal/render"
	"github.com/jsaigou/forge-voice-studio/internal/voice"
)

func main() {
	var (
		configPath string
		listen     string
		dataDir    string
		dev        bool
	)
	flag.StringVar(&configPath, "config", "", "path to JSON config file")
	flag.StringVar(&listen, "listen", "", "listen address (overrides config/env)")
	flag.StringVar(&dataDir, "data", "", "data directory (overrides config/env)")
	flag.BoolVar(&dev, "dev", false, "use mock provider (no GPU needed)")
	flag.Parse()

	cfg, err := config.Load(config.Options{File: configPath, Listen: listen, DataDir: dataDir, Dev: dev})
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	if old := config.IgnoredNodeVars(os.Environ()); len(old) > 0 {
		log.Printf("voice-studio: %s no longer read: name the node with VOICE_STUDIO_NODE_NAME, _URL and _TOKEN", strings.Join(old, ", "))
	}
	live := config.NewLive(cfg)

	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		log.Fatalf("data dir: %v", err)
	}

	reg, err := voice.NewRegistry(cfg.DataDir)
	if err != nil {
		log.Fatalf("registry: %v", err)
	}

	var p provider.Provider
	switch cfg.Provider {
	case "qwen":
		p = qwen.New(live)
	case "mock":
		p = mock.New()
	}

	jq, err := job.NewQueue(cfg.DataDir, p)
	if err != nil {
		log.Fatalf("job queue: %v", err)
	}

	ps, err := project.NewStore(cfg.DataDir)
	if err != nil {
		log.Fatalf("project store: %v", err)
	}

	alignerURL := cfg.AlignerURL
	if cfg.Dev {
		alignerURL = ""
	}
	al, err := aligner.New(alignerURL, cfg.DataDir)
	if err != nil {
		log.Fatalf("aligner: %v", err)
	}
	al.Model = cfg.AlignerModel

	rp := render.NewProcessor(cfg.DataDir)

	srv := httpapi.New(live, reg, p, jq, ps, al, rp)
	srv.SyncOnStartup()
	httpSrv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("voice-studio: provider=%s listen=%s data=%s", p.Name(), cfg.ListenAddr, cfg.DataDir)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("listen: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	log.Printf("voice-studio: shutting down…")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(ctx)
}
