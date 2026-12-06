package sync

import (
	"compress/gzip"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/annotate"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/archive"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/catalog"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/home"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/now"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/search"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/stats"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/store"
)

//go:embed webui.html
var vaultWebHTML []byte

const (
	vaultCookieName = "skit_vault"
	maxBundleBytes  = 256 << 20
)

// VaultServer serves `skitd`: the remote archive vault (`/sync/v0/*`) and the
// token-protected read-only web UI (`/` and `/vault/v0/*`, ADR 0013).
type VaultServer struct {
	Archive *archive.Archive
	Token   string
	Version string
	Device  string
	Logf    func(string, ...any)

	nowMu      sync.Mutex
	nowLoaded  bool
	nowDevices map[string]NowSnapshot
}

// Handler returns the HTTP handler for `skitd`.
func (v *VaultServer) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", v.healthz)
	mux.HandleFunc("POST /login", v.login)
	mux.HandleFunc("POST /logout", v.logout)
	mux.HandleFunc("GET /", v.indexPage)

	// Sync API (`/sync/v0/*`)
	mux.HandleFunc("GET /sync/v0/manifest", v.requireAuth(v.manifest, false))
	mux.HandleFunc("POST /sync/v0/state", v.requireAuth(v.syncState, false))
	mux.HandleFunc("GET /sync/v0/now", v.requireAuth(v.syncNowGet, false))
	mux.HandleFunc("PUT /sync/v0/now", v.requireAuth(v.syncNowPut, false))
	mux.HandleFunc("GET /sync/v0/sessions/{id}", v.requireAuth(v.getBundle, false))
	mux.HandleFunc("PUT /sync/v0/sessions/{id}", v.requireAuth(v.putBundle, false))

	// Read-only Web Vault JSON API (`/vault/v0/*`)
	mux.HandleFunc("GET /vault/v0/now", v.requireAuth(v.vaultNow, true))
	mux.HandleFunc("GET /vault/v0/overview", v.requireAuth(v.vaultOverview, true))
	mux.HandleFunc("GET /vault/v0/sessions", v.requireAuth(v.vaultSessions, true))
	mux.HandleFunc("GET /vault/v0/sessions/{id}", v.requireAuth(v.vaultSessionDetail, true))
	mux.HandleFunc("GET /vault/v0/sessions/{id}/artifacts/{name}", v.requireAuth(v.vaultArtifact, true))
	mux.HandleFunc("GET /vault/v0/search", v.requireAuth(v.vaultSearch, true))
	return mux
}

func (v *VaultServer) deviceName() string {
	if v.Device != "" {
		return v.Device
	}
	return home.LocalHost(v.Archive.Home)
}

func (v *VaultServer) cookieValue() string {
	mac := hmac.New(sha256.New, []byte(v.Token))
	_, _ = mac.Write([]byte("skitd-vault-cookie-v1"))
	return hex.EncodeToString(mac.Sum(nil))
}

func (v *VaultServer) isAuthorized(r *http.Request, allowCookie bool) bool {
	if strings.TrimSpace(v.Token) == "" {
		return false
	}
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
		got := strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
		if subtle.ConstantTimeCompare([]byte(got), []byte(v.Token)) == 1 {
			return true
		}
	}
	if allowCookie {
		if c, err := r.Cookie(vaultCookieName); err == nil && c.Value != "" {
			want := v.cookieValue()
			if subtle.ConstantTimeCompare([]byte(c.Value), []byte(want)) == 1 {
				return true
			}
		}
	}
	return false
}

func (v *VaultServer) requireAuth(next http.HandlerFunc, allowCookie bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !v.isAuthorized(r, allowCookie) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		next(w, r)
	}
}

func (v *VaultServer) healthz(w http.ResponseWriter, _ *http.Request) {
	c, _ := v.Archive.Store.Counts()
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"version":  v.Version,
		"device":   v.deviceName(),
		"sessions": c.Archived,
	})
}

func (v *VaultServer) login(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	tok := strings.TrimSpace(r.FormValue("token"))
	if v.Token == "" || subtle.ConstantTimeCompare([]byte(tok), []byte(v.Token)) != 1 {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(loginPageHTML("Invalid vault token.")))
		return
	}
	secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     vaultCookieName,
		Value:    v.cookieValue(),
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   90 * 24 * 3600,
	})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (v *VaultServer) logout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     vaultCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		MaxAge:   -1,
	})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (v *VaultServer) indexPage(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if !v.isAuthorized(r, true) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(loginPageHTML("")))
		return
	}
	_, _ = w.Write(vaultWebHTML)
}

func (v *VaultServer) manifest(w http.ResponseWriter, _ *http.Request) {
	rows, err := v.Archive.Store.Sessions()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	forgotten := v.Archive.ForgottenMap()
	anns, _ := annotate.All(v.Archive.Home)
	vSrc, _ := v.Archive.Store.VectorSource()

	sessions := make([]ManifestEntry, 0, len(rows))
	for _, r := range rows {
		if !r.Archived() || !forgotten[r.ID].IsZero() {
			continue
		}
		sha := fileSHA256Hex(r.ArchivePath)
		if sha == "" {
			continue
		}
		compDir := filepath.Join(filepath.Dir(r.ArchivePath), r.ID)
		compCount := countFiles(compDir)
		_, vecs, _ := v.Archive.Store.SessionVectors(r.ID)
		sessions = append(sessions, ManifestEntry{
			ID:            r.ID,
			Harness:       r.Harness,
			Project:       r.Project,
			Title:         r.Title,
			OriginHost:    r.OriginHost,
			Recovered:     r.Recovered,
			SupersededBy:  r.SupersededBy,
			Records:       r.Records,
			ArchivedBytes: r.ArchivedBytes,
			ArchiveSize:   r.ArchiveSize,
			ArchiveSHA256: sha,
			Companions:    compCount,
			FirstAt:       r.FirstAt,
			LastAt:        r.LastAt,
			HasVectors:    len(vecs) > 0,
		})
	}
	writeJSON(w, http.StatusOK, Manifest{
		Version:      v.Version,
		Device:       v.deviceName(),
		VectorSource: vSrc,
		Sessions:     sessions,
		Annotations:  anns,
		Forgotten:    forgotten,
	})
}

func (v *VaultServer) syncState(w http.ResponseWriter, r *http.Request) {
	var req StateExchange
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if len(req.Annotations) > 0 {
		_, _ = annotate.Merge(v.Archive.Home, req.Annotations)
	}
	if len(req.Forgotten) > 0 {
		_, _ = v.Archive.ApplyRemoteForgotten(req.Forgotten)
	}
	anns, _ := annotate.All(v.Archive.Home)
	writeJSON(w, http.StatusOK, StateExchange{
		Device:      v.deviceName(),
		Annotations: anns,
		Forgotten:   v.Archive.ForgottenMap(),
	})
}

func (v *VaultServer) getBundle(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	b, err := v.Archive.ExportBundle(id, true)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	writeJSONMaybeGzip(w, r, http.StatusOK, b)
}

func (v *VaultServer) putBundle(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	reader := io.LimitReader(r.Body, maxBundleBytes)
	var body io.Reader = reader
	if strings.EqualFold(r.Header.Get("Content-Encoding"), "gzip") {
		gz, err := gzip.NewReader(reader)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid gzip body"})
			return
		}
		defer gz.Close()
		body = io.LimitReader(gz, maxBundleBytes)
	}
	var b archive.SessionBundle
	if err := json.NewDecoder(body).Decode(&b); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if b.ID == "" {
		b.ID = id
	}
	res, err := v.Archive.ImportBundle(&b, archive.Options{OriginHost: b.OriginHost})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if v.Logf != nil && res.Action != "unchanged" {
		v.Logf("sync put %s (%s from %s): %s (%d records)", b.ID[:min(8, len(b.ID))], b.Project, b.OriginHost, res.Action, res.Records)
	}
	writeJSON(w, http.StatusOK, res)
}

// ─── Multi-Machine Live Now (`/sync/v0/now` and `/vault/v0/now`, #25) ────────

func (v *VaultServer) ensureNowLoadedLocked() {
	if v.nowLoaded {
		return
	}
	v.nowDevices = loadNowStore(v.Archive.Home)
	v.nowLoaded = true
}

func (v *VaultServer) snapshotNowEntries() map[string]NowSnapshot {
	v.nowMu.Lock()
	defer v.nowMu.Unlock()
	v.ensureNowLoadedLocked()
	cp := make(map[string]NowSnapshot, len(v.nowDevices))
	for k, val := range v.nowDevices {
		cp[k] = val
	}
	return cp
}

func (v *VaultServer) vaultedIDSet() map[string]bool {
	rows, err := v.Archive.Store.Sessions()
	if err != nil {
		return nil
	}
	forgotten := v.Archive.ForgottenSet()
	set := make(map[string]bool, len(rows))
	for _, r := range rows {
		if r.Archived() && !forgotten[r.ID] {
			set[r.ID] = true
		}
	}
	return set
}

func (v *VaultServer) syncNowPut(w http.ResponseWriter, r *http.Request) {
	reader := io.LimitReader(r.Body, 8<<20)
	var body io.Reader = reader
	if strings.EqualFold(r.Header.Get("Content-Encoding"), "gzip") {
		gz, err := gzip.NewReader(reader)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid gzip body"})
			return
		}
		defer gz.Close()
		body = io.LimitReader(gz, 8<<20)
	}
	var snap NowSnapshot
	if err := json.NewDecoder(body).Decode(&snap); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	dev := home.NormalizeHost(snap.Device)
	if dev == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "device is required"})
		return
	}
	nowAt := time.Now().UTC()
	snap.Device = dev
	snap.ReceivedAt = nowAt
	if snap.At.IsZero() {
		snap.At = nowAt
	}
	for i := range snap.Sessions {
		if snap.Sessions[i].OriginHost == "" {
			snap.Sessions[i].OriginHost = dev
		}
	}

	v.nowMu.Lock()
	v.ensureNowLoadedLocked()
	v.nowDevices[dev] = snap
	entries := make(map[string]NowSnapshot, len(v.nowDevices))
	for k, val := range v.nowDevices {
		entries[k] = val
	}
	saveNowStore(v.Archive.Home, entries)
	v.nowMu.Unlock()

	rep := BuildHubNowReport(entries, v.deviceName(), NowMaxWindow, "", "", v.vaultedIDSet(), nowAt)
	writeJSONMaybeGzip(w, r, http.StatusOK, rep)
}

func (v *VaultServer) syncNowGet(w http.ResponseWriter, r *http.Request) {
	v.serveHubNow(w, r, NowMaxWindow)
}

func (v *VaultServer) vaultNow(w http.ResponseWriter, r *http.Request) {
	v.serveHubNow(w, r, now.DefaultWindow)
}

func (v *VaultServer) serveHubNow(w http.ResponseWriter, r *http.Request, defWindow time.Duration) {
	harness := r.URL.Query().Get("harness")
	if !archive.ValidHarness(harness) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown harness"})
		return
	}
	window := defWindow
	if m := r.URL.Query().Get("minutes"); m != "" {
		minutes, err := strconv.Atoi(m)
		if err != nil || minutes <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "minutes must be positive"})
			return
		}
		window = time.Duration(minutes) * time.Minute
	}
	entries := v.snapshotNowEntries()
	rep := BuildHubNowReport(entries, v.deviceName(), window, harness, r.URL.Query().Get("origin"), v.vaultedIDSet(), time.Now().UTC())
	writeJSONMaybeGzip(w, r, http.StatusOK, rep)
}

// ─── Read-Only Web Vault API (`/vault/v0/*`) ─────────────────────────────────

func (v *VaultServer) vaultOverview(w http.ResponseWriter, r *http.Request) {
	empty := &catalog.Report{}
	allRows, err := v.Archive.ListFiltered(empty, archive.ListOptions{UseIndex: true})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	originsSet := map[string]bool{}
	for _, row := range allRows {
		if row.OriginHost != "" {
			originsSet[row.OriginHost] = true
		}
	}
	origins := make([]string, 0, len(originsSet))
	for o := range originsSet {
		origins = append(origins, o)
	}
	sort.Strings(origins)

	rows, err := v.Archive.ListFiltered(empty, archive.ListOptions{
		Project:  r.URL.Query().Get("project"),
		Harness:  r.URL.Query().Get("harness"),
		Origin:   r.URL.Query().Get("origin"),
		UseIndex: true,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	sums := make([]stats.Summary, len(rows))
	for i, row := range rows {
		sums[i] = row.Summary
	}
	ov := stats.Overall(sums, home.LocalZone())
	writeJSON(w, http.StatusOK, map[string]any{
		"version":  v.Version,
		"device":   v.deviceName(),
		"origins":  origins,
		"overview": ov,
	})
}

func (v *VaultServer) vaultSessions(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	rows, err := v.Archive.ListFiltered(&catalog.Report{}, archive.ListOptions{
		Project:  r.URL.Query().Get("project"),
		Harness:  r.URL.Query().Get("harness"),
		Origin:   r.URL.Query().Get("origin"),
		UseIndex: true,
		Limit:    limit,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, rows)
}

func (v *VaultServer) vaultSessionDetail(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	resolved, err := v.Archive.Resolve(&catalog.Report{}, id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	doc := archive.Document(resolved)
	rel := resolved.Relations()
	arts, _ := v.Archive.Store.Artifacts(store.ArtifactFilter{Session: resolved.Session.ID})
	if arts == nil {
		arts = []store.ArtifactItem{}
	}
	ann, _ := annotate.Get(v.Archive.Home, resolved.Session.ID)
	writeJSONMaybeGzip(w, r, http.StatusOK, map[string]any{
		"document":   doc,
		"relations":  rel,
		"artifacts":  arts,
		"annotation": ann,
	})
}

func (v *VaultServer) vaultArtifact(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	name := r.PathValue("name")
	resolved, err := v.Archive.Resolve(&catalog.Report{}, id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	content, _, err := v.Archive.ReadArtifact(resolved, name)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, content)
}

func (v *VaultServer) vaultSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSON(w, http.StatusOK, []search.Hit{})
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 50
	}
	hits, err := search.Run(v.Archive.Store, q, search.Options{
		Harness: r.URL.Query().Get("harness"),
		Project: r.URL.Query().Get("project"),
		Kind:    r.URL.Query().Get("kind"),
		Limit:   limit,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, hits)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeJSONMaybeGzip(w http.ResponseWriter, r *http.Request, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		w.Header().Set("Content-Encoding", "gzip")
		w.WriteHeader(status)
		gz := gzip.NewWriter(w)
		enc := json.NewEncoder(gz)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(v)
		_ = gz.Close()
		return
	}
	writeJSON(w, status, v)
}

func fileSHA256Hex(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func countFiles(dir string) int {
	n := 0
	_ = filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !strings.Contains(d.Name(), ".prev-") {
			n++
		}
		return nil
	})
	return n
}

func loginPageHTML(errMsg string) string {
	errBanner := ""
	if errMsg != "" {
		errBanner = fmt.Sprintf(`<div class="err">%s</div>`, errMsg)
	}
	return `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1,viewport-fit=cover">
<title>SessionKit Vault · Sign In</title>
<style>
:root{color-scheme:dark light;--bg:#0d1016;--panel:#151a24;--line:#262f40;--ink:#eef2f9;--muted:#8d99ae;--accent:#7c8cff;--err:#ff6b6b}
@media(prefers-color-scheme:light){:root{--bg:#f5f6fa;--panel:#ffffff;--line:#dde2ec;--ink:#141821;--muted:#5e687a;--accent:#4a58d8;--err:#d63333}}
*{box-sizing:border-box}body{margin:0;min-height:100dvh;display:grid;place-items:center;padding:20px;background:var(--bg);color:var(--ink);font:15px/1.5 -apple-system,BlinkMacSystemFont,"SF Pro Text",sans-serif}
.card{width:min(400px,100%);background:var(--panel);border:1px solid var(--line);border-radius:14px;padding:24px;box-shadow:0 12px 32px rgba(0,0,0,.22)}
h1{margin:0 0 6px;font-size:21px;letter-spacing:-.01em}
p{margin:0 0 18px;color:var(--muted);font-size:13.5px}
input{width:100%;padding:11px 12px;border-radius:9px;border:1px solid var(--line);background:var(--bg);color:var(--ink);font:14px ui-monospace,SFMono-Regular,Menlo,monospace;margin-bottom:12px}
button{width:100%;padding:11px;border:0;border-radius:9px;background:var(--accent);color:#fff;font-weight:600;font-size:14.5px;cursor:pointer}
.err{margin-bottom:12px;padding:9px 11px;border-radius:8px;background:rgba(255,107,107,.14);color:var(--err);font-size:13px}
</style>
</head>
<body>
<form class="card" method="post" action="/login">
  <h1>SessionKit Vault</h1>
  <p>Enter your <code>skitd</code> vault token to browse archived Claude Code and Antigravity sessions.</p>
  ` + errBanner + `
  <input type="password" name="token" placeholder="Vault token" autocomplete="current-password" autofocus required>
  <button type="submit">Unlock Vault</button>
</form>
</body>
</html>`
}
