package sync

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/annotate"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/archive"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/catalog"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/now"
)

func seedClaudeSession(t *testing.T, claudeDir, project, id, title string, at time.Time) {
	t.Helper()
	pDir := filepath.Join(claudeDir, "projects", project)
	if err := os.MkdirAll(pDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ts1 := at.UTC().Format(time.RFC3339)
	ts2 := at.Add(15 * time.Second).UTC().Format(time.RFC3339)
	lines := strings.Join([]string{
		`{"type":"user","uuid":"u1","sessionId":"` + id + `","cwd":"/Users/test/work","timestamp":"` + ts1 + `","turnOrigin":{"kind":"human"},"message":{"role":"user","content":[{"type":"text","text":"` + title + `"}]}}`,
		`{"type":"assistant","uuid":"a1","parentUuid":"u1","requestId":"req_` + id[:8] + `","timestamp":"` + ts2 + `","message":{"id":"msg_` + id[:8] + `","model":"claude-sonnet-4-6","stop_reason":"end_turn","usage":{"input_tokens":100,"output_tokens":40},"content":[{"type":"text","text":"Implemented ` + title + ` cleanly."}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(pDir, id+".jsonl"), []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAsymmetricMultiMacSyncAndWebVault(t *testing.T) {
	t.Setenv("SKIT_SYNC_NO_KEYCHAIN", "1")
	const testSecret = "vault-token-for-unit-test-1234567890"

	// 1. Stand up `skitd` (jojo-3 vault).
	vaultHome := t.TempDir()
	vaultArch, err := archive.OpenAt(vaultHome)
	if err != nil {
		t.Fatal(err)
	}
	defer vaultArch.Close()

	vault := &VaultServer{
		Archive: vaultArch,
		Token:   testSecret,
		Version: "v0.5.0-test",
		Device:  "jojo-3",
	}
	srv := httptest.NewServer(vault.Handler())
	defer srv.Close()

	// Verify /healthz is open and /sync/v0/manifest requires auth.
	resp, err := http.Get(srv.URL + "/healthz")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz = %v %v", resp, err)
	}
	resp.Body.Close()

	unauth, err := http.Get(srv.URL + "/sync/v0/manifest")
	if err != nil || unauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth manifest = %v %v", unauth, err)
	}
	unauth.Body.Close()

	// 2. Seed MacBook Pro (`mbp-1`) with one recent session (10d ago) and one older session (120d ago).
	mbpClaude := t.TempDir()
	idRecentMBP := "aaaaaaaa-1111-2222-3333-444444444441"
	idOldMBP := "aaaaaaaa-1111-2222-3333-444444444442"
	now := time.Now()
	seedClaudeSession(t, mbpClaude, "-Users-juanv-ergo-workspaces-tools", idRecentMBP, "Recent MBP architecture work", now.Add(-10*24*time.Hour))
	seedClaudeSession(t, mbpClaude, "-Users-juanv-ergo-workspaces-tools", idOldMBP, "Summer archival prototype", now.Add(-120*24*time.Hour))

	mbpHome := t.TempDir()
	mbpArch, err := archive.OpenAt(mbpHome)
	if err != nil {
		t.Fatal(err)
	}
	defer mbpArch.Close()
	if err := SaveConfig(mbpHome, Config{Enabled: true, URL: srv.URL, Device: "mbp-1", PullDays: 90}); err != nil {
		t.Fatal(err)
	}
	if err := StoreToken(mbpHome, srv.URL, testSecret); err != nil {
		t.Fatal(err)
	}
	mbpRep, _ := catalog.InspectDir(mbpClaude)
	for _, l := range mbpRep.Sessions() {
		if _, err := mbpArch.Ingest(l, archive.Options{OriginHost: "mbp-1"}); err != nil {
			t.Fatal(err)
		}
	}
	// Seed a vector on idRecentMBP and an annotation to verify both travel through skitd.
	if _, err := mbpArch.Store.UseVectorSource("test-embed-v1"); err != nil {
		t.Fatal(err)
	}
	if _, err := mbpArch.ChunkSession(context.Background(), idRecentMBP); err != nil {
		t.Fatal(err)
	}
	chunks, _ := mbpArch.Store.ChunksWithoutVector(10)
	fakeVec := make([]byte, 1536)
	fakeVec[0] = 1
	for _, ch := range chunks {
		_ = mbpArch.Store.PutVectors([][]byte{ch.Hash}, [][]byte{fakeVec})
	}
	if _, err := annotate.Apply(mbpHome, idRecentMBP, annotate.Patch{AddTags: []string{"cluster"}, Notes: map[string]string{"session": "Synced from M4 Max"}}); err != nil {
		t.Fatal(err)
	}

	mbpSyncRes, err := Sync(context.Background(), mbpArch, RunOptions{CustomHTTP: srv.Client()})
	if err != nil {
		t.Fatalf("mbp Sync: %v", err)
	}
	if mbpSyncRes.Pushed != 2 {
		t.Fatalf("mbp pushed = %d, want 2 (100%% of sessions pushed to skitd)", mbpSyncRes.Pushed)
	}

	// 3. Seed MacBook Air (`air`) with one 3-day-old session and PullDays = 90.
	airClaude := t.TempDir()
	idAir := "bbbbbbbb-1111-2222-3333-444444444443"
	seedClaudeSession(t, airClaude, "-Users-jrv-ergo-workspaces-jojo-cluster", idAir, "Bedroom Caddy reverse proxy note", now.Add(-3*24*time.Hour))

	airHome := t.TempDir()
	airArch, err := archive.OpenAt(airHome)
	if err != nil {
		t.Fatal(err)
	}
	defer airArch.Close()
	if err := SaveConfig(airHome, Config{Enabled: true, URL: srv.URL, Device: "air", PullDays: 90}); err != nil {
		t.Fatal(err)
	}
	if err := StoreToken(airHome, srv.URL, testSecret); err != nil {
		t.Fatal(err)
	}
	airRep, _ := catalog.InspectDir(airClaude)
	for _, l := range airRep.Sessions() {
		if _, err := airArch.Ingest(l, archive.Options{OriginHost: "air"}); err != nil {
			t.Fatal(err)
		}
	}

	airSyncRes, err := Sync(context.Background(), airArch, RunOptions{CustomHTTP: srv.Client()})
	if err != nil {
		t.Fatalf("air Sync: %v", err)
	}
	// Air pushes 1 (`idAir`), pulls 1 (`idRecentMBP`, within 90d), and sees 1 older on server (`idOldMBP`, 120d ago).
	if airSyncRes.Pushed != 1 || airSyncRes.Pulled != 1 || airSyncRes.OlderOnServer != 1 {
		t.Fatalf("airSyncRes = %+v, want Pushed=1 Pulled=1 OlderOnServer=1", airSyncRes)
	}

	// Verify vectors and annotations arrived on Air without running llama-server!
	vSrc, airVecs, err := airArch.Store.SessionVectors(idRecentMBP)
	if err != nil || vSrc != "test-embed-v1" || len(airVecs) == 0 {
		t.Fatalf("vectors did not transfer to Air: src=%q len=%d err=%v", vSrc, len(airVecs), err)
	}
	airAnn, _ := annotate.Get(airHome, idRecentMBP)
	if airAnn.Notes["session"] != "Synced from M4 Max" {
		t.Fatalf("annotation did not transfer to Air: %+v", airAnn)
	}

	// 4. On-demand pull of the 120-day-old session onto Air (`skit sync pull <id>`).
	onDemand, err := Sync(context.Background(), airArch, RunOptions{SessionID: idOldMBP[:8], CustomHTTP: srv.Client()})
	if err != nil || onDemand.Pulled != 1 {
		t.Fatalf("on-demand pull = %+v, err=%v", onDemand, err)
	}

	// 5. Verify Web Vault cookie sign-in and `/vault/v0/*` endpoints (iPhone over Teleport).
	noRedirect := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	loginResp, err := noRedirect.PostForm(srv.URL+"/login", url.Values{"token": {testSecret}})
	if err != nil || loginResp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST /login = %v %v", loginResp, err)
	}
	cookies := loginResp.Cookies()
	loginResp.Body.Close()
	if len(cookies) == 0 {
		t.Fatal("expected skit_vault cookie from POST /login")
	}

	req, _ := http.NewRequest("GET", srv.URL+"/vault/v0/overview", nil)
	req.AddCookie(cookies[0])
	ovResp, err := srv.Client().Do(req)
	if err != nil || ovResp.StatusCode != http.StatusOK {
		t.Fatalf("vault overview = %v %v", ovResp, err)
	}
	var ovPayload struct {
		Origins  []string `json:"origins"`
		Overview struct {
			Sessions int `json:"sessions"`
		} `json:"overview"`
	}
	if err := json.NewDecoder(ovResp.Body).Decode(&ovPayload); err != nil {
		t.Fatal(err)
	}
	ovResp.Body.Close()
	if ovPayload.Overview.Sessions != 3 || len(ovPayload.Origins) != 2 {
		t.Fatalf("vault overview = %+v, want 3 sessions across [air, mbp-1]", ovPayload)
	}

	// 6. Forget `idOldMBP` on MBP, sync MBP -> skitd -> Air, and verify tombstone propagation.
	if _, err := mbpArch.Forget(&catalog.Report{}, idOldMBP); err != nil {
		t.Fatal(err)
	}
	if _, err := Sync(context.Background(), mbpArch, RunOptions{CustomHTTP: srv.Client()}); err != nil {
		t.Fatal(err)
	}
	if !vaultArch.IsForgotten(idOldMBP) {
		t.Fatal("expected skitd vault to apply forgotten tombstone")
	}
	if _, err := Sync(context.Background(), airArch, RunOptions{CustomHTTP: srv.Client()}); err != nil {
		t.Fatal(err)
	}
	if !airArch.IsForgotten(idOldMBP) {
		t.Fatal("expected Air to apply forgotten tombstone from skitd")
	}
}

func TestNativeSessionArrivalReconcilesEarlierTeleportOnVaultAndPeer(t *testing.T) {
	t.Setenv("SKIT_SYNC_NO_KEYCHAIN", "1")
	const testSecret = "vault-token-supersede-test"

	vaultHome := t.TempDir()
	vaultArch, err := archive.OpenAt(vaultHome)
	if err != nil {
		t.Fatal(err)
	}
	defer vaultArch.Close()
	vault := &VaultServer{Archive: vaultArch, Token: testSecret, Version: "v0.6.1-test", Device: "jojo-3"}
	srv := httptest.NewServer(vault.Handler())
	defer srv.Close()

	baseAt := time.Now().Add(-5 * 24 * time.Hour).UTC().Truncate(time.Second)
	sharedMsg1 := "msg_011SharedTeleportFirst"
	sharedMsg2 := "msg_011SharedTeleportSecond"

	// 1. MBP holds a rescued teleport reconstruction (`idTeleport`) and syncs FIRST.
	mbpClaude := t.TempDir()
	idTeleport := "11111111-aaaa-bbbb-cccc-000000000001"
	tpDir := filepath.Join(mbpClaude, "projects", "-private-var-folders-tmp-skit-recover")
	if err := os.MkdirAll(tpDir, 0o755); err != nil {
		t.Fatal(err)
	}
	tpLines := strings.Join([]string{
		`{"type":"teleported-from","version":"1.0","timestamp":"` + baseAt.Format(time.RFC3339) + `"}`,
		`{"type":"user","uuid":"u1","sessionId":"` + idTeleport + `","cwd":"/Users/juanv/ergo-workspaces/tools","timestamp":"` + baseAt.Format(time.RFC3339) + `","message":{"role":"user","content":[{"type":"text","text":"Design floorplan layout in /Users/jrv/ergo-workspaces/floorplaniq/README.md"}]}}`,
		`{"type":"assistant","uuid":"a1","parentUuid":"u1","requestId":"req_tp_1","timestamp":"` + baseAt.Add(10*time.Second).Format(time.RFC3339) + `","message":{"id":"` + sharedMsg1 + `","model":"claude-sonnet-4-6","stop_reason":"end_turn","usage":{"input_tokens":500,"output_tokens":150},"content":[{"type":"text","text":"Here is the layout."}]}}`,
		`{"type":"user","uuid":"u2","parentUuid":"a1","sessionId":"` + idTeleport + `","cwd":"/Users/juanv/ergo-workspaces/tools","timestamp":"` + baseAt.Add(20*time.Second).Format(time.RFC3339) + `","message":{"role":"user","content":[{"type":"text","text":"Refine rooms"}]}}`,
		`{"type":"assistant","uuid":"a2","parentUuid":"u2","requestId":"req_tp_2","timestamp":"` + baseAt.Add(30*time.Second).Format(time.RFC3339) + `","message":{"id":"` + sharedMsg2 + `","model":"claude-sonnet-4-6","stop_reason":"end_turn","usage":{"input_tokens":700,"output_tokens":200},"content":[{"type":"text","text":"Rooms refined."}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(tpDir, idTeleport+".jsonl"), []byte(tpLines), 0o600); err != nil {
		t.Fatal(err)
	}

	mbpHome := t.TempDir()
	mbpArch, err := archive.OpenAt(mbpHome)
	if err != nil {
		t.Fatal(err)
	}
	defer mbpArch.Close()
	_ = SaveConfig(mbpHome, Config{Enabled: true, URL: srv.URL, Device: "mbp-1", PullDays: 90})
	_ = StoreToken(mbpHome, srv.URL, testSecret)
	mbpRep, _ := catalog.InspectDir(mbpClaude)
	for _, l := range mbpRep.Sessions() {
		if _, err := mbpArch.Ingest(l, archive.Options{OriginHost: "mbp-1"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Sync(context.Background(), mbpArch, RunOptions{CustomHTTP: srv.Client()}); err != nil {
		t.Fatal(err)
	}

	// 2. Air pushes the NATIVE original (`idNative`, Recovered=false) SECOND.
	airClaude := t.TempDir()
	idNative := "22222222-aaaa-bbbb-cccc-000000000002"
	natDir := filepath.Join(airClaude, "projects", "-Users-jrv-ergo-workspaces-floorplaniq")
	if err := os.MkdirAll(natDir, 0o755); err != nil {
		t.Fatal(err)
	}
	natLines := strings.Join([]string{
		`{"type":"user","uuid":"u1","sessionId":"` + idNative + `","cwd":"/Users/jrv/ergo-workspaces/floorplaniq","timestamp":"` + baseAt.Format(time.RFC3339) + `","turnOrigin":{"kind":"human"},"message":{"role":"user","content":[{"type":"text","text":"Design floorplan layout"}]}}`,
		`{"type":"assistant","uuid":"a1","parentUuid":"u1","requestId":"req_nat_1","timestamp":"` + baseAt.Add(10*time.Second).Format(time.RFC3339) + `","message":{"id":"` + sharedMsg1 + `","model":"claude-sonnet-4-6","stop_reason":"end_turn","usage":{"input_tokens":500,"output_tokens":150},"content":[{"type":"text","text":"Here is the layout."}]}}`,
		`{"type":"user","uuid":"u2","parentUuid":"a1","sessionId":"` + idNative + `","cwd":"/Users/jrv/ergo-workspaces/floorplaniq","timestamp":"` + baseAt.Add(20*time.Second).Format(time.RFC3339) + `","turnOrigin":{"kind":"human"},"message":{"role":"user","content":[{"type":"text","text":"Refine rooms"}]}}`,
		`{"type":"assistant","uuid":"a2","parentUuid":"u2","requestId":"req_nat_2","timestamp":"` + baseAt.Add(30*time.Second).Format(time.RFC3339) + `","message":{"id":"` + sharedMsg2 + `","model":"claude-sonnet-4-6","stop_reason":"end_turn","usage":{"input_tokens":700,"output_tokens":200},"content":[{"type":"text","text":"Rooms refined."}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(natDir, idNative+".jsonl"), []byte(natLines), 0o600); err != nil {
		t.Fatal(err)
	}

	airHome := t.TempDir()
	airArch, err := archive.OpenAt(airHome)
	if err != nil {
		t.Fatal(err)
	}
	defer airArch.Close()
	_ = SaveConfig(airHome, Config{Enabled: true, URL: srv.URL, Device: "air", PullDays: 90})
	_ = StoreToken(airHome, srv.URL, testSecret)
	airRep, _ := catalog.InspectDir(airClaude)
	for _, l := range airRep.Sessions() {
		if _, err := airArch.Ingest(l, archive.Options{OriginHost: "air"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Sync(context.Background(), airArch, RunOptions{CustomHTTP: srv.Client()}); err != nil {
		t.Fatal(err)
	}

	// Vault must immediately list ONLY 1 non-superseded session (`idNative`), not double-count `idTeleport`.
	vaultListed, err := vaultArch.ListFiltered(&catalog.Report{}, archive.ListOptions{UseIndex: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(vaultListed) != 1 || vaultListed[0].ID != idNative {
		t.Fatalf("vault listed = %+v, want [idNative] only", vaultListed)
	}

	// 3. MBP syncs again, pulls `idNative`, and must ALSO list only `idNative` (no double cost!).
	if _, err := Sync(context.Background(), mbpArch, RunOptions{CustomHTTP: srv.Client()}); err != nil {
		t.Fatal(err)
	}
	mbpListed, err := mbpArch.ListFiltered(mbpRep, archive.ListOptions{UseIndex: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(mbpListed) != 1 || mbpListed[0].ID != idNative {
		t.Fatalf("mbp listed after sync = %+v, want [idNative] only", mbpListed)
	}
}

func TestMultiMachineLiveNowHubAndStaleLidClose(t *testing.T) {
	t.Setenv("SKIT_SYNC_NO_KEYCHAIN", "1")
	const testSecret = "vault-token-now-test"

	vaultHome := t.TempDir()
	vaultArch, err := archive.OpenAt(vaultHome)
	if err != nil {
		t.Fatal(err)
	}
	defer vaultArch.Close()
	vault := &VaultServer{Archive: vaultArch, Token: testSecret, Version: "v0.6.1-test", Device: "jojo-3"}
	srv := httptest.NewServer(vault.Handler())
	defer srv.Close()

	mbpHome := t.TempDir()
	_ = SaveConfig(mbpHome, Config{Enabled: true, URL: srv.URL, Device: "mbp-1", PullDays: 90})
	_ = StoreToken(mbpHome, srv.URL, testSecret)

	airHome := t.TempDir()
	_ = SaveConfig(airHome, Config{Enabled: true, URL: srv.URL, Device: "air", PullDays: 90})
	_ = StoreToken(airHome, srv.URL, testSecret)

	nowAt := time.Now().UTC().Truncate(time.Second)
	expWarm := nowAt.Add(45 * time.Minute)

	// Push live sessions from both MBP (Antigravity running) and Air (Claude waiting for user with warm cache).
	_, err = PushNow(context.Background(), mbpHome, NowSnapshot{
		Device:        "mbp-1",
		At:            nowAt,
		WindowMinutes: 1440,
		Sessions: []now.Session{
			{
				ID:      "conv-mbp-live",
				Harness: "antigravity",
				Project: "tools",
				Title:   "Multi-machine Now slice",
				Running: true,
				State:   now.StateTool,
				Focus:   "Testing live Now hub",
				Since:   nowAt.Add(-20 * time.Second),
				LastAt:  nowAt.Add(-5 * time.Second),
				Tools:   []now.Tool{{ID: "t1", Name: "run_command", Summary: "go test", Since: nowAt.Add(-8 * time.Second)}},
			},
		},
	}, srv.Client())
	if err != nil {
		t.Fatalf("mbp PushNow: %v", err)
	}

	hubRep, err := PushNow(context.Background(), airHome, NowSnapshot{
		Device:        "air",
		At:            nowAt,
		WindowMinutes: 1440,
		Sessions: []now.Session{
			{
				ID:      "conv-air-live",
				Harness: "claude",
				Project: "jojo-cluster",
				Title:   "Off-site backup design",
				Running: true,
				State:   now.StateYou,
				Since:   nowAt.Add(-2 * time.Minute),
				LastAt:  nowAt.Add(-2 * time.Minute),
				Host:    &now.Host{Kind: "editor", App: "Visual Studio Code", Open: "/Users/jrv/jojo-cluster", Sure: true},
				Cache: &now.Cache{
					ReadTokens:    90000,
					ContextTokens: 100000,
					HitRatio:      0.9,
					TTLSeconds:    3600,
					LastRequestAt: nowAt.Add(-15 * time.Minute),
					ExpiresAt:     &expWarm,
					SecondsLeft:   2700,
				},
			},
		},
	}, srv.Client())
	if err != nil {
		t.Fatalf("air PushNow: %v", err)
	}
	if len(hubRep.Sessions) != 2 || len(hubRep.Devices) != 2 {
		t.Fatalf("hubRep = %+v, want 2 sessions across 2 devices", hubRep)
	}

	// Verify MergeLocalAndRemoteNow on MBP marks Air's session Remote=true and strips Air's local Host window handle.
	mbpLocal := &now.Report{
		At:            nowAt,
		WindowMinutes: 60,
		Device:        "mbp-1",
		Sessions:      []now.Session{hubRep.Sessions[0]},
	}
	// Ensure mbpLocal has conv-mbp-live specifically.
	for _, s := range hubRep.Sessions {
		if s.ID == "conv-mbp-live" {
			mbpLocal.Sessions = []now.Session{s}
		}
	}
	mergedOnMBP := MergeLocalAndRemoteNow(mbpLocal, hubRep, "mbp-1", "", "", 60*time.Minute, nowAt)
	if len(mergedOnMBP.Sessions) != 2 {
		t.Fatalf("mergedOnMBP sessions = %d, want 2", len(mergedOnMBP.Sessions))
	}
	for _, s := range mergedOnMBP.Sessions {
		if s.ID == "conv-air-live" {
			if !s.Remote || s.OriginHost != "air" || s.Host != nil {
				t.Fatalf("expected Air session on MBP to have Remote=true, OriginHost=air, Host=nil; got %+v", s)
			}
		}
	}

	// Simulate Air closing its lid: 5 minutes pass without a heartbeat from Air.
	future := nowAt.Add(5 * time.Minute)
	entries := vault.snapshotNowEntries()
	staleRep := BuildHubNowReport(entries, "jojo-3", 60*time.Minute, "", "air", nil, future)
	if len(staleRep.Sessions) != 1 {
		t.Fatalf("staleRep sessions = %d, want 1", len(staleRep.Sessions))
	}
	airStale := staleRep.Sessions[0]
	if airStale.Running || airStale.State != now.StateClosed {
		t.Fatalf("expected closed-lid Air session to downgrade Running->false / State->closed, got %+v", airStale)
	}
	if airStale.Cache == nil || airStale.Cache.SecondsLeft != 40*60 {
		t.Fatalf("expected server-side prompt cache countdown to remain accurate (2400s left), got %+v", airStale.Cache)
	}
}
