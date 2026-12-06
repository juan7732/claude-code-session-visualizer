package pricing

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestStarterMatchingAndLongestPrefix(t *testing.T) {
	tb := Starter()
	cases := []struct {
		model string
		want  float64
	}{
		{"claude-fable-5-1", 5},
		{"claude-opus-4-6", 5},
		{"claude-opus-4-1-20250805", 15},
		{"claude-opus-4-0-20250514", 15},
		{"claude-sonnet-4-5-20250929", 3},
		{"claude-haiku-4-5-20251001", 1},
		{"claude-haiku-5-5", 1},
		{"gemini-4-carbon-medium", 2},
		{"gemini-4-neon-high", 0.5},
		{"gemini-2.5-pro-preview", 1.25},
		{"gemini-2.5-flash", 0.3},
	}
	for _, tc := range cases {
		r, ok := tb.Match(tc.model)
		if !ok || r.InputPerMillion != tc.want {
			t.Fatalf("Match(%q) = (%+v, %v), want input=%v", tc.model, r, ok, tc.want)
		}
	}
	if _, ok := tb.Match("unknown-model-1"); ok {
		t.Fatal("unknown model must not match")
	}

	// Exact ID beats wildcard prefix even when shorter/equal.
	custom := Starter()
	custom.Models["claude-sonnet-4-special"] = Rates{InputPerMillion: 99, OutputPerMillion: 199}
	if r, ok := custom.Match("claude-sonnet-4-special"); !ok || r.InputPerMillion != 99 {
		t.Fatalf("exact match failed: %+v %v", r, ok)
	}
}

func TestComputeCostAndCacheSavings(t *testing.T) {
	tb := Starter()

	// Synthetic model always has exact zero cost.
	if c, s, ok := tb.Compute(SyntheticModel, Tokens{Input: 500, Output: 500}); !ok || c != 0 || s != 0 {
		t.Fatalf("synthetic = %v %v %v", c, s, ok)
	}

	// Unknown model is never estimated.
	if _, _, ok := tb.Compute("mystery-v1", Tokens{Input: 100, Output: 50}); ok {
		t.Fatal("unknown model must return ok=false")
	}

	// Claude Sonnet 4: $3 in, $15 out, $3.75 5m write, $6 1h write, $0.30 read.
	// 100k uncached in ($0.30) + 200k 1h write ($1.20) + 1M cache read ($0.30) + 50k out ($0.75) = $2.55.
	// Without cache: (100k + 200k + 1M) * $3 ($3.90) + 50k * $15 ($0.75) = $4.65.
	// Saved by cache: $4.65 - $2.55 = $2.10 (1M * $2.70 read discount - 200k * $3.00 1h surcharge).
	cost, saved, ok := tb.Compute("claude-sonnet-4-5", Tokens{
		Input:         100_000,
		Output:        50_000,
		CacheCreation: 200_000,
		CacheWrite1h:  200_000,
		CacheRead:     1_000_000,
	})
	if !ok || !near(cost, 2.55) || !near(saved, 2.10) {
		t.Fatalf("sonnet = cost %v saved %v ok %v, want 2.55 / 2.10", cost, saved, ok)
	}

	// Gemini 4 Carbon: $2 in, $12 out, $0 write surcharge, $0.20 read.
	// 10k in ($0.02) + 500k cache read ($0.10) + 5k out ($0.06) = $0.18.
	// Saved by cache: 500k * ($2.00 - $0.20) = $0.90.
	gCost, gSaved, ok := tb.Compute("gemini-4-carbon-medium", Tokens{
		Input:     10_000,
		Output:    5_000,
		CacheRead: 500_000,
	})
	if !ok || !near(gCost, 0.18) || !near(gSaved, 0.90) {
		t.Fatalf("gemini = cost %v saved %v ok %v, want 0.18 / 0.90", gCost, gSaved, ok)
	}
}

func TestLoadOrCreateNeverOverwritesUserEdits(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pricing.json")

	st := Inspect(path)
	if st.Exists || st.Rules == 0 {
		t.Fatalf("before creation: %+v", st)
	}

	tb, err := LoadOrCreate(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("pricing.json mode = %o, want 0600", perm)
	}
	origDigest := tb.Digest()

	// User replaces pricing.json with a single custom rule.
	userJSON := `{"updated":"custom","models":{"my-local-*":{"input_per_million":1,"output_per_million":2,"cache_write_5m_per_million":1,"cache_write_1h_per_million":1,"cache_read_per_million":0.1}}}` + "\n"
	if err := os.WriteFile(path, []byte(userJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	tb2, err := LoadOrCreate(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(tb2.Models) != 1 || tb2.Updated != "custom" || tb2.Digest() == origDigest {
		t.Fatalf("LoadOrCreate overwrote or ignored user edits: %+v", tb2)
	}
}
