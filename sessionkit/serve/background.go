package serve

import (
	"context"
	"path/filepath"
	"runtime/debug"
	"time"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/archive"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/catalog"
)

// cacheIdle is how long a parsed session stays in memory with nobody asking for it.
const cacheIdle = 10 * time.Minute

// IngestPath archives the session whose transcript is at path (used by the watcher).
func (s *Server) IngestPath(path string) (archive.Result, error) {
	rep, err := s.Inspect()
	if err != nil {
		return archive.Result{}, err
	}
	abs, _ := filepath.Abs(path)
	for _, cand := range rep.Sessions() {
		for _, sub := range cand.File.SubagentFiles {
			if sub.Path == abs || sub.Path == path {
				return s.ingestKeepingMode(cand)
			}
		}
	}
	l, err := rep.Find(path)
	if err != nil {
		return archive.Result{}, err
	}
	return s.ingestKeepingMode(l)
}

// ingestKeepingMode archives a session the way its copy was made: one archived
// with --strip-requests is not turned lossless behind the user's back.
func (s *Server) ingestKeepingMode(l catalog.Located) (archive.Result, error) {
	opt := archive.Options{}
	if row, err := s.Archive.Store.Session(l.File.ID); err == nil && row != nil && row.Archived() {
		opt.StripRequests = !row.KeepsRequests
	}
	return s.Archive.Ingest(l, opt)
}

// Sweep archives every session on disk whose copy is missing or behind. The
// watcher only hears about changes made while it runs; the sweep catches what
// changed while no skit was running, and anything a file event missed. Cheap
// when nothing changed: one stat and one index row per session.
func (s *Server) Sweep() (changed, failed int) {
	defer s.sweptOnce.Do(func() { close(s.swept) })
	rep, err := s.Inspect()
	if err != nil {
		s.Logf("sweep: %v", err)
		return 0, 1
	}
	for _, l := range rep.Sessions() {
		if l.File.Kind != "main" {
			continue
		}
		res, err := s.ingestKeepingMode(l)
		switch {
		case err != nil:
			failed++
			s.Logf("sweep: %s: %v", l.File.ID, err)
		case res.Action != "unchanged" && res.Action != "forgotten":
			changed++
			s.Logf("sweep: %s %s (%d records)", res.Action, short(res.ID), res.Records)
		}
	}
	return changed, failed
}

func short(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// SweepEvery runs Sweep now and then at every interval until ctx is done.
func (s *Server) SweepEvery(ctx context.Context, interval time.Duration) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		s.Sweep()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// EmbedEvery keeps meaning search level with the archive: once the first
// sweep has finished (or after two minutes, if nothing sweeps), and then at
// every interval, it gives vectors to whatever text has none.
//
// SPEC: issue #3 and docs/decisions/0009-background-agent.md: background work
// is the tool's to manage. It runs on a period and not on every change, so the
// model is not loaded again each time a live transcript grows.
func (s *Server) EmbedEvery(ctx context.Context, interval time.Duration) {
	select {
	case <-ctx.Done():
		return
	case <-s.swept:
	case <-time.After(2 * time.Minute):
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		s.EmbedPass(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// EmbedPass embeds what has no vector yet and returns how many texts it
// embedded. It asks the index first, so the model is started only when there
// is work, and it stops a sidecar it started once the work is done. It never
// downloads anything: without the model or llama-server it does nothing and
// says why in the log, once.
func (s *Server) EmbedPass(ctx context.Context) int {
	if s.Embedder == nil || !s.embedding.CompareAndSwap(false, true) {
		return 0
	}
	defer s.embedding.Store(false)
	pending, err := s.Archive.EmbedPending(ctx, s.Embedder.Source())
	if err != nil {
		s.logEmbedFailure(err)
		return 0
	}
	if pending == 0 {
		return 0
	}
	// A sidecar that was already up is serving someone's searches; leave it.
	type lifecycle interface {
		Running() bool
		StopIfIdle()
	}
	if lc, ok := s.Embedder.(lifecycle); ok && !lc.Running() {
		defer lc.StopIfIdle()
	}
	res, err := s.Archive.Embed(ctx, s.Embedder, nil)
	if err != nil {
		if ctx.Err() == nil {
			s.logEmbedFailure(err)
		}
		return res.Embedded
	}
	s.lastEmbedErr = ""
	s.Logf("embed: %d texts in %.1fs; %d of %d have vectors", res.Embedded, res.Seconds, res.Vectors, res.Texts)
	return res.Embedded
}

// logEmbedFailure logs a background failure when it is new. A missing model
// would otherwise be reported at every interval for as long as it is missing.
func (s *Server) logEmbedFailure(err error) {
	if msg := err.Error(); msg != s.lastEmbedErr {
		s.lastEmbedErr = msg
		s.Logf("embed: %v", err)
	}
}

// trimCacheEvery gives memory back when nobody is reading.
func (s *Server) trimCacheEvery(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if s.Archive.TrimCache(cacheIdle) > 0 {
				debug.FreeOSMemory() // a parsed session is hundreds of megabytes; hand them back now
			}
		}
	}
}
