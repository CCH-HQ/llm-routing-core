// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package azureinferenceembedding provides azureinferenceembedding primitives.
package azureinferenceembedding

import (
	"github.com/CCH-HQ/llm-routing-core/convert/retrieval"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// Register handles register.
func Register(r *structure.Registry) { retrieval.Register(r, "azure_inference_embedding") }
