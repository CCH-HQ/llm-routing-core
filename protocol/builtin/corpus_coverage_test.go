// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/protocol/protocoltest"
)

func TestConversionCorpusCoversEveryBuiltinAdapter(t *testing.T) {
	t.Parallel()

	counts := make(map[string]int)
	referenced := make(map[string]bool)
	for _, c := range protocoltest.All() {
		counts[c.Protocol]++
		referenced[c.Protocol] = true
		if c.TargetProtocol != "" {
			referenced[c.TargetProtocol] = true
		}
	}

	for name := range adapterFactories {
		if counts[name] == 0 {
			t.Errorf("builtin adapter %q 没有任何专属语料", name)
		}
	}
	for name := range referenced {
		if _, ok := adapterFactories[name]; !ok {
			t.Errorf("语料引用的 adapter %q 不在 builtin registry", name)
		}
	}
}
