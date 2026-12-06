// Package sync implements ADR 0013: `skitd` (the self-hosted vault server with
// a token-protected web UI) and `skit`'s opt-in asymmetric push/pull sync client.
package sync

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/annotate"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/home"
)

// DefaultPullDays is the default window of recent sessions each MacBook
// auto-pulls from `skitd`; older sessions remain vaulted on `skitd` and can be
// pulled on demand.
const DefaultPullDays = 90

// Config is stored at `<skit_home>/sync.json` (mode 0600). Secrets never live
// here; the Bearer token lives in macOS Keychain (`skit-sync`).
type Config struct {
	Enabled    bool       `json:"enabled"`
	URL        string     `json:"url"`
	Device     string     `json:"device"`
	PullDays   int        `json:"pull_days"` // >0: recent window; 0: push-only; -1: pull all
	LastSyncAt *time.Time `json:"last_sync_at,omitempty"`
	LastResult *RunResult `json:"last_result,omitempty"`
}

// ManifestEntry summarises one archived session held by `skitd` (or listed in
// `remote-catalog.json` on a client).
type ManifestEntry struct {
	ID            string    `json:"id"`
	Harness       string    `json:"harness"`
	Project       string    `json:"project"`
	Title         string    `json:"title"`
	OriginHost    string    `json:"origin_host,omitempty"`
	Recovered     bool      `json:"recovered,omitempty"`
	SupersededBy  string    `json:"superseded_by,omitempty"`
	Records       int       `json:"records"`
	ArchivedBytes int64     `json:"archived_bytes"`
	ArchiveSize   int64     `json:"archive_size"`
	ArchiveSHA256 string    `json:"archive_sha256"`
	Companions    int       `json:"companions"`
	FirstAt       time.Time `json:"first_at"`
	LastAt        time.Time `json:"last_at"`
	HasVectors    bool      `json:"has_vectors"`
	Local         bool      `json:"local,omitempty"` // populated in client Status / remote catalog
}

// Manifest is returned by `GET /sync/v0/manifest`.
type Manifest struct {
	Version      string                         `json:"version"`
	Device       string                         `json:"device"`
	VectorSource string                         `json:"vector_source,omitempty"`
	Sessions     []ManifestEntry                `json:"sessions"`
	Annotations  map[string]annotate.Annotation `json:"annotations,omitempty"`
	Forgotten    map[string]time.Time           `json:"forgotten,omitempty"`
}

// StateExchange is posted to `POST /sync/v0/state` to merge human annotations
// and `forgotten.json` tombstones bidirectionally.
type StateExchange struct {
	Device      string                         `json:"device,omitempty"`
	Annotations map[string]annotate.Annotation `json:"annotations,omitempty"`
	Forgotten   map[string]time.Time           `json:"forgotten,omitempty"`
}

// RunResult summarises one sync pass.
type RunResult struct {
	URL               string    `json:"url"`
	Device            string    `json:"device"`
	Reachable         bool      `json:"reachable"`
	Pushed            int       `json:"pushed"`
	Pulled            int       `json:"pulled"`
	Unchanged         int       `json:"unchanged"`
	RemoteVaulted     int       `json:"remote_vaulted"`
	OlderOnServer     int       `json:"older_on_server"`
	AnnotationsMerged int       `json:"annotations_merged"`
	ForgottenApplied  int       `json:"forgotten_applied"`
	DurationMs        int64     `json:"duration_ms"`
	At                time.Time `json:"at"`
	Error             string    `json:"error,omitempty"`
}

// StatusReport is returned by `skit sync status --json` and `GET /v0/sync`.
type StatusReport struct {
	Configured  bool            `json:"configured"`
	Enabled     bool            `json:"enabled"`
	URL         string          `json:"url,omitempty"`
	Device      string          `json:"device"`
	PullDays    int             `json:"pull_days"`
	HasToken    bool            `json:"has_token"`
	LastSyncAt  *time.Time      `json:"last_sync_at,omitempty"`
	LastResult  *RunResult      `json:"last_result,omitempty"`
	RemoteItems []ManifestEntry `json:"remote_items"`
}

// RemoteCatalogPath holds the latest remote session manifest cached on a client.
func RemoteCatalogPath(homeDir string) string {
	return filepath.Join(homeDir, "remote-catalog.json")
}

// LoadConfig reads `<homeDir>/sync.json`. When absent, returns a disabled
// default Config with `Device` set to `home.LocalHost(homeDir)`.
func LoadConfig(homeDir string) (Config, bool, error) {
	def := Config{
		Enabled:  false,
		Device:   home.LocalHost(homeDir),
		PullDays: DefaultPullDays,
	}
	b, err := os.ReadFile(home.SyncConfigPath(homeDir))
	if errors.Is(err, os.ErrNotExist) {
		return def, false, nil
	}
	if err != nil {
		return def, false, err
	}
	var cfg Config
	if err := json.Unmarshal(b, &cfg); err != nil {
		return def, false, err
	}
	cfg.URL = strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	if strings.TrimSpace(cfg.Device) == "" {
		cfg.Device = home.LocalHost(homeDir)
	} else {
		cfg.Device = home.NormalizeHost(cfg.Device)
	}
	return cfg, cfg.URL != "", nil
}

// SaveConfig writes `<homeDir>/sync.json` atomically with mode 0600.
func SaveConfig(homeDir string, cfg Config) error {
	if err := os.MkdirAll(homeDir, 0o700); err != nil {
		return err
	}
	cfg.URL = strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	if cfg.Device == "" {
		cfg.Device = home.LocalHost(homeDir)
	} else {
		cfg.Device = home.NormalizeHost(cfg.Device)
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic0600(home.SyncConfigPath(homeDir), append(b, '\n'))
}

// LoadRemoteCatalog reads cached remote manifest entries.
func LoadRemoteCatalog(homeDir string) []ManifestEntry {
	b, err := os.ReadFile(RemoteCatalogPath(homeDir))
	if err != nil {
		return []ManifestEntry{}
	}
	var items []ManifestEntry
	if json.Unmarshal(b, &items) != nil || items == nil {
		return []ManifestEntry{}
	}
	return items
}

// SaveRemoteCatalog writes cached remote manifest entries atomically.
func SaveRemoteCatalog(homeDir string, items []ManifestEntry) error {
	if items == nil {
		items = []ManifestEntry{}
	}
	b, err := json.MarshalIndent(items, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic0600(RemoteCatalogPath(homeDir), append(b, '\n'))
}

func writeAtomic0600(dst string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), filepath.Base(dst)+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	_ = os.Chmod(name, 0o600)
	return os.Rename(name, dst)
}
