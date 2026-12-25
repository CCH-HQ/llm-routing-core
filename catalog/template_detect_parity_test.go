// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"fmt"
	"maps"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func TestMatchTemplatePathMatchesRegexAcrossCatalog(t *testing.T) {
	probePaths := []string{
		"/",
		"/v1/chat/completions",
		"/v1/messages",
		"/v1/messages/count_tokens",
		"/v1/responses",
		"/v1/responses/resp_123",
		"/v1/responses/resp_123/cancel",
		"/v1/models",
		"/v1/models/gpt-4o",
		"/v1beta/models/gemini-2.5-pro:generateContent",
		"/v1beta/models/gemini-2.5-pro:streamGenerateContent",
		"/v1/projects/p/locations/us/publishers/google/models/gemini-2.5-pro:generateContent",
		"/model/anthropic.claude-3-5-sonnet/converse",
		"/model/anthropic.claude-3-5-sonnet/converse-stream",
		"/v1/chat/completions/",
		"/v1/../v1/messages",
		"/v1/./messages",
		"v1/messages",
		"v1beta/models/a/b:generateContent",
		"",
	}

	// Also synthesize a concrete path for every single template in the catalog.
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		for _, tmpl := range []*catgen.PathTemplate{&ep.Template, ep.Streaming.StreamTemplate} {
			if tmpl == nil || tmpl.Pattern == nil {
				continue
			}
			var b strings.Builder
			for _, s := range tmpl.Segments {
				b.WriteByte('/')
				switch s.Kind {
				case catgen.PathSegmentKindLiteral:
					b.WriteString(s.Literal)
				case catgen.PathSegmentKindSimple:
					b.WriteString(s.Prefix)
					b.WriteString("sampleval")
					b.WriteString(s.Suffix)
				case catgen.PathSegmentKindResource:
					for k, part := range s.Resource {
						if k > 0 {
							b.WriteByte('/')
						}
						if part == "*" {
							b.WriteString("sampleval")
						} else {
							b.WriteString(part)
						}
					}
					b.WriteString(s.Suffix)
				}
			}
			if b.Len() == 0 {
				b.WriteByte('/')
			}
			probePaths = append(probePaths, b.String())
		}
	}

	// Deduplicate probe paths to keep runtime tight.
	seen := make(map[string]struct{}, len(probePaths))
	unique := probePaths[:0]
	for _, p := range probePaths {
		if _, ok := seen[p]; !ok {
			seen[p] = struct{}{}
			unique = append(unique, p)
		}
	}

	epIdxMap := make(map[*catgen.Endpoint]int, len(catgen.Endpoints))
	for i := range catgen.Endpoints {
		epIdxMap[&catgen.Endpoints[i]] = i
	}

	var firstErr atomic.Pointer[string]
	setErr := func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		firstErr.CompareAndSwap(nil, &msg)
	}

	workers := min(max(runtime.GOMAXPROCS(0), 1), len(unique))
	var next atomic.Int64
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for firstErr.Load() == nil {
				idx := int(next.Add(1) - 1)
				if idx >= len(unique) {
					return
				}
				path := unique[idx]
				// Verify forEachCandidateEndpoint never misses any endpoint matched by linear scan
				// and visits strictly ascending indices with no duplicates.
				prevIdx := -1
				visited := make(map[string]bool)
				forEachCandidateEndpoint(path, func(ep *catgen.Endpoint) {
					eIdx := epIdxMap[ep]
					if eIdx <= prevIdx {
						setErr("path %q: candidate index %d not strictly greater than %d (%s)", path, eIdx, prevIdx, ep.Key)
					}
					prevIdx = eIdx
					visited[ep.Key] = true
				})
				if firstErr.Load() != nil {
					return
				}

				for i := range catgen.Endpoints {
					ep := &catgen.Endpoints[i]
					for _, tmpl := range []*catgen.PathTemplate{&ep.Template, ep.Streaming.StreamTemplate} {
						if tmpl == nil || tmpl.Pattern == nil {
							continue
						}
						gotParams, gotOK := matchTemplatePath(tmpl, path)
						wantParams, wantOK := matchTemplatePathRegex(tmpl, path)
						if gotOK != wantOK || !maps.Equal(gotParams, wantParams) {
							setErr("endpoint %s path %q: direct=(%v, %v) != regex=(%v, %v)",
								ep.Key, path, gotParams, gotOK, wantParams, wantOK)
							return
						}
						if wantOK && !visited[ep.Key] {
							setErr("endpoint %s path %q matched template %q but was skipped by detectPathIndex",
								ep.Key, path, tmpl.Pattern.String())
							return
						}
					}
				}
			}
		}()
	}
	wg.Wait()
	if msg := firstErr.Load(); msg != nil {
		t.Fatal(*msg)
	}

	// Sanity check Detect still matches end-to-end with the 2-segment index.
	d, err := Detect(DetectInput{
		Method: http.MethodPost,
		Path:   "/v1/chat/completions",
		Header: http.Header{},
		Body:   BodyJSON,
	})
	if err != nil || d.Endpoint == nil {
		t.Fatalf("Detect(/v1/chat/completions) failed: %v", err)
	}
}
