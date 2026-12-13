// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

import (
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/audiovendor"
)

func init() {
	for _, name := range audiovendor.StandaloneFormats {
		adapterFactories[name] = func() protocol.Adapter { return audiovendor.NewAdapter(name) }
	}
	for _, name := range audiovendor.ComposedFormats {
		previous, ok := adapterFactories[name]
		if !ok {
			panic("builtin: format " + name + " has audio endpoints but no adapter")
		}
		adapterFactories[name] = func() protocol.Adapter { return audiovendor.Compose(name, previous()) }
	}
}
