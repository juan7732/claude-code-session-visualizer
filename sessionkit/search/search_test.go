package search

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/store"
)

func TestTermsAndQuery(t *testing.T) {
	got := Terms("Where did we talk about the ENOTFOUND error, in session 36086585?")
	want := []string{"talk", "enotfound", "error", "36086585"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Terms = %v, want %v", got, want)
	}
	if FTSQuery(got, true) != `"talk" OR "enotfound" OR "error" OR "36086585"*` {
		t.Fatalf("FTSQuery = %s", FTSQuery(got, true))
	}
	// A question keeps its subject and loses the words every text has.
	if got := Terms("How did we figure out how to get ergo into winget?"); !reflect.DeepEqual(got, []string{"figure", "get", "ergo", "winget"}) {
		t.Fatalf("Terms of a question = %v", got)
	}
	if got := Terms("What is it that they were doing there?"); len(got) != 0 {
		t.Fatalf("a question of nothing but function words has no terms, got %v", got)
	}
	// Versions, dates and numbered names stay whole and are searched as a
	// phrase; hyphenated words and ids with letters in every part do not.
	got = Terms("Does v0.6.0 merit a 0.5.1? See 2026-11-10, issue-3, gemma-embedding-2, co-authored-by toolu_01abc 3.5.")
	want = []string{"v0 6 0", "merit", "0 5 1", "see", "2026 11 10", "issue 3", "gemma embedding 2", "co", "authored", "toolu", "01abc", "3 5"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Terms with numbered words =\n  %q\nwant\n  %q", got, want)
	}
	if q := FTSQuery([]string{"merit", "0 5 1"}, true); q != `"merit" OR "0 5 1"*` {
		t.Fatalf("FTSQuery with a phrase = %s", q)
	}
	if !IsLookup([]string{"0 5 1"}) || !IsLookup([]string{"v0 6 0"}) {
		t.Fatal("a version is a lookup")
	}
	if coverage([]string{"0 5 1", "merit"}, "does it merit a 0.5.1 instead") != 1 || coverage([]string{"0 5 1"}, "0.5 and 1.5.0") != 0 || coverage([]string{"0 5 1"}, "port 5 of 10.5.12") != 0 {
		t.Fatal("coverage of a phrase term wrong")
	}
	if !IsLookup([]string{"e1234", "toolu_01abc"}) || IsLookup([]string{"error", "e1234"}) || IsLookup(nil) {
		t.Fatal("IsLookup wrong")
	}
	if coverage([]string{"grok", "zebra"}, "Grokking the zebras") != 1 || coverage([]string{"grok", "lion"}, "zebras") != 0 {
		t.Fatal("coverage wrong")
	}
}

func TestPorterStemAndInflectedSearch(t *testing.T) {
	pairs := [][2]string{
		{"failing", "failed"},
		{"migrations", "migration"},
		{"running", "runs"},
		{"stopping", "stopped"},
		{"queries", "query"},
		{"archiving", "archived"},
		{"ponies", "poni"},
		{"caresses", "caress"},
		{"relational", "relate"},
	}
	for _, p := range pairs {
		if a, b := porterStem(p[0]), porterStem(p[1]); a != b {
			t.Fatalf("porterStem(%q) = %q != porterStem(%q) = %q", p[0], a, p[1], b)
		}
	}
	// Identifiers with digits stay exact.
	if porterStem("e1234") != "e1234" || porterStem("01abc") != "01abc" {
		t.Fatal("porterStem altered an identifier with digits")
	}
	if coverage([]string{"failing", "migrations"}, "the database migration failed at step two") != 1 {
		t.Fatal("coverage dropped stemmed match for failing migrations")
	}
	if coverage([]string{"running", "tests"}, "one test run timed out") != 1 {
		t.Fatal("coverage dropped stemmed match for running tests")
	}

	// End-to-end against SQLite FTS5 ("porter unicode61"): inflected multi-word
	// queries keep their hits instead of falling below the 0.5 coverage floor,
	// while segments matching only one common word are still filtered out.
	st, err := store.Open(filepath.Join(t.TempDir(), "skit.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	if err := st.UpsertSummary(store.SessionRow{
		ID: "s1", Project: "proj", SourcePath: "/p", Title: "Migrations",
		FirstAt: now, LastAt: now, Summary: []byte(`{}`),
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceSegments("s1", []store.Segment{
		{Session: "s1", Turn: 0, Action: 0, Kind: "assistant", At: now, Text: "The schema migration failed because a foreign key pointed at the old table."},
		{Session: "s1", Turn: 1, Action: 1, Kind: "tool_result", At: now, Text: " build failed with exit status 1"},
		{Session: "s1", Turn: 2, Action: 2, Kind: "assistant", At: now, Text: "Every integration test run passed on macOS and Linux."},
	}); err != nil {
		t.Fatal(err)
	}

	// Two-word inflected query ("failing migrations"): previously both words had
	// coverage 0 against "migration failed" and Turn 0 was dropped (< 0.5); now
	// Turn 0 comes first with coverage 1 ahead of Turn 1 (coverage 0.5).
	hits, err := Run(st, "failing migrations", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 || hits[0].Turn != 0 || hits[0].Coverage != 1 || hits[1].Turn != 1 {
		t.Fatalf("Run(\"failing migrations\") = %+v, want turn 0 first with coverage 1", hits)
	}

	// Three-word inflected query: Turn 0 matches all three stems (coverage 1),
	// while Turn 1 matches only "failed" (1/3 < 0.5) and is dropped.
	hits, err = Run(st, "failing schema migrations", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Turn != 0 || hits[0].Coverage != 1 {
		t.Fatalf("Run(\"failing schema migrations\") = %+v, want only turn 0 with coverage 1", hits)
	}

	hits, err = Run(st, "running integration tests", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Turn != 2 || hits[0].Coverage != 1 {
		t.Fatalf("Run(\"running integration tests\") = %+v, want only turn 2 with coverage 1", hits)
	}
}
