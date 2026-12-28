package server

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/protowords"
)

// Protocol words for the HTML report, from the shared table in
// internal/protowords (the same as protoOf in web/js/proto.js).

type rptWords struct {
	proto, mode, one, many, rate, Many, label string
	gap                                       bool
}

func rptWordsOf(cfg models.TestConfig, env *models.Environment) rptWords {
	w := protowords.Of(cfg, env, nil)
	if w.IsHTTP() {
		w = protowords.HTTP
	}
	return rptWords{w.Proto, w.Mode, w.One, w.Many, w.Rate, w.Title(), w.Label, w.Gap}
}

// say rewrites an HTTP sentence in the words of w.
func (w rptWords) say(s string) string {
	if w.proto == "http" {
		return s
	}
	return protowords.Words{Proto: w.proto, One: w.one, Many: w.many, Rate: w.rate}.Say(s)
}

var rptGRPCCodes = map[string]string{
	"Canceled": "The call was cancelled (usually by the run ending).", "Unknown": "The server failed without a gRPC status.",
	"InvalidArgument": "The server rejected the request data.", "DeadlineExceeded": "No reply within the timeout.",
	"NotFound": "The server says the thing asked for does not exist.", "AlreadyExists": "The server says it already exists.",
	"PermissionDenied": "Authenticated, but not allowed.", "ResourceExhausted": "Rate limited or out of a quota or resource.",
	"FailedPrecondition": "The server is not in a state to do this.", "Aborted": "Aborted, often a concurrency conflict.",
	"OutOfRange": "A value was out of range.", "Unimplemented": "The server does not implement this method.",
	"Internal": "An internal server error.", "Unavailable": "The server could not be reached or is overloaded.",
	"DataLoss": "Unrecoverable data loss or corruption.", "Unauthenticated": "Missing or bad credentials (check the metadata).",
}

var rptWSErrors = map[string]string{
	"unexpected response":         "A reply without the expected text.",
	"websocket upgrade refused":   "The server answered the upgrade with an HTTP status instead of 101.",
	"connection closed":           "The server closed the connection.",
	"message over the size limit": "A reply over the response size limit.",
	"timeout":                     "No reply within the timeout.",
	"connection refused":          "Nothing was listening on that port.",
}

var rptGapHints = map[string]string{
	"p50": "Half of the gaps were shorter than this: the usual pace of the feed.", "p90": "9 in 10 gaps were shorter than this.",
	"p95": "95 in 100 gaps were shorter than this.", "p99": "1 in 100 gaps was longer than this: the pauses a client notices.",
	"p999": "1 in 1,000 gaps was longer than this. Needs at least 1,000 messages to mean much.", "max": "The longest pause between two messages on one connection.",
}

var reRedacted = regexp.MustCompile(`^\[redacted: (\d+) bytes\]$`)

func rptPayloadSize(s string) string {
	if m := reRedacted.FindStringSubmatch(s); m != nil {
		n, _ := strconv.ParseInt(m[1], 10, 64)
		return rptFmtInt(n) + " bytes (text not stored)"
	}
	if s == "" {
		return "none"
	}
	return rptFmtInt(int64(len(s))) + " bytes"
}

// rptProtoView relabels a WebSocket or gRPC report: messages or calls
// instead of requests, outcomes (gRPC status classes) instead of HTTP
// status codes, gap wording for subscribe, and no HTTP-only phases.
func rptProtoView(v *reportView, fr models.FinalResult, w rptWords, total, failed int64) {
	cfg := fr.Test.Config
	v.Proto, v.ProtoLabel, v.RateUnit, v.One = true, w.label, w.rate, w.one
	v.InfLabel = w.many + " waiting for a reply"
	v.ScatterHint = w.say(v.ScatterHint)
	v.HistHint = w.say(v.HistHint)
	v.HeatNote = w.say(v.HeatNote)
	v.SegmentNote = w.say(v.SegmentNote)
	if w.gap {
		v.LatLabel, v.InfLabel = "Gap between messages, ms", "connections waiting for a message"
		v.ScatterHint = "Each dot is one message: when it arrived (x) and the gap since the one before (y). Up to 5,000 picked at random."
		v.HistHint = "How many gaps lasted each amount of time. A long tail to the right is where the feed pauses. Latency axis is logarithmic."
	}
	// summary: key, throughput, success, count, dropped
	if len(v.Summary) == 5 {
		v.Summary[0].Hint = w.say(v.Summary[0].Hint)
		if w.gap {
			v.Summary[0].Label, v.Summary[0].Hint = "p99 gap", "Longest 1 in 100 gaps."
		}
		v.Summary[1].Unit = w.rate
		v.Summary[1].Sub = strings.Replace(v.Summary[1].Sub, " workers", " connections", 1)
		switch {
		case w.proto == "grpc":
			v.Summary[2].Hint = "Returned status OK."
		case w.gap:
			v.Summary[2].Hint = "Received without an error."
		default:
			v.Summary[2].Hint = "Completed without an error."
		}
		v.Summary[3].Label = w.Many
		v.Summary[4].Hint = w.say(v.Summary[4].Hint)
	}
	check := "the outcomes"
	if w.proto == "grpc" {
		check = "the gRPC status table"
	}
	for i := range v.Banners {
		v.Banners[i].Head = w.say(v.Banners[i].Head)
		v.Banners[i].Body = strings.Replace(w.say(v.Banners[i].Body), "check status codes", "check "+check, 1)
		v.Banners[i].Body = strings.Replace(v.Banners[i].Body, "describe error responses", "describe errors", 1)
	}
	// omission
	if !v.Om.Corrected {
		if w.gap {
			v.OmHead = "What this subscribe run measures"
			v.Om.Closed = fmt.Sprintf("Subscribe mode sends nothing on a schedule: %d connection(s) opened once and counted what the server pushed. Throughput is messages per second over all connections, and the percentiles are the gaps between consecutive messages on one connection, so a feed that bunches up or pauses shows in the tail. There is no request to queue, so there is no coordinated omission to correct. The first message on each connection only starts its clock and is not counted.", cfg.Workers)
			v.Om.Verdict, v.Om.Suggest = "", ""
		} else {
			v.Om.Closed = strings.Replace(v.Om.Closed, "Each client", "Each connection", 1)
			v.Om.Suggest = w.say(v.Om.Suggest)
		}
	}
	v.Om.One, v.Om.Reply = w.one, "reply"
	v.Om.Verdict = w.say(v.Om.Verdict)
	for i := range v.Om.Facts {
		v.Om.Facts[i].Hint = w.say(v.Om.Facts[i].Hint)
		v.Om.Facts[i].Line = w.say(v.Om.Facts[i].Line)
	}
	// percentiles
	if w.gap {
		v.PctHint = "Time between consecutive messages on one connection. From every message, via an HDR histogram."
		v.LatHeader = "Gap, ms"
	} else {
		v.PctHint = w.say(v.PctHint)
	}
	keys := []string{"p50", "p90", "p95", "p99", "p999", "max"}
	for i := range v.Pcts {
		if w.gap && i < len(keys) && !v.Pcts[i].LowN {
			v.Pcts[i].Hint = rptGapHints[keys[i]]
		} else {
			v.Pcts[i].Hint = w.say(v.Pcts[i].Hint)
		}
	}
	v.AvgLine = w.say(v.AvgLine)
	v.PrecisionNote = w.say(v.PrecisionNote)
	for _, s := range fr.Samples {
		if s.OK != nil {
			v.SampleOutcomes = true
			break
		}
	}
	if v.SamplesNote != "" {
		tbl := "outcomes"
		if w.proto == "grpc" {
			tbl = "gRPC status"
		}
		if v.SampleOutcomes {
			v.SamplesNote = w.say(v.SamplesNote) + fmt.Sprintf(" Failed %s are drawn in red; the %s table counts them by kind.", w.many, tbl)
		} else {
			v.SamplesNote = w.say(v.SamplesNote) + fmt.Sprintf(" Samples do not record each %s's outcome, so dots are not coloured by success; failures are counted in the %s table.", w.one, tbl)
		}
	}
	v.Phases = nil
	// outcomes
	share := func(n int64) string {
		if total == 0 {
			return "0%"
		}
		return strconv.FormatFloat(float64(n)/float64(total)*100, 'f', 3, 64) + "%"
	}
	okName, okHint := "succeeded", "The "+w.one+" completed."
	if w.mode == "echo" {
		okHint = "The message was sent and a reply came back."
	}
	v.OutcomeHead = "Outcomes"
	v.OutcomeHint = fmt.Sprintf("Each %s by how it ended; %s of %s failed.", w.one, rptFmtInt(failed), rptFmtInt(total))
	if w.proto == "grpc" {
		okName, okHint = "OK", "The call returned status OK."
		v.OutcomeHead = "gRPC status"
		v.OutcomeHint = fmt.Sprintf("Each call by the status it ended with. gRPC calls have no HTTP status code; %s of %s failed.", rptFmtInt(failed), rptFmtInt(total))
	}
	v.Outcomes = []rvErr{{Name: okName, Hint: okHint, Count: rptFmtInt(total - failed), Share: share(total - failed)}}
	errs := fr.Errors
	if len(errs) == 0 {
		errs = fr.Metrics.Errors
	}
	ek := make([]string, 0, len(errs))
	for k := range errs {
		ek = append(ek, k)
	}
	sort.Slice(ek, func(i, j int) bool { return errs[ek[i]] > errs[ek[j]] })
	for _, k := range ek {
		name, hint := k, rptWSErrors[k]
		if w.proto == "grpc" {
			name = strings.TrimPrefix(k, "grpc ")
			hint = rptGRPCCodes[name]
		}
		v.Outcomes = append(v.Outcomes, rvErr{Name: name, Hint: hint, Count: rptFmtInt(errs[k]), Share: share(errs[k])})
	}
	v.Errors = nil
	v.CodesHead = "HTTP status on the upgrade"
	v.CodesHint = "The status the server answered the WebSocket upgrade with (101 = switched to WebSocket)."
	for i := range v.Codes {
		if v.Codes[i].Code == "101" {
			v.Codes[i].Meaning = "Switching Protocols"
		}
	}
	// setup
	var rows []rvKV
	rows = append(rows, rvKV{"Protocol", w.label})
	if w.proto == "websocket" && cfg.WebSocket != nil {
		msg := rptPayloadSize(cfg.WebSocket.Message)
		if cfg.WebSocket.Binary {
			msg += ", binary"
		}
		rows = append(rows, rvKV{"Message", msg}, rvKV{"Expect", rptPayloadSize(cfg.WebSocket.Expect)})
	}
	if w.proto == "grpc" && cfg.GRPC != nil {
		tr := "TLS"
		if cfg.GRPC.Plaintext {
			tr = "plaintext (h2c)"
		} else if cfg.GRPC.Insecure {
			tr = "TLS, certificate not checked"
		}
		rows = append(rows, rvKV{"Method", cfg.GRPC.Method}, rvKV{"Request data", rptPayloadSize(cfg.GRPC.Data)}, rvKV{"Transport", tr}, rvKV{"Connections", strconv.Itoa(max(cfg.GRPC.Connections, 1))})
	}
	for _, kv := range v.Setup {
		switch kv.K {
		case "Executor":
			kv.V = strings.Replace(kv.V, "fixed workers", "fixed connections", 1)
		case "Workers":
			kv.K = "Connections"
		case "Rate", "Throttle", "Stop after":
			kv.V = w.say(kv.V)
		case "Headers sent":
			kv.K = "Upgrade headers"
			if w.proto == "grpc" {
				kv.K = "Metadata sent"
			}
		case "Requests in latency":
			kv.K = w.Many + " in latency"
		}
		rows = append(rows, kv)
	}
	v.Setup = rows
	v.Stream = rptStreamView(fr.Stream)
}

// rptStreamView is the Streams panel for gRPC streaming runs: the main
// latency is the whole call (or one bidi round trip); these are the timings
// inside a stream.
func rptStreamView(st *models.StreamStats) *rvStream {
	if st == nil {
		return nil
	}
	out := &rvStream{Head: "Streams"}
	unit := "Messages"
	switch st.Kind {
	case models.GRPCServerStream:
		out.Hint = "Server streaming: the latency above is the whole call. Time to first message is measured from the intended start, so queueing is included."
		unit = "Messages received"
	case models.GRPCClientStream:
		out.Hint = "Client streaming: the latency above is the whole call, from the first message sent to the reply."
		unit = "Messages sent"
	case models.GRPCBidi:
		out.Hint = "Bidirectional streaming: each measured call above is one message sent and its reply on a long-lived stream."
		unit = "Round trips"
	}
	out.Totals = []rvKV{{"Streams", rptFmtInt(st.Streams)}, {unit, rptFmtInt(st.Messages)},
		{"Messages per second", strconv.FormatFloat(st.MessagesPerSecond, 'f', 1, 64) + " msg/s"}}
	add := func(name, hint string, l *models.LatencyStats) {
		if l == nil || l.Count == 0 {
			return
		}
		out.Rows = append(out.Rows, rvStreamRow{Name: name, Hint: hint, Count: rptFmtInt(l.Count),
			P50: rptFmtMs(l.P50), P90: rptFmtMs(l.P90), P99: rptFmtMs(l.P99), Max: rptFmtMs(l.Max)})
	}
	add("Time to first message", "From when the call should have started to the first message back.", st.FirstMessage)
	add("Gap between messages", "Time between consecutive messages of one stream.", st.Gap)
	add("Half-close to reply", "From the client closing its side to the server's reply.", st.AfterClose)
	return out
}
