package sync

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/home"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/now"
)

// NowStaleAfter is how long a device snapshot on `skitd` may go without a
// heartbeat before its `Running` flags are treated as stale (e.g. closed laptop lid).
const NowStaleAfter = 2 * time.Minute

// NowMaxWindow is the rolling horizon personal Macs push to `skitd` so phone and
// desktop readers can slice 1h, 4h, or 24h views immediately (#25).
const NowMaxWindow = 24 * time.Hour

// NowSnapshot is pushed by each personal Mac to `PUT /sync/v0/now` (#25).
type NowSnapshot struct {
	Device         string        `json:"device"`
	At             time.Time     `json:"at"`
	ReceivedAt     time.Time     `json:"received_at,omitempty"`
	WindowMinutes  int           `json:"window_minutes"`
	Sessions       []now.Session `json:"sessions"`
	RunningOutside int           `json:"running_outside_window"`
}

func nowStorePath(homeDir string) string {
	return filepath.Join(homeDir, "now-devices.json")
}

func loadNowStore(homeDir string) map[string]NowSnapshot {
	b, err := os.ReadFile(nowStorePath(homeDir))
	if err != nil {
		return map[string]NowSnapshot{}
	}
	var m map[string]NowSnapshot
	if json.Unmarshal(b, &m) != nil || m == nil {
		return map[string]NowSnapshot{}
	}
	return m
}

func saveNowStore(homeDir string, m map[string]NowSnapshot) {
	if m == nil {
		m = map[string]NowSnapshot{}
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return
	}
	_ = writeAtomic0600(nowStorePath(homeDir), append(b, '\n'))
}

// BuildHubNowReport combines per-device `NowSnapshot`s stored on `skitd` into a
// single `now.Report` narrowed by `window`, `harness`, and `origin` (#25).
func BuildHubNowReport(
	entries map[string]NowSnapshot,
	hubDevice string,
	window time.Duration,
	harness, origin string,
	vaulted map[string]bool,
	nowAt time.Time,
) *now.Report {
	if nowAt.IsZero() {
		nowAt = time.Now().UTC()
	} else {
		nowAt = nowAt.UTC()
	}
	if window <= 0 {
		window = now.DefaultWindow
	}
	cutoff := nowAt.Add(-window)
	wantOrigin := strings.ToLower(strings.TrimSpace(origin))
	wantHarness := strings.ToLower(strings.TrimSpace(harness))

	devices := make([]now.DeviceStatus, 0, len(entries))
	byID := map[string]now.Session{}
	runningOutside := 0

	devNames := make([]string, 0, len(entries))
	for d := range entries {
		devNames = append(devNames, d)
	}
	sort.Strings(devNames)

	for _, dev := range devNames {
		snap := entries[dev]
		updated := snap.ReceivedAt
		if updated.IsZero() {
			updated = snap.At
		}
		stale := !updated.IsZero() && nowAt.Sub(updated) > NowStaleAfter
		if !stale && (wantOrigin == "" || strings.ToLower(dev) == wantOrigin) {
			runningOutside += snap.RunningOutside
		}
		activeCount := 0
		inWindowCount := 0
		for _, raw := range snap.Sessions {
			s := now.RefreshSessionForClock(raw, nowAt, stale)
			if s.OriginHost == "" {
				s.OriginHost = dev
			}
			if vaulted != nil && vaulted[s.ID] {
				s.Vaulted = true
			}
			if s.Running {
				activeCount++
			}
			if !s.LastAt.IsZero() && s.LastAt.Before(cutoff) {
				if s.Running && (wantOrigin == "" || strings.ToLower(s.OriginHost) == wantOrigin) {
					runningOutside++
				}
				continue
			}
			inWindowCount++
			if wantHarness != "" && strings.ToLower(s.Harness) != wantHarness {
				continue
			}
			if wantOrigin != "" && strings.ToLower(s.OriginHost) != wantOrigin {
				continue
			}
			if prev, exists := byID[s.ID]; exists {
				if !preferNowSession(s, prev) {
					continue
				}
			}
			byID[s.ID] = s
		}
		devices = append(devices, now.DeviceStatus{
			Device:    dev,
			UpdatedAt: updated,
			Stale:     stale,
			Active:    activeCount,
			InWindow:  inWindowCount,
		})
	}

	sessions := make([]now.Session, 0, len(byID))
	for _, s := range byID {
		sessions = append(sessions, s)
	}
	sortNowSessions(sessions)

	return &now.Report{
		At:             nowAt,
		WindowMinutes:  int(window / time.Minute),
		Device:         hubDevice,
		Devices:        devices,
		Sessions:       sessions,
		RunningOutside: runningOutside,
	}
}

// MergeLocalAndRemoteNow overlays remote machines' live sessions from `skitd`
// onto a Mac's authoritative `local` Now report (#25).
func MergeLocalAndRemoteNow(
	local *now.Report,
	remote *now.Report,
	localDevice, harness, origin string,
	window time.Duration,
	nowAt time.Time,
) *now.Report {
	if local == nil {
		return &now.Report{At: nowAt.UTC(), WindowMinutes: int(window / time.Minute), Device: localDevice, Sessions: []now.Session{}}
	}
	if nowAt.IsZero() {
		nowAt = local.At
	}
	nowAt = nowAt.UTC()
	if window <= 0 {
		window = time.Duration(local.WindowMinutes) * time.Minute
		if window <= 0 {
			window = now.DefaultWindow
		}
	}
	cutoff := nowAt.Add(-window)
	localDevNorm := home.NormalizeHost(localDevice)
	wantOrigin := strings.ToLower(strings.TrimSpace(origin))
	wantHarness := strings.ToLower(strings.TrimSpace(harness))

	byID := make(map[string]now.Session, len(local.Sessions))
	localActive := 0
	localInWin := 0
	for _, s := range local.Sessions {
		if s.OriginHost == "" {
			s.OriginHost = localDevNorm
		}
		s = now.RefreshSessionForClock(s, nowAt, false)
		if s.Running {
			localActive++
		}
		localInWin++
		if wantHarness != "" && strings.ToLower(s.Harness) != wantHarness {
			continue
		}
		if wantOrigin != "" && strings.ToLower(s.OriginHost) != wantOrigin {
			continue
		}
		byID[s.ID] = s
	}

	devMap := map[string]now.DeviceStatus{}
	if localDevNorm != "" {
		devMap[localDevNorm] = now.DeviceStatus{
			Device:    localDevNorm,
			UpdatedAt: nowAt,
			Active:    localActive,
			InWindow:  localInWin,
		}
	}

	runningOutside := 0
	if wantOrigin == "" || wantOrigin == strings.ToLower(localDevNorm) {
		runningOutside += local.RunningOutside
	}

	if remote != nil {
		staleByDev := map[string]bool{}
		for _, d := range remote.Devices {
			dn := home.NormalizeHost(d.Device)
			if dn == "" || dn == localDevNorm {
				continue
			}
			stale := d.Stale || (!d.UpdatedAt.IsZero() && nowAt.Sub(d.UpdatedAt) > NowStaleAfter)
			d.Device = dn
			d.Stale = stale
			staleByDev[dn] = stale
			devMap[dn] = d
		}
		for _, raw := range remote.Sessions {
			orig := home.NormalizeHost(raw.OriginHost)
			if orig == "" || orig == localDevNorm {
				continue
			}
			stale := staleByDev[orig]
			s := now.RefreshSessionForClock(raw, nowAt, stale)
			s.OriginHost = orig
			s.Remote = true
			// Host window handles & PIDs belong to the remote Mac, never this Mac.
			s.Host = nil
			if !s.LastAt.IsZero() && s.LastAt.Before(cutoff) {
				if s.Running && (wantOrigin == "" || wantOrigin == strings.ToLower(orig)) {
					runningOutside++
				}
				continue
			}
			if wantHarness != "" && strings.ToLower(s.Harness) != wantHarness {
				continue
			}
			if wantOrigin != "" && wantOrigin != strings.ToLower(orig) {
				continue
			}
			if prev, exists := byID[s.ID]; exists {
				// Local copy wins unless remote is actively running and local is closed.
				if !prev.Remote && (prev.Running || !s.Running) {
					continue
				}
				if !preferNowSession(s, prev) {
					continue
				}
			}
			byID[s.ID] = s
		}
	}

	devices := make([]now.DeviceStatus, 0, len(devMap))
	for _, d := range devMap {
		devices = append(devices, d)
	}
	sort.Slice(devices, func(i, j int) bool { return devices[i].Device < devices[j].Device })

	sessions := make([]now.Session, 0, len(byID))
	for _, s := range byID {
		sessions = append(sessions, s)
	}
	sortNowSessions(sessions)

	return &now.Report{
		At:             nowAt,
		WindowMinutes:  int(window / time.Minute),
		Device:         localDevNorm,
		Devices:        devices,
		Sessions:       sessions,
		RunningOutside: runningOutside,
	}
}

func preferNowSession(cand, existing now.Session) bool {
	if cand.Running != existing.Running {
		return cand.Running
	}
	if !cand.LastAt.Equal(existing.LastAt) {
		return cand.LastAt.After(existing.LastAt)
	}
	return !cand.Remote && existing.Remote
}

func sortNowSessions(sessions []now.Session) {
	sort.SliceStable(sessions, func(i, j int) bool {
		a, b := sessions[i], sessions[j]
		if !a.LastAt.Equal(b.LastAt) {
			return a.LastAt.After(b.LastAt)
		}
		return a.ID < b.ID
	})
}

func newFastNowHTTPClient(timeout time.Duration) *http.Client {
	var tlsCfg *tls.Config
	if caFile := strings.TrimSpace(os.Getenv("SKIT_SYNC_CA_FILE")); caFile != "" {
		if pem, err := os.ReadFile(caFile); err == nil {
			pool, _ := x509.SystemCertPool()
			if pool == nil {
				pool = x509.NewCertPool()
			}
			if pool.AppendCertsFromPEM(pem) {
				tlsCfg = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
			}
		}
	}
	tr := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
		TLSClientConfig:       tlsCfg,
	}
	return &http.Client{Transport: tr, Timeout: timeout}
}

// PushNow uploads this machine's live `NowSnapshot` to `PUT /sync/v0/now` and
// returns the hub's merged multi-machine `now.Report` (#25).
func PushNow(ctx context.Context, homeDir string, snap NowSnapshot, hc *http.Client) (*now.Report, error) {
	cfg, configured, err := LoadConfig(homeDir)
	if err != nil {
		return nil, err
	}
	if !configured || !cfg.Enabled || cfg.URL == "" {
		return nil, errors.New("sync is not enabled")
	}
	tok, err := ReadToken(homeDir, cfg.URL)
	if err != nil {
		return nil, err
	}
	if snap.Device == "" {
		snap.Device = cfg.Device
	}
	snap.Device = home.NormalizeHost(snap.Device)
	for i := range snap.Sessions {
		if snap.Sessions[i].OriginHost == "" {
			snap.Sessions[i].OriginHost = snap.Device
		}
	}
	if hc == nil {
		hc = newFastNowHTTPClient(3 * time.Second)
	}
	var out now.Report
	if err := doJSONGzip(ctx, hc, tok, "PUT", cfg.URL+"/sync/v0/now", snap, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// FetchRemoteNow fetches `GET /sync/v0/now` from `skitd` with a short timeout
// so local `GET /v0/now` never stalls when away from the home network (#25).
func FetchRemoteNow(ctx context.Context, homeDir string, minutes int, hc *http.Client) (*now.Report, error) {
	cfg, configured, err := LoadConfig(homeDir)
	if err != nil {
		return nil, err
	}
	if !configured || !cfg.Enabled || cfg.URL == "" {
		return nil, errors.New("sync is not enabled")
	}
	tok, err := ReadToken(homeDir, cfg.URL)
	if err != nil {
		return nil, err
	}
	if hc == nil {
		hc = newFastNowHTTPClient(1500 * time.Millisecond)
	}
	q := url.Values{}
	if minutes > 0 {
		q.Set("minutes", strconv.Itoa(minutes))
	}
	endpoint := cfg.URL + "/sync/v0/now"
	if enc := q.Encode(); enc != "" {
		endpoint += "?" + enc
	}
	var out now.Report
	if err := doJSON(ctx, hc, tok, "GET", endpoint, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
