package serve

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

// waitForProjects is how often Watch looks for a projects directory that is
// not there yet (Claude Code has never run). A variable so a test need not wait.
var waitForProjects = 30 * time.Second

// Watch keeps the archive current: it watches <claude>/projects and every
// project directory in it, and archives a session a little after its
// transcript stops changing. New project directories are picked up as they
// appear. It returns when ctx is done. The hooks installer on the roadmap is
// the lighter alternative; this needs nothing installed.
func (s *Server) Watch(ctx context.Context, projectsDir string, settle time.Duration) error {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer w.Close()
	addAll := func() {
		_ = w.Add(projectsDir)
		entries, err := os.ReadDir(projectsDir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if e.IsDir() {
				_ = w.Add(filepath.Join(projectsDir, e.Name()))
			}
		}
	}
	// SPEC: AGENTS.md, "Never write under ~/.claude". The directory is Claude
	// Code's to make; until it has, there is nothing to watch, so wait for it.
	for {
		if st, err := os.Stat(projectsDir); err == nil && st.IsDir() {
			break
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(waitForProjects):
		}
	}
	addAll()

	var mu sync.Mutex
	pending := map[string]*time.Timer{}
	schedule := func(path string) {
		mu.Lock()
		defer mu.Unlock()
		if t, ok := pending[path]; ok {
			t.Reset(settle)
			return
		}
		pending[path] = time.AfterFunc(settle, func() {
			mu.Lock()
			delete(pending, path)
			mu.Unlock()
			res, err := s.IngestPath(path)
			if err != nil {
				s.Logf("watch: %s: %v", filepath.Base(path), err)
				return
			}
			if res.Action != "unchanged" {
				s.Logf("watch: %s %s (%d records)", res.Action, short(res.ID), res.Records)
			}
		})
	}
	for {
		select {
		case <-ctx.Done():
			mu.Lock()
			for _, t := range pending {
				t.Stop()
			}
			mu.Unlock()
			return nil
		case ev, ok := <-w.Events:
			if !ok {
				return nil
			}
			if ev.Has(fsnotify.Create) {
				if st, err := os.Stat(ev.Name); err == nil && st.IsDir() && filepath.Dir(ev.Name) == projectsDir {
					_ = w.Add(ev.Name)
					continue
				}
			}
			if strings.HasSuffix(ev.Name, ".jsonl") && filepath.Dir(filepath.Dir(ev.Name)) == projectsDir && (ev.Has(fsnotify.Write) || ev.Has(fsnotify.Create)) {
				schedule(ev.Name)
			}
		case err, ok := <-w.Errors:
			if !ok {
				return nil
			}
			s.Logf("watch: %v", err)
		}
	}
}

// WatchAntigravity keeps the archive current for Antigravity conversations under
// <appDataDir>/brain/<conv-uuid>/.system_generated/logs/transcript_full.jsonl
// (and annotations/<conv-uuid>.pbtxt). It never creates or modifies anything
// under appDataDir, and waits quietly if <appDataDir>/brain does not exist yet.
func (s *Server) WatchAntigravity(ctx context.Context, appDataDir string, settle time.Duration) error {
	if appDataDir == "" {
		return nil
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer w.Close()

	brainDir := filepath.Join(appDataDir, "brain")
	annDir := filepath.Join(appDataDir, "annotations")

	for {
		if st, err := os.Stat(brainDir); err == nil && st.IsDir() {
			break
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(waitForProjects):
		}
	}

	var mu sync.Mutex
	pending := map[string]*time.Timer{}
	schedule := func(path string) {
		mu.Lock()
		defer mu.Unlock()
		if t, ok := pending[path]; ok {
			t.Reset(settle)
			return
		}
		pending[path] = time.AfterFunc(settle, func() {
			mu.Lock()
			delete(pending, path)
			mu.Unlock()
			res, err := s.IngestPath(path)
			if err != nil {
				s.Logf("watch-antigravity: %s: %v", filepath.Base(path), err)
				return
			}
			if res.Action != "unchanged" {
				s.Logf("watch-antigravity: %s %s (%d records)", res.Action, short(res.ID), res.Records)
			}
		})
	}

	resolveConvTranscript := func(convDir string) string {
		logsDir := filepath.Join(convDir, ".system_generated", "logs")
		full := filepath.Join(logsDir, "transcript_full.jsonl")
		if st, err := os.Stat(full); err == nil && !st.IsDir() {
			return full
		}
		compact := filepath.Join(logsDir, "transcript.jsonl")
		if st, err := os.Stat(compact); err == nil && !st.IsDir() {
			return compact
		}
		return ""
	}

	watchConv := func(convDir string, triggerIfPresent bool) {
		_ = w.Add(convDir)
		sysDir := filepath.Join(convDir, ".system_generated")
		if st, err := os.Stat(sysDir); err == nil && st.IsDir() {
			_ = w.Add(sysDir)
		}
		logsDir := filepath.Join(sysDir, "logs")
		if st, err := os.Stat(logsDir); err == nil && st.IsDir() {
			_ = w.Add(logsDir)
			if triggerIfPresent {
				if p := resolveConvTranscript(convDir); p != "" {
					schedule(p)
				}
			}
		}
	}

	_ = w.Add(appDataDir)
	_ = w.Add(brainDir)
	if st, err := os.Stat(annDir); err == nil && st.IsDir() {
		_ = w.Add(annDir)
	}
	if entries, err := os.ReadDir(brainDir); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				watchConv(filepath.Join(brainDir, e.Name()), false)
			}
		}
	}

	for {
		select {
		case <-ctx.Done():
			mu.Lock()
			for _, t := range pending {
				t.Stop()
			}
			mu.Unlock()
			return nil
		case ev, ok := <-w.Events:
			if !ok {
				return nil
			}
			if ev.Has(fsnotify.Create) {
				if st, err := os.Stat(ev.Name); err == nil && st.IsDir() {
					switch {
					case ev.Name == annDir:
						_ = w.Add(annDir)
					case filepath.Dir(ev.Name) == brainDir:
						watchConv(ev.Name, true)
					case filepath.Base(ev.Name) == ".system_generated" && filepath.Dir(filepath.Dir(ev.Name)) == brainDir:
						watchConv(filepath.Dir(ev.Name), true)
					case filepath.Base(ev.Name) == "logs" && filepath.Base(filepath.Dir(ev.Name)) == ".system_generated":
						watchConv(filepath.Dir(filepath.Dir(ev.Name)), true)
					}
					continue
				}
			}
			if ev.Has(fsnotify.Write) || ev.Has(fsnotify.Create) {
				base := filepath.Base(ev.Name)
				switch {
				case base == "transcript_full.jsonl" && filepath.Base(filepath.Dir(ev.Name)) == "logs":
					schedule(ev.Name)
				case base == "transcript.jsonl" && filepath.Base(filepath.Dir(ev.Name)) == "logs":
					full := filepath.Join(filepath.Dir(ev.Name), "transcript_full.jsonl")
					if _, err := os.Stat(full); err != nil {
						schedule(ev.Name)
					}
				case filepath.Dir(ev.Name) == annDir && strings.HasSuffix(base, ".pbtxt"):
					id := strings.TrimSuffix(base, ".pbtxt")
					if p := resolveConvTranscript(filepath.Join(brainDir, id)); p != "" {
						schedule(p)
					}
				}
			}
		case err, ok := <-w.Errors:
			if !ok {
				return nil
			}
			s.Logf("watch-antigravity: %v", err)
		}
	}
}
