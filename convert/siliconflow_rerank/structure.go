// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package siliconflowrerank provides siliconflowrerank primitives.
package siliconflowrerank

import (
	"github.com/CCH-HQ/llm-routing-core/convert/retrieval"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// Register handles register.
func Register(r *structure.Registry) { retrieval.Register(r, "siliconflow_rerank") }
