// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package azurecontentsafety provides azurecontentsafety primitives.
package azurecontentsafety

import (
	"github.com/CCH-HQ/llm-routing-core/convert/moderation"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// Register handles register.
func Register(r *structure.Registry) { moderation.Register(r, "azure_content_safety") }
