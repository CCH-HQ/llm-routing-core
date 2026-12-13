// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package canonical

import (
	"encoding/json"
	"fmt"
	"testing"

	"pgregory.net/rapid"
)

func TestFreeformToolInputInvertsArguments(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		text := rapid.OneOf(
			rapid.String(),
			rapid.SampledFrom([]string{"", "{", `{"input":"a teapot"}`, `"quoted lamp"`, "*** Begin Patch\n*** Add File: book.txt\n+Dune\n*** End Patch", "const lamp = await tools.exec_command({ cmd: \"ls\" });\ntext(lamp.output);\n"}),
		).Draw(rt, "text")
		if got := FreeformToolInput(FreeformToolArguments(text)); got != text {
			rt.Fatalf("FreeformToolInput(FreeformToolArguments(%q)) = %q", text, got)
		}

		quoted, err := json.Marshal(text)
		if err != nil {
			rt.Fatalf("encode text: %v", err)
		}
		variant := rapid.SampledFrom([]string{
			`{ "input" : %s }`,
			`{"note":"a shelf of books","input":%s}`,
			`{"input":%s,"timeout_ms":250,"nested":{"input":"a lamp"}}`,
		}).Draw(rt, "variant")
		arguments := fmt.Sprintf(variant, quoted)
		if got := FreeformToolInput(arguments); got != text {
			rt.Fatalf("FreeformToolInput(%s) = %q, want %q", arguments, got, text)
		}
	})
}

func TestFreeformToolInputKeepsMalformedArguments(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		whole := FreeformToolArguments(rapid.String().Draw(rt, "text"))
		arguments := rapid.OneOf(

			rapid.Custom(func(rt *rapid.T) string { return whole[:rapid.IntRange(0, len(whole)-1).Draw(rt, "cut")] }),
			rapid.SampledFrom([]string{
				`{}`, `{"input":7}`, `{"input":null}`, `{"input":["a teapot"]}`, `{"Input":"a teapot"}`, `{"text":"a teapot"}`,
				`["a teapot"]`, `"a teapot"`, `7`, `null`, `a teapot on the shelf`, `{"input":"a teapot"} trailing`,
			}),
		).Draw(rt, "arguments")
		if got := FreeformToolInput(arguments); got != arguments {
			rt.Fatalf("FreeformToolInput(%q) = %q, want the arguments unchanged", arguments, got)
		}
	})
}

func codexDeclaration() *Request {
	return &Request{
		Tools: []Tool{
			{Type: "custom", Name: "apply_patch"},
			{Type: "function", Name: "shell"},
		},
		Messages: []Message{
			{Role: "developer", Content: []ContentBlock{{Type: ContentTypeToolAddition, ToolAddition: &ToolAdditionContent{Role: "developer", Tools: []Tool{
				{Type: "namespace", Name: "functions", Tools: []Tool{{Type: "custom", Name: "exec"}, {Type: "function", Name: "wait"}}},
				{Type: "namespace", Name: "clock", Tools: []Tool{{Type: "function", Name: "sleep"}}},
			}}}}},
			{Role: "user", Content: []ContentBlock{{Type: ContentTypeText, Text: "read the note on the teapot"}}},
		},
	}
}

func TestDeclaredToolsCoversAdditionalTools(t *testing.T) {
	req := codexDeclaration()
	declared := DeclaredTools(req)
	if len(declared) != 4 || declared[0].Name != "apply_patch" || declared[1].Name != "shell" || declared[2].Name != "functions" || declared[3].Name != "clock" {
		t.Fatalf("declared tools = %+v, want the request tools followed by the additional tools", declared)
	}
	if len(req.Tools) != 2 {
		t.Fatalf("request tools were modified: %+v", req.Tools)
	}
	freeform := FreeformToolNames(declared)
	if _, ok := freeform["exec"]; !ok || len(freeform) != 2 {
		t.Fatalf("freeform tools = %v, want exec and apply_patch", freeform)
	}
	if _, ok := freeform["apply_patch"]; !ok {
		t.Fatalf("freeform tools = %v, want exec and apply_patch", freeform)
	}
	namespaces := ToolNamespaces(declared)
	if namespaces["exec"] != "functions" || namespaces["wait"] != "functions" || namespaces["sleep"] != "clock" || len(namespaces) != 3 {
		t.Fatalf("namespaces = %v", namespaces)
	}

	plain := &Request{Tools: []Tool{{Type: "function", Name: "shell"}}}
	if got := DeclaredTools(plain); len(got) != 1 || &got[0] != &plain.Tools[0] {
		t.Fatalf("declared tools of a request without additional tools = %+v, want req.Tools itself", got)
	}
	if got := FreeformToolNames(plain.Tools); got != nil {
		t.Fatalf("freeform tools = %v, want none", got)
	}
	if DeclaredTools(nil) != nil {
		t.Fatal("declared tools of a nil request must be nil")
	}
}

func TestFreeformToolNamesSkipsAmbiguousNames(t *testing.T) {
	tools := []Tool{
		{Type: "custom", Name: "exec"},
		{Type: "namespace", Name: "books", Tools: []Tool{{Type: "function", Name: "exec"}, {Type: "custom", Name: "shelve"}}},
		{Type: "custom", Name: ""},
	}
	freeform := FreeformToolNames(tools)
	if _, ok := freeform["shelve"]; !ok || len(freeform) != 1 {
		t.Fatalf("freeform tools = %v, want only shelve", freeform)
	}
}

func TestRestoreFreeformToolCalls(t *testing.T) {
	freeform := FreeformToolNames(DeclaredTools(codexDeclaration()))
	rapid.Check(t, func(rt *rapid.T) {
		text := rapid.String().Draw(rt, "text")
		name := rapid.SampledFrom([]string{"exec", "apply_patch"}).Draw(rt, "name")
		already := NewFreeformToolCall("call_lamp", "exec", "functions", `{"input":"kept as text"}`)
		content := []ContentBlock{
			{Type: ContentTypeText, Text: "I will read the note."},
			{Type: ContentTypeToolCall, ToolCall: &ToolCall{ID: "call_teapot", Name: name, Arguments: FreeformToolArguments(text)}},
			{Type: ContentTypeToolCall, ToolCall: &ToolCall{ID: "call_shell", Name: "shell", Arguments: `{"input":"ls"}`}},
			{Type: ContentTypeToolCall, ToolCall: already},
		}
		RestoreFreeformToolCalls(content, freeform)

		restored := content[1].ToolCall
		if !restored.Freeform || restored.Input != text || restored.Arguments != FreeformToolArguments(text) || restored.ID != "call_teapot" || restored.Name != name {
			rt.Fatalf("restored call = %+v, want a freeform call with input %q", restored, text)
		}
		if shell := content[2].ToolCall; shell.Freeform || shell.Input != "" || shell.Arguments != `{"input":"ls"}` {
			rt.Fatalf("function tool call was changed: %+v", shell)
		}
		if already.Input != `{"input":"kept as text"}` || !already.Freeform {
			rt.Fatalf("freeform call was changed: %+v", already)
		}
	})
}

func TestFreeformToolsDisambiguatesSameNameAcrossNamespaces(t *testing.T) {
	tools := []Tool{
		{Type: "function", Name: "exec"},
		{Type: "namespace", Name: "artifact_session", Tools: []Tool{{Type: "custom", Name: "exec"}, {Type: "function", Name: "js"}}},
		{Type: "namespace", Name: "cua_repl", Tools: []Tool{{Type: "function", Name: "exec"}, {Type: "custom", Name: "js"}}},
		{Type: "namespace", Name: "node_repl", Tools: []Tool{{Type: "custom", Name: "unique_custom"}}},
	}
	set := FreeformTools(tools)
	if !set.Has("artifact_session", "exec") {
		t.Fatal("artifact_session.exec should be freeform")
	}
	if set.Has("cua_repl", "exec") {
		t.Fatal("cua_repl.exec is a function tool and must NOT be freeform")
	}
	if set.Has("", "exec") {
		t.Fatal("top-level exec is a function tool and must NOT be freeform")
	}
	if set.Has("artifact_session", "js") {
		t.Fatal("artifact_session.js is a function tool and must NOT be freeform")
	}
	if !set.Has("cua_repl", "js") {
		t.Fatal("cua_repl.js should be freeform")
	}
	if !set.Has("node_repl", "unique_custom") || !set.Has("", "unique_custom") {
		t.Fatal("unambiguous unique_custom should match with or without namespace")
	}

	content := []ContentBlock{
		{Type: ContentTypeToolCall, ToolCall: &ToolCall{ID: "c1", Name: "exec", Namespace: "artifact_session", Arguments: FreeformToolArguments("console.log(1)")}},
		{Type: ContentTypeToolCall, ToolCall: &ToolCall{ID: "c2", Name: "exec", Namespace: "cua_repl", Arguments: `{"input":"keep json"}`}},
		{Type: ContentTypeToolCall, ToolCall: &ToolCall{ID: "c3", Name: "exec", Arguments: `{"input":"top json"}`}},
		{Type: ContentTypeToolCall, ToolCall: &ToolCall{ID: "c4", Name: "js", Namespace: "cua_repl", Arguments: FreeformToolArguments("1+1")}},
	}
	RestoreFreeformToolCallsWithNamespaces(content, set)
	if !content[0].ToolCall.Freeform || content[0].ToolCall.Input != "console.log(1)" {
		t.Fatalf("c1 = %+v, want freeform console.log(1)", content[0].ToolCall)
	}
	if content[1].ToolCall.Freeform || content[1].ToolCall.Arguments != `{"input":"keep json"}` {
		t.Fatalf("c2 = %+v, want function call unchanged", content[1].ToolCall)
	}
	if content[2].ToolCall.Freeform || content[2].ToolCall.Arguments != `{"input":"top json"}` {
		t.Fatalf("c3 = %+v, want top-level function call unchanged", content[2].ToolCall)
	}
	if !content[3].ToolCall.Freeform || content[3].ToolCall.Input != "1+1" {
		t.Fatalf("c4 = %+v, want freeform 1+1", content[3].ToolCall)
	}
}
