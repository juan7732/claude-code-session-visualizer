package sync

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/annotate"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/archive"
)

// RunOptions overrides defaults for a single `Sync` invocation.
type RunOptions struct {
	PushOnly         bool
	PullAll          bool
	PullDaysOverride *int
	SessionID        string // when non-empty, pulls this specific session ID regardless of age
	CustomHTTP       *http.Client
}

// Status builds a `StatusReport` from `<home>/sync.json`, Keychain token
// presence, and `<home>/remote-catalog.json` merged with local indexed IDs.
func Status(arch *archive.Archive) (StatusReport, error) {
	cfg, configured, err := LoadConfig(arch.Home)
	if err != nil {
		return StatusReport{}, err
	}
	hasTok := false
	if cfg.URL != "" {
		if tok, tErr := ReadToken(arch.Home, cfg.URL); tErr == nil && tok != "" {
			hasTok = true
		}
	}
	remote := LoadRemoteCatalog(arch.Home)
	localRows, _ := arch.Store.Sessions()
	localArchived := make(map[string]bool, len(localRows))
	for _, r := range localRows {
		if r.Archived() {
			localArchived[r.ID] = true
		}
	}
	for i := range remote {
		remote[i].Local = localArchived[remote[i].ID]
	}
	return StatusReport{
		Configured:  configured,
		Enabled:     cfg.Enabled,
		URL:         cfg.URL,
		Device:      cfg.Device,
		PullDays:    cfg.PullDays,
		HasToken:    hasTok,
		LastSyncAt:  cfg.LastSyncAt,
		LastResult:  cfg.LastResult,
		RemoteItems: remote,
	}, nil
}

// Sync runs one asymmetric push + windowed pull cycle against the configured
// `skitd` server (`<home>/sync.json`).
func Sync(ctx context.Context, arch *archive.Archive, opt RunOptions) (RunResult, error) {
	start := time.Now()
	cfg, configured, err := LoadConfig(arch.Home)
	if err != nil {
		return RunResult{}, err
	}
	if !configured || cfg.URL == "" {
		return RunResult{}, errors.New("sync is not configured (run `skit sync setup <url>`)")
	}
	res := RunResult{
		URL:    cfg.URL,
		Device: cfg.Device,
		At:     start.UTC().Truncate(time.Second),
	}
	tok, err := ReadToken(arch.Home, cfg.URL)
	if err != nil {
		res.Error = err.Error()
		saveResult(arch.Home, &cfg, res)
		return res, err
	}

	hc := opt.CustomHTTP
	if hc == nil {
		hc = newHTTPClient()
	}

	// 1. Fetch remote manifest (fast 5s dial timeout so away-from-home polls fail fast).
	var manifest Manifest
	if err := doJSON(ctx, hc, tok, "GET", cfg.URL+"/sync/v0/manifest", nil, &manifest); err != nil {
		res.Reachable = false
		res.Error = err.Error()
		res.DurationMs = time.Since(start).Milliseconds()
		saveResult(arch.Home, &cfg, res)
		return res, err
	}
	res.Reachable = true

	// 2. Exchange annotations and forgotten tombstones.
	localAnns, _ := annotate.All(arch.Home)
	localForgotten := arch.ForgottenMap()
	var stateResp StateExchange
	if err := doJSON(ctx, hc, tok, "POST", cfg.URL+"/sync/v0/state", StateExchange{
		Device:      cfg.Device,
		Annotations: localAnns,
		Forgotten:   localForgotten,
	}, &stateResp); err == nil {
		if len(stateResp.Annotations) > 0 {
			res.AnnotationsMerged, _ = annotate.Merge(arch.Home, stateResp.Annotations)
		}
		if len(stateResp.Forgotten) > 0 {
			res.ForgottenApplied, _ = arch.ApplyRemoteForgotten(stateResp.Forgotten)
		}
	}

	forgotten := arch.ForgottenSet()
	remoteByID := make(map[string]ManifestEntry, len(manifest.Sessions))
	for _, m := range manifest.Sessions {
		if !forgotten[m.ID] {
			remoteByID[m.ID] = m
		}
	}

	// 3. Push 100% of non-forgotten local archived sessions that skitd lacks or is behind on.
	if opt.SessionID == "" {
		localRows, err := arch.Store.Sessions()
		if err != nil {
			res.Error = err.Error()
			saveResult(arch.Home, &cfg, res)
			return res, err
		}
		for _, r := range localRows {
			if !r.Archived() || forgotten[r.ID] {
				continue
			}
			localSHA := fileSHA256Hex(r.ArchivePath)
			if localSHA == "" {
				continue
			}
			_, localVecs, _ := arch.Store.SessionVectors(r.ID)
			rem, exists := remoteByID[r.ID]
			if exists && rem.ArchiveSHA256 == localSHA && (rem.HasVectors || len(localVecs) == 0) {
				res.Unchanged++
				continue
			}
			if exists && rem.Records > r.Records {
				// Remote already holds a fuller copy; pull step below will bring it down if in window.
				continue
			}
			bundle, bErr := arch.ExportBundle(r.ID, true)
			if bErr != nil {
				continue
			}
			if bundle.OriginHost == "" {
				bundle.OriginHost = cfg.Device
			}
			var putRes archive.Result
			if err := doJSONGzip(ctx, hc, tok, "PUT", cfg.URL+"/sync/v0/sessions/"+r.ID, bundle, &putRes); err != nil {
				res.Error = fmt.Sprintf("push %s: %v", r.ID, err)
				saveResult(arch.Home, &cfg, res)
				return res, err
			}
			if putRes.Action == "unchanged" {
				res.Unchanged++
			} else {
				res.Pushed++
			}
			remoteByID[r.ID] = ManifestEntry{
				ID:            r.ID,
				Harness:       bundle.Harness,
				Project:       bundle.Project,
				Title:         r.Title,
				OriginHost:    bundle.OriginHost,
				Recovered:     bundle.Recovered,
				SupersededBy:  r.SupersededBy,
				Records:       bundle.Records,
				ArchivedBytes: bundle.ArchivedBytes,
				ArchiveSize:   int64(len(bundle.ArchiveZst)),
				ArchiveSHA256: bundle.ArchiveSHA256,
				Companions:    len(bundle.Companions),
				FirstAt:       bundle.FirstAt,
				LastAt:        bundle.LastAt,
				HasVectors:    len(bundle.Vectors) > 0,
				Local:         true,
			}
		}
	}

	// 4. Pull remote sessions according to policy (`SessionID`, `PullAll`, `PullDays`).
	pullDays := cfg.PullDays
	if opt.PullDaysOverride != nil {
		pullDays = *opt.PullDaysOverride
	}
	if opt.PullAll {
		pullDays = -1
	}
	if opt.PushOnly {
		pullDays = 0
	}

	var cutoff time.Time
	if pullDays > 0 {
		cutoff = time.Now().Add(-time.Duration(pullDays) * 24 * time.Hour)
	}

	localRowsAfter, _ := arch.Store.Sessions()
	localByID := make(map[string]int, len(localRowsAfter))
	localSHA := make(map[string]string, len(localRowsAfter))
	for _, r := range localRowsAfter {
		if r.Archived() {
			localByID[r.ID] = r.Records
			localSHA[r.ID] = fileSHA256Hex(r.ArchivePath)
		}
	}

	var catalogItems []ManifestEntry
	for _, rem := range remoteByID {
		isLocal := localSHA[rem.ID] != ""
		shouldPull := false
		switch {
		case opt.SessionID != "":
			shouldPull = (rem.ID == opt.SessionID || strings.HasPrefix(rem.ID, opt.SessionID))
		case opt.PushOnly || pullDays == 0:
			shouldPull = false
		case pullDays < 0:
			shouldPull = true
		default:
			shouldPull = rem.LastAt.IsZero() || !rem.LastAt.Before(cutoff)
		}

		if !shouldPull {
			if !isLocal && rem.SupersededBy == "" {
				res.OlderOnServer++
			}
			rem.Local = isLocal
			catalogItems = append(catalogItems, rem)
			continue
		}

		if isLocal && (localSHA[rem.ID] == rem.ArchiveSHA256 || localByID[rem.ID] >= rem.Records) {
			rem.Local = true
			catalogItems = append(catalogItems, rem)
			continue
		}

		var bundle archive.SessionBundle
		if err := doJSON(ctx, hc, tok, "GET", cfg.URL+"/sync/v0/sessions/"+rem.ID, nil, &bundle); err != nil {
			res.Error = fmt.Sprintf("pull %s: %v", rem.ID, err)
			saveResult(arch.Home, &cfg, res)
			return res, err
		}
		impRes, err := arch.ImportBundle(&bundle, archive.Options{OriginHost: bundle.OriginHost})
		if err != nil {
			res.Error = fmt.Sprintf("import %s: %v", rem.ID, err)
			saveResult(arch.Home, &cfg, res)
			return res, err
		}
		if impRes.Action != "unchanged" {
			res.Pulled++
		}
		rem.Local = true
		catalogItems = append(catalogItems, rem)
	}

	if opt.SessionID != "" && res.Pulled == 0 {
		// Check if it was already up to date locally or missing on server.
		matched := false
		for _, rem := range remoteByID {
			if rem.ID == opt.SessionID || strings.HasPrefix(rem.ID, opt.SessionID) {
				matched = true
				break
			}
		}
		if !matched {
			err := fmt.Errorf("no session matching %q on %s", opt.SessionID, cfg.URL)
			res.Error = err.Error()
			return res, err
		}
	}

	// Reconcile superseded recovered pulls even when both archives were already
	// present locally (e.g. a native session pulled before this version).
	if supMap, rErr := arch.ReconcileSuperseded(); rErr == nil && len(supMap) > 0 {
		for i := range catalogItems {
			if sup := supMap[catalogItems[i].ID]; sup != "" {
				catalogItems[i].SupersededBy = sup
			}
		}
	}

	sort.Slice(catalogItems, func(i, j int) bool { return catalogItems[i].LastAt.After(catalogItems[j].LastAt) })
	res.RemoteVaulted = len(catalogItems)
	_ = SaveRemoteCatalog(arch.Home, catalogItems)

	res.DurationMs = time.Since(start).Milliseconds()
	nowAt := time.Now().UTC().Truncate(time.Second)
	cfg.LastSyncAt = &nowAt
	saveResult(arch.Home, &cfg, res)
	return res, nil
}

func saveResult(homeDir string, cfg *Config, res RunResult) {
	cp := res
	cfg.LastResult = &cp
	_ = SaveConfig(homeDir, *cfg)
}

func newHTTPClient() *http.Client {
	// Load system roots + optional SKIT_SYNC_CA_FILE (e.g. for custom local CA tests).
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
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		TLSClientConfig:       tlsCfg,
	}
	return &http.Client{Transport: tr, Timeout: 5 * time.Minute}
}

func doJSON(ctx context.Context, hc *http.Client, token, method, url string, reqBody any, respOut any) error {
	var bodyReader io.Reader
	if reqBody != nil {
		b, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept-Encoding", "gzip")
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var r io.Reader = resp.Body
	if strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip") {
		gz, gErr := gzip.NewReader(resp.Body)
		if gErr != nil {
			return gErr
		}
		defer gz.Close()
		r = gz
	}
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(r, 4096))
		return fmt.Errorf("HTTP %d from %s: %s", resp.StatusCode, url, strings.TrimSpace(string(msg)))
	}
	if respOut != nil {
		return json.NewDecoder(r).Decode(respOut)
	}
	return nil
}

func doJSONGzip(ctx context.Context, hc *http.Client, token, method, url string, reqBody any, respOut any) error {
	var gzBuf bytes.Buffer
	gz := gzip.NewWriter(&gzBuf)
	if err := json.NewEncoder(gz).Encode(reqBody); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, url, &gzBuf)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("HTTP %d from %s: %s", resp.StatusCode, url, strings.TrimSpace(string(msg)))
	}
	if respOut != nil {
		return json.NewDecoder(resp.Body).Decode(respOut)
	}
	return nil
}
