package serve

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	skitsync "github.com/juan7732/claude-code-session-visualizer/sessionkit/sync"
)

type syncPatchRequest struct {
	Enabled   *bool   `json:"enabled,omitempty"`
	URL       *string `json:"url,omitempty"`
	Device    *string `json:"device,omitempty"`
	PullDays  *int    `json:"pull_days,omitempty"`
	Token     string  `json:"token,omitempty"`
	Run       bool    `json:"run,omitempty"`
	PushOnly  bool    `json:"push_only,omitempty"`
	PullAll   bool    `json:"pull_all,omitempty"`
	SessionID string  `json:"session_id,omitempty"`
}

func (s *Server) syncStatus(w http.ResponseWriter, _ *http.Request) {
	rep, err := skitsync.Status(s.Archive)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) syncControl(w http.ResponseWriter, r *http.Request) {
	var req syncPatchRequest
	if r.ContentLength != 0 {
		if err := json.NewDecoder(io.LimitReader(r.Body, maxBody)).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	cfg, _, err := skitsync.LoadConfig(s.Archive.Home)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	cfgChanged := false
	if req.URL != nil {
		cfg.URL = strings.TrimRight(strings.TrimSpace(*req.URL), "/")
		cfgChanged = true
	}
	if req.Device != nil {
		cfg.Device = strings.TrimSpace(*req.Device)
		cfgChanged = true
	}
	if req.PullDays != nil {
		cfg.PullDays = *req.PullDays
		cfgChanged = true
	}
	if req.Enabled != nil {
		cfg.Enabled = *req.Enabled
		cfgChanged = true
	}
	if strings.TrimSpace(req.Token) != "" {
		if cfg.URL == "" {
			writeError(w, http.StatusBadRequest, "url is required when storing a sync token")
			return
		}
		if err := skitsync.StoreToken(s.Archive.Home, cfg.URL, req.Token); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if cfgChanged {
		if err := skitsync.SaveConfig(s.Archive.Home, cfg); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if req.Run || req.SessionID != "" {
		_, runErr := skitsync.Sync(r.Context(), s.Archive, skitsync.RunOptions{
			PushOnly:  req.PushOnly,
			PullAll:   req.PullAll,
			SessionID: strings.TrimSpace(req.SessionID),
		})
		if runErr != nil {
			// Still return updated StatusReport when caller inspects /v0/sync, or error on explicit run.
			writeError(w, http.StatusBadGateway, runErr.Error())
			return
		}
	}
	rep, err := skitsync.Status(s.Archive)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

// SyncEvery periodically syncs with the configured `skitd` server when
// `<home>/sync.json` has `enabled: true` (ADR 0013). Quietly skips when away
// from the home network.
func (s *Server) SyncEvery(ctx context.Context, interval time.Duration) {
	select {
	case <-ctx.Done():
		return
	case <-s.swept:
	case <-time.After(30 * time.Second):
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		s.syncPass(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (s *Server) syncPass(ctx context.Context) {
	cfg, configured, err := skitsync.LoadConfig(s.Archive.Home)
	if err != nil || !configured || !cfg.Enabled {
		return
	}
	if !s.syncMu.TryLock() {
		return
	}
	defer s.syncMu.Unlock()
	res, err := skitsync.Sync(ctx, s.Archive, skitsync.RunOptions{})
	if err != nil {
		// Away from home network is normal on a laptop: log only once per distinct message.
		if msg := err.Error(); msg != s.lastSyncErr {
			s.lastSyncErr = msg
			s.Logf("sync (%s): %v", cfg.URL, err)
		}
		return
	}
	s.lastSyncErr = ""
	if res.Pushed > 0 || res.Pulled > 0 || res.AnnotationsMerged > 0 || res.ForgottenApplied > 0 {
		s.Logf("sync (%s): pushed %d, pulled %d, %d vaulted (%d older on server)",
			cfg.URL, res.Pushed, res.Pulled, res.RemoteVaulted, res.OlderOnServer)
	}
}
