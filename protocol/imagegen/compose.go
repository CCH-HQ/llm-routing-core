// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imagegen

import (
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

type Composed struct {
	protocol.Adapter
	image *FormatAdapter
}

var _ protocol.EndpointBinder = (*Composed)(nil)

// Compose handles compose.
func Compose(image *FormatAdapter, other protocol.Adapter) protocol.Adapter {
	if other == nil {
		return image
	}
	return &Composed{Adapter: other, image: image}
}

// ForEndpoint handles for endpoint.
func (c *Composed) ForEndpoint(key string) (protocol.Adapter, error) {
	if Handles(key) {
		return c.image.ForEndpoint(key)
	}
	return protocol.BindEndpoint(c.Adapter, key)
}
