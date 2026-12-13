// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imagegen

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/protocol/protocoltest"
)

func TestCorpus(t *testing.T) {
	for _, name := range FormatNames() {
		t.Run(name, func(t *testing.T) {
			protocoltest.RunProtocolEndpoints(t, NewFormatAdapter(name), Handles)
		})
	}
}
