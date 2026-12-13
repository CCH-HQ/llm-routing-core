// Package protocol defines the inbound/outbound wire format Adapter registry, protocol detection, and streaming interfaces.
package protocol

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/tidwall/gjson"
)

type Protocol string

const (
	ProtocolAnthropic       Protocol = "anthropic"
	ProtocolOpenAICompat    Protocol = "openaicompat"
	ProtocolOpenAIResponses Protocol = "openairesponses"
	ProtocolGemini          Protocol = "gemini"
)

// BodyRef defines the interface for body ref.
type BodyRef interface {
	Open() (rc readCloser, err error)

	Size() int64
}

type readCloser interface {
	Read(p []byte) (n int, err error)
	Close() error
}

type ToolHints struct {
	HasToolCalls bool
	ToolNames    []string
}

type RequestEnvelope struct {
	RequestID  string
	TraceID    string
	OrgID      string
	UserID     string
	UserKeyID  string
	ProtocolIn Protocol
	RawHeaders http.Header
	RawBodyRef BodyRef
	Model      string
	SessionID  string
	Stream     bool
	ToolHints  ToolHints
	Metadata   map[string]string
}

type envelopeProbe struct {
	model              string
	streamRaw          gjson.Result
	streamSeen         bool
	tools              gjson.Result
	toolsSeen          bool
	hasToolUse         bool
	functions          gjson.Result
	functionsSeen      bool
	user               string
	metadataUserID     string
	previousResponseID string
	promptCacheKey     string
}

// Build handles build.
func Build(body []byte, protocolIn Protocol) (*RequestEnvelope, error) {
	if len(body) == 0 {
		return nil, fmt.Errorf("envelope: empty body")
	}
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("envelope: invalid JSON body")
	}
	probe := scanEnvelopeProbe(body)

	env := &RequestEnvelope{
		ProtocolIn: protocolIn,
		Model:      probe.model,
	}
	if probe.streamSeen {

		env.Stream = probe.streamRaw.Bool()
	}

	env.SessionID = sessionIDFor(protocolIn, probe)
	env.ToolHints = toolHintsFrom(probe)

	return env, nil
}

func scanEnvelopeProbe(body []byte) envelopeProbe {
	var probe envelopeProbe
	gjson.ParseBytes(body).ForEach(func(key, value gjson.Result) bool {
		switch key.Str {
		case "model":
			if value.Type == gjson.String {
				probe.model = value.Str
			}
		case "stream":
			probe.streamRaw = value
			probe.streamSeen = true
		case "tools":
			probe.tools = value
			probe.toolsSeen = true
		case "tool_use":
			probe.hasToolUse = true
		case "functions":
			probe.functions = value
			probe.functionsSeen = true
		case "user":
			if value.Type == gjson.String {
				probe.user = value.Str
			}
		case "previous_response_id":
			if value.Type == gjson.String {
				probe.previousResponseID = value.Str
			}
		case "prompt_cache_key":
			if value.Type == gjson.String {
				probe.promptCacheKey = value.Str
			}
		case "metadata":

			if value.IsObject() {
				value.ForEach(func(k, v gjson.Result) bool {
					if k.Str == "user_id" && v.Type == gjson.String {
						probe.metadataUserID = v.Str
						return false
					}
					return true
				})
			}
		}
		return true
	})
	return probe
}

func sessionIDFor(protocolIn Protocol, probe envelopeProbe) string {
	switch protocolIn {
	case ProtocolOpenAIResponses:

		if probe.previousResponseID != "" {
			return probe.previousResponseID
		}
		return probe.promptCacheKey
	case ProtocolOpenAICompat:
		return probe.user
	case ProtocolAnthropic, ProtocolGemini:
		return probe.metadataUserID
	default:
		return probe.user
	}
}

const maxToolHintsPerRequest = 256

func toolHintsFrom(probe envelopeProbe) ToolHints {
	hints := ToolHints{}
	if probe.toolsSeen && probe.tools.IsArray() {
		hints.HasToolCalls = true
		probe.tools.ForEach(func(_, t gjson.Result) bool {
			if len(hints.ToolNames) >= maxToolHintsPerRequest {
				return false
			}
			var directName, funcName string
			if t.IsObject() {
				t.ForEach(func(k, v gjson.Result) bool {
					switch k.Str {
					case "name":
						if v.Type == gjson.String {
							directName = v.Str
						}
					case "function":
						if v.IsObject() {
							v.ForEach(func(kk, vv gjson.Result) bool {
								if kk.Str == "name" && vv.Type == gjson.String {
									funcName = vv.Str
									return false
								}
								return true
							})
						}
					}
					return true
				})
			}
			if s := strings.TrimSpace(directName); s != "" {
				hints.ToolNames = append(hints.ToolNames, s)
			} else if s := strings.TrimSpace(funcName); s != "" {
				hints.ToolNames = append(hints.ToolNames, s)
			}
			return true
		})
	}
	if !hints.HasToolCalls {

		if probe.hasToolUse {
			hints.HasToolCalls = true
		} else if probe.functionsSeen && probe.functions.IsArray() {
			hints.HasToolCalls = true
		}
	}
	return hints
}
