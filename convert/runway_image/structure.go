// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package runwayimage provides runwayimage primitives.
package runwayimage

import (
	"github.com/CCH-HQ/llm-routing-core/convert/imaging"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// Register handles register.
func Register(r *structure.Registry) { imaging.Register(r, "runway_image") }
