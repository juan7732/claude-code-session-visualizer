//go:build integration

package integration_test

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/archive"
	skitsync "github.com/juan7732/claude-code-session-visualizer/sessionkit/sync"
	"github.com/juan7732/claude-code-session-visualizer/test/integration/harness"
)

func TestTeleportDedupImportAndVaultSync(t *testing.T) {
	t.Parallel()
	h := harness.New(t)
	h.Env = append(h.Env, "SKIT_SYNC_NO_KEYCHAIN=1")

	projDir := filepath.Join(h.ClaudeDir, "projects", "-Users-juanv-ergo-workspaces-tools")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}

	idSubset := "99999999-0000-4000-8000-000000000001"
	idCanonical := "99999999-0000-4000-8000-000000000002"

	subsetLines := []string{
		`{"type":"teleported-from","version":"1.0","timestamp":"2026-09-02T14:00:00Z"}`,
		`{"type":"user","uuid":"u1","sessionId":"` + idSubset + `","cwd":"/Users/juanv/ergo-workspaces/tools","timestamp":"2026-09-02T14:00:01Z","turnOrigin":{"kind":"human"},"message":{"role":"user","content":[{"type":"text","text":"Audit Caddy config"}]}}`,
		`{"type":"assistant","uuid":"a1","parentUuid":"u1","requestId":"r_blk_1","timestamp":"2026-09-02T14:00:03Z","message":{"id":"msg_tele_01","model":"claude-sonnet-4-6","usage":{"input_tokens":100,"output_tokens":25},"content":[{"type":"thinking","thinking":"Inspect Caddyfile."}]}}`,
		`{"type":"assistant","uuid":"a2","parentUuid":"a1","requestId":"r_blk_2","timestamp":"2026-09-02T14:00:04Z","message":{"id":"msg_tele_01","model":"claude-sonnet-4-6","stop_reason":"tool_use","usage":{"input_tokens":100,"output_tokens":25},"content":[{"type":"tool_use","id":"toolu_t1","name":"Read","input":{"file_path":"/Users/jrv/ergo-workspaces/jojo-cluster/Stacks/jojo-3/caddy/Caddyfile"}}]}}`,
		`{"type":"user","uuid":"u2","parentUuid":"a2","timestamp":"2026-09-02T14:00:05Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_t1","content":"git.jojos.local {}"}]}}`,
	}
	fullLines := append(append([]string{}, subsetLines...),
		`{"type":"assistant","uuid":"a3","parentUuid":"u2","requestId":"r_blk_3","timestamp":"2026-09-02T14:01:00Z","message":{"id":"msg_tele_02","model":"claude-sonnet-4-6","stop_reason":"end_turn","usage":{"input_tokens":120,"output_tokens":35},"content":[{"type":"text","text":"Caddyfile verified on Air."}]}}`,
	)
	fullLines[1] = strings.ReplaceAll(fullLines[1], idSubset, idCanonical)

	if err := os.WriteFile(filepath.Join(projDir, idSubset+".jsonl"), []byte(strings.Join(subsetLines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projDir, idCanonical+".jsonl"), []byte(strings.Join(fullLines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	h.Run("archive").AssertOK(t)

	// 1. Default `list --json` shows only the canonical teleport pull, with 2 coalesced actions (not 3),
	//    inferred project `-Users-jrv-ergo-workspaces-jojo-cluster`, and `origin_host: "air"`.
	listRes := h.Run("list", "--json")
	listRes.AssertOK(t)
	var rows []struct {
		ID         string `json:"id"`
		Project    string `json:"project"`
		OriginHost string `json:"origin_host"`
		Recovered  bool   `json:"recovered"`
		Requests   int    `json:"requests"`
	}
	if err := json.Unmarshal([]byte(listRes.Stdout), &rows); err != nil {
		t.Fatalf("list json: %v\n%s", err, listRes.Stdout)
	}
	if len(rows) != 1 || rows[0].ID != idCanonical || rows[0].Requests != 2 || rows[0].OriginHost != "air" || !rows[0].Recovered {
		t.Fatalf("unexpected list rows: %+v", rows)
	}
	if rows[0].Project != "-Users-jrv-ergo-workspaces-jojo-cluster" {
		t.Fatalf("project = %q, want -Users-jrv-ergo-workspaces-jojo-cluster", rows[0].Project)
	}

	// 2. `recover --check` identifies present vs missing IDs without touching credentials.
	chk := h.Run("recover", "--check", idCanonical, "session_01MissingRemoteExample", "--json")
	chk.AssertOK(t)
	if !strings.Contains(chk.Stdout, `"session_01MissingRemoteExample"`) {
		t.Fatalf("recover --check output:\n%s", chk.Stdout)
	}

	// 3. Spin up an in-process `skitd` vault and sync `h` -> `skitd` -> a second Mac harness `h2`.
	vaultDir := t.TempDir()
	vaultArch, err := archive.OpenAt(vaultDir)
	if err != nil {
		t.Fatal(err)
	}
	defer vaultArch.Close()
	const tok = "integration-vault-secret-9876543210"
	srv := httptest.NewServer((&skitsync.VaultServer{
		Archive: vaultArch,
		Token:   tok,
		Version: "test",
		Device:  "jojo-3",
	}).Handler())
	defer srv.Close()

	h.Env = append(h.Env, "SKIT_SYNC_TOKEN="+tok)
	h.Run("sync", "setup", srv.URL, "--device", "mbp-1", "--pull-days", "90").AssertOK(t)
	h.Run("sync", "run", "--json").AssertOK(t)

	h2 := harness.New(t)
	h2.Env = append(h2.Env, "SKIT_SYNC_NO_KEYCHAIN=1", "SKIT_SYNC_TOKEN="+tok)
	h2.Run("sync", "setup", srv.URL, "--device", "air", "--pull-days", "90").AssertOK(t)
	h2.Run("sync", "run", "--all", "--json").AssertOK(t)

	list2 := h2.Run("list", "--json")
	list2.AssertOK(t)
	if !strings.Contains(list2.Stdout, idCanonical) {
		t.Fatalf("expected second Mac harness to pull %s via skitd:\n%s", idCanonical, list2.Stdout)
	}
}
