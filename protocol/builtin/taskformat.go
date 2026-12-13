// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

import (
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/embedrerank"
	"github.com/CCH-HQ/llm-routing-core/protocol/imagegen"
	"github.com/CCH-HQ/llm-routing-core/protocol/taskformat"
)

func init() {
	for _, name := range taskformat.FormatNames() {
		adapterFactories[name] = func() protocol.Adapter { return taskformat.NewAdapter(name) }
	}
	shared := map[string]bool{}
	for _, name := range imagegen.FormatNames() {
		shared[name] = true
	}
	for _, name := range embedrerank.FormatAdapterNames {
		shared[name] = true
	}
	composed := map[string]bool{}
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		if !taskformat.TaskEndpointType(ep.EndpointType) || !shared[ep.Format] || composed[ep.Format] {
			continue
		}
		previous, ok := adapterFactories[ep.Format]
		if !ok {
			panic("builtin: format " + ep.Format + " has video or 3D endpoints but no adapter")
		}
		composed[ep.Format] = true
		adapterFactories[ep.Format] = func() protocol.Adapter { return taskformat.Compose(previous()) }
	}
}
