// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package openaimoderation provides openaimoderation primitives.
package openaimoderation

import (
	"github.com/CCH-HQ/llm-routing-core/convert/moderation"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// Register handles register.
func Register(r *structure.Registry) { moderation.Register(r, "openai_moderation") }
