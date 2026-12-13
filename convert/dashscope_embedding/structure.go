// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package dashscopeembedding provides dashscopeembedding primitives.
package dashscopeembedding

import (
	"github.com/CCH-HQ/llm-routing-core/convert/retrieval"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// Register handles register.
func Register(r *structure.Registry) { retrieval.Register(r, "dashscope_embedding") }
