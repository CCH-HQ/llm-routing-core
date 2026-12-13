// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package siliconflowimage provides siliconflowimage primitives.
package siliconflowimage

import (
	"github.com/CCH-HQ/llm-routing-core/convert/imaging"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// Register handles register.
func Register(r *structure.Registry) { imaging.Register(r, "siliconflow_image") }
