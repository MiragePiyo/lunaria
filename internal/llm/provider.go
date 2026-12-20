package llm

import (
	"net/url"
	"strings"
)

// MistralAPI reports whether baseURL points at Mistral's chat API.
// Both https://api.mistral.ai/v1 and https://api.mistral.ai/openai/v1 match.
func MistralAPI(baseURL string) bool {
	raw := strings.TrimSpace(baseURL)
	if raw == "" {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return strings.Contains(strings.ToLower(raw), "api.mistral.ai")
	}
	host := strings.ToLower(u.Hostname())
	return host == "api.mistral.ai" || strings.HasSuffix(host, ".mistral.ai")
}

func openCodeUsageURL(usageURL string) bool {
	u, err := url.Parse(strings.TrimSpace(usageURL))
	if err != nil {
		return strings.Contains(strings.ToLower(usageURL), "opencode.ai")
	}
	host := strings.ToLower(u.Hostname())
	return host == "opencode.ai" || strings.HasSuffix(host, ".opencode.ai")
}

// UsageURLFor returns the usage endpoint to poll. An empty URL skips the
// lookup. When the chat host is Mistral, the OpenCode Go usage URL is dropped
// so that key is not sent to a different provider.
func UsageURLFor(baseURL, usageURL string) string {
	usageURL = strings.TrimSpace(usageURL)
	if usageURL == "" {
		return ""
	}
	if MistralAPI(baseURL) && openCodeUsageURL(usageURL) {
		return ""
	}
	return usageURL
}
