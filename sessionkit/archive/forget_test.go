package archive

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/annotate"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/catalog"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/primitives"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/search"
)

func TestForgetPurgesSQLiteWALArchiveAnnotationsAndBlocksReingest(t *testing.T) {
	const canary = "canary-purged-token-9988776655"
	claudeDir := t.TempDir()
	projDir := filepath.Join(claudeDir, "projects", "-Users-me-secret")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	secretID := "11111111-0000-0000-0000-000000000099"
	keepID := "22222222-0000-0000-0000-000000000088"

	secretJSONL := `{"type":"user","uuid":"u1","sessionId":"` + secretID + `","cwd":"/Users/me/secret","turnOrigin":"human","timestamp":"2026-12-05T10:00:00Z","message":{"role":"user","content":"Deploy with key ` + canary + `"}}` + "\n" +
		`{"type":"assistant","uuid":"a1","parentUuid":"u1","requestId":"r1","sessionId":"` + secretID + `","timestamp":"2026-12-05T10:00:02Z","message":{"model":"claude-fable-5-1","stop_reason":"end_turn","content":[{"type":"tool_use","id":"t1","name":"Write","input":{"file_path":"/Users/me/secret/config.env","content":"` + canary + `"}}],"usage":{"input_tokens":10,"output_tokens":20}}}` + "\n" +
		`{"type":"user","uuid":"u2","parentUuid":"a1","sessionId":"` + secretID + `","timestamp":"2026-12-05T10:00:03Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"wrote ` + canary + `"}]}}` + "\n"
	keepJSONL := `{"type":"user","uuid":"ku1","sessionId":"` + keepID + `","cwd":"/Users/me/secret","turnOrigin":"human","timestamp":"2026-12-05T11:00:00Z","message":{"role":"user","content":"Harmless note to keep"}}` + "\n" +
		`{"type":"assistant","uuid":"ka1","parentUuid":"ku1","requestId":"kr1","sessionId":"` + keepID + `","timestamp":"2026-12-05T11:00:02Z","message":{"model":"claude-fable-5-1","stop_reason":"end_turn","content":[{"type":"text","text":"Kept cleanly."}],"usage":{"input_tokens":8,"output_tokens":12}}}` + "\n"

	secretSrc := filepath.Join(projDir, secretID+".jsonl")
	if err := os.WriteFile(secretSrc, []byte(secretJSONL), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projDir, keepID+".jsonl"), []byte(keepJSONL), 0o600); err != nil {
		t.Fatal(err)
	}

	skitHome := t.TempDir()
	a, err := OpenAt(skitHome)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	rep, err := catalog.InspectDir(claudeDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range rep.Sessions() {
		if _, err := a.Ingest(l, Options{}); err != nil {
			t.Fatal(err)
		}
	}
	// Seed a .prev-* snapshot and an annotation on secretID too.
	prevCopy := a.Path("-Users-me-secret", secretID) + ".prev-20261205T100000Z"
	if err := os.WriteFile(prevCopy, []byte(canary), 0o600); err != nil {
		t.Fatal(err)
	}
	pinned := true
	if _, err := annotate.Apply(skitHome, secretID, annotate.Patch{Pinned: &pinned, Notes: map[string]string{"session": canary}}); err != nil {
		t.Fatal(err)
	}
	// Seed chunks and fake vectors for both sessions so orphaned vector pruning is exercised.
	if _, err := a.Store.UseVectorSource("test-v1"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ChunkSession(context.Background(), secretID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ChunkSession(context.Background(), keepID); err != nil {
		t.Fatal(err)
	}
	chunks, err := a.Store.ChunksWithoutVector(100)
	if err != nil || len(chunks) < 2 {
		t.Fatalf("ChunksWithoutVector = %d, err=%v", len(chunks), err)
	}
	hashes := make([][]byte, len(chunks))
	vecs := make([][]byte, len(chunks))
	for i, ch := range chunks {
		hashes[i] = ch.Hash
		vecs[i] = []byte{1, 0, 0, 0}
	}
	if err := a.Store.PutVectors(hashes, vecs); err != nil {
		t.Fatal(err)
	}

	// Forget secretID while its source file STILL exists in claudeDir.
	res, err := a.Forget(rep, secretID[:8])
	if err != nil {
		t.Fatalf("Forget: %v", err)
	}
	if res.ID != secretID || !res.RemovedIndex || !res.RemovedAnnotation || res.RemovedFiles < 2 || res.PrunedVectors < 1 || !res.Forgotten {
		t.Fatalf("unexpected ForgetResult: %+v", res)
	}
	// Source file in ~/.claude must NEVER be deleted or modified!
	if _, err := os.Stat(secretSrc); err != nil {
		t.Fatalf("source transcript was touched: %v", err)
	}

	// 1. Gone from List, Resolve, Search, FileNow, Primitives, and Verify is clean.
	rows, err := a.List(rep, "", true, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != keepID {
		t.Fatalf("List after Forget = %+v, want only %s", rows, keepID)
	}
	if _, err := a.Resolve(rep, secretID); err == nil {
		t.Fatal("expected Resolve on forgotten session to fail")
	}
	hits, err := search.Search(context.Background(), a.Store, nil, "canary", search.Options{})
	if err != nil || len(hits) != 0 {
		t.Fatalf("Search for canary after Forget = %+v, err=%v", hits, err)
	}
	if _, err := a.FileNow("/Users/me/secret/config.env", "", false); err != ErrUntouched {
		t.Fatalf("FileNow after Forget = %v, want ErrUntouched", err)
	}
	primRep, err := primitives.Read(a.Store, primitives.Places{ClaudeDir: claudeDir}, primitives.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if primRep.Sessions != 1 {
		t.Fatalf("Primitives.Sessions = %d, want 1", primRep.Sessions)
	}
	checks, err := a.Verify(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(checks) != 1 || checks[0].ID != keepID || checks[0].Status != "ok" {
		t.Fatalf("Verify after Forget = %+v", checks)
	}

	// 2. Background Ingest without Unforget is a no-op ("forgotten").
	for _, l := range rep.Sessions() {
		if l.File.ID == secretID {
			ing, err := a.Ingest(l, Options{})
			if err != nil || ing.Action != "forgotten" {
				t.Fatalf("Ingest on forgotten session = %+v, err=%v", ing, err)
			}
		}
	}

	// 3. Byte-for-byte scan across skitHome (skit.sqlite, -wal, -shm, archive/, annotations.json):
	// the canary secret must not appear anywhere!
	err = filepath.WalkDir(skitHome, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil || d.IsDir() {
			return werr
		}
		b, rerr := os.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		if bytes.Contains(b, []byte(canary)) {
			t.Errorf("canary leaked in %s (%d bytes)", p, len(b))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// 4. Explicit Unforget allows archiving again when requested.
	for _, l := range rep.Sessions() {
		if l.File.ID == secretID {
			ing, err := a.Ingest(l, Options{Unforget: true})
			if err != nil || ing.Action != "archived" {
				t.Fatalf("Ingest with Unforget = %+v, err=%v", ing, err)
			}
		}
	}
}
