package canonical

import (
	"regexp"
	"strings"
	"testing"
)

func TestToolNamespaces(t *testing.T) {
	tools := []Tool{
		{Type: "namespace", Name: "web", Tools: []Tool{{Type: "function", Name: "run"}, {Type: "function", Name: "shared"}}},
		{Type: "namespace", Name: "files", Tools: []Tool{{Type: "function", Name: "shared"}, {Type: "function", Name: "exec"}}},
		{Type: "function", Name: "exec"},
	}
	got := ToolNamespaces(tools)
	if len(got) != 1 || got["run"] != "web" {
		t.Fatalf("namespaces = %v, want only run → web", got)
	}
	content := []ContentBlock{
		{Type: ContentTypeToolCall, ToolCall: &ToolCall{Name: "run"}},
		{Type: ContentTypeToolCall, ToolCall: &ToolCall{Name: "run", Namespace: "other"}},
		{Type: ContentTypeToolCall, ToolCall: &ToolCall{Name: "exec"}},
		{Type: ContentTypeText, Text: "x"},
	}
	RestoreToolCallNamespaces(content, got)
	if content[0].ToolCall.Namespace != "web" || content[1].ToolCall.Namespace != "other" || content[2].ToolCall.Namespace != "" {
		t.Fatalf("restored = %+v %+v %+v", content[0].ToolCall, content[1].ToolCall, content[2].ToolCall)
	}
}

func TestPlanNamespaceToolsCodexCollisionAndRestore(t *testing.T) {
	tools := []Tool{
		{Type: "namespace", Name: "artifact_session", Tools: []Tool{
			{Type: "function", Name: "js"},
			{Type: "function", Name: "js_reset"},
			{Type: "function", Name: "js_add_node_module_dir"},
		}},
		{Type: "namespace", Name: "cua_repl", Tools: []Tool{
			{Type: "function", Name: "js"},
			{Type: "function", Name: "js_reset"},
			{Type: "function", Name: "js_add_node_module_dir"},
		}},
		{Type: "namespace", Name: "node_repl", Tools: []Tool{
			{Type: "function", Name: "js"},
			{Type: "function", Name: "js_reset"},
			{Type: "function", Name: "js_add_node_module_dir"},
		}},
		{Type: "function", Name: "exec_command"},
	}

	plan := PlanNamespaceTools(tools)
	if plan.Empty() {
		t.Fatal("expected non-empty namespace plan")
	}
	restore := plan.RestoreMap()
	if len(restore) != 9 {
		t.Fatalf("restore map len = %d, want 9: %v", len(restore), restore)
	}

	for _, ns := range []string{"artifact_session", "cua_repl", "node_repl"} {
		for _, bare := range []string{"js", "js_reset", "js_add_node_module_dir"} {
			wantWire := ns + "__" + bare
			gotWire, ok := plan.WireName(ns, bare)
			if !ok || gotWire != wantWire {
				t.Fatalf("WireName(%q, %q) = (%q, %v), want (%q, true)", ns, bare, gotWire, ok, wantWire)
			}
			if back := restore[gotWire]; back != (ToolIdentity{Name: bare, Namespace: ns}) {
				t.Fatalf("restore[%q] = %+v, want {Name:%q Namespace:%q}", gotWire, back, bare, ns)
			}
		}
	}

	// Ambiguous bare name "js" must NOT resolve without explicit namespace.
	if wire, ns, ok := plan.Resolve("", "js"); ok {
		t.Fatalf("ambiguous bare js resolved to (%q, %q)", wire, ns)
	}

	targets := NamespaceToolTargets(tools)
	content := []ContentBlock{
		{Type: ContentTypeToolCall, ToolCall: &ToolCall{ID: "c1", Name: "artifact_session__js"}},
		{Type: ContentTypeToolCall, ToolCall: &ToolCall{ID: "c2", Name: "cua_repl__js"}},
		{Type: ContentTypeToolCall, ToolCall: &ToolCall{ID: "c3", Name: "node_repl__js_add_node_module_dir"}},
		{Type: ContentTypeToolCall, ToolCall: &ToolCall{ID: "c4", Name: "exec_command"}},
	}
	RestoreToolCallIdentities(content, targets)
	want := []ToolIdentity{
		{Name: "js", Namespace: "artifact_session"},
		{Name: "js", Namespace: "cua_repl"},
		{Name: "js_add_node_module_dir", Namespace: "node_repl"},
		{Name: "exec_command", Namespace: ""},
	}
	for i, w := range want {
		c := content[i].ToolCall
		if c.Name != w.Name || c.Namespace != w.Namespace {
			t.Fatalf("content[%d] = {Name:%q Namespace:%q}, want %+v", i, c.Name, c.Namespace, w)
		}
	}
}

func TestPlanNamespaceToolsCollisionWithTopLevelAndLengthLimit(t *testing.T) {
	wireRe := regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
	longNS := "very_long_codex_desktop_namespace_alpha_0123456789"
	longTool := "extremely_long_repl_tool_operation_name_0123456789"
	tools := []Tool{
		// Top-level tool literally colliding with artifact_session__js.
		{Type: "function", Name: "artifact_session__js"},
		// Separator ambiguity: ("a", "b__c") vs ("a__b", "c").
		{Type: "namespace", Name: "a", Tools: []Tool{{Type: "function", Name: "b__c"}}},
		{Type: "namespace", Name: "a__b", Tools: []Tool{{Type: "function", Name: "c"}}},
		{Type: "namespace", Name: "artifact_session", Tools: []Tool{{Type: "function", Name: "js"}}},
		{Type: "namespace", Name: longNS, Tools: []Tool{
			{Type: "function", Name: longTool},
			{Type: "function", Name: longTool + "_reset"},
		}},
	}
	extra := []ToolIdentity{{Name: "historical_fn", Namespace: "removed_ns"}}

	plan := PlanNamespaceTools(tools, extra...)
	seen := map[string]ToolIdentity{
		"artifact_session__js": {Name: "artifact_session__js", Namespace: ""},
	}
	ids := []ToolIdentity{
		{Name: "b__c", Namespace: "a"},
		{Name: "c", Namespace: "a__b"},
		{Name: "js", Namespace: "artifact_session"},
		{Name: longTool, Namespace: longNS},
		{Name: longTool + "_reset", Namespace: longNS},
		{Name: "historical_fn", Namespace: "removed_ns"},
	}
	restore := plan.RestoreMap()
	for _, id := range ids {
		wire, ok := plan.WireName(id.Namespace, id.Name)
		if !ok {
			t.Fatalf("missing wire name for %+v", id)
		}
		if !wireRe.MatchString(wire) {
			t.Fatalf("wire name %q (len=%d) for %+v violates %s", wire, len(wire), id, wireRe)
		}
		if prev, dup := seen[wire]; dup {
			t.Fatalf("wire name %q collided between %+v and %+v", wire, prev, id)
		}
		seen[wire] = id
		if got := restore[wire]; got != id {
			t.Fatalf("restore[%q] = %+v, want %+v", wire, got, id)
		}
	}
	// Top-level literal artifact_session__js must NEVER appear in restore map.
	if _, shadowed := restore["artifact_session__js"]; shadowed {
		t.Fatalf("top-level literal tool artifact_session__js was shadowed in restore map: %v", restore)
	}
	// Verify determinism across repeated planning.
	plan2 := PlanNamespaceTools(tools, extra...)
	for _, id := range ids {
		w1, _ := plan.WireName(id.Namespace, id.Name)
		w2, _ := plan2.WireName(id.Namespace, id.Name)
		if w1 != w2 {
			t.Fatalf("non-deterministic wire name for %+v: %q vs %q", id, w1, w2)
		}
	}
}

func TestPlanNamespaceToolsInvalidCharsAndSanitizedToolNames(t *testing.T) {
	wireRe := regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
	tools := []Tool{
		{Type: "namespace", Name: "my.ns", Tools: []Tool{{Type: "custom", Name: "run.script"}}},
	}
	plan := PlanNamespaceTools(tools)
	wire, ok := plan.WireName("my.ns", "run.script")
	if !ok || !wireRe.MatchString(wire) {
		t.Fatalf("wire name %q (ok=%v) must match %s", wire, ok, wireRe)
	}
	if strings.Contains(wire, ".") {
		t.Fatalf("wire name %q still contains invalid '.'", wire)
	}
}
