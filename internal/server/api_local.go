package server

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"

	"github.com/samanx10/brench/internal/models"
)

// Local targets from the web UI.
//
//	GET  /api/local-targets  whether private and local targets are allowed,
//	                         whether this page may turn them on, and the
//	                         exact restart command when it may not.
//	POST /api/local-targets  {"allow": true|false}: turn them on (or back
//	                         off) until brench serve stops.
//
// The safety model is the one brench serve already has: --allow-private is
// fine on a loopback listener (serve warns only for other binds), because
// only this machine can reach it. So the page may flip the same switch, but
// only when nothing else can reach the server either:
//
//   - the listener is on loopback (127.0.0.1, ::1, localhost),
//   - no --allowed-hosts names (a reverse proxy's name means others browse in),
//   - no --cors origins (another site's page could call the API),
//   - the request comes from a loopback peer with no X-Forwarded-For (not
//     relayed by a proxy on this machine).
//
// The originGuard already refuses cross-origin POSTs and non-loopback Host
// names on a loopback listener (DNS rebinding). The switch lasts until the
// server stops; it is never saved. A server started with --allow-private
// (or ALLOW_PRIVATE=true) keeps it: the page cannot turn that off.

// Scopes the page may turn on (localTargets).
const (
	scopeOff      int32 = 0
	scopeLoopback int32 = 1 // this machine only, as --allow-loopback
	scopePrivate  int32 = 2 // every private address, as --allow-private
)

// runLimits are the limits a new run gets: the server's own, widened by what
// the page turned on.
func (s *Server) runLimits() models.Limits {
	l := s.limits
	switch s.localTargets.Load() {
	case scopeLoopback:
		l.AllowLoopback = true
	case scopePrivate:
		l.AllowPrivate = true
	}
	return l
}

// localToggleRefusal says why this server cannot let the page allow local
// targets, or "" when it can. r may be nil (capabilities for any caller).
func (s *Server) localToggleRefusal(r *http.Request) string {
	switch {
	case !s.loopback.Load() || !loopbackHost(s.config.Host):
		return "brench serve listens on a network address, so others could use the switch: restart it with --allow-private only if everyone who can reach this port may send load into your network"
	case strings.TrimSpace(s.config.AllowedHosts) != "":
		return "brench serve answers extra host names (--allowed-hosts), so others may reach it through a proxy: restart it with --allow-private instead"
	case strings.TrimSpace(s.config.CORSAllowOrigins) != "":
		return "brench serve lets other sites call its API (--cors), so a page from one of them could use the switch: restart it with --allow-private instead"
	}
	if r != nil && !loopbackPeer(r) {
		return "only a browser on this machine can allow local targets"
	}
	return ""
}

// loopbackPeer: the request comes straight from this machine, not relayed.
func loopbackPeer(r *http.Request) bool {
	if r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Real-IP") != "" || r.Header.Get("Forwarded") != "" {
		return false
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// restartCommand is the serve command line with --allow-private added, with
// the port and host when they are not the defaults.
func (s *Server) restartCommand() string {
	cmd := "brench serve --allow-private"
	if h := s.config.Host; h != "" && h != "127.0.0.1" {
		cmd += " --host " + h
	}
	if p := s.config.Port; p != "" && p != "8080" {
		cmd += " --port " + p
	}
	return cmd
}

// restartLoopbackCommand is restartCommand with --allow-loopback instead.
func (s *Server) restartLoopbackCommand() string {
	return strings.Replace(s.restartCommand(), "--allow-private", "--allow-loopback", 1)
}

// localTargetsState is the body of both GET and POST /api/local-targets,
// and the "localTargets" object in /api/capabilities.
func (s *Server) localTargetsState(r *http.Request) map[string]any {
	l := s.runLimits()
	scope := ""
	switch {
	case l.AllowPrivate:
		scope = "private"
	case l.AllowLoopback:
		scope = "loopback"
	}
	st := map[string]any{
		// allowed: every private and local address (as --allow-private)
		"allowed": l.AllowPrivate,
		// loopback: this machine's addresses (127.0.0.1, ::1, localhost)
		"loopback": l.AllowPrivate || l.AllowLoopback,
		// scope: "", "loopback" or "private", what runs may reach now
		"scope": scope,
		// fromFlag: started with --allow-private; the page cannot change it
		"fromFlag": s.limits.AllowPrivate,
		// loopbackFromFlag: started with --allow-loopback; the page may
		// still allow the private network for the session
		"loopbackFromFlag": s.limits.AllowLoopback && !s.limits.AllowPrivate,
		// session: turned on from the page, until the server stops
		"session": s.localTargets.Load() != scopeOff && !s.limits.AllowPrivate,
		"restart": s.restartCommand(),
		// restartLoopback: the narrower restart, this machine only
		"restartLoopback": s.restartLoopbackCommand(),
	}
	if why := s.localToggleRefusal(r); why != "" || s.limits.AllowPrivate {
		st["toggle"] = false
		if why != "" {
			st["reason"] = why
		}
	} else {
		st["toggle"] = true
	}
	return st
}

func (s *Server) handleLocalTargets(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		writeJSON(w, http.StatusOK, s.localTargetsState(r))
		return
	case http.MethodPost:
	default:
		methodNotAllowed(w, http.MethodGet, http.MethodPost)
		return
	}
	var body struct {
		Allow *bool `json:"allow"`
		// Scope: "loopback" (this machine only) or "private" (every private
		// address; the default, as before scopes existed)
		Scope string `json:"scope"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil || body.Allow == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": `send {"allow": true, "scope": "loopback"} (this machine only), {"allow": true, "scope": "private"} or {"allow": false}`})
		return
	}
	want := scopeOff
	if *body.Allow {
		switch strings.ToLower(strings.TrimSpace(body.Scope)) {
		case "", "private":
			want = scopePrivate
		case "loopback":
			want = scopeLoopback
		default:
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf(`scope %q is not one of "loopback" (this machine only) or "private" (every private address)`, body.Scope)})
			return
		}
	}
	if s.limits.AllowPrivate {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "brench serve was started with --allow-private, so local targets stay allowed until it stops", "state": s.localTargetsState(r)})
		return
	}
	if why := s.localToggleRefusal(r); why != "" {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": why, "restart": s.restartCommand()})
		return
	}
	if s.localTargets.Swap(want) != want {
		switch want {
		case scopePrivate:
			slog.Warn("local and private targets allowed from the web UI until brench serve stops", "peer", r.RemoteAddr)
		case scopeLoopback:
			slog.Warn("loopback targets (this machine only) allowed from the web UI until brench serve stops", "peer", r.RemoteAddr)
		default:
			slog.Info("local and private targets blocked again from the web UI")
		}
	}
	writeJSON(w, http.StatusOK, s.localTargetsState(r))
}
