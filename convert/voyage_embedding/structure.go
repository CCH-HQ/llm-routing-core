// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package voyageembedding provides voyageembedding primitives.
package voyageembedding

import (
	"github.com/CCH-HQ/llm-routing-core/convert/retrieval"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// Register handles register.
func Register(r *structure.Registry) { retrieval.Register(r, "voyage_embedding") }
