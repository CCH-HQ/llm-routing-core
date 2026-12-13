// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package googlemodelarmor provides googlemodelarmor primitives.
package googlemodelarmor

import (
	"github.com/CCH-HQ/llm-routing-core/convert/moderation"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// Register handles register.
func Register(r *structure.Registry) { moderation.Register(r, "google_model_armor") }
