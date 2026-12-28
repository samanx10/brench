package loadtest

import (
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// An invalid target was quoted back as typed, login and ?token= included,
// into terminals and CI logs. The message quotes it redacted.
func TestTargetErrorsHideSecrets(t *testing.T) {
	limits := models.DefaultLimits()
	for _, tc := range []struct {
		cfg  models.TestConfig
		want string
	}{
		{models.TestConfig{URL: "https://ann:pw-s3cret@exa mple.com/?token=tok-s3cret"}, `invalid URL "https://redacted@exa mple.com/?token=redacted"`},
		{models.TestConfig{URL: "https://ann:pw-s3cret@/x?token=tok-s3cret"}, `URL "https://redacted@/x?token=redacted" has no host`},
		{models.TestConfig{URL: "http://ann:pw-s3cret@example.com/%zz?token=tok-s3cret"}, `invalid URL "http://redacted@example.com/%zz?token=redacted"`},
		{models.TestConfig{URL: "https://ann:pw-s3cret@{{.Vars.h}}/?token=tok-s3cret"}, `URL "https://redacted@{{.Vars.h}}/?token=redacted": the scheme, host and port`},
		{models.TestConfig{Protocol: models.ProtocolWebSocket, URL: "wss://ann:pw-s3cret@/x?token=tok-s3cret"}, `WebSocket URL "wss://redacted@/x?token=redacted"`},
		{models.TestConfig{Protocol: models.ProtocolGRPC, URL: "tok-s3cret@api.example.com", GRPC: &models.GRPCConfig{Method: "a.B/C"}}, `gRPC target "redacted@api.example.com"`},
	} {
		cfg := tc.cfg
		cfg.Method, cfg.Workers, cfg.DurationSeconds, cfg.TimeoutSeconds = "GET", 1, 1, 1
		err := ValidateConfig(cfg, limits)
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%s: %v\nwant %s", tc.cfg.URL, err, tc.want)
		}
	}
}

func TestRedactTarget(t *testing.T) {
	for in, want := range map[string]string{
		"https://ann:pw@h/?token=t":  "https://redacted@h/?token=redacted",
		"ann:pw@h.example.com/x?a=1": "redacted@h.example.com/x?a=1",
		"tok@h:443":                  "redacted@h:443",
		"h.example.com/users/@me":    "h.example.com/users/@me",
		":8080/x?api_key=k":          ":8080/x?api_key=redacted",
	} {
		if got := RedactTarget(in); got != want {
			t.Errorf("RedactTarget(%q) = %q, want %q", in, got, want)
		}
	}
}
