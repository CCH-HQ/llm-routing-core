package canonical

import "strings"

type ServerToolKind string

const (
	ServerToolWebSearch ServerToolKind = "web_search"
	ServerToolWebFetch  ServerToolKind = "web_fetch"
)

// HostedToolKind handles hosted tool kind.
func HostedToolKind(t Tool) ServerToolKind {
	toolType := strings.ToLower(strings.TrimSpace(t.Type))
	switch {
	case toolType == "web_search" || strings.HasPrefix(toolType, "web_search_") || toolType == "google_search":
		return ServerToolWebSearch
	case toolType == "web_fetch" || strings.HasPrefix(toolType, "web_fetch_") || toolType == "url_context":
		return ServerToolWebFetch
	default:
		return ""
	}
}
