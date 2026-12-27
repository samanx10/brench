// Command fakellm is a fake OpenAI-compatible streaming chat server for
// testing brench llm. It answers POST /v1/chat/completions with an SSE stream
// whose time to first token, inter-token latency, token count, error rate and
// usage chunk are configurable, so brench's measurements can be checked
// against known values.
//
//	go run ./scripts/fakellm --addr 127.0.0.1:18130 --ttft 200ms --itl 20ms --tokens 64
//	go run . llm --base-url http://127.0.0.1:18130/v1 --model fake --allow-private
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math/rand/v2"
	"net/http"
	"os"
	"time"
)

// Config sets the shape of every stream.
type Config struct {
	TTFT      time.Duration // after the role chunk, before the first content token
	ITL       time.Duration // between content tokens
	Tokens    int           // content tokens per response (capped by max_tokens)
	ErrorRate float64       // fraction of requests answered with HTTP 500
	CutRate   float64       // fraction of streams cut mid-way (no [DONE])
	Usage     bool          // send a usage chunk when the client asks for it
	Slots     int           // streams generated at once; more wait in a queue (0 = unlimited)

	// Observe, when set, is called once per completed stream with the times
	// the server really wrote each token. Tests compare brench against these
	// rather than against TTFT/ITL: a busy machine delays timers, and a
	// measurement tool should report what happened, not what was configured.
	Observe func(StreamTiming)
}

// StreamTiming is the server-side ground truth of one stream.
type StreamTiming struct {
	Arrived time.Time       // handler entered (request fully received)
	Queued  time.Duration   // Arrived to a generation slot (0 without Slots)
	TTFT    time.Duration   // Arrived to the write of the first content token
	Gaps    []time.Duration // between consecutive content tokens
	Gen     time.Duration   // first content token to [DONE] written
	Tokens  int
}

// Handler returns the chat completions handler.
func Handler(cfg Config) http.Handler {
	mux := http.NewServeMux()
	var slots chan struct{}
	if cfg.Slots > 0 {
		slots = make(chan struct{}, cfg.Slots)
	}
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		arrived := time.Now()
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			MaxTokens     int  `json:"max_tokens"`
			Stream        bool `json:"stream"`
			StreamOptions struct {
				IncludeUsage bool `json:"include_usage"`
			} `json:"stream_options"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil || !req.Stream {
			http.Error(w, `{"error":{"message":"expected a JSON body with stream=true"}}`, http.StatusBadRequest)
			return
		}
		if cfg.ErrorRate > 0 && rand.Float64() < cfg.ErrorRate {
			http.Error(w, `{"error":{"message":"injected failure"}}`, http.StatusInternalServerError)
			return
		}
		var queued time.Duration
		if slots != nil {
			// Like a GPU with a fixed batch size: requests beyond the slots
			// queue, which shows up as TTFT, and throughput stops scaling.
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-r.Context().Done():
				return
			}
			queued = time.Since(arrived)
		}
		n := cfg.Tokens
		if req.MaxTokens > 0 && req.MaxTokens < n {
			n = req.MaxTokens
		}
		cut := -1
		if cfg.CutRate > 0 && rand.Float64() < cfg.CutRate {
			cut = n / 2
		}
		fl, _ := w.(http.Flusher)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		send := func(s string) bool {
			if _, err := fmt.Fprint(w, s); err != nil {
				return false
			}
			if fl != nil {
				fl.Flush()
			}
			return true
		}
		id := fmt.Sprintf("chatcmpl-%d", rand.Int64())
		chunk := func(delta string, finish string) string {
			d := map[string]any{}
			if delta != "" {
				d["content"] = delta
			}
			c := map[string]any{"index": 0, "delta": d, "finish_reason": nil}
			if finish != "" {
				c["finish_reason"] = finish
			}
			b, _ := json.Marshal(map[string]any{"id": id, "object": "chat.completion.chunk", "model": "fake", "choices": []any{c}})
			return "data: " + string(b) + "\n\n"
		}
		send(`data: {"id":"` + id + `","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":""}}]}` + "\n\n")
		// Tokens are paced on an absolute schedule (first token at start+TTFT,
		// token i at start+TTFT+i*ITL) so timer overshoot does not accumulate.
		t0 := time.Now()
		if !sleepUntil(r, t0.Add(cfg.TTFT)) {
			return
		}
		var written []time.Time
		for i := 0; i < n; i++ {
			if i > 0 {
				if i%8 == 0 {
					send(": keep-alive\n\n")
				}
				if !sleepUntil(r, t0.Add(cfg.TTFT+time.Duration(i)*cfg.ITL)) {
					return
				}
			}
			if i == cut {
				return // mid-stream disconnect
			}
			// The time is taken before the write: a client cannot see the
			// token earlier than this, while a starved server may return
			// from the write (and flush) after the client already has it.
			at := time.Now()
			if !send(chunk(fmt.Sprintf("tok%d ", i), "")) {
				return
			}
			if cfg.Observe != nil {
				written = append(written, at)
			}
		}
		send(chunk("", "length"))
		if cfg.Usage && req.StreamOptions.IncludeUsage {
			send(fmt.Sprintf(`data: {"id":"%s","object":"chat.completion.chunk","choices":[],"usage":{"prompt_tokens":12,"completion_tokens":%d,"total_tokens":%d}}`+"\n\n", id, n, n+12))
		}
		send("data: [DONE]\n\n")
		if cfg.Observe != nil && len(written) > 0 {
			st := StreamTiming{Arrived: arrived, Queued: queued, TTFT: written[0].Sub(arrived), Gen: time.Since(written[0]), Tokens: len(written)}
			for i := 1; i < len(written); i++ {
				st.Gaps = append(st.Gaps, written[i].Sub(written[i-1]))
			}
			cfg.Observe(st)
		}
	})
	return mux
}

func sleepUntil(r *http.Request, at time.Time) bool {
	d := time.Until(at)
	if d <= 0 {
		return true
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-r.Context().Done():
		return false
	}
}

func main() {
	var cfg Config
	addr := flag.String("addr", "127.0.0.1:18130", "listen address (keep it on 127.0.0.1)")
	flag.DurationVar(&cfg.TTFT, "ttft", 200*time.Millisecond, "time to first content token")
	flag.DurationVar(&cfg.ITL, "itl", 20*time.Millisecond, "gap between content tokens")
	flag.IntVar(&cfg.Tokens, "tokens", 64, "content tokens per response")
	flag.Float64Var(&cfg.ErrorRate, "error-rate", 0, "fraction of requests that get HTTP 500")
	flag.Float64Var(&cfg.CutRate, "cut-rate", 0, "fraction of streams cut half way")
	flag.BoolVar(&cfg.Usage, "usage", true, "send a usage chunk when stream_options.include_usage is set")
	flag.IntVar(&cfg.Slots, "slots", 0, "streams served at once, the rest queue (0 = unlimited)")
	flag.Parse()
	srv := &http.Server{Addr: *addr, Handler: Handler(cfg), ReadHeaderTimeout: 5 * time.Second}
	fmt.Fprintf(os.Stderr, "fakellm on http://%s/v1 (ttft %s, itl %s, %d tokens)\n", *addr, cfg.TTFT, cfg.ITL, cfg.Tokens)
	log.Fatal(srv.ListenAndServe())
}
