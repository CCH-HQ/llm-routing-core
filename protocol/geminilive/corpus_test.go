// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package geminilive

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol/protocoltest"
)

func TestConversionCorpus(t *testing.T) {
	protocoltest.RunProtocol(t, NewAdapter())
}

func TestAdapterIdentity(t *testing.T) {
	a := NewAdapter()
	assert.Equal(t, "google_gemini_live", a.Name())
	assert.Equal(t,
		"/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent",
		a.OutboundPath(canonical.OperationGenerate))
	assert.Empty(t, a.OutboundHeaders(nil), "provider key 由 bridge 注入,adapter 不带 header")
}
