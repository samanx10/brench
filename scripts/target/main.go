// Command target is the local HTTP server brench is verified against.
//
//	go run ./scripts/target                       # http://127.0.0.1:18090
//	go run ./scripts/target -tls-addr 127.0.0.1:18443 -tls-cert /tmp/target.pem
//	go run ./scripts/target -tls-addr 127.0.0.1:18443 -tls-h1   # HTTPS without HTTP/2
//
// Routes:
//
//	/                       200, 12-byte body, no delay
//	/sleep?ms=N             sleeps N ms, then 200
//	/stall?every=S&for=MS   instant, except that for MS ms out of every S seconds
//	                        every request is held until the stall ends (a GC
//	                        pause or a DB lock). Stalls are aligned to the
//	                        server's start time.
//	/cap?ms=N&slots=K       a server with K workers: each request holds one
//	                        for N ms (default 5 ms, 8 slots), later ones wait
//	                        in line, so it sustains about K*1000/N req/s and
//	                        queues past that (for brench find)
//	/status?code=N          responds with status N
//	/json                   {"id": <n>, "token": "t-<n>"} with an increasing n
//	/big?kb=N               N KB body
//	/app?db=MS&app=MS&slow=N&slowms=MS
//	                        an app with a database: sleeps about db+app ms
//	                        (db varies by up to ±50%), and every Nth request
//	                        (default 50) spends slowms (default 200) more in
//	                        the database. Answers with Server-Timing (db, app,
//	                        cache;desc=hit|miss) and logs the traceparent of
//	                        each slow request to stderr ("slow traceparent=...").
//	/ws/echo?delay_ms=N&every=S&for=MS
//	                        WebSocket: echoes each message after N ms, with
//	                        optional stalls like /stall
//	/ws/subscribe?rate=N&size=B
//	                        WebSocket: pushes N messages/s of B bytes
//
// It only listens on loopback addresses: it is a test kit, not a service.
package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/samanx10/brench/internal/prototarget"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:18090", "HTTP listen address (loopback only)")
	tlsAddr := flag.String("tls-addr", "", "optional HTTPS listen address with a self-signed certificate (loopback only)")
	tlsCert := flag.String("tls-cert", "", "write the self-signed certificate (PEM) here so clients can trust it")
	tlsH1 := flag.Bool("tls-h1", false, "HTTPS offers HTTP/1.1 only (no h2 in ALPN), like a server without HTTP/2")
	flag.Parse()

	h := newHandler(time.Now())
	var servers []*http.Server
	serve := func(a string, cfg *tls.Config) {
		if err := requireLoopback(a); err != nil {
			log.Fatal(err)
		}
		srv := &http.Server{Addr: a, Handler: h, TLSConfig: cfg, ReadHeaderTimeout: 10 * time.Second}
		if cfg != nil && *tlsH1 {
			srv.TLSNextProto = map[string]func(*http.Server, *tls.Conn, http.Handler){} // documented way to turn h2 off
		}
		servers = append(servers, srv)
		go func() {
			var err error
			if cfg != nil {
				err = srv.ListenAndServeTLS("", "")
			} else {
				err = srv.ListenAndServe()
			}
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Fatal(err)
			}
		}()
		scheme := "http"
		if cfg != nil {
			scheme = "https"
		}
		log.Printf("target listening on %s://%s", scheme, a)
	}

	serve(*addr, nil)
	if *tlsAddr != "" {
		cfg, pemBytes, err := selfSigned()
		if err != nil {
			log.Fatal(err)
		}
		if *tlsCert != "" {
			if err := os.WriteFile(*tlsCert, pemBytes, 0o644); err != nil {
				log.Fatal(err)
			}
		}
		serve(*tlsAddr, cfg)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, s := range servers {
		_ = s.Shutdown(shutdown)
	}
}

func requireLoopback(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return fmt.Errorf("refusing to listen on %q: target only binds loopback addresses", addr)
	}
	return nil
}

var helloBody = []byte("hello brench") // 12 bytes

func newHandler(start time.Time) http.Handler {
	var jsonSeq atomic.Int64
	kb := make([]byte, 1024)
	for i := range kb {
		kb[i] = 'a' + byte(i%26)
	}

	mux := http.NewServeMux()
	mux.Handle("/ws/", prototarget.WSHandler(start))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		w.Write(helloBody)
	})
	mux.HandleFunc("/sleep", func(w http.ResponseWriter, r *http.Request) {
		ms := intParam(r, "ms", 0, 0, 60_000)
		select {
		case <-time.After(time.Duration(ms) * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		w.Write(helloBody)
	})
	mux.HandleFunc("/stall", func(w http.ResponseWriter, r *http.Request) {
		every := time.Duration(intParam(r, "every", 2, 1, 3600)) * time.Second
		stall := time.Duration(intParam(r, "for", 500, 0, 3_600_000)) * time.Millisecond
		if phase := time.Since(start) % every; phase < stall {
			select {
			case <-time.After(stall - phase):
			case <-r.Context().Done():
				return
			}
		}
		w.Write(helloBody)
	})
	var capMu sync.Mutex
	capSlots := map[int]chan struct{}{}
	mux.HandleFunc("/cap", func(w http.ResponseWriter, r *http.Request) {
		ms := intParam(r, "ms", 5, 0, 60_000)
		k := intParam(r, "slots", 8, 1, 1024)
		capMu.Lock()
		sem := capSlots[k]
		if sem == nil {
			sem = make(chan struct{}, k)
			capSlots[k] = sem
		}
		capMu.Unlock()
		select {
		case sem <- struct{}{}:
		case <-r.Context().Done():
			return
		}
		defer func() { <-sem }()
		select {
		case <-time.After(time.Duration(ms) * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		w.Write(helloBody)
	})
	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(intParam(r, "code", 200, 100, 599))
	})
	mux.HandleFunc("/json", func(w http.ResponseWriter, r *http.Request) {
		n := jsonSeq.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id": %d, "token": "t-%d"}`, n, n)
	})
	var appSeq atomic.Int64
	mux.HandleFunc("/app", func(w http.ResponseWriter, r *http.Request) {
		n := appSeq.Add(1)
		db := float64(intParam(r, "db", 5, 0, 10_000))
		app := float64(intParam(r, "app", 2, 0, 10_000))
		every := int64(intParam(r, "slow", 50, 1, 1_000_000))
		db *= 0.5 + float64((n*7919)%1000)/1000 // ±50%, deterministic
		slow := n%every == 0
		if slow {
			db += float64(intParam(r, "slowms", 200, 0, 60_000))
			log.Printf("slow traceparent=%s", r.Header.Get("Traceparent"))
		}
		select {
		case <-time.After(time.Duration((db + app) * float64(time.Millisecond))):
		case <-r.Context().Done():
			return
		}
		cache := "hit"
		if n%4 == 0 {
			cache = "miss"
		}
		w.Header().Set("Server-Timing", fmt.Sprintf("db;dur=%.1f, app;dur=%.1f, cache;desc=%s", db, app, cache))
		w.Write(helloBody)
	})
	mux.HandleFunc("/big", func(w http.ResponseWriter, r *http.Request) {
		n := intParam(r, "kb", 64, 0, 10*1024)
		w.Header().Set("Content-Length", strconv.Itoa(n*1024))
		for i := 0; i < n; i++ {
			if _, err := w.Write(kb); err != nil {
				return
			}
		}
	})
	return mux
}

func intParam(r *http.Request, name string, def, lo, hi int) int {
	v, err := strconv.Atoi(r.URL.Query().Get(name))
	if err != nil {
		return def
	}
	return max(lo, min(hi, v))
}

// selfSigned makes an in-memory ECDSA certificate for 127.0.0.1 and localhost.
func selfSigned() (*tls.Config, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "brench target"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
		DNSNames:              []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}, pemBytes, nil
}
