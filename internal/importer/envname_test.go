package importer

import "testing"

// TestEnvName: names keep their word breaks, camelCase included, so a
// Postman/Bruno/.http variable adminToken is ${env:ADMIN_TOKEN}.
func TestEnvName(t *testing.T) {
	for in, want := range map[string]string{
		"adminToken":      "ADMIN_TOKEN",
		"accessToken":     "ACCESS_TOKEN",
		"userId":          "USER_ID",
		"APIKey":          "API_KEY",
		"apiKey":          "API_KEY",
		"X-API-Key":       "X_API_KEY",
		"X-Auth-Token":    "X_AUTH_TOKEN",
		"x-api-key":       "X_API_KEY",
		"oauth2Token":     "OAUTH2_TOKEN",
		"token2":          "TOKEN2",
		"base_url":        "BASE_URL",
		"PASSWORD":        "PASSWORD",
		"getHTTPResponse": "GET_HTTP_RESPONSE",
		"process.env.Key": "PROCESS_ENV_KEY",
		"2fa":             "SECRET_2FA",
		"":                "SECRET_",
	} {
		if got := EnvName(in); got != want {
			t.Errorf("EnvName(%q) = %q, want %q", in, got, want)
		}
	}
}
