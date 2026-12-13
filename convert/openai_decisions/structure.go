// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package openaidecisions provides openaidecisions primitives.
package openaidecisions

import (
	"github.com/CCH-HQ/llm-routing-core/convert/decision"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// Register handles register.
func Register(r *structure.Registry) { decision.Register(r, "openai_decisions") }
