// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package infiniairerank provides infiniairerank primitives.
package infiniairerank

import (
	"github.com/CCH-HQ/llm-routing-core/convert/retrieval"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// Register handles register.
func Register(r *structure.Registry) { retrieval.Register(r, "infiniai_rerank") }
