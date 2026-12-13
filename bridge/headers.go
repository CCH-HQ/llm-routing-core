// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"net/http"
	"runtime"
	"sync"
	"weak"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

var HeaderDifferences = map[string]string{
	"anthropic:Anthropic-Beta": "新引擎随 AI SDK prepareTools:模型支持结构化输出时 function 工具带 structured-outputs-2025-11-13 beta;" +
		"旧适配器不发这个 beta",
}

type headerCache struct {
	mu sync.Mutex
	m  map[weak.Pointer[canonical.Request]]http.Header
}

func newHeaderCache() *headerCache {
	return &headerCache{m: map[weak.Pointer[canonical.Request]]http.Header{}}
}

func (c *headerCache) put(req *canonical.Request, h http.Header) {
	k := weak.Make(req)
	c.mu.Lock()
	_, existed := c.m[k]
	c.m[k] = h
	c.mu.Unlock()
	if !existed {
		runtime.AddCleanup(req, c.drop, k)
	}
}

func (c *headerCache) drop(k weak.Pointer[canonical.Request]) {
	c.mu.Lock()
	delete(c.m, k)
	c.mu.Unlock()
}

func (c *headerCache) get(req *canonical.Request) (http.Header, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	h, ok := c.m[weak.Make(req)]
	return h, ok
}

func mergeHeaders(engine, inner http.Header) http.Header {
	out := engine.Clone()
	if out == nil {
		out = http.Header{}
	}
	for k, vs := range inner {
		if _, set := out[k]; set {
			continue
		}
		out[k] = append([]string(nil), vs...)
	}
	return out
}
