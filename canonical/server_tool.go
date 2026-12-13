package canonical

import (
	"encoding/json"
	"strings"
)

const (
	gatewayCallIDPrefix            = "srvtoolu_"
	GatewayResponsesCallItemPrefix = "ws_cchp_"
	GatewayResponsesCarrierPrefix  = "rs_cchp_"
)

// GatewayResponsesCallItemID handles gateway responses call item ID.
func GatewayResponsesCallItemID(callID string) string {
	return GatewayResponsesCallItemPrefix + strings.TrimPrefix(callID, gatewayCallIDPrefix)
}

// GatewayResponsesCarrierItemID handles gateway responses carrier item ID.
func GatewayResponsesCarrierItemID(callID string) string {
	return GatewayResponsesCarrierPrefix + strings.TrimPrefix(callID, gatewayCallIDPrefix)
}

// GatewayCallIDOfResponsesItem handles gateway call ID of responses item.
func GatewayCallIDOfResponsesItem(itemID string) (string, bool) {
	rest, ok := strings.CutPrefix(itemID, GatewayResponsesCallItemPrefix)
	if !ok || rest == "" {
		return "", false
	}
	return gatewayCallIDPrefix + rest, true
}

const (
	ServerToolExecutedByUpstream = "upstream"
	ServerToolExecutedByGateway  = "gateway"
)

type ServerToolCall struct {
	ID   string
	Kind ServerToolKind
	Name string

	Input json.RawMessage `json:",omitempty"`

	Action string

	ExecutedBy string

	Sources []string `json:",omitempty"`

	Encrypted string `json:",omitempty"`

	Native json.RawMessage `json:",omitempty"`

	NativeProtocol string `json:",omitempty"`
}

type ServerToolResult struct {
	CallID   string
	Kind     ServerToolKind
	Results  []WebResult
	Document *WebDocument

	ErrorCode  string
	ExecutedBy string

	Native json.RawMessage `json:",omitempty"`

	NativeProtocol string `json:",omitempty"`
}

type WebResult struct {
	RefID, URL, Title, Snippet, PageAge string

	Encrypted string
}

type WebDocument struct {
	URL, Title, MediaType, Text, RetrievedAt string
}
