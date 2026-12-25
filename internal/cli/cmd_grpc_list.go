package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// grpcList is brench grpc HOST:PORT --list: the methods the server offers by
// reflection, with the same discovery code the web UI uses
// (/api/grpc/methods). -H values go along as metadata for servers that list
// their methods only to authenticated clients; they are never printed.
func (a *App) grpcList(own map[string]string, rest []string) int {
	var target string
	md := map[string]string{}
	allowPrivate := false
	var tlsOpts runOptions // --cacert, --cert/--key, --sni, --tls-min
	for i := 0; i < len(rest); i++ {
		arg := rest[i]
		val := func() (string, bool) {
			if k, v, ok := strings.Cut(arg, "="); ok && strings.HasPrefix(k, "-") {
				return v, true
			}
			if i+1 < len(rest) {
				i++
				return rest[i], true
			}
			return "", false
		}
		name, _, _ := strings.Cut(arg, "=")
		switch name {
		case "-H", "--header":
			v, ok := val()
			k, hv, found := strings.Cut(v, ":")
			if !ok || !found || strings.TrimSpace(k) == "" {
				return a.grpcListUsage(fmt.Sprintf("-H wants \"key: value\", got %q", v))
			}
			md[strings.TrimSpace(k)] = strings.TrimSpace(hv)
		case "--allow-private":
			allowPrivate = true
		case "--cacert", "--ca-cert", "--cert", "--key", "--sni", "--tls-min":
			v, ok := val()
			if !ok || v == "" {
				return a.grpcListUsage(name + " needs a value")
			}
			switch name {
			case "--cacert", "--ca-cert":
				tlsOpts.caCert = append(tlsOpts.caCert, v)
			case "--cert":
				tlsOpts.cert = v
			case "--key":
				tlsOpts.key = v
			case "--sni":
				tlsOpts.sni = v
			case "--tls-min":
				tlsOpts.tlsMin = v
			}
		default:
			if strings.HasPrefix(arg, "-") {
				return a.grpcListUsage(fmt.Sprintf("%s does not apply to --list (it takes -H, --plaintext, --insecure, --cacert, --cert/--key, --sni, --tls-min and --allow-private)", name))
			}
			if target != "" {
				return a.grpcListUsage(fmt.Sprintf("one target only, got %q and %q", target, arg))
			}
			target = arg
		}
	}
	if target == "" {
		return a.grpcListUsage("give the server as HOST:PORT, for example brench grpc localhost:50051 --list --plaintext --allow-private")
	}
	if own["method"] != "" {
		return a.grpcListUsage("--list shows the methods; drop --method (or drop --list to run it)")
	}
	tlsCfg, err := tlsOpts.tlsConfig(models.TestConfig{Protocol: models.ProtocolGRPC,
		GRPC: &models.GRPCConfig{Plaintext: own["plaintext"] == "true", Insecure: own["insecure"] == "true"}})
	if err != nil {
		return a.grpcListUsage(strings.TrimPrefix(err.Error(), "brench: "))
	}
	limits := limitsFromEnv(a.getenv)
	limits.AllowPrivate = limits.AllowPrivate || allowPrivate
	if len(md) == 0 {
		md = nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	methods, err := loadtest.DiscoverGRPC(ctx, limits, loadtest.GRPCDiscoverOptions{
		Target: target, Plaintext: own["plaintext"] == "true", Insecure: own["insecure"] == "true", Metadata: md, Timeout: 10 * time.Second, TLS: tlsCfg,
	})
	if err != nil {
		fmt.Fprintf(a.stderr, "brench grpc --list: %v\n", err)
		return ExitRunFailed
	}
	if len(methods) == 0 {
		fmt.Fprintln(a.stdout, "The server answered reflection but lists no methods.")
		return ExitOK
	}
	w := 0
	for _, m := range methods {
		w = max(w, len(m.Name))
	}
	for _, m := range methods {
		fmt.Fprintf(a.stdout, "%-*s  %-16s %s -> %s\n", w, m.Name, m.Kind, m.Input, m.Output)
		if m.Template != "" && m.Template != "{}" {
			fmt.Fprintf(a.stdout, "%-*s  --data '%s'\n", w, "", m.Template)
		}
	}
	fmt.Fprintf(a.stdout, "\n%d methods. Run one with: brench grpc %s --method %s", len(methods), target, methods[0].Name)
	if own["plaintext"] == "true" {
		fmt.Fprint(a.stdout, " --plaintext")
	}
	if allowPrivate {
		fmt.Fprint(a.stdout, " --allow-private")
	}
	fmt.Fprintln(a.stdout)
	return ExitOK
}

func (a *App) grpcListUsage(msg string) int {
	fmt.Fprintf(a.stderr, "brench grpc --list: %s\nRun 'brench help grpc' for usage.\n", msg)
	return ExitUsage
}
