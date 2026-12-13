// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package decision

import (
	"fmt"

	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

type countLimits struct {
	target                 string
	minOptions, maxOptions int
	minLevels, maxLevels   int
}

var (
	decisionsLimits      = countLimits{target: "OpenAI Decisions", minOptions: 2, maxOptions: 255, minLevels: 2, maxLevels: 10}
	systemOneLimits      = countLimits{target: "TypeSafe SystemOne", minOptions: 1, maxOptions: 255, minLevels: 1, maxLevels: 10}
	cloudflareClefLimits = countLimits{target: "Cloudflare Workers AI Clef", minOptions: 2, maxOptions: 255, minLevels: 2, maxLevels: 10}
)

func (l countLimits) options(question string, n int) error {
	if n >= l.minOptions && n <= l.maxOptions {
		return nil
	}
	return &structure.UnsupportedError{
		Field:  "questions",
		Reason: fmt.Sprintf("question %q has %d options, and a %s choice question takes %d to %d", question, n, l.target, l.minOptions, l.maxOptions),
	}
}

func (l countLimits) levels(question string, n int) error {
	if n >= l.minLevels && n <= l.maxLevels {
		return nil
	}
	return &structure.UnsupportedError{
		Field:  "questions",
		Reason: fmt.Sprintf("question %q has %d levels, and a %s score question takes %d to %d", question, n, l.target, l.minLevels, l.maxLevels),
	}
}
