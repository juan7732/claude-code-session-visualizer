package catalog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func seed(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"cleanupPeriodDays": 90}`), 0o644))
	proj := filepath.Join(dir, "projects", "-Users-me-work")
	must(os.MkdirAll(filepath.Join(proj, "11111111-2222-3333-4444-555555555555", "subagents"), 0o755))
	must(os.WriteFile(filepath.Join(proj, "11111111-2222-3333-4444-555555555555.jsonl"), []byte("{\"type\":\"user\"}\n"), 0o644))
	must(os.WriteFile(filepath.Join(proj, "11111111-2222-3333-4444-555555555555", "subagents", "agent-abc.jsonl"), []byte("{}\n{}\n"), 0o644))
	must(os.WriteFile(filepath.Join(proj, "11111111-2222-3333-4444-555555555555.orphaned-123-x.jsonl"), []byte("{}\n"), 0o644))
	must(os.WriteFile(filepath.Join(proj, "notes.txt"), []byte("ignored"), 0o644))
	must(os.MkdirAll(filepath.Join(dir, "projects", "-Users-me-empty", "memory"), 0o755))
	must(os.MkdirAll(filepath.Join(dir, "sessions"), 0o755))
	must(os.WriteFile(filepath.Join(dir, "sessions", "42.json"), []byte(`{"pid":42,"sessionId":"11111111-2222-3333-4444-555555555555","cwd":"/Users/me/work","name":"work-a1","status":"busy","version":"2.1.319"}`), 0o644))
	must(os.WriteFile(filepath.Join(dir, "sessions", "42.abc.key"), []byte(`{}`), 0o600))
	return dir
}

func TestInspectDir(t *testing.T) {
	r, err := InspectDir(seed(t))
	if err != nil {
		t.Fatal(err)
	}
	if !r.Exists {
		t.Fatal("expected Exists")
	}
	if r.Retention.CleanupPeriodDays != 90 || r.Retention.Source == "default" {
		t.Fatalf("retention = %+v", r.Retention)
	}
	if len(r.Projects) != 1 {
		t.Fatalf("projects with sessions = %d, want 1 (empty project skipped)", len(r.Projects))
	}
	p := r.Projects[0]
	if p.Slug != "-Users-me-work" || len(p.Sessions) != 2 {
		t.Fatalf("project = %+v", p)
	}
	if r.Totals.Sessions != 1 || r.Totals.Orphaned != 1 || r.Totals.Subagents != 1 {
		t.Fatalf("totals = %+v", r.Totals)
	}
	if len(r.Live) != 1 || r.Live[0].PID != 42 || r.Live[0].Status != "busy" {
		t.Fatalf("live = %+v", r.Live)
	}
}

func TestLiveSessionEmitsSnakeCaseAndReadsCamelCase(t *testing.T) {
	raw := `{"pid":42,"sessionId":"s1","cwd":"/w","name":"n","status":"waiting","version":"2","waitingFor":"approve","startedAt":10,"updatedAt":20,"statusUpdatedAt":30}`
	var l LiveSession
	if err := json.Unmarshal([]byte(raw), &l); err != nil {
		t.Fatal(err)
	}
	if l.SessionID != "s1" || l.WaitingFor != "approve" || l.StartedAt != 10 || l.UpdatedAt != 20 || l.StatusUpdatedAt != 30 {
		t.Fatalf("decoded = %+v", l)
	}
	b, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{`"session_id":"s1"`, `"waiting_for":"approve"`, `"started_at":10`, `"updated_at":20`, `"status_updated_at":30`} {
		if !strings.Contains(s, want) {
			t.Fatalf("marshaled LiveSession missing %s: %s", want, s)
		}
	}
	for _, bad := range []string{`"sessionId"`, `"waitingFor"`, `"startedAt"`, `"updatedAt"`, `"statusUpdatedAt"`} {
		if strings.Contains(s, bad) {
			t.Fatalf("marshaled LiveSession leaked camelCase %s: %s", bad, s)
		}
	}
	var roundTrip LiveSession
	if err := json.Unmarshal(b, &roundTrip); err != nil || roundTrip != l {
		t.Fatalf("round-trip = %+v %v", roundTrip, err)
	}
}

func TestInspectMissingDir(t *testing.T) {
	r, err := InspectDir(filepath.Join(t.TempDir(), "nope"))
	if err != nil {
		t.Fatal(err)
	}
	if r.Exists || len(r.Warnings) != 1 || r.Retention.CleanupPeriodDays != DefaultCleanupPeriodDays {
		t.Fatalf("report = %+v", r)
	}
}

func TestDirHonoursConfigDir(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "/tmp/elsewhere")
	d, err := Dir()
	if err != nil || d != "/tmp/elsewhere" {
		t.Fatalf("Dir() = %q, %v", d, err)
	}
}
