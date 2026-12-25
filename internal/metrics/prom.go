package metrics

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// PromContentType is the Prometheus text exposition format, version 0.0.4.
const PromContentType = "text/plain; version=0.0.4; charset=utf-8"

// WriteProm writes fams in the Prometheus text exposition format: one HELP
// and TYPE line per family, histograms as cumulative _bucket series ending in
// le="+Inf", then _sum and _count. No timestamps (Prometheus stamps the
// scrape; the node_exporter textfile collector refuses them).
func WriteProm(w io.Writer, fams []Family) error {
	bw := bufio.NewWriter(w)
	for _, f := range fams {
		typ := "gauge"
		switch f.Kind {
		case Counter:
			typ = "counter"
		case HistogramKind:
			typ = "histogram"
		}
		fmt.Fprintf(bw, "# HELP %s %s\n# TYPE %s %s\n", f.Name, escapeHelp(f.Help), f.Name, typ)
		for _, p := range f.Points {
			if p.Hist == nil {
				writeSample(bw, f.Name, p.Labels, nil, fmtFloat(p.Value))
				continue
			}
			h := p.Hist
			for i, b := range h.Bounds {
				writeSample(bw, f.Name+"_bucket", p.Labels, &Label{"le", fmtFloat(b)}, fmtInt(h.Counts[i]))
			}
			writeSample(bw, f.Name+"_bucket", p.Labels, &Label{"le", "+Inf"}, fmtInt(h.Count))
			writeSample(bw, f.Name+"_sum", p.Labels, nil, fmtFloat(h.Sum))
			writeSample(bw, f.Name+"_count", p.Labels, nil, fmtInt(h.Count))
		}
	}
	return bw.Flush()
}

func fmtInt(n int64) string { return fmt.Sprint(n) }

func writeSample(w *bufio.Writer, name string, ls []Label, extra *Label, value string) {
	w.WriteString(name)
	if len(ls) > 0 || extra != nil {
		w.WriteByte('{')
		first := true
		put := func(l Label) {
			if !first {
				w.WriteByte(',')
			}
			first = false
			w.WriteString(l.Name)
			w.WriteString(`="`)
			w.WriteString(escapeLabel(l.Value))
			w.WriteByte('"')
		}
		for _, l := range ls {
			put(l)
		}
		if extra != nil {
			put(*extra)
		}
		w.WriteByte('}')
	}
	w.WriteByte(' ')
	w.WriteString(value)
	w.WriteByte('\n')
}

var labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)
var helpEscaper = strings.NewReplacer(`\`, `\\`, "\n", `\n`)

func escapeLabel(s string) string { return labelEscaper.Replace(s) }
func escapeHelp(s string) string  { return helpEscaper.Replace(s) }

// Handler serves /metrics from c (GET and HEAD only) and a short index on /.
func Handler(c *Collector) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		fams, _ := c.Collect()
		var buf bytes.Buffer
		_ = WriteProm(&buf, fams)
		w.Header().Set("Content-Type", PromContentType)
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == http.MethodHead {
			return
		}
		w.Write(buf.Bytes())
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintln(w, "brench metrics: scrape /metrics (Prometheus text format). See docs/guide/metrics.md.")
	})
	return mux
}

// ErrPublicListen is returned for a non-loopback --prometheus address
// without --prometheus-public.
var ErrPublicListen = errors.New("--prometheus listens on loopback only: anyone who can reach a public address could read the run's numbers. Use 127.0.0.1:PORT and scrape it locally or through an ssh tunnel, or add --prometheus-public to listen there anyway")

// IsLoopbackAddr reports whether a host:port listen address is loopback
// only. An empty host (":9464") listens on every interface.
func IsLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// PromServer is a running /metrics endpoint.
type PromServer struct {
	srv *http.Server
	ln  net.Listener
}

// Listen binds addr ("127.0.0.1:9464"; a bare port means 127.0.0.1) and
// serves c on it. A non-loopback address needs public.
func Listen(addr string, public bool, c *Collector) (*PromServer, error) {
	addr = NormalizeAddr(addr)
	if !IsLoopbackAddr(addr) && !public {
		return nil, ErrPublicListen
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	s := &PromServer{ln: ln, srv: &http.Server{Handler: Handler(c), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second}}
	go s.srv.Serve(ln)
	return s, nil
}

// NormalizeAddr turns "9464" or ":9464"... into a listen address. A bare
// port becomes 127.0.0.1:PORT; ":PORT" stays (every interface, needs
// --prometheus-public).
func NormalizeAddr(addr string) string {
	addr = strings.TrimSpace(addr)
	if !strings.Contains(addr, ":") {
		return net.JoinHostPort("127.0.0.1", addr)
	}
	return addr
}

// URL is the scrape URL.
func (s *PromServer) URL() string {
	a := s.ln.Addr().(*net.TCPAddr)
	host := a.IP.String()
	if a.IP.IsUnspecified() {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, fmt.Sprint(a.Port)) + "/metrics"
}

// Close stops the server.
func (s *PromServer) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return s.srv.Shutdown(ctx)
}

// WriteTextfile writes fams to path for the node_exporter textfile
// collector: to a temporary file in the same directory, then renamed, so
// the collector never reads half a file.
func WriteTextfile(path string, fams []Family) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".brench-*.prom.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_ = tmp.Chmod(0o644) // the collector often runs as another user
	if err := WriteProm(tmp, fams); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}
