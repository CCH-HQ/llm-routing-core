// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package googlerank provides googlerank primitives.
package googlerank

import (
	"github.com/CCH-HQ/llm-routing-core/convert/retrieval"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// Register handles register.
func Register(r *structure.Registry) { retrieval.Register(r, "google_rank") }
