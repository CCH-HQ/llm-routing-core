// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package canonical

import "github.com/tidwall/gjson"

// DeclaredTools handles declared tools.
func DeclaredTools(req *Request) []Tool {
	if req == nil {
		return nil
	}
	tools := req.Tools
	copied := false
	for i := range req.Messages {
		for j := range req.Messages[i].Content {
			addition := req.Messages[i].Content[j].ToolAddition
			if addition == nil || len(addition.Tools) == 0 {
				continue
			}
			if !copied {
				tools = append(make([]Tool, 0, len(tools)+len(addition.Tools)), tools...)
				copied = true
			}
			tools = append(tools, addition.Tools...)
		}
	}
	return tools
}

// FreeformToolSet tracks declared Responses custom (freeform) tools keyed by
// (Namespace, Name) so a custom tool in one namespace never collides with a
// same-named function tool in another namespace or at top level.
type FreeformToolSet struct {
	exact    map[ToolIdentity]struct{}
	topLevel map[string]struct{}
	bare     map[string]struct{}
}

// FreeformTools collects declared custom (freeform) tools with full
// (Namespace, Name) disambiguation plus an unambiguous bare-name fallback.
func FreeformTools(tools []Tool) *FreeformToolSet {
	var exactFreeform, exactOther map[ToolIdentity]struct{}
	var topLevel map[string]struct{}
	var bareFreeform, bareOther map[string]struct{}
	var visit func(list []Tool, ns string)
	visit = func(list []Tool, ns string) {
		for i := range list {
			tool := &list[i]
			switch {
			case tool.Type == "namespace":
				next := tool.Name
				if ns != "" && next != "" {
					next = ns + NamespaceToolSeparator + next
				} else if ns != "" {
					next = ns
				}
				visit(tool.Tools, next)
			case tool.Name == "":
			default:
				id := ToolIdentity{Name: tool.Name, Namespace: ns}
				if ns == "" {
					if topLevel == nil {
						topLevel = map[string]struct{}{}
					}
					topLevel[tool.Name] = struct{}{}
				}
				if tool.Type == "custom" {
					if exactFreeform == nil {
						exactFreeform = map[ToolIdentity]struct{}{}
					}
					exactFreeform[id] = struct{}{}
					if bareFreeform == nil {
						bareFreeform = map[string]struct{}{}
					}
					bareFreeform[tool.Name] = struct{}{}
				} else {
					if exactOther == nil {
						exactOther = map[ToolIdentity]struct{}{}
					}
					exactOther[id] = struct{}{}
					if bareOther == nil {
						bareOther = map[string]struct{}{}
					}
					bareOther[tool.Name] = struct{}{}
				}
			}
		}
	}
	visit(tools, "")
	for id := range exactOther {
		delete(exactFreeform, id)
	}
	for name := range bareOther {
		delete(bareFreeform, name)
	}
	if len(exactFreeform) == 0 && len(bareFreeform) == 0 {
		return nil
	}
	return &FreeformToolSet{
		exact:    exactFreeform,
		topLevel: topLevel,
		bare:     bareFreeform,
	}
}

// Empty reports whether no freeform tools are tracked.
func (s *FreeformToolSet) Empty() bool {
	return s == nil || (len(s.exact) == 0 && len(s.bare) == 0)
}

// Has reports whether the tool identified by (namespace, name) is a custom
// (freeform) tool. When namespace is non-empty, it checks the exact
// (namespace, name) pair. When namespace is empty, any top-level declaration of
// name takes precedence; otherwise it falls back to the unambiguous bare set.
func (s *FreeformToolSet) Has(namespace, name string) bool {
	if s == nil || name == "" {
		return false
	}
	if namespace != "" {
		_, ok := s.exact[ToolIdentity{Name: name, Namespace: namespace}]
		return ok
	}
	if _, ok := s.exact[ToolIdentity{Name: name}]; ok {
		return true
	}
	if _, declaredTop := s.topLevel[name]; declaredTop {
		return false
	}
	_, ok := s.bare[name]
	return ok
}

// FreeformToolNames handles freeform tool names.
func FreeformToolNames(tools []Tool) map[string]struct{} {
	var freeform, other map[string]struct{}
	var visit func(tools []Tool)
	visit = func(tools []Tool) {
		for i := range tools {
			tool := &tools[i]
			switch {
			case tool.Type == "namespace":
				visit(tool.Tools)
			case tool.Name == "":
			case tool.Type == "custom":
				if freeform == nil {
					freeform = map[string]struct{}{}
				}
				freeform[tool.Name] = struct{}{}
			default:
				if other == nil {
					other = map[string]struct{}{}
				}
				other[tool.Name] = struct{}{}
			}
		}
	}
	visit(tools)
	for name := range other {
		delete(freeform, name)
	}
	if len(freeform) == 0 {
		return nil
	}
	return freeform
}

// FreeformToolInput handles freeform tool input.
func FreeformToolInput(arguments string) string {
	if gjson.Valid(arguments) {
		if doc := gjson.Parse(arguments); doc.IsObject() {
			if input := doc.Get(FreeformToolInputKey); input.Type == gjson.String {
				return input.String()
			}
		}
	}
	return arguments
}

// RestoreFreeformToolCalls handles restore freeform tool calls.
func RestoreFreeformToolCalls(content []ContentBlock, freeform map[string]struct{}) {
	if len(freeform) == 0 {
		return
	}
	for i := range content {
		call := content[i].ToolCall
		if call == nil || call.Freeform {
			continue
		}
		if _, ok := freeform[call.Name]; !ok {
			continue
		}
		call.Freeform = true
		call.Input = FreeformToolInput(call.Arguments)
		call.Arguments = FreeformToolArguments(call.Input)
	}
}

// RestoreFreeformToolCallsWithNamespaces restores lowered custom tool calls
// using full (Namespace, Name) disambiguation.
func RestoreFreeformToolCallsWithNamespaces(content []ContentBlock, freeform *FreeformToolSet) {
	if freeform.Empty() {
		return
	}
	for i := range content {
		call := content[i].ToolCall
		if call == nil || call.Freeform {
			continue
		}
		if !freeform.Has(call.Namespace, call.Name) {
			continue
		}
		call.Freeform = true
		call.Input = FreeformToolInput(call.Arguments)
		call.Arguments = FreeformToolArguments(call.Input)
	}
}
