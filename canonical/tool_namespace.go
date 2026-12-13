package canonical

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
)

const (
	// NamespaceToolSeparator joins namespace and tool name when flattening
	// OpenAI Responses namespace tools for flat-tool upstreams. Double underscore
	// satisfies ^[a-zA-Z0-9_-]+$ across Anthropic, OpenAI Chat, Gemini, Bedrock
	// Converse, Mistral, xAI, Cohere, Ollama, DashScope, and Hunyuan.
	NamespaceToolSeparator = "__"

	// NamespaceWireNameMaxLen caps generated flattened namespace tool wire names
	// so they fit within the strictest common upstream limit (64 characters).
	NamespaceWireNameMaxLen = 64

	namespaceWireHashSuffixLen = 9 // "_" + 8 hex chars
)

// ToolIdentity identifies a tool by its namespace (empty for top-level tools)
// and bare name.
type ToolIdentity struct {
	Name      string
	Namespace string
}

// QualifiedName returns "<namespace>__<name>" when Namespace is non-empty, or Name.
func (t ToolIdentity) QualifiedName() string {
	if t.Namespace == "" {
		return t.Name
	}
	return t.Namespace + NamespaceToolSeparator + t.Name
}

// NamespaceToolPlan maps declared (and optional historical) namespaced tools
// onto deterministic, collision-free, length-bounded flat wire names and back
// to their original (Namespace, Name) identities.
type NamespaceToolPlan struct {
	forward  map[ToolIdentity]string
	restore  map[string]ToolIdentity
	bareToNS map[string]string
	used     map[string]struct{}
}

// PlanNamespaceTools builds a deterministic flattening plan for any namespace
// tools declared in tools plus any additional historical/choice identities in
// extra (e.g. a previously called namespaced tool no longer present in tools).
// Top-level tool names are always reserved verbatim so a literal top-level tool
// such as "artifact_session__js" never collides with a flattened namespace tool.
func PlanNamespaceTools(tools []Tool, extra ...ToolIdentity) *NamespaceToolPlan {
	p := &NamespaceToolPlan{
		forward:  map[ToolIdentity]string{},
		restore:  map[string]ToolIdentity{},
		bareToNS: map[string]string{},
		used:     map[string]struct{}{},
	}
	topLevel := map[string]struct{}{}
	for i := range tools {
		if tools[i].Type == "namespace" {
			continue
		}
		if name := tools[i].Name; name != "" {
			topLevel[name] = struct{}{}
			p.used[name] = struct{}{}
		}
	}

	bareNS := map[string]string{}
	bareAmbiguous := map[string]bool{}
	var visit func(list []Tool, prefix string)
	visit = func(list []Tool, prefix string) {
		for i := range list {
			tool := &list[i]
			if tool.Type == "namespace" {
				next := tool.Name
				if prefix != "" && next != "" {
					next = prefix + NamespaceToolSeparator + next
				} else if prefix != "" {
					next = prefix
				}
				visit(tool.Tools, next)
				continue
			}
			if prefix == "" || tool.Name == "" {
				continue
			}
			id := ToolIdentity{Name: tool.Name, Namespace: prefix}
			if _, exists := p.forward[id]; !exists {
				p.assign(id)
			}
			if _, isTop := topLevel[tool.Name]; isTop {
				bareAmbiguous[tool.Name] = true
			} else if prev, seen := bareNS[tool.Name]; seen && prev != prefix {
				bareAmbiguous[tool.Name] = true
			} else {
				bareNS[tool.Name] = prefix
			}
		}
	}
	visit(tools, "")

	if len(extra) > 0 {
		sorted := make([]ToolIdentity, 0, len(extra))
		for _, id := range extra {
			if id.Namespace == "" || id.Name == "" {
				continue
			}
			if _, exists := p.forward[id]; exists {
				continue
			}
			sorted = append(sorted, id)
		}
		slices.SortFunc(sorted, func(a, b ToolIdentity) int {
			if c := strings.Compare(a.Namespace, b.Namespace); c != 0 {
				return c
			}
			return strings.Compare(a.Name, b.Name)
		})
		for _, id := range sorted {
			if _, exists := p.forward[id]; !exists {
				p.assign(id)
			}
		}
	}

	for name, ns := range bareNS {
		if !bareAmbiguous[name] {
			p.bareToNS[name] = ns
		}
	}
	return p
}

func (p *NamespaceToolPlan) assign(id ToolIdentity) string {
	cand := id.QualifiedName()
	if len(cand) <= NamespaceWireNameMaxLen && isValidNamespaceWireName(cand) {
		if _, clash := p.used[cand]; !clash {
			p.used[cand] = struct{}{}
			p.forward[id] = cand
			p.restore[cand] = id
			return cand
		}
	}
	for attempt := 0; ; attempt++ {
		alias := shortNamespaceWireName(id.Namespace, id.Name, NamespaceWireNameMaxLen, attempt)
		if _, clash := p.used[alias]; clash {
			continue
		}
		p.used[alias] = struct{}{}
		p.forward[id] = alias
		p.restore[alias] = id
		return alias
	}
}

// Empty reports whether any namespaced tools were planned.
func (p *NamespaceToolPlan) Empty() bool {
	return p == nil || len(p.restore) == 0
}

// WireName returns the flattened wire name assigned to (namespace, name).
func (p *NamespaceToolPlan) WireName(namespace, name string) (string, bool) {
	if p == nil || namespace == "" || name == "" {
		return "", false
	}
	wire, ok := p.forward[ToolIdentity{Name: name, Namespace: namespace}]
	return wire, ok
}

// Resolve maps a (namespace, name) reference (such as a historical tool call,
// tool output label, or tool_choice) to its flattened wire name. When namespace
// is empty, it falls back only if name is unambiguously declared in a single
// namespace and not also a top-level tool.
func (p *NamespaceToolPlan) Resolve(namespace, name string) (wireName, resolvedNS string, ok bool) {
	if p == nil || name == "" {
		return "", "", false
	}
	if namespace != "" {
		wire, found := p.forward[ToolIdentity{Name: name, Namespace: namespace}]
		if found {
			return wire, namespace, true
		}
		return "", "", false
	}
	ns, found := p.bareToNS[name]
	if !found {
		return "", "", false
	}
	wire, found := p.forward[ToolIdentity{Name: name, Namespace: ns}]
	if !found {
		return "", "", false
	}
	return wire, ns, true
}

// RestoreMap returns a copy of wireName -> original ToolIdentity, or nil if empty.
func (p *NamespaceToolPlan) RestoreMap() map[string]ToolIdentity {
	if p == nil || len(p.restore) == 0 {
		return nil
	}
	out := make(map[string]ToolIdentity, len(p.restore))
	for wire, id := range p.restore {
		out[wire] = id
	}
	return out
}

func isValidNamespaceWireByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-'
}

func isValidNamespaceWireName(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if !isValidNamespaceWireByte(s[i]) {
			return false
		}
	}
	return true
}

func sanitizeNamespacePart(s string) string {
	buf := make([]byte, 0, len(s))
	replacedLast := false
	meaningful := false
	for i := range len(s) {
		c := s[i]
		if !isValidNamespaceWireByte(c) {
			if replacedLast {
				continue
			}
			c, replacedLast = '_', true
		} else {
			replacedLast = false
			meaningful = meaningful || (c != '_' && c != '-')
		}
		buf = append(buf, c)
	}
	if !meaningful {
		return "tool"
	}
	return string(buf)
}

func shortNamespaceWireName(namespace, name string, maxLen, attempt int) string {
	budget := maxLen - namespaceWireHashSuffixLen
	sanNS := sanitizeNamespacePart(namespace)
	sanName := sanitizeNamespacePart(name)

	rem := budget - len(NamespaceToolSeparator)
	switch {
	case len(sanNS)+len(sanName) <= rem:
	case len(sanNS) <= rem/2:
		sanName = sanName[:rem-len(sanNS)]
	case len(sanName) <= rem/2:
		sanNS = sanNS[:rem-len(sanName)]
	default:
		sanNS = sanNS[:(rem+1)/2]
		sanName = sanName[:rem/2]
	}

	h := sha256.New()
	writeLenPrefixed := func(part string) {
		var lenBuf [20]byte
		h.Write(append(strconv.AppendInt(lenBuf[:0], int64(len(part)), 10), ':'))
		h.Write([]byte(part))
	}
	writeLenPrefixed(namespace)
	writeLenPrefixed(name)
	if attempt > 0 {
		writeLenPrefixed(strconv.Itoa(attempt))
	}
	var sum [sha256.Size]byte
	out := make([]byte, 0, len(sanNS)+len(NamespaceToolSeparator)+len(sanName)+namespaceWireHashSuffixLen)
	out = append(out, sanNS...)
	out = append(out, NamespaceToolSeparator...)
	out = append(out, sanName...)
	out = append(out, '_')
	out = hex.AppendEncode(out, h.Sum(sum[:0])[:4])
	return string(out)
}

// NamespaceToolTargets builds a restoration lookup from outbound wire tool names
// back to their client-visible ToolIdentity{Name, Namespace}. It includes every
// flattened wire name produced by PlanNamespaceTools (resolving collisions such
// as artifact_session__js, cua_repl__js, node_repl__js) as well as unambiguous
// bare names when not shadowed by top-level tools or assigned wire names.
func NamespaceToolTargets(tools []Tool) map[string]ToolIdentity {
	plan := PlanNamespaceTools(tools)
	if plan.Empty() {
		return nil
	}
	out := plan.RestoreMap()
	for bare, ns := range plan.bareToNS {
		if _, exists := out[bare]; exists {
			continue
		}
		if _, reserved := plan.used[bare]; reserved {
			continue
		}
		out[bare] = ToolIdentity{Name: bare, Namespace: ns}
	}
	return out
}

// RestoreToolCallIdentities restores both bare Name and Namespace on tool calls
// whose wire Name matches a planned flattened namespace tool (or unambiguous bare
// namespaced tool). Calls that already carry a Namespace are left unchanged.
func RestoreToolCallIdentities(content []ContentBlock, targets map[string]ToolIdentity) {
	if len(targets) == 0 {
		return
	}
	for i := range content {
		call := content[i].ToolCall
		if call == nil || call.Namespace != "" {
			continue
		}
		if target, ok := targets[call.Name]; ok {
			call.Name = target.Name
			call.Namespace = target.Namespace
		}
	}
}

// ToolNamespaces handles tool namespaces.
func ToolNamespaces(tools []Tool) map[string]string {
	out := map[string]string{}
	ambiguous := map[string]bool{}
	for _, tool := range tools {
		if tool.Type != "namespace" {
			if tool.Name != "" {
				ambiguous[tool.Name] = true
			}
			continue
		}
		for _, sub := range tool.Tools {
			if sub.Name == "" {
				continue
			}
			if namespace, seen := out[sub.Name]; seen && namespace != tool.Name {
				ambiguous[sub.Name] = true
			}
			out[sub.Name] = tool.Name
		}
	}
	for name := range ambiguous {
		delete(out, name)
	}
	return out
}

// RestoreToolCallNamespaces handles restore tool call namespaces.
func RestoreToolCallNamespaces(content []ContentBlock, namespaces map[string]string) {
	if len(namespaces) == 0 {
		return
	}
	for i := range content {
		call := content[i].ToolCall
		if call == nil || call.Namespace != "" {
			continue
		}
		if namespace, ok := namespaces[call.Name]; ok {
			call.Namespace = namespace
		}
	}
}

// SanitizedToolNames handles sanitized tool names.
func SanitizedToolNames(tools []Tool, sanitizers ...func(string) string) map[string]string {
	if len(tools) == 0 || len(sanitizers) == 0 {
		return nil
	}
	exact := map[string]bool{}
	out := map[string]string{}
	ambiguous := map[string]bool{}
	record := func(orig string) {
		if orig == "" {
			return
		}
		exact[orig] = true
		for _, fn := range sanitizers {
			if fn == nil {
				continue
			}
			san := fn(orig)
			if san == "" || san == orig {
				continue
			}
			if prev, seen := out[san]; seen && prev != orig {
				ambiguous[san] = true
			}
			out[san] = orig
		}
	}
	plan := PlanNamespaceTools(tools)
	for _, tool := range tools {
		if tool.Type == "namespace" {
			for _, sub := range tool.Tools {
				record(sub.Name)
				if wire, ok := plan.WireName(tool.Name, sub.Name); ok {
					record(wire)
				}
			}
			continue
		}
		record(tool.Name)
	}
	for san := range out {
		if exact[san] || ambiguous[san] {
			delete(out, san)
		}
	}
	return out
}

// RestoreSanitizedToolNames handles restore sanitized tool names.
func RestoreSanitizedToolNames(content []ContentBlock, restored map[string]string) {
	if len(restored) == 0 {
		return
	}
	for i := range content {
		call := content[i].ToolCall
		if call == nil || call.Name == "" {
			continue
		}
		if orig, ok := restored[call.Name]; ok {
			call.Name = orig
		}
	}
}
