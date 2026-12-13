// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package fallbackcatalog

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEmbeddedCatalogsCoverConversationTargets(t *testing.T) {
	roles, err := Roles()
	require.NoError(t, err)
	reasoning, err := Reasoning()
	require.NoError(t, err)

	targets := []string{
		"conversation.anthropic_messages.create",
		"conversation.chat_completions.create",
		"conversation.gemini_generate_content.create",
		"conversation.interactions.create",
		"conversation.responses.create",
	}
	for _, operationID := range targets {
		require.Truef(t, hasRoleCapability(roles, operationID), "role capability for %s", operationID)
		require.Truef(t, hasRoleFallback(roles, operationID), "role fallback for %s", operationID)
		require.Truef(t, hasReasoningCapability(reasoning, operationID), "reasoning capability for %s", operationID)
		require.Truef(t, hasReasoningFallback(reasoning, operationID), "reasoning fallback for %s", operationID)
	}
}

func TestEmbeddedCatalogsReturnCopies(t *testing.T) {
	first, err := Roles()
	require.NoError(t, err)
	original := first.Capabilities[0].ID
	first.Capabilities[0].ID = "changed"
	second, err := Roles()
	require.NoError(t, err)
	require.Equal(t, original, second.Capabilities[0].ID)
}

func TestValidateRejectsBrokenReferences(t *testing.T) {
	roles, err := Roles()
	require.NoError(t, err)
	reasoning, err := Reasoning()
	require.NoError(t, err)

	missing := cloneRoles(roles)
	missing.Capabilities[0].OperationID = "conversation.no_such_operation.create"
	require.ErrorContains(t, ValidateRoles(missing), "missing from the endpoint catalog")

	mismatched := cloneRoles(roles)
	mismatched.Fallbacks[0].TargetEndpointType = "embedding"
	require.ErrorContains(t, ValidateRoles(mismatched), "endpoint type")

	unknownProfile := ReasoningCatalog{
		Capabilities: reasoning.Capabilities,
		Fallbacks:    append([]ReasoningFallback(nil), reasoning.Fallbacks...),
		Profiles:     reasoning.Profiles,
	}
	unknownProfile.Fallbacks[0].ProfileIDs = []string{"missing.default"}
	require.ErrorContains(t, ValidateReasoning(unknownProfile), "missing profile missing.default")
}

func TestDecodeRejectsUnknownFields(t *testing.T) {
	var out []RoleCapability
	err := decode("role_capabilities.json", []byte(`[{"id":"x","unexpected":true}]`), &out)
	require.ErrorContains(t, err, "decode role_capabilities.json")
}

func cloneRoles(cat RoleCatalog) RoleCatalog {
	return RoleCatalog{
		Capabilities: append([]RoleCapability(nil), cat.Capabilities...),
		Fallbacks:    append([]RoleFallback(nil), cat.Fallbacks...),
	}
}

func hasRoleCapability(cat RoleCatalog, operationID string) bool {
	for _, capability := range cat.Capabilities {
		if capability.OperationID == operationID {
			return true
		}
	}
	return false
}

func hasRoleFallback(cat RoleCatalog, operationID string) bool {
	for _, fallback := range cat.Fallbacks {
		if fallback.TargetOperationID == operationID {
			return true
		}
	}
	return false
}

func hasReasoningCapability(cat ReasoningCatalog, operationID string) bool {
	for _, capability := range cat.Capabilities {
		if capability.OperationID == operationID {
			return true
		}
	}
	return false
}

func hasReasoningFallback(cat ReasoningCatalog, operationID string) bool {
	for _, fallback := range cat.Fallbacks {
		if fallback.TargetOperationID == operationID {
			return true
		}
	}
	return false
}
