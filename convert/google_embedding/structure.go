// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package googleembedding provides googleembedding primitives.
package googleembedding

import (
	"github.com/CCH-HQ/llm-routing-core/convert/retrieval"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// Register handles register.
func Register(r *structure.Registry) { retrieval.Register(r, "google_embedding") }
