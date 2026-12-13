// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package mistralmoderation provides mistralmoderation primitives.
package mistralmoderation

import (
	"github.com/CCH-HQ/llm-routing-core/convert/moderation"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// Register handles register.
func Register(r *structure.Registry) { moderation.Register(r, "mistral_moderation") }
