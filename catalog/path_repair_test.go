// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"slices"
	"strings"
	"testing"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func TestRepairPathFixesMisconfiguredBaseURLs(t *testing.T) {
	const gemini = "/v1beta/models/gemini-2.5-pro:generateContent"
	cases := []struct {
		method, path, want string
		fixes              []PathFix
	}{

		{"POST", "/v1/v1/messages", "/v1/messages", []PathFix{PathFixDuplicateVersion}},
		{"POST", "/v1/v1/v1/messages", "/v1/messages", []PathFix{PathFixDuplicateVersion}},
		{"POST", "/v1/v1/responses", "/v1/responses", []PathFix{PathFixDuplicateVersion}},
		{"POST", "/v1/v1/responses/input_tokens", "/v1/responses/input_tokens", []PathFix{PathFixDuplicateVersion}},
		{"POST", "/responses/input_tokens", "/v1/responses/input_tokens", []PathFix{PathFixMissingVersion}},
		{"POST", "/v1/v1/chat/completions", "/v1/chat/completions", []PathFix{PathFixDuplicateVersion}},
		{"POST", "/v1/v1beta/models/gemini-2.5-pro:generateContent", gemini, []PathFix{PathFixDuplicateVersion}},
		{"POST", "/v1beta/v1beta/models/gemini-2.5-pro:streamGenerateContent", "/v1beta/models/gemini-2.5-pro:streamGenerateContent", []PathFix{PathFixDuplicateVersion}},
		{"POST", "/v1beta/v1/messages", "/v1/messages", []PathFix{PathFixDuplicateVersion}},
		{"POST", "/v1/v1beta/chat/completions", "/v1/chat/completions", []PathFix{PathFixDuplicateVersion}},
		{"GET", "/v1/v1/models", "/v1/models", []PathFix{PathFixDuplicateVersion}},
		{"GET", "/v1/v1/models/gpt-4o", "/v1/models/gpt-4o", []PathFix{PathFixDuplicateVersion}},
		{"DELETE", "/v1/v1/files/file-1", "/v1/files/file-1", []PathFix{PathFixDuplicateVersion}},

		{"POST", "/responses", "/v1/responses", []PathFix{PathFixMissingVersion}},
		{"POST", "/messages", "/v1/messages", []PathFix{PathFixMissingVersion}},
		{"POST", "/chat/completions", "/v1/chat/completions", []PathFix{PathFixMissingVersion}},
		{"POST", "/embeddings", "/v1/embeddings", []PathFix{PathFixMissingVersion}},
		{"GET", "/models", "/v1/models", []PathFix{PathFixMissingVersion}},
		{"POST", "/models/gemini-2.5-pro:generateContent", gemini, []PathFix{PathFixMissingVersion}},
		{"POST", "/interactions", "/v1beta/interactions", []PathFix{PathFixMissingVersion}},

		{"POST", "/v1beta/chat/completions", "/v1/chat/completions", []PathFix{PathFixWrongVersion}},
		{"POST", "/v4/chat/completions", "/v1/chat/completions", []PathFix{PathFixWrongVersion}},
		{"POST", "/v1/chat", "/v2/chat", []PathFix{PathFixWrongVersion}},
		{"POST", "/v1bata/models/gemini-2.5-pro:generateContent", gemini, []PathFix{PathFixWrongVersion}},
		{"POST", "/v1alpha/models/gemini-2.5-pro:generateContent", gemini, []PathFix{PathFixWrongVersion}},
		{"POST", "/beta/models/gemini-2.5-pro:generateContent", gemini, []PathFix{PathFixSegmentTypo}},

		{"POST", "/api/v1/messages", "/v1/messages", []PathFix{PathFixExtraPrefix}},
		{"POST", "/anthropic/v1/messages", "/v1/messages", []PathFix{PathFixExtraPrefix}},
		{"POST", "/api/openai/v1/chat/completions", "/v1/chat/completions", []PathFix{PathFixExtraPrefix}},
		{"POST", "/compatible-mode/v1/chat/completions", "/v1/chat/completions", []PathFix{PathFixExtraPrefix}},
		{"POST", "/openai/chat/completions", "/v1/chat/completions", []PathFix{PathFixExtraPrefix, PathFixMissingVersion}},
		{"POST", "/v1beta/openai/chat/completions", "/v1/chat/completions", []PathFix{PathFixExtraPrefix, PathFixMissingVersion}},
		{"POST", "/api/openai/deployments/gpt-4o/chat/completions", "/openai/deployments/gpt-4o/chat/completions", []PathFix{PathFixExtraPrefix}},
		{"POST", "/api/openai/deployments/text-embedding-3-small/embeddings", "/openai/deployments/text-embedding-3-small/embeddings", []PathFix{PathFixExtraPrefix}},
		{"POST", "/api/openai/deployments/dall-e-3/images/generations", "/openai/deployments/dall-e-3/images/generations", []PathFix{PathFixExtraPrefix}},
		{"POST", "/api/openai/deployments/whisper/audio/transcriptions", "/openai/deployments/whisper/audio/transcriptions", []PathFix{PathFixExtraPrefix}},
		{"POST", "/api/paas/v4/chat/completions", "/v1/chat/completions", []PathFix{PathFixExtraPrefix, PathFixWrongVersion}},
		{"POST", "/api/v1/v1/messages", "/v1/messages", []PathFix{PathFixExtraPrefix}},

		{"POST", "/v1/chat/completions/chat/completions", "/v1/chat/completions", []PathFix{PathFixDuplicateSegments}},
		{"POST", "/v1/messages/v1/messages", "/v1/messages", []PathFix{PathFixDuplicateSegments}},
		{"POST", "/v1/responses/responses", "/v1/responses", []PathFix{PathFixDuplicateSegments}},
		{"POST", "/v1/chat/completions/responses", "/v1/responses", []PathFix{PathFixExtraPrefix}},
		{"POST", "/v1/responses/chat/completions", "/v1/chat/completions", []PathFix{PathFixExtraPrefix}},
		{"POST", "/v1/messages/chat/completions", "/v1/chat/completions", []PathFix{PathFixExtraPrefix}},
		{"POST", "/v1/chat/completions/v1/messages", "/v1/messages", []PathFix{PathFixExtraPrefix}},
		{"POST", "/v1/chat/completions/embeddings", "/v1/embeddings", []PathFix{PathFixExtraPrefix}},
		{"GET", "/v1/chat/completions/models", "/v1/models", []PathFix{PathFixExtraPrefix}},

		{"POST", "//v1/messages", "/v1/messages", []PathFix{PathFixDuplicateSlash}},
		{"POST", "/v1//messages", "/v1/messages", []PathFix{PathFixDuplicateSlash}},
		{"POST", "//v1/v1//messages/", "/v1/messages", []PathFix{PathFixDuplicateSlash, PathFixDuplicateVersion}},

		{"POST", "/v1/message", "/v1/messages", []PathFix{PathFixSegmentTypo}},
		{"POST", "/v1/v1/message", "/v1/messages", []PathFix{PathFixDuplicateVersion, PathFixSegmentTypo}},
		{"POST", "/v1/chat/completion", "/v1/chat/completions", []PathFix{PathFixSegmentTypo}},
		{"POST", "/v1/chta/completions", "/v1/chat/completions", []PathFix{PathFixSegmentTypo}},
		{"POST", "/v1/response", "/v1/responses", []PathFix{PathFixSegmentTypo}},
		{"POST", "/V1/Messages", "/v1/messages", []PathFix{PathFixSegmentTypo}},
		{"POST", "/v1beta/models/gemini-2.5-pro:generatecontent", gemini, []PathFix{PathFixSegmentTypo}},
		{"GET", "/v1/model", "/v1/models", []PathFix{PathFixSegmentTypo}},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			if InboundPathKnown(tc.method, tc.path) {
				t.Fatalf("%s is a catalog path: the case does not exercise the repair", tc.path)
			}
			got, ok := RepairPath(tc.method, tc.path)
			if !ok {
				t.Fatalf("RepairPath = no repair, want %s", tc.want)
			}
			if got.Path != tc.want || !slices.Equal(got.Fixes, tc.fixes) {
				t.Fatalf("RepairPath = %s %v, want %s %v", got.Path, got.Fixes, tc.want, tc.fixes)
			}
			if !InboundPathKnown(tc.method, got.Path) {
				t.Fatalf("repaired path %s is not a catalog path for %s", got.Path, tc.method)
			}
			if again, ok := RepairPath(tc.method, got.Path); ok {
				t.Fatalf("repaired path %s is repaired again to %s", got.Path, again.Path)
			}
		})
	}
}

func TestRepairPathLeavesOtherPathsAlone(t *testing.T) {
	cases := []struct{ method, path string }{

		{"POST", "/v1/messages"},
		{"POST", "/v1/messages/"},
		{"GET", "/v1/models/"},
		{"GET", "/v1/chat/completions"},
		{"PUT", "/v1/v1/messages"},

		{"POST", "/v1/threads/thread_1/messages"},
		{"POST", "/threads/thread_1/messages"},
		{"GET", "/v1/chat/completions/chatcmpl-1/messages"},
		{"POST", "/v1/chat/completions/chatcmpl-1"},
		{"POST", "/v1/responses/input_tokens"},
		{"POST", "/v1/responses/compact"},
		{"POST", "/v1/responses/resp_1/cancel"},
		{"GET", "/v1/responses/resp_1/input_items"},
		{"POST", "/v1/conversations/conv_1/items"},
		{"GET", "/v1/assistants/asst_1/files/file-1"},
		{"POST", "/v1/realtime/sessions"},
		{"POST", "/v1/uploads/upload_1/parts"},
		{"POST", "/v1/fine_tuning/jobs/ft_1/cancel"},
		{"POST", "/v1/images/variations"},
		{"POST", "/v1/completions"},
		{"POST", "/v1/complete"},

		{"POST", "/api/chat"},
		{"POST", "/api/generate"},
		{"POST", "/api/embeddings"},
		{"POST", "/v2/chat"},
		{"POST", "/anthropic/messages"},
		{"POST", "/api/responses"},

		{"GET", "/"},
		{"GET", "/health"},
		{"GET", "/livez"},
		{"GET", "/readyz"},
		{"GET", "/metrics"},
		{"GET", "/favicon.ico"},
		{"GET", "/v1"},
		{"GET", "/v1/v1"},
		{"POST", "/wp-login.php"},
		{"POST", "/internal/replay/owner/read"},
		{"GET", "/v1/cchp/tasks"},

		{"POST", "/v1/../v1/messages"},
		{"POST", "/v1/%2e%2e/v1/messages"},
		{"POST", "/v1/v1/%zz/messages"},

		{"POST", "/v1/vl/messages"},

		{"POST", "/" + strings.Repeat("v1/", maxRepairSegments) + "messages"},
		{"POST", "/v1/v1/" + strings.Repeat("m", maxRepairPathBytes)},

		{"TRACE", "/v1/v1/messages"},
	}
	for _, tc := range cases {
		if got, ok := RepairPath(tc.method, tc.path); ok {
			t.Errorf("RepairPath(%s %s) = %s %v, want no repair", tc.method, tc.path, got.Path, got.Fixes)
		}
	}
}

func TestRepairPathNeverRewritesCatalogPaths(t *testing.T) {
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		if !ep.Eligibility.ClientInbound && ep.Runtime.Supported {
			continue
		}
		for _, tmpl := range []*catgen.PathTemplate{&ep.Template, ep.Streaming.StreamTemplate} {
			if tmpl == nil {
				continue
			}
			path, _, err := RenderPath(tmpl, sampleValues(tmpl))
			if err != nil {
				t.Fatalf("%s: render: %v", ep.Key, err)
			}
			for _, method := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
				if got, ok := RepairPath(method, path); ok {
					t.Errorf("%s: RepairPath(%s %s) = %s %v, want the catalog path left alone", ep.Key, method, path, got.Path, got.Fixes)
				}
			}
			if known := InboundPathKnown(string(ep.Method), path); known != ep.Eligibility.ClientInbound && ep.Eligibility.ClientInbound {
				t.Errorf("%s: InboundPathKnown(%s %s) = %v, want true", ep.Key, ep.Method, path, known)
			}
		}
	}
}

func TestRepairPathRecoversEveryVersionedInboundPath(t *testing.T) {
	index := pathTemplates()
	checked := 0
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		if !ep.Eligibility.ClientInbound || len(ep.Template.Segments) == 0 {
			continue
		}
		first := ep.Template.Segments[0]
		if first.Kind != catgen.PathSegmentKindLiteral || !IsAPIVersionSegment(first.Literal) {
			continue
		}
		path, _, err := RenderPath(&ep.Template, sampleValues(&ep.Template))
		if err != nil {
			t.Fatalf("%s: render: %v", ep.Key, err)
		}
		method := string(ep.Method)
		for _, mangled := range []string{"/" + first.Literal + path, "/api" + path, "/" + path} {
			if index.any.claims(strings.Replace(mangled, "//", "/", 1)) {

				continue
			}
			checked++
			got, ok := RepairPath(method, mangled)
			if !ok || got.Path != path {
				t.Errorf("%s: RepairPath(%s %s) = %q ok=%v, want %s", ep.Key, method, mangled, got.Path, ok, path)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no versioned inbound endpoint path was checked")
	}
}

func TestInboundPathKnown(t *testing.T) {
	cases := []struct {
		method, path string
		want         bool
	}{
		{"POST", "/v1/messages", true},
		{"POST", "/v1/chat/completions", true},
		{"POST", "/v1beta/models/gemini-2.5-pro:generateContent", true},
		{"POST", "/v1beta/models/gemini-2.5-pro:streamGenerateContent", true},
		{"POST", "/v1beta/models/google/gemini-2.5-pro:generateContent", true},
		{"POST", "/v1/publishers/google/models/gemini-2.5-flash:generateContent", true},
		{"POST", "/v1/publishers/google/models/gemini-2.5-flash:streamGenerateContent", true},
		{"POST", "/openai/deployments/gpt-4o/chat/completions", true},
		{"GET", "/v1/models", true},
		{"GET", "/v1/messages", false},
		{"POST", "/v1/v1/messages", false},
		{"POST", "/v1/messages/", false},
		{"post", "/v1/messages", false},
		{"POST", "", false},
		{"TRACE", "/v1/messages", false},
	}
	for _, tc := range cases {
		if got := InboundPathKnown(tc.method, tc.path); got != tc.want {
			t.Errorf("InboundPathKnown(%q, %q) = %v, want %v", tc.method, tc.path, got, tc.want)
		}
	}
}

func TestStructuralVariantsAreBounded(t *testing.T) {
	segs := strings.Split(strings.Repeat("v1/v2/v1beta/", 5)+"x", "/")
	variants := structuralVariants(pathVariant{segs: segs}, pathTemplates())
	if len(variants) > maxRepairVariants {
		t.Fatalf("structuralVariants = %d variants, want at most %d", len(variants), maxRepairVariants)
	}
}

func TestEditDistanceMatchesTheFullComputation(t *testing.T) {
	words := []string{"", "a", "v1", "chat", "chta", "caht", "Chat", "messages", "message", "mesages", "messagse", "MESSAGES",
		"completions", "completion", "compeltions", "responses", "response", "embeddings", "embedding", "models", "model",
		"v1beta", "beta", "v1bata", ":generateContent", ":generatecontent", ":streamGenerateContent", "wp-login.php",
		"moderations", "interactions", "transcriptions", "translations", strings.Repeat("ab", 40), strings.Repeat("ba", 40)}
	for _, a := range words {
		for _, b := range words {
			full := fullEditDistance(strings.ToLower(a), strings.ToLower(b))
			for limit := 0; limit <= 3; limit++ {
				if got, want := editDistance(a, b, limit), min(full, limit+1); got != want {
					t.Errorf("editDistance(%q, %q, %d) = %d, want %d", a, b, limit, got, want)
				}
			}
		}
	}
}

func fullEditDistance(a, b string) int {
	d := make([][]int, len(a)+1)
	for i := range d {
		d[i] = make([]int, len(b)+1)
		d[i][0] = i
	}
	for j := range d[0] {
		d[0][j] = j
	}
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			sub := 1
			if a[i-1] == b[j-1] {
				sub = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+sub)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[len(a)][len(b)]
}

func BenchmarkInboundPathKnown(b *testing.B) {
	for _, path := range []string{"/v1/messages", "/v1/chat/completions", "/v1beta/models/gemini-2.5-pro:streamGenerateContent", "/health"} {
		b.Run(path, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				InboundPathKnown("POST", path)
			}
		})
	}
}

func BenchmarkRepairPath(b *testing.B) {
	for _, path := range []string{"/v1/v1/messages", "/responses", "/wp-login.php", "/api/chat/completion"} {
		b.Run(path, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				RepairPath("POST", path)
			}
		})
	}
}
