// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"net/http"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

// DefaultHeaders handles default headers.
func DefaultHeaders(ep *catgen.Endpoint) http.Header {
	headers := http.Header{}
	for _, p := range ep.Parameters {
		if p.In == catgen.ParameterInHeader && p.Required && p.HasDefault {
			headers.Set(p.Name, p.Default)
		}
	}
	return headers
}
