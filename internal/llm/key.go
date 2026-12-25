package llm

import (
	"fmt"
	"net/url"
	"strings"
)

// ServiceKey returns the API key brench serve and brench mcp send with an
// LLM run: the value of the environment variable that BRENCH_LLM_API_KEY_ENV
// names. A caller of those APIs chooses the base URL, so the key goes only
// to the hosts BRENCH_LLM_API_KEY_HOSTS lists (comma-separated host or
// host:port); without that list a configured key is refused rather than
// sent wherever a request points.
func ServiceKey(baseURL string, getenv func(string) string) (string, error) {
	name := getenv("BRENCH_LLM_API_KEY_ENV")
	if name == "" {
		return "", nil
	}
	key := getenv(name)
	if key == "" {
		return "", nil
	}
	list := getenv("BRENCH_LLM_API_KEY_HOSTS")
	if strings.TrimSpace(list) == "" {
		return "", fmt.Errorf("BRENCH_LLM_API_KEY_ENV is set but BRENCH_LLM_API_KEY_HOSTS is not: list the hosts that may receive the API key (for example api.openai.com)")
	}
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("base URL %q has no host", baseURL)
	}
	host, hostport := strings.ToLower(u.Hostname()), strings.ToLower(u.Host)
	for _, h := range strings.Split(list, ",") {
		h = strings.ToLower(strings.TrimSpace(h))
		if h != "" && (h == host || h == hostport) {
			return key, nil
		}
	}
	return "", fmt.Errorf("the API key is sent only to BRENCH_LLM_API_KEY_HOSTS (%s); %s is not listed", strings.TrimSpace(list), u.Host)
}
