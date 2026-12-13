// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package geminiinteractions

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/protocol/protocoltest"
)

func TestConversionCorpus(t *testing.T) {
	protocoltest.RunProtocol(t, NewAdapter())
}
