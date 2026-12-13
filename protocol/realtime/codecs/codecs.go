// Package codecs provides codecs primitives.
package codecs

import (
	"fmt"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/protocol/geminilive"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime/dashscopeinference"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime/elevenlabs"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime/minimax"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime/mistral"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime/openai"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime/openailive"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime/volcsauc"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime/volctts"
)

// ForUpstream handles for upstream.
func ForUpstream(ep *catgen.Endpoint) (realtime.Codec, error) {
	return build(ep, ep.Usage)
}

// ForClient handles for client.
func ForClient(ep *catgen.Endpoint) (realtime.Codec, error) {
	return build(ep, nil)
}

// Wire handles wire.
func Wire(ep *catgen.Endpoint) string {
	if ep == nil {
		return ""
	}
	if ep.Format == openai.Format {
		return ep.Format + "/" + openai.DialectFor(ep.Provider)
	}
	return ep.Format
}

func Supported(ep *catgen.Endpoint) bool {
	_, err := build(ep, nil)
	return err == nil
}

func build(ep *catgen.Endpoint, rule *catgen.UsageRule) (realtime.Codec, error) {
	if ep == nil {
		return nil, fmt.Errorf("realtime codecs: endpoint is nil")
	}
	switch ep.Format {
	case openai.Format:
		c, err := openai.New(openai.DialectFor(ep.Provider), rule)
		if err != nil {
			return nil, err
		}
		if ep.Provider == "azure" {
			c.SetOmitSessionModel(true)
		}
		return c, nil
	case geminilive.Format:
		return geminilive.NewCodec(rule), nil
	case openailive.Format:
		return openailive.New(rule), nil
	case dashscopeinference.Format:
		return dashscopeinference.New(rule), nil
	case mistral.Format:
		return mistral.New(rule), nil
	case elevenlabs.Format:
		return elevenlabs.New(rule), nil
	case minimax.Format:
		return minimax.New(rule), nil
	case volcsauc.Format:
		return volcsauc.New(rule, ep.Variant), nil
	case volctts.Format:
		return volctts.New(rule), nil
	}
	return nil, fmt.Errorf("realtime codecs: endpoint %s has no realtime codec for format %q", ep.Key, ep.Format)
}
