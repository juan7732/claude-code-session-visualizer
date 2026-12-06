package archive

import (
	"context"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/catalog"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/embed"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/embed/embedtest"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/search"
)

// fakeEmbedder is the real embed.Embedder talking to a stand-in for
// llama-server over HTTP.
func fakeEmbedder(t *testing.T, source string) (*embed.Embedder, *embedtest.Server) {
	t.Helper()
	fake := &embedtest.Server{}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	return embed.NewClientEmbedder(&embed.Client{BaseURL: srv.URL}, source), fake
}

func TestEmbedCoversTheIndexOnceAndSurvivesReindexing(t *testing.T) {
	_, l := seedProse(t)
	a, err := OpenAt(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if _, err := a.Ingest(l, Options{}); err != nil {
		t.Fatal(err)
	}
	e, fake := fakeEmbedder(t, "fake v1")
	ctx := context.Background()

	var lastDone, lastTotal int
	res, err := a.Embed(ctx, e, func(done, total int) { lastDone, lastTotal = done, total })
	if err != nil {
		t.Fatal(err)
	}
	if res.Cut == 0 || res.Embedded == 0 || res.Texts == 0 || res.Vectors != res.Texts || res.Source != "fake v1" {
		t.Fatalf("first embed = %+v", res)
	}
	if lastDone != res.Embedded || lastTotal != res.Embedded {
		t.Fatalf("progress ended at %d of %d, embedded %d", lastDone, lastTotal, res.Embedded)
	}
	if res.Bytes != int64(res.Vectors)*2*embed.Dimensions {
		t.Fatalf("%d vectors take %d bytes, want 1,536 each", res.Vectors, res.Bytes)
	}
	first := res
	asked := fake.Texts.Load()
	if asked != int64(res.Embedded) {
		t.Fatalf("the server embedded %d texts for %d vectors", asked, res.Embedded)
	}

	// Nothing to do the second time: no segment cut, no text sent.
	res, err = a.Embed(ctx, e, nil)
	if err != nil || res.Cut != 0 || res.Embedded != 0 || fake.Texts.Load() != asked {
		t.Fatalf("second embed = %+v %v (server texts %d → %d)", res, err, asked, fake.Texts.Load())
	}

	// Re-indexing a session replaces its segments, which takes their chunks
	// with them. The text is the same, so the vectors are found again by hash
	// and the model is not asked.
	s, _, err := a.Load(proseID)
	if err != nil {
		t.Fatal(err)
	}
	segs := Segments(s)
	if err := a.Store.ReplaceSegments(proseID, segs); err != nil {
		t.Fatal(err)
	}
	if c, _ := a.Store.VectorCounts(); c.Chunks != 0 {
		t.Fatalf("chunks should go with their segments, %d left", c.Chunks)
	}
	res, err = a.Embed(ctx, e, nil)
	if err != nil || res.Cut != first.Cut || res.Embedded != 0 || res.Vectors != first.Vectors || fake.Texts.Load() != asked {
		t.Fatalf("after re-indexing = %+v %v (server texts %d → %d)", res, err, asked, fake.Texts.Load())
	}

	// A session that lost text loses the vectors nothing else uses.
	var fewer = segs[:0:0]
	dropped := false
	for _, g := range segs {
		if !dropped && g.Kind == "assistant" && len(embed.Chunks(g.Text, embed.MaxChunkRunes)) > 0 {
			dropped = true
			continue
		}
		fewer = append(fewer, g)
	}
	if !dropped {
		t.Fatal("the fixture has no assistant text worth a vector")
	}
	if err := a.Store.ReplaceSegments(proseID, fewer); err != nil {
		t.Fatal(err)
	}
	res, err = a.Embed(ctx, e, nil)
	if err != nil || res.Pruned == 0 || res.Vectors != res.Texts || res.Vectors >= first.Vectors {
		t.Fatalf("after losing a segment = %+v %v", res, err)
	}
	remaining := res.Vectors

	// Another model: every vector is dropped and made again, never mixed.
	e2, fake2 := fakeEmbedder(t, "fake v2")
	res, err = a.Embed(ctx, e2, nil)
	if err != nil || res.Dropped != remaining || res.Embedded != remaining || res.Source != "fake v2" || fake2.Texts.Load() != int64(remaining) {
		t.Fatalf("after changing the source = %+v %v", res, err)
	}
}

func TestEmbedLeavesToolOutputToKeywordSearch(t *testing.T) {
	_, l := seedProse(t)
	a, err := OpenAt(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if _, err := a.Ingest(l, Options{}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Chunk(context.Background()); err != nil {
		t.Fatal(err)
	}
	rows, err := a.Store.DB().Query(`SELECT g.kind, count(*) FROM chunks c JOIN segments g ON g.id = c.segment GROUP BY g.kind`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	kinds := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		rows.Scan(&k, &n)
		kinds[k] = n
	}
	// Four prompts (the fifth is "ok"), one thinking block, and six pieces of
	// replies: four short ones, the long reply in two (cut at the paragraph
	// where it changes subject), and "Done." left out.
	if kinds["prompt"] != 4 || kinds["thinking"] != 1 || kinds["assistant"] != 6 {
		t.Fatalf("chunks by kind = %v, want prompt 4, thinking 1, assistant 6", kinds)
	}
	var second string
	if err := a.Store.DB().QueryRow(`SELECT substr(CAST(g.text AS BLOB), c.start + 1, c.len) FROM chunks c JOIN segments g ON g.id = c.segment WHERE c.ord = 1`).Scan(&second); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(second, "One more thing I noticed") || !strings.Contains(second, "exponential backoff") {
		t.Fatalf("the long reply's second piece should be its last paragraph, got %q", second)
	}
	for _, k := range []string{"tool_use", "tool_result", "context"} {
		if kinds[k] != 0 {
			t.Fatalf("%s should not be cut: %v", k, kinds)
		}
	}
}

func TestEmbedCutsProseToolOutputsAndSkipsCodeAndJSON(t *testing.T) {
	proseHelp := "Usage:\n  skit forget <id> [flags]\n\nforget removes one session permanently from both the raw compressed archive and the SQLite index, rebuilding full-text search and vacuuming free pages so no residue remains on disk.\n\nFlags:\n  --dry-run   report the files and byte counts without deleting anything\n"
	proseDoc := "     1→# Architecture Overview\n     2→\n     3→The session archive stores raw transcripts compressed with Zstandard beside a rebuildable SQLite index. Every read command inspects the archive without mutating live harness directories.\n"
	goCode := "     1→package main\n     2→func main() {\n     3→\tif err := run(os.Args[1:]); err != nil { os.Exit(1) }\n     4→\tm := map[string]int{\"alpha\": 1, \"beta\": 2}\n     5→\tfmt.Println(m[\"alpha\"])\n     6→}\n"
	jsonBlob := `{"sessions":[{"id":"123","actions":42,"tool_calls":19,"models":[{"name":"claude","count":4}]}]}`

	if len(embed.ProseToolChunks("Bash", proseHelp, embed.MaxChunkRunes)) == 0 {
		t.Fatal("expected --help prose tool output to produce vector chunks")
	}
	if len(embed.ProseToolChunks("Read", proseDoc, embed.MaxChunkRunes)) == 0 {
		t.Fatal("expected markdown Read tool output to produce vector chunks")
	}
	if got := embed.ProseToolChunks("Read", goCode, embed.MaxChunkRunes); len(got) != 0 {
		t.Fatalf("expected Go source code to produce 0 vector chunks, got %d", len(got))
	}
	if got := embed.ProseToolChunks("Bash", jsonBlob, embed.MaxChunkRunes); len(got) != 0 {
		t.Fatalf("expected JSON blob to produce 0 vector chunks, got %d", len(got))
	}
	if got := embed.ProseToolChunks("Grep", proseDoc, embed.MaxChunkRunes); len(got) != 0 {
		t.Fatalf("expected Grep output to stay keyword-only, got %d", len(got))
	}
}

func TestEmbedStoppedEarlyKeepsWhatLanded(t *testing.T) {
	_, l := seedProse(t)
	a, err := OpenAt(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if _, err := a.Ingest(l, Options{}); err != nil {
		t.Fatal(err)
	}
	e, _ := fakeEmbedder(t, "fake v1")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := a.Embed(ctx, e, nil)
	if err == nil {
		t.Fatalf("a cancelled run should say so: %+v", res)
	}
	// Run again to completion: nothing is in a state that needs repair.
	res, err = a.Embed(context.Background(), e, nil)
	if err != nil || res.Vectors == 0 || res.Vectors != res.Texts {
		t.Fatalf("resumed run = %+v %v", res, err)
	}
}

// TestReingestKeepsSessionInMeaningSearch covers issue #10: when a live session
// grows and Ingest replaces its segments, unchanged prose reconnects to its
// existing vectors immediately (and bumps the vector generation for in-memory
// caches) without waiting for the next Embed pass.
func TestReingestKeepsSessionInMeaningSearch(t *testing.T) {
	claude, l := seedProse(t)
	a, err := OpenAt(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if _, err := a.Ingest(l, Options{}); err != nil {
		t.Fatal(err)
	}
	e, fake := fakeEmbedder(t, "fake v1")
	ctx := context.Background()
	first, err := a.Embed(ctx, e, nil)
	if err != nil || first.Vectors == 0 {
		t.Fatalf("first embed = %+v %v", first, err)
	}

	vecs := &search.Vectors{}
	hitsBefore, err := search.Meaning(ctx, a.Store, e, "exponential backoff retry jitter", search.Options{NoGate: true, Vectors: vecs})
	if err != nil || len(hitsBefore) == 0 {
		t.Fatalf("meaning before growth = %v %v", hitsBefore, err)
	}
	genBefore, _ := a.Store.VectorGeneration()

	// Append a new user prompt to the live transcript and re-ingest WITHOUT
	// calling Embed again.
	f, err := os.OpenFile(l.File.Path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"type":"user","uuid":"u99","parentUuid":"a5","turnOrigin":"human","sessionId":"` + proseID + `","timestamp":"2026-11-09T12:00:00.000Z","message":{"role":"user","content":[{"type":"text","text":"Let us also document the migration rollback checklist before shipping tomorrow."}]}}` + "\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()

	rep, err := catalog.InspectDir(claude)
	if err != nil {
		t.Fatal(err)
	}
	grown, err := rep.Find(proseID)
	if err != nil {
		t.Fatal(err)
	}
	askedBeforeReingest := fake.Texts.Load()
	ing, err := a.Ingest(grown, Options{})
	if err != nil || ing.Action != "updated" {
		t.Fatalf("re-ingest = %+v %v", ing, err)
	}
	if fake.Texts.Load() != askedBeforeReingest {
		t.Fatalf("Ingest must not call the embedder (%d → %d)", askedBeforeReingest, fake.Texts.Load())
	}
	genAfter, _ := a.Store.VectorGeneration()
	if genAfter <= genBefore {
		t.Fatalf("vector generation should advance after re-chunking (%d → %d)", genBefore, genAfter)
	}
	counts, err := a.Store.VectorCounts()
	if err != nil {
		t.Fatal(err)
	}
	if counts.Vectors != first.Vectors || counts.Texts != first.Texts+1 {
		t.Fatalf("after re-ingest want %d vectors of %d texts, got %+v", first.Vectors, first.Texts+1, counts)
	}

	// Unchanged turns remain searchable in meaning mode immediately, and the
	// in-memory Vectors cache reloads the new segment IDs instead of going empty.
	hitsAfter, err := search.Meaning(ctx, a.Store, e, "exponential backoff retry jitter", search.Options{NoGate: true, Vectors: vecs})
	if err != nil || len(hitsAfter) == 0 || hitsAfter[0].Session != proseID {
		t.Fatalf("meaning immediately after re-ingest = %v %v", hitsAfter, err)
	}

	// Next Embed pass embeds only the single new prompt, cutting 0 segments.
	next, err := a.Embed(ctx, e, nil)
	if err != nil || next.Cut != 0 || next.Embedded != 1 || next.Vectors != next.Texts {
		t.Fatalf("follow-up embed = %+v %v", next, err)
	}
}
