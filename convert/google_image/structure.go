// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package googleimage provides googleimage primitives.
package googleimage

import (
	"github.com/CCH-HQ/llm-routing-core/convert/imaging"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// Register handles register.
func Register(r *structure.Registry) { imaging.Register(r, "google_image") }
