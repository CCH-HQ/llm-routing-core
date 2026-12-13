// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"github.com/CCH-HQ/llm-routing-core/canonical"
	bedrockconverse "github.com/CCH-HQ/llm-routing-core/convert/bedrock_converse"
	mistralchat "github.com/CCH-HQ/llm-routing-core/convert/mistral_chat"
)

func declaredToolIdentities(req *canonical.Request) (targets map[string]canonical.ToolIdentity, freeform *canonical.FreeformToolSet) {
	declared := canonical.DeclaredTools(req)
	return canonical.NamespaceToolTargets(declared), canonical.FreeformTools(declared)
}

func declaredSanitizedToolNames(req *canonical.Request) map[string]string {
	return canonical.SanitizedToolNames(canonical.DeclaredTools(req), bedrockconverse.SanitizeToolName, mistralchat.SanitizeToolName)
}

func (s *streamEncoder) markLoweredFreeform(t *openTool) {
	if t.freeform {
		return
	}
	if s.freeformTools != nil && s.freeformTools.Has(t.namespace, t.name) {
		t.freeform, t.lowered = true, true
	}
}

func (t *openTool) bufferLoweredArguments(tc canonical.ToolCallDelta) {
	if tc.Arguments == "" || (tc.Complete && t.argsSent) {
		return
	}
	if tc.Complete {
		t.args = []byte(tc.Arguments)
	} else {
		t.args = append(t.args, tc.Arguments...)
	}
	t.argsSent = true
}
