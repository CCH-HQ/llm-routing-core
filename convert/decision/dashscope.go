// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package decision

import (
	"fmt"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const DashScopeSystemOneEndpoint = "dashscope.evaluation.create"

const dashScopeMaxQuestions = 16

// CheckSystemOneEndpoint handles check system one endpoint.
func CheckSystemOneEndpoint(endpoint string, req *composite.DecisionRequest) error {
	if endpoint != DashScopeSystemOneEndpoint || req == nil {
		return nil
	}
	for _, part := range req.State {
		if part.Type == v4.DecisionModelStatePartTypeFile {
			return &structure.UnsupportedError{
				Field:  "input",
				Reason: "the Model Studio decision model takes text or structured state only, and the request has an image",
			}
		}
	}
	if n := len(req.Questions); n > dashScopeMaxQuestions {
		return &structure.UnsupportedError{
			Field:  "questions",
			Reason: fmt.Sprintf("the Model Studio decision model takes at most %d questions per request, and the request has %d", dashScopeMaxQuestions, n),
		}
	}
	return nil
}
