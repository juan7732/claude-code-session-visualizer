// Package pricing computes API-equivalent USD costs and prompt-cache savings
// from a local, user-editable pricing table (~/.sessionkit/pricing.json).
//
// SPEC: docs/decisions/0003-pricing-table.md and docs/tenets.md (Tenet 4:
// exact numbers beat fast estimates). Never makes network requests, never
// overwrites a user's pricing.json, and never estimates an unknown model.
package pricing

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// SyntheticModel is the pseudo-model name harnesses write for synthetic local
// records that made no API request and therefore have zero cost.
const SyntheticModel = "<synthetic>"

// Rates are USD prices per 1,000,000 tokens for one model or model family.
type Rates struct {
	InputPerMillion        float64 `json:"input_per_million"`
	OutputPerMillion       float64 `json:"output_per_million"`
	CacheWrite5mPerMillion float64 `json:"cache_write_5m_per_million"`
	CacheWrite1hPerMillion float64 `json:"cache_write_1h_per_million"`
	CacheReadPerMillion    float64 `json:"cache_read_per_million"`
}

// Tokens are the token counts of one request or aggregated span.
type Tokens struct {
	Input         int
	Output        int
	CacheCreation int
	CacheWrite5m  int
	CacheWrite1h  int
	CacheRead     int
}

// Table maps model IDs or prefix patterns (trailing '*') to token rates.
type Table struct {
	Updated string           `json:"updated,omitempty"`
	Note    string           `json:"note,omitempty"`
	Models  map[string]Rates `json:"models"`
}

// Status describes the pricing table file on disk for `skit doctor`.
type Status struct {
	Path    string `json:"path"`
	Exists  bool   `json:"exists"`
	Rules   int    `json:"rules"`
	Updated string `json:"updated,omitempty"`
	Warning string `json:"warning,omitempty"`
}

// Starter returns skit's built-in starter pricing table. Users may edit or
// replace ~/.sessionkit/pricing.json to adjust rates or add models.
func Starter() *Table {
	return &Table{
		Updated: "2026-12-05",
		Note:    "USD per 1M tokens for API-equivalent session value. Exact model IDs win first, then the longest prefix ending in '*'. Unknown models report unknown cost.",
		Models: map[string]Rates{
			"claude-fable-*": {
				InputPerMillion:        5,
				OutputPerMillion:       25,
				CacheWrite5mPerMillion: 6.25,
				CacheWrite1hPerMillion: 10,
				CacheReadPerMillion:    0.5,
			},
			"claude-opus-4*": {
				InputPerMillion:        5,
				OutputPerMillion:       25,
				CacheWrite5mPerMillion: 6.25,
				CacheWrite1hPerMillion: 10,
				CacheReadPerMillion:    0.5,
			},
			"claude-opus-4-0*": {
				InputPerMillion:        15,
				OutputPerMillion:       75,
				CacheWrite5mPerMillion: 18.75,
				CacheWrite1hPerMillion: 30,
				CacheReadPerMillion:    1.5,
			},
			"claude-opus-4-1*": {
				InputPerMillion:        15,
				OutputPerMillion:       75,
				CacheWrite5mPerMillion: 18.75,
				CacheWrite1hPerMillion: 30,
				CacheReadPerMillion:    1.5,
			},
			"claude-sonnet-4*": {
				InputPerMillion:        3,
				OutputPerMillion:       15,
				CacheWrite5mPerMillion: 3.75,
				CacheWrite1hPerMillion: 6,
				CacheReadPerMillion:    0.3,
			},
			"claude-haiku-4-5*": {
				InputPerMillion:        1,
				OutputPerMillion:       5,
				CacheWrite5mPerMillion: 1.25,
				CacheWrite1hPerMillion: 2,
				CacheReadPerMillion:    0.1,
			},
			"claude-haiku-5*": {
				InputPerMillion:        1,
				OutputPerMillion:       5,
				CacheWrite5mPerMillion: 1.25,
				CacheWrite1hPerMillion: 2,
				CacheReadPerMillion:    0.1,
			},
			"gemini-4-carbon-*": {
				InputPerMillion:        2,
				OutputPerMillion:       12,
				CacheWrite5mPerMillion: 0,
				CacheWrite1hPerMillion: 0,
				CacheReadPerMillion:    0.2,
			},
			"gemini-4-neon-*": {
				InputPerMillion:        0.5,
				OutputPerMillion:       3,
				CacheWrite5mPerMillion: 0,
				CacheWrite1hPerMillion: 0,
				CacheReadPerMillion:    0.05,
			},
			"gemini-2.5-pro*": {
				InputPerMillion:        1.25,
				OutputPerMillion:       10,
				CacheWrite5mPerMillion: 0,
				CacheWrite1hPerMillion: 0,
				CacheReadPerMillion:    0.125,
			},
			"gemini-2.5-flash*": {
				InputPerMillion:        0.3,
				OutputPerMillion:       2.5,
				CacheWrite5mPerMillion: 0,
				CacheWrite1hPerMillion: 0,
				CacheReadPerMillion:    0.03,
			},
		},
	}
}

// Load reads a pricing table from path.
func Load(path string) (*Table, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var t Table
	if err := json.Unmarshal(b, &t); err != nil {
		return nil, fmt.Errorf("pricing table %s: %w", path, err)
	}
	if t.Models == nil {
		t.Models = map[string]Rates{}
	}
	return &t, nil
}

// LoadOrCreate loads path if present, or writes Starter() with mode 0600 when
// missing. Existing files are never overwritten, even if another process
// creates the file concurrently.
func LoadOrCreate(path string) (*Table, error) {
	if t, err := Load(path); err == nil {
		return t, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	starter := Starter()
	b, err := json.MarshalIndent(starter, "", "  ")
	if err != nil {
		return nil, err
	}
	b = append(b, '\n')
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return Load(path)
	}
	if err != nil {
		return nil, err
	}
	_, werr := f.Write(b)
	cerr := f.Close()
	if werr != nil {
		return nil, werr
	}
	if cerr != nil {
		return nil, cerr
	}
	return starter, nil
}

// Inspect checks the pricing table at path without creating or modifying it.
func Inspect(path string) Status {
	st := Status{Path: path}
	t, err := Load(path)
	if errors.Is(err, fs.ErrNotExist) {
		def := Starter()
		st.Rules = len(def.Models)
		st.Updated = def.Updated
		return st
	}
	if err != nil {
		st.Exists = true
		st.Warning = err.Error()
		return st
	}
	st.Exists = true
	st.Rules = len(t.Models)
	st.Updated = t.Updated
	return st
}

// Digest returns a short content hash of the table's model rates so the index
// knows when a user edited pricing.json and cached summaries need refreshing.
func (t *Table) Digest() string {
	if t == nil {
		return ""
	}
	// encoding/json sorts map keys deterministically.
	b, _ := json.Marshal(t.Models)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// Match looks up rates for model: exact ID match first, else longest prefix
// pattern ending in '*'. Returns false when no rule matches.
func (t *Table) Match(model string) (Rates, bool) {
	if t == nil || model == "" {
		return Rates{}, false
	}
	if r, ok := t.Models[model]; ok {
		return r, true
	}
	var best Rates
	bestLen := -1
	for pat, r := range t.Models {
		if !strings.HasSuffix(pat, "*") {
			continue
		}
		prefix := strings.TrimSuffix(pat, "*")
		if strings.HasPrefix(model, prefix) && len(prefix) > bestLen {
			best = r
			bestLen = len(prefix)
		}
	}
	if bestLen < 0 {
		return Rates{}, false
	}
	return best, true
}

// Compute returns the API-equivalent cost and net prompt-cache savings in USD
// for one request. SyntheticModel always costs $0 with $0 cache savings. Any
// unmatched real model returns ok=false (Tenet 4: unknown, never estimated).
func (t *Table) Compute(model string, tok Tokens) (costUSD, cacheSavedUSD float64, ok bool) {
	if model == SyntheticModel {
		return 0, 0, true
	}
	r, found := t.Match(model)
	if !found {
		return 0, 0, false
	}
	w5m := tok.CacheWrite5m
	w1h := tok.CacheWrite1h
	if rem := tok.CacheCreation - w5m - w1h; rem > 0 {
		w5m += rem
	}
	costUSD = (float64(tok.Input)*r.InputPerMillion +
		float64(tok.Output)*r.OutputPerMillion +
		float64(w5m)*r.CacheWrite5mPerMillion +
		float64(w1h)*r.CacheWrite1hPerMillion +
		float64(tok.CacheRead)*r.CacheReadPerMillion) / 1_000_000

	surcharge5m := max(0, r.CacheWrite5mPerMillion-r.InputPerMillion)
	surcharge1h := max(0, r.CacheWrite1hPerMillion-r.InputPerMillion)
	readDiscount := float64(tok.CacheRead) * (r.InputPerMillion - r.CacheReadPerMillion)
	writeSurcharge := float64(w5m)*surcharge5m + float64(w1h)*surcharge1h
	cacheSavedUSD = (readDiscount - writeSurcharge) / 1_000_000
	return costUSD, cacheSavedUSD, true
}
