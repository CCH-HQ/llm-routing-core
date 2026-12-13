// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package builtin provides builtin primitives.
package builtin

import (
	"slices"

	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/anthropic"
	"github.com/CCH-HQ/llm-routing-core/protocol/azurecontentsafety"
	"github.com/CCH-HQ/llm-routing-core/protocol/bedrockconverse"
	"github.com/CCH-HQ/llm-routing-core/protocol/cloudflare"
	"github.com/CCH-HQ/llm-routing-core/protocol/cohere"
	"github.com/CCH-HQ/llm-routing-core/protocol/dashscopegeneration"
	"github.com/CCH-HQ/llm-routing-core/protocol/embedrerank"
	"github.com/CCH-HQ/llm-routing-core/protocol/gemini"
	"github.com/CCH-HQ/llm-routing-core/protocol/geminiinteractions"
	"github.com/CCH-HQ/llm-routing-core/protocol/geminilive"
	"github.com/CCH-HQ/llm-routing-core/protocol/hunyuanchat"
	"github.com/CCH-HQ/llm-routing-core/protocol/mistral"
	"github.com/CCH-HQ/llm-routing-core/protocol/modelarmor"
	"github.com/CCH-HQ/llm-routing-core/protocol/ollama"
	"github.com/CCH-HQ/llm-routing-core/protocol/openaicompat"
	"github.com/CCH-HQ/llm-routing-core/protocol/openairesponses"
	"github.com/CCH-HQ/llm-routing-core/protocol/typesafe"
)

type adapterFactory func() protocol.Adapter

var adapterFactories = map[string]adapterFactory{
	"anthropic":                     func() protocol.Adapter { return anthropic.NewAdapter() },
	cloudflare.AdapterName:          func() protocol.Adapter { return cloudflare.NewAdapter() },
	cohere.AdapterName:              func() protocol.Adapter { return cohere.NewAdapter() },
	ollama.AdapterName:              func() protocol.Adapter { return ollama.NewAdapter() },
	azurecontentsafety.AdapterName:  func() protocol.Adapter { return azurecontentsafety.NewAdapter() },
	bedrockconverse.AdapterName:     func() protocol.Adapter { return bedrockconverse.NewAdapter() },
	dashscopegeneration.AdapterName: func() protocol.Adapter { return dashscopegeneration.NewAdapter() },
	hunyuanchat.AdapterName:         func() protocol.Adapter { return hunyuanchat.NewAdapter() },
	"gemini":                        func() protocol.Adapter { return gemini.NewAdapter() },
	geminiinteractions.AdapterName:  func() protocol.Adapter { return geminiinteractions.NewAdapter() },
	"google_gemini_live":            func() protocol.Adapter { return geminilive.NewAdapter() },
	mistral.AdapterName:             func() protocol.Adapter { return mistral.NewAdapter() },
	modelarmor.AdapterName:          func() protocol.Adapter { return modelarmor.NewAdapter() },
	"openaicompat":                  func() protocol.Adapter { return openaicompat.NewAdapter() },
	"openairesponses":               func() protocol.Adapter { return openairesponses.NewAdapter() },
	typesafe.AdapterName:            func() protocol.Adapter { return typesafe.NewAdapter() },
}

func init() {
	for _, name := range embedrerank.FormatAdapterNames {
		adapterFactories[name] = func() protocol.Adapter { return embedrerank.NewFormatAdapter(name) }
	}
}

// AdapterNames handles adapter names.
func AdapterNames() []string {
	names := make([]string, 0, len(adapterFactories))
	for name := range adapterFactories {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// NewAdapter constructs and initializes a adapter.
func NewAdapter(name string) (protocol.Adapter, bool) {
	factory, ok := adapterFactories[name]
	if !ok || factory == nil {
		return nil, false
	}
	adapter := factory()
	if adapter == nil {
		return nil, false
	}
	return adapter, true
}

// NewRegistry constructs and initializes a registry.
func NewRegistry() *protocol.Registry {
	registry := protocol.NewRegistry()
	for name := range adapterFactories {
		adapter, ok := NewAdapter(name)
		if ok {
			registry.Register(name, adapter)
		}
	}
	return registry
}
