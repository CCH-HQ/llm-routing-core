// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

import (
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/imagegen"
)

func init() {
	for _, name := range imagegen.FormatNames() {
		name := name
		previous, shared := adapterFactories[name]
		if !shared {
			adapterFactories[name] = func() protocol.Adapter { return imagegen.NewFormatAdapter(name) }
			continue
		}
		adapterFactories[name] = func() protocol.Adapter {
			return imagegen.Compose(imagegen.NewFormatAdapter(name), previous())
		}
	}
}
