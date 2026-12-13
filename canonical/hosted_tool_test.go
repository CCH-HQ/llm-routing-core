package canonical

import "testing"

func TestHostedToolKindUsesTypeOnly(t *testing.T) {
	cases := []struct {
		name string
		tool Tool
		want ServerToolKind
	}{
		{name: "anthropic_web_search_20250305", tool: Tool{Type: "web_search_20250305", Name: "web_search"}, want: ServerToolWebSearch},
		{name: "anthropic_web_search_20260209", tool: Tool{Type: "web_search_20260209", Name: "web_search"}, want: ServerToolWebSearch},
		{name: "responses_web_search", tool: Tool{Type: "web_search"}, want: ServerToolWebSearch},
		{name: "responses_web_search_2025_08_26", tool: Tool{Type: "web_search_2025_08_26"}, want: ServerToolWebSearch},
		{name: "responses_web_search_preview", tool: Tool{Type: "web_search_preview"}, want: ServerToolWebSearch},
		{name: "responses_web_search_preview_dated", tool: Tool{Type: "web_search_preview_2025_03_11"}, want: ServerToolWebSearch},
		{name: "type_case_and_space_insensitive", tool: Tool{Type: "  WEB_SEARCH_20250305 "}, want: ServerToolWebSearch},
		{name: "anthropic_web_fetch_20250910", tool: Tool{Type: "web_fetch_20250910", Name: "web_fetch"}, want: ServerToolWebFetch},
		{name: "anthropic_web_fetch_20260209", tool: Tool{Type: "web_fetch_20260209", Name: "web_fetch"}, want: ServerToolWebFetch},
		{name: "client_function_named_web_search", tool: Tool{Type: "function", Name: "web_search"}, want: ""},
		{name: "untyped_function_named_web_search", tool: Tool{Name: "web_search"}, want: ""},
		{name: "custom_tool_named_web_search", tool: Tool{Type: "custom", Name: "WEB_SEARCH"}, want: ""},
		{name: "client_function_named_web_fetch", tool: Tool{Type: "function", Name: "web_fetch"}, want: ""},
		{name: "other_hosted_tool", tool: Tool{Type: "code_execution_20250522", Name: "code_execution"}, want: ""},
		{name: "prefix_without_separator_is_not_hosted", tool: Tool{Type: "web_searcher"}, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := HostedToolKind(tc.tool); got != tc.want {
				t.Fatalf("HostedToolKind(%+v) = %q, want %q", tc.tool, got, tc.want)
			}
		})
	}
}
