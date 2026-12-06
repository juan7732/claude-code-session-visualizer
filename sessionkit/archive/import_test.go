package archive

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/annotate"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/catalog"
)

func TestTeleportSubsetDeduplicationAndImportFrom(t *testing.T) {
	claudeDir := t.TempDir()
	projDir := filepath.Join(claudeDir, "projects", "-Users-juanv-ergo-workspaces-tools")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}

	idEarly := "11111111-2222-3333-4444-555555555551"
	idFull := "11111111-2222-3333-4444-555555555552"

	earlyLines := []string{
		`{"type":"teleported-from","version":"1.0","timestamp":"2026-08-20T12:00:00Z"}`,
		`{"type":"user","uuid":"u1","sessionId":"` + idEarly + `","cwd":"/Users/juanv/ergo-workspaces/tools","timestamp":"2026-08-20T12:00:01Z","turnOrigin":{"kind":"human"},"message":{"role":"user","content":[{"type":"text","text":"Start feature"}]}}`,
		`{"type":"assistant","uuid":"a1","parentUuid":"u1","requestId":"r1","timestamp":"2026-08-20T12:00:02Z","message":{"id":"msg_shared_1","model":"claude-sonnet-4-6","usage":{"input_tokens":50,"output_tokens":20},"content":[{"type":"tool_use","id":"t1","name":"Read","input":{"file_path":"/Users/jrv/ergo-workspaces/ergo-work/app.go"}}]}}`,
		`{"type":"user","uuid":"u2","parentUuid":"a1","timestamp":"2026-08-20T12:00:03Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"package main"}]}}`,
	}
	fullLines := append(append([]string{}, earlyLines...),
		`{"type":"assistant","uuid":"a2","parentUuid":"u2","requestId":"r2","timestamp":"2026-08-20T12:05:00Z","message":{"id":"msg_shared_2","model":"claude-sonnet-4-6","stop_reason":"end_turn","usage":{"input_tokens":80,"output_tokens":40},"content":[{"type":"text","text":"Finished feature on Air."}]}}`,
	)
	// Give fullLines its own file sessionId so both look like separate teleport pulls on disk.
	fullLines[1] = strings.ReplaceAll(fullLines[1], idEarly, idFull)

	if err := os.WriteFile(filepath.Join(projDir, idEarly+".jsonl"), []byte(strings.Join(earlyLines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projDir, idFull+".jsonl"), []byte(strings.Join(fullLines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	homeA := t.TempDir()
	archA, err := OpenAt(homeA)
	if err != nil {
		t.Fatal(err)
	}
	defer archA.Close()

	rep, err := catalog.InspectDir(claudeDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range rep.Sessions() {
		if _, err := archA.Ingest(l, Options{}); err != nil {
			t.Fatalf("Ingest %s: %v", l.File.ID, err)
		}
	}
	if _, err := annotate.Apply(homeA, idFull, annotate.Patch{AddTags: []string{"important"}, Notes: map[string]string{"session": "Recovered from Air"}}); err != nil {
		t.Fatal(err)
	}

	// Default List hides the superseded earlier subset pull (`idEarly`), leaving `idFull` under its inferred project (`-Users-jrv-ergo-workspaces-ergo-work`).
	emptyRep := &catalog.Report{}
	rows, err := archA.List(emptyRep, "", true, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != idFull {
		t.Fatalf("List got %d rows (%+v), want only %s", len(rows), rows, idFull)
	}
	if rows[0].OriginHost != "air" || !rows[0].Recovered {
		t.Fatalf("OriginHost=%q Recovered=%v, want air / true", rows[0].OriginHost, rows[0].Recovered)
	}
	if rows[0].Project != "-Users-jrv-ergo-workspaces-ergo-work" {
		t.Fatalf("Project=%q, want -Users-jrv-ergo-workspaces-ergo-work", rows[0].Project)
	}

	// IncludeSuperseded shows both and exposes SupersededBy on idEarly.
	allRows, err := archA.ListFiltered(emptyRep, ListOptions{UseIndex: true, IncludeSuperseded: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(allRows) != 2 {
		t.Fatalf("IncludeSuperseded got %d rows, want 2", len(allRows))
	}

	// Now import `homeA` into a second machine's skit home (`homeB`) via ImportFrom.
	homeB := t.TempDir()
	archB, err := OpenAt(homeB)
	if err != nil {
		t.Fatal(err)
	}
	defer archB.Close()

	imported, err := archB.ImportFrom(homeA, Options{})
	if err != nil {
		t.Fatalf("ImportFrom: %v", err)
	}
	if len(imported) != 2 {
		t.Fatalf("imported %d sessions, want 2", len(imported))
	}
	rowsB, err := archB.List(emptyRep, "", true, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rowsB) != 1 || rowsB[0].ID != idFull || rowsB[0].OriginHost != "air" {
		t.Fatalf("archB List = %+v", rowsB)
	}
	annB, err := annotate.Get(homeB, idFull)
	if err != nil || annB.Notes["session"] != "Recovered from Air" {
		t.Fatalf("annotations did not merge on ImportFrom: %+v (%v)", annB, err)
	}
}
