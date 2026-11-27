package httpapi

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/jsaigou/forge-voice-studio/internal/voice"
)

func (s *Server) handleBackup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if voice.Reserved[id] {
		writeErr(w, http.StatusBadRequest, "cannot backup a built-in voice", "")
		return
	}
	e, ok := s.registry.Get(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "voice not found", "not_found")
		return
	}
	backupDir := filepath.Join(s.cfg().DataDir, "backups", id)
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error(), "server_error")
		return
	}
	tarPath := filepath.Join(backupDir, fmt.Sprintf("%s_%d.tar.gz", id, time.Now().Unix()))
	if err := createBackupTar(tarPath, e, s.registry); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error(), "server_error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"backup": tarPath, "id": id})
}

func (s *Server) handleDownloadBackup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	backupDir := filepath.Join(s.cfg().DataDir, "backups", id)
	entries, err := os.ReadDir(backupDir)
	if err != nil || len(entries) == 0 {
		writeErr(w, http.StatusNotFound, "no backup available", "not_found")
		return
	}
	var latest string
	var latestMod time.Time
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, _ := e.Info()
		if latest == "" || info.ModTime().After(latestMod) {
			latest = filepath.Join(backupDir, e.Name())
			latestMod = info.ModTime()
		}
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%s_backup.tar.gz", id))
	http.ServeFile(w, r, latest)
}

func (s *Server) handleRestore(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	backupDir := filepath.Join(s.cfg().DataDir, "backups", id)
	entries, err := os.ReadDir(backupDir)
	if err != nil || len(entries) == 0 {
		writeErr(w, http.StatusNotFound, "no backup available", "not_found")
		return
	}
	var latest string
	var latestMod time.Time
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, _ := e.Info()
		if latest == "" || info.ModTime().After(latestMod) {
			latest = filepath.Join(backupDir, e.Name())
			latestMod = info.ModTime()
		}
	}
	entry, err := extractBackup(latest, s.registry.AudioDir(), id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error(), "server_error")
		return
	}
	entry.Shared = nil
	if err := s.registry.Add(entry); err != nil {
		writeErr(w, http.StatusConflict, err.Error(), "")
		return
	}
	deploy := s.deployAll(r.Context(), entry, nil)
	writeJSON(w, http.StatusOK, map[string]any{"restored": id, "deploy": deploy})
}

func createBackupTar(path string, e voice.Entry, reg *voice.Registry) error {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)

	entryJSON, _ := json.MarshalIndent(e, "", "  ")
	if err := writeTarFile(tw, "voice.json", entryJSON); err != nil {
		return err
	}
	if e.Clone != nil {
		if data, err := os.ReadFile(reg.RefAudioPath(e.ID)); err == nil {
			if err := writeTarFile(tw, "ref.wav", data); err != nil {
				return err
			}
		}
	}
	if reg.SampleExists(e.ID) {
		if data, err := os.ReadFile(reg.SamplePath(e.ID)); err == nil {
			if err := writeTarFile(tw, "sample.wav", data); err != nil {
				return err
			}
		}
	}
	tw.Close()
	gz.Close()
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func extractBackup(path, audioDir, id string) (voice.Entry, error) {
	f, err := os.Open(path)
	if err != nil {
		return voice.Entry{}, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return voice.Entry{}, err
	}
	tr := tar.NewReader(gz)
	var entry voice.Entry
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return voice.Entry{}, err
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			return voice.Entry{}, err
		}
		switch hdr.Name {
		case "voice.json":
			if err := json.Unmarshal(data, &entry); err != nil {
				return voice.Entry{}, err
			}
		case "ref.wav":
			if err := os.MkdirAll(audioDir, 0o755); err != nil {
				return voice.Entry{}, err
			}
			if err := os.WriteFile(filepath.Join(audioDir, id+".wav"), data, 0o644); err != nil {
				return voice.Entry{}, err
			}
		case "sample.wav":
			if err := os.MkdirAll(audioDir, 0o755); err != nil {
				return voice.Entry{}, err
			}
			if err := os.WriteFile(filepath.Join(audioDir, id+"_sample.wav"), data, 0o644); err != nil {
				return voice.Entry{}, err
			}
		}
	}
	if entry.ID == "" {
		return voice.Entry{}, fmt.Errorf("backup did not contain voice.json")
	}
	return entry, nil
}

func writeTarFile(tw *tar.Writer, name string, data []byte) error {
	if err := tw.WriteHeader(&tar.Header{
		Name: name,
		Mode: 0o644,
		Size: int64(len(data)),
	}); err != nil {
		return err
	}
	_, err := tw.Write(data)
	return err
}
