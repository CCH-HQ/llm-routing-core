// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package modelarmor_test

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/protocol/modelarmor"
	"github.com/CCH-HQ/llm-routing-core/protocol/protocoltest"
)

func TestCorpus(t *testing.T) {
	protocoltest.RunProtocol(t, modelarmor.NewAdapter())
}
