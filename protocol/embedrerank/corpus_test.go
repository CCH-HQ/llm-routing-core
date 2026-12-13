// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/protocol/protocoltest"
)

func TestCorpus(t *testing.T) {
	for _, name := range FormatAdapterNames {
		t.Run(name, func(t *testing.T) {
			protocoltest.RunProtocolEndpoints(t, NewFormatAdapter(name), Handles)
		})
	}
}
