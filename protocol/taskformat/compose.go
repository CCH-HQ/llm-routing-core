// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package taskformat

import (
	"fmt"
	"net/http"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

type Composed struct {
	protocol.Adapter
}

var _ protocol.EndpointBinder = (*Composed)(nil)

// Compose handles compose.
func Compose(other protocol.Adapter) protocol.Adapter {
	return &Composed{Adapter: other}
}

func TaskEndpointType(endpointType string) bool {
	return endpointType == "video" || endpointType == "model3d"
}

// ForEndpoint handles for endpoint.
func (c *Composed) ForEndpoint(key string) (protocol.Adapter, error) {
	ep, ok := catalog.EndpointByID(key)
	if !ok {
		return nil, fmt.Errorf("taskformat: endpoint %q is not in the catalog", key)
	}
	if !TaskEndpointType(ep.EndpointType) {
		return protocol.BindEndpoint(c.Adapter, key)
	}
	if ep.Format != c.Name() {
		return nil, fmt.Errorf("taskformat: endpoint %q has format %s, not %s", key, ep.Format, c.Name())
	}
	return &TaskBound{Adapter: c.Adapter, async: ep.AsyncTask != nil}, nil
}

type TaskBound struct {
	protocol.Adapter
	async bool
}

// DecodeResponse decodes response from wire format.
func (b *TaskBound) DecodeResponse(body []byte, headers http.Header) (*canonical.Response, error) {
	if b.async {
		return decodeTaskObject(b.Name(), body, headers)
	}
	return &canonical.Response{Shallow: true, RawHeaders: headers.Clone()}, nil
}

// EncodeResponse encodes response into wire format.
func (b *TaskBound) EncodeResponse(_ *canonical.Response) ([]byte, error) {
	return nil, fmt.Errorf("%s encode response: task objects are written by the client task codec", b.Name())
}
