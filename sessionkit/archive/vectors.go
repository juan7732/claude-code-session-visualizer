package archive

import (
	"context"
	"time"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/embed"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/store"
)

// Embedder is what the archive needs to give text a vector: package embed's
// Embedder, over a llama-server sidecar.
type Embedder interface {
	// Source names the model and settings; vectors from two sources never mix.
	Source() string
	// Documents returns one unit vector per text.
	Documents(ctx context.Context, texts []string) ([][]float32, error)
}

// EmbedKinds are the segment kinds inspected for vectors: what a person or the
// model wrote in sentences, plus prose-shaped tool outputs (markdown docs read
// from disk, CLI --help text, and web summaries; see embed.ProseToolChunks).
// Non-prose tool results (JSON, code, diffs, stack traces, build logs) are
// marked chunked with zero chunks so they stay in keyword search only (#4).
var EmbedKinds = []string{"prompt", "assistant", "thinking", "summary", "tool_result"}

// EmbedResult says what Embed did.
type EmbedResult struct {
	Source   string  `json:"source"`
	Cut      int     `json:"segments_cut"`     // segments cut into chunks in this run
	Embedded int     `json:"embedded"`         // texts given a vector in this run
	Dropped  int     `json:"dropped"`          // vectors discarded because another source made them
	Pruned   int     `json:"pruned"`           // vectors discarded because no text uses them any more
	Seconds  float64 `json:"embed_seconds"`    // time spent embedding
	PerSec   float64 `json:"texts_per_second"` // 0 when nothing was embedded
	store.VectorCounts
}

// chunkBatch and embedBatch bound one transaction and one round of requests.
const (
	chunkBatch = 500
	embedBatch = 256
)

// Chunk cuts every segment that should have vectors and has not been cut yet.
// It needs no model. It returns how many segments it cut.
func (a *Archive) Chunk(ctx context.Context) (int, error) {
	return a.chunk(ctx, "")
}

// ChunkSession cuts the unchunked vector-eligible segments of one session.
// It needs no model, so Ingest can reconnect unchanged text to its existing
// vectors immediately after replacing a session's segments.
func (a *Archive) ChunkSession(ctx context.Context, session string) (int, error) {
	return a.chunk(ctx, session)
}

func (a *Archive) chunk(ctx context.Context, session string) (int, error) {
	cut := 0
	for {
		if err := ctx.Err(); err != nil {
			return cut, err
		}
		var (
			segs []store.SegmentText
			err  error
		)
		if session != "" {
			segs, err = a.Store.UnchunkedSessionSegments(session, EmbedKinds, chunkBatch)
		} else {
			segs, err = a.Store.UnchunkedSegments(EmbedKinds, chunkBatch)
		}
		if err != nil {
			return cut, err
		}
		if len(segs) == 0 {
			return cut, nil
		}
		ids := make([]int64, len(segs))
		var chunks []store.Chunk
		for i, g := range segs {
			ids[i] = g.ID
			var pieces []embed.Piece
			if g.Kind == "tool_result" {
				pieces = embed.ProseToolChunks(g.Tool, g.Text, embed.MaxChunkRunes)
			} else {
				pieces = embed.Chunks(g.Text, embed.MaxChunkRunes)
			}
			for ord, p := range pieces {
				chunks = append(chunks, store.Chunk{Segment: g.ID, Ord: ord, Start: p.Start, Len: p.Len, Hash: store.ChunkHash(g.Text[p.Start : p.Start+p.Len])})
			}
		}
		if err := a.Store.PutChunks(ids, chunks); err != nil {
			return cut, err
		}
		cut += len(segs)
	}
}

// EmbedPending cuts what is not cut and reports how many distinct texts have
// no vector made by source yet. It needs no model, so a caller can ask before
// deciding to start one. When the stored vectors come from another source,
// every text is pending.
func (a *Archive) EmbedPending(ctx context.Context, source string) (int, error) {
	if _, err := a.Chunk(ctx); err != nil {
		return 0, err
	}
	c, err := a.Store.VectorCounts()
	if err != nil {
		return 0, err
	}
	if c.Source != "" && c.Source != source {
		return c.Texts, nil
	}
	return c.Texts - c.Vectors, nil
}

// Embed brings the vectors up to date with the segments: it cuts what is not
// cut, embeds every distinct text that has no vector, and drops vectors
// nothing uses. It is safe to stop and run again; each batch is kept as it
// lands. progress, when set, is called with the texts embedded so far and the
// number this run set out to embed.
//
// It does not hold the archive lock: an ingest may replace a session's
// segments meanwhile. Vectors are keyed by text, so whatever that session
// still says keeps its vector, and the next Embed covers what is new.
func (a *Archive) Embed(ctx context.Context, e Embedder, progress func(done, total int)) (EmbedResult, error) {
	res := EmbedResult{Source: e.Source()}
	var err error
	if res.Dropped, err = a.Store.UseVectorSource(res.Source); err != nil {
		return res, err
	}
	if res.Cut, err = a.Chunk(ctx); err != nil {
		return res, err
	}
	before, err := a.Store.VectorCounts()
	if err != nil {
		return res, err
	}
	total := before.Texts - before.Vectors
	started := time.Now()
	for {
		if err = ctx.Err(); err != nil {
			break
		}
		var batch []store.ChunkText
		if batch, err = a.Store.ChunksWithoutVector(embedBatch); err != nil || len(batch) == 0 {
			break
		}
		texts := make([]string, len(batch))
		hashes := make([][]byte, len(batch))
		for i, c := range batch {
			texts[i], hashes[i] = c.Text, c.Hash
		}
		var vecs [][]float32
		if vecs, err = e.Documents(ctx, texts); err != nil {
			break
		}
		packed := make([][]byte, len(vecs))
		for i, v := range vecs {
			packed[i] = embed.Pack(v)
		}
		if err = a.Store.PutVectors(hashes, packed); err != nil {
			break
		}
		res.Embedded += len(batch)
		if progress != nil {
			progress(res.Embedded, max(total, res.Embedded))
		}
	}
	if res.Embedded > 0 {
		res.Seconds = time.Since(started).Seconds()
		res.PerSec = float64(res.Embedded) / res.Seconds
	}
	if err == nil {
		res.Pruned, err = a.Store.PruneVectors()
	}
	if err == nil {
		err = a.Store.MarkEmbedded(time.Now())
	}
	// The counts are reported even when the run stopped early: what landed is kept.
	if counts, cerr := a.Store.VectorCounts(); cerr == nil {
		res.VectorCounts = counts
	}
	return res, err
}
