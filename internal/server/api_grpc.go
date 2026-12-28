package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/envexpand"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// grpcDiscoverTimeout bounds one /api/grpc/methods lookup; tests shorten it.
var grpcDiscoverTimeout = 5 * time.Second

// grpcDiscoverRequest is the POST /api/grpc/methods body. headers are sent
// as gRPC metadata on the reflection requests and are never stored, logged
// or echoed back.
type grpcDiscoverRequest struct {
	Target    string            `json:"target"`
	Plaintext bool              `json:"plaintext,omitempty"`
	Insecure  bool              `json:"insecure,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
}

// handleGRPCMethods lists the server's methods by reflection, each with a
// JSON template of its request, for the web form. Same private-address rule
// as a run, and 30 lookups per minute per client.
//
//	GET  /api/grpc/methods?target=host:port[&plaintext=1][&insecure=1]
//	POST /api/grpc/methods {"target", "plaintext", "insecure", "headers"}
//
// POST carries headers (metadata) for servers that list their methods only
// to authenticated clients: in a body, not the URL, so they stay out of
// proxy and access logs. With brench serve --expand-env their ${env:NAME}
// placeholders are filled from --env-allow, as for a run, when the target
// is in --env-hosts.
func (s *Server) handleGRPCMethods(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodGet, http.MethodPost)
		return
	}
	if !s.allow("grpc-discover:"+clientIP(r), 30) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "rate limit: max 30 method lookups per minute per IP"})
		return
	}
	var req grpcDiscoverRequest
	if r.Method == http.MethodPost {
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body: want {\"target\": \"host:port\", \"plaintext\": bool, \"insecure\": bool, \"headers\": {\"name\": \"value\"}}"})
			return
		}
		if s.config.ExpandEnv && len(req.Headers) > 0 {
			cfg := models.TestConfig{Headers: req.Headers}
			if envexpand.Uses(cfg) {
				if err := envexpand.CheckGRPCTarget("target", req.Target, s.config.EnvHosts, envHostsFlag); err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
					return
				}
			}
			if err := s.expandEnv(&cfg); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
		}
	} else {
		q := r.URL.Query()
		flag := func(k string) bool { v := strings.ToLower(q.Get(k)); return v == "1" || v == "true" }
		req = grpcDiscoverRequest{Target: q.Get("target"), Plaintext: flag("plaintext"), Insecure: flag("insecure")}
	}
	methods, err := loadtest.DiscoverGRPC(r.Context(), s.runLimits(), loadtest.GRPCDiscoverOptions{
		Target: req.Target, Plaintext: req.Plaintext, Insecure: req.Insecure, Metadata: req.Headers, Timeout: grpcDiscoverTimeout,
	})
	if err != nil {
		code := http.StatusBadGateway
		var de *loadtest.DiscoverError
		if errors.As(err, &de) {
			switch de.Kind {
			case "target":
				code = http.StatusBadRequest
			case "timeout":
				code = http.StatusGatewayTimeout
			}
		}
		writeJSON(w, code, map[string]string{"error": err.Error()})
		return
	}
	if methods == nil {
		methods = []loadtest.GRPCMethodInfo{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"methods": methods})
}
