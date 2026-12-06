package archive

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/catalog"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/store"
)

func TestAntigravityArtifactsMirrorIndexAndSurviveDeletion(t *testing.T) {
	root := t.TempDir()
	claudeDir := filepath.Join(root, "claude")
	agDir := filepath.Join(root, "antigravity")
	cfgDir := filepath.Join(root, "config")
	convID := "eeeeeeee-0000-0000-0000-000000000005"
	brainDir := filepath.Join(agDir, "brain", convID)
	logsDir := filepath.Join(brainDir, ".system_generated", "logs")
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(brainDir, "scratch"), 0o755); err != nil {
		t.Fatal(err)
	}
	planText := "# Architecture Plan\n\n```mermaid\nflowchart TD\n  A --> B\n```\n"
	if err := os.WriteFile(filepath.Join(brainDir, "plan.md"), []byte(planText), 0o644); err != nil {
		t.Fatal(err)
	}
	// Scratch and hidden files must NOT be indexed as user-facing deliverables.
	if err := os.WriteFile(filepath.Join(brainDir, "scratch", "tmp.txt"), []byte("ignore"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(brainDir, ".hidden"), []byte("ignore"), 0o644); err != nil {
		t.Fatal(err)
	}

	planPath := filepath.ToSlash(filepath.Join(brainDir, "plan.md"))
	jsonl := strings.Join([]string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-12-05T11:00:00Z","content":"<USER_REQUEST>Draft architecture plan</USER_REQUEST>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-12-05T11:00:05Z","model":"gemini-4-carbon-medium","input_tokens":800,"output_tokens":300,"tool_calls":[{"id":"w1","name":"write_file","args":{"Path":"` + planPath + `","Content":"# Architecture Plan","ArtifactMetadata":{"Summary":"End-to-end architecture plan with Mermaid diagram","UserFacing":true,"RequestFeedback":true}}}]}`,
		`{"step_index":2,"source":"MODEL","type":"GENERIC","created_at":"2026-12-05T11:00:06Z","content":"Created At: 2026-12-05T11:00:05Z\nCompleted At: 2026-12-05T11:00:06Z\nCreated file."}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(logsDir, "transcript_full.jsonl"), []byte(jsonl), 0o644); err != nil {
		t.Fatal(err)
	}

	rep, err := catalog.InspectAll(claudeDir, agDir, cfgDir)
	if err != nil {
		t.Fatal(err)
	}
	loc, err := rep.Find(convID)
	if err != nil {
		t.Fatal(err)
	}

	a, err := OpenAt(filepath.Join(root, "skit"))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	// Unarchived live session still surfaces artifacts via Archive.Artifacts.
	liveItems, err := a.Artifacts(rep, store.ArtifactFilter{Query: "Mermaid"})
	if err != nil || len(liveItems) != 1 || liveItems[0].Name != "plan.md" || !liveItems[0].HasMermaid || !liveItems[0].RequestFeedback {
		t.Fatalf("live artifacts = %+v %v", liveItems, err)
	}

	// Ingest mirrors plan.md into archive/.../artifacts/plan.md and indexes it in SQLite.
	if _, err := a.Ingest(loc, Options{}); err != nil {
		t.Fatal(err)
	}
	// Delete the entire live Antigravity brain directory!
	if err := os.RemoveAll(agDir); err != nil {
		t.Fatal(err)
	}

	emptyRep, err := catalog.InspectAll(claudeDir, agDir, cfgDir)
	if err != nil {
		t.Fatal(err)
	}
	archivedItems, err := a.Artifacts(emptyRep, store.ArtifactFilter{})
	if err != nil || len(archivedItems) != 1 || archivedItems[0].Summary != "End-to-end architecture plan with Mermaid diagram" {
		t.Fatalf("archived artifacts after source deletion = %+v %v", archivedItems, err)
	}

	resolved, err := a.Resolve(emptyRep, convID)
	if err != nil {
		t.Fatal(err)
	}
	doc, _, err := a.ReadArtifact(resolved, "plan.md")
	if err != nil || !doc.Exists || doc.Text != planText || !doc.HasMermaid {
		t.Fatalf("ReadArtifact from archived mirror = %+v %v", doc, err)
	}
	if _, _, err := a.ReadArtifact(resolved, "../secret.txt"); !errors.Is(err, ErrInvalidArtifactName) {
		t.Fatalf("expected ErrInvalidArtifactName on traversal, got %v", err)
	}
}
