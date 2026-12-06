package serve

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/home"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/now"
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

func (s *Server) localDeviceName() string {
	cfg, _, err := skitsync.LoadConfig(s.Archive.Home)
	if err == nil && cfg.Device != "" {
		return cfg.Device
	}
	return home.LocalHost(s.Archive.Home)
}

// mergedNow overlays live sessions from other personal Macs onto `local` when
// sync is enabled (#25). Uses a short cached snapshot or a bounded 1.5s fetch
// so local `GET /v0/now` never stalls when offline.
func (s *Server) mergedNow(ctx context.Context, local *now.Report, window time.Duration, harness, origin string) *now.Report {
	cfg, configured, err := skitsync.LoadConfig(s.Archive.Home)
	dev := cfg.Device
	if dev == "" {
		dev = home.LocalHost(s.Archive.Home)
	}
	if err != nil || !configured || !cfg.Enabled {
		if strings.TrimSpace(origin) == "" {
			return skitsync.MergeLocalAndRemoteNow(local, nil, dev, harness, "", window, local.At)
		}
		return skitsync.MergeLocalAndRemoteNow(local, nil, dev, harness, origin, window, local.At)
	}

	s.nowSyncMu.Lock()
	cached := s.remoteNow
	fresh := cached != nil && time.Since(s.remoteNowAt) <= 4*time.Second
	backedOff := !s.remoteNowFailed.IsZero() && time.Since(s.remoteNowFailed) < 15*time.Second
	hc := s.nowHTTP
	s.nowSyncMu.Unlock()

	if !fresh && !backedOff {
		fetched, fErr := skitsync.FetchRemoteNow(ctx, s.Archive.Home, int(skitsync.NowMaxWindow/time.Minute), hc)
		s.nowSyncMu.Lock()
		if fErr == nil && fetched != nil {
			s.remoteNow = fetched
			s.remoteNowAt = time.Now()
			s.remoteNowFailed = time.Time{}
			cached = fetched
		} else {
			s.remoteNowFailed = time.Now()
		}
		s.nowSyncMu.Unlock()
	}

	return skitsync.MergeLocalAndRemoteNow(local, cached, dev, harness, origin, window, local.At)
}

// NowPushEvery keeps `skitd` updated with this Mac's live `Now` state (#25):
// pushes immediately when a session's state/tool/focus changes, every 15s while
// any session is running or has a warm prompt cache, and every 60s when idle.
func (s *Server) NowPushEvery(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	// Initial push shortly after startup so skitd sees this Mac right away.
	s.nowPushTick(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.nowPushTick(ctx)
		}
	}
}

func (s *Server) nowPushTick(ctx context.Context) {
	cfg, configured, err := skitsync.LoadConfig(s.Archive.Home)
	if err != nil || !configured || !cfg.Enabled {
		return
	}

	s.nowSyncMu.Lock()
	if !s.remoteNowFailed.IsZero() && time.Since(s.remoteNowFailed) < 30*time.Second {
		s.nowSyncMu.Unlock()
		return
	}
	lastPush := s.lastNowPushAt
	lastSig := s.lastNowSig
	hc := s.nowPushHTTP
	s.nowSyncMu.Unlock()

	rep, err := s.Inspect()
	if err != nil {
		return
	}
	rep = s.Archive.FilterCatalog(rep)
	localRep, err := s.Now.Read(rep, now.Options{
		Window: skitsync.NowMaxWindow,
		Device: cfg.Device,
		Known:  s.Archive.Known,
	})
	if err != nil {
		return
	}

	sig, activeOrWarm := nowStateSignature(localRep)
	sincePush := time.Since(lastPush)
	changed := sig != lastSig
	minInterval := 60 * time.Second
	if activeOrWarm {
		minInterval = 15 * time.Second
	}
	if !changed && !lastPush.IsZero() && sincePush < minInterval {
		return
	}

	merged, pushErr := skitsync.PushNow(ctx, s.Archive.Home, skitsync.NowSnapshot{
		Device:         cfg.Device,
		At:             localRep.At,
		WindowMinutes:  localRep.WindowMinutes,
		Sessions:       localRep.Sessions,
		RunningOutside: localRep.RunningOutside,
	}, hc)

	s.nowSyncMu.Lock()
	defer s.nowSyncMu.Unlock()
	if pushErr != nil {
		s.remoteNowFailed = time.Now()
		if msg := pushErr.Error(); msg != s.lastNowErr {
			s.lastNowErr = msg
			s.Logf("now-sync (%s): %v", cfg.URL, pushErr)
		}
		return
	}
	s.lastNowErr = ""
	s.remoteNowFailed = time.Time{}
	s.lastNowPushAt = time.Now()
	s.lastNowSig = sig
	if merged != nil {
		s.remoteNow = merged
		s.remoteNowAt = time.Now()
	}
}

func nowStateSignature(rep *now.Report) (string, bool) {
	if rep == nil {
		return "", false
	}
	var b strings.Builder
	activeOrWarm := false
	fmt.Fprintf(&b, "out:%d;", rep.RunningOutside)
	for _, s := range rep.Sessions {
		if s.Running || (s.Cache != nil && s.Cache.SecondsLeft > 0) {
			activeOrWarm = true
		}
		fmt.Fprintf(&b, "%s|%t|%s|%s|%s|%d|%d;",
			s.ID, s.Running, s.State, s.Focus, s.WaitingFor, len(s.Tools), s.LastAt.Unix())
	}
	return b.String(), activeOrWarm
}
