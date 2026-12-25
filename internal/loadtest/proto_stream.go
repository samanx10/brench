package loadtest

import (
	"github.com/samanx10/brench/internal/models"
)

// streamTotals are the gRPC streaming counters of a run (or one session):
// measured streams and messages, time to the first message and gaps between
// messages (server streaming), and half-close to reply (client streaming).
type streamTotals struct {
	kind              string
	streams, messages int64
	first, gap, after Histogram
}

func (t *streamTotals) add(o *streamTotals) {
	t.streams += o.streams
	t.messages += o.messages
	t.first.Merge(&o.first)
	t.gap.Merge(&o.gap)
	t.after.Merge(&o.after)
}

// stats is the report block; sec is the measured duration.
func (t *streamTotals) stats(sec float64) *models.StreamStats {
	st := &models.StreamStats{Kind: t.kind, Streams: t.streams, Messages: t.messages}
	if sec > 0 {
		st.MessagesPerSecond = roundTo(float64(t.messages)/sec, 2)
	}
	opt := func(h *Histogram) *models.LatencyStats {
		if h.Count() == 0 {
			return nil
		}
		s := h.Stats()
		return &s
	}
	switch t.kind {
	case models.GRPCServerStream:
		st.FirstMessage, st.Gap = opt(&t.first), opt(&t.gap)
	case models.GRPCClientStream:
		st.AfterClose = opt(&t.after)
	}
	return st
}

// PartialStream is a run's stream totals inside a Partial, mergeable.
type PartialStream struct {
	Kind       string           `json:"kind"`
	Streams    int64            `json:"streams"`
	Messages   int64            `json:"messages"`
	First      EncodedHistogram `json:"first"`
	Gap        EncodedHistogram `json:"gap"`
	AfterClose EncodedHistogram `json:"afterClose"`
}

func (t *streamTotals) partial() *PartialStream {
	return &PartialStream{Kind: t.kind, Streams: t.streams, Messages: t.messages,
		First: t.first.Encode(), Gap: t.gap.Encode(), AfterClose: t.after.Encode()}
}

// mergeStreams adds the agents' stream totals (nil when none had any).
func mergeStreams(parts []*Partial) (*streamTotals, error) {
	ps := make([]*PartialStream, 0, len(parts))
	for _, p := range parts {
		ps = append(ps, p.Stream)
	}
	return addStreams(ps)
}

// addStreams adds stream totals; nil entries are skipped, and the result is
// nil when every entry is.
func addStreams(parts []*PartialStream) (*streamTotals, error) {
	var t *streamTotals
	for _, p := range parts {
		if p == nil {
			continue
		}
		if t == nil {
			t = &streamTotals{kind: p.Kind}
		}
		t.streams += p.Streams
		t.messages += p.Messages
		for _, x := range []struct {
			dst *Histogram
			src EncodedHistogram
		}{{&t.first, p.First}, {&t.gap, p.Gap}, {&t.after, p.AfterClose}} {
			h, err := DecodeHistogram(x.src)
			if err != nil {
				return nil, err
			}
			x.dst.Merge(h)
		}
	}
	return t, nil
}

// MergeStreamStats adds several engines' live stream totals (a distributed
// run's agents) into one stream block, the same block LiveView.Stream holds
// for a single engine; sec is the measured time so far. It is nil when no
// part has stream totals, or when one does not decode (the live view is a
// view: the report comes from the final partials).
func MergeStreamStats(parts []*PartialStream, sec float64) *models.StreamStats {
	t, err := addStreams(parts)
	if err != nil || t == nil {
		return nil
	}
	return t.stats(sec)
}

// LiveStream is the engine's gRPC streaming totals so far, in the mergeable
// form agents send in their progress messages; nil before Start and for
// runs without streams (unary gRPC, WebSocket, HTTP).
func (e *Engine) LiveStream() *PartialStream {
	if !e.started() {
		return nil
	}
	if st := e.streamTotals(); st != nil {
		return st.partial()
	}
	return nil
}

// streamer is a protoClient with streaming counters.
type streamer interface{ streamTotals() *streamTotals }

func (e *Engine) streamTotals() *streamTotals {
	if sp, ok := e.proto.(streamer); ok {
		return sp.streamTotals()
	}
	return nil
}

// GRPCKind is the call kind the engine resolved for a gRPC run (unary,
// server-streaming, client-streaming or bidi-streaming); "" before Start and
// for other protocols. Live views use it to name a method typed by hand.
func (e *Engine) GRPCKind() string {
	if !e.started() {
		return ""
	}
	if g, ok := e.proto.(*grpcClient); ok {
		return g.kind
	}
	return ""
}
