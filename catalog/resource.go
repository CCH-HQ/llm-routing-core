// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
)

func ResourceEndpointType(endpointType string) bool {
	switch endpointType {
	case catgen.EndpointTypeIDFile, catgen.EndpointTypeIDBatch, catgen.EndpointTypeIDVectorStore, catgen.EndpointTypeIDContainer:
		return true
	}
	return false
}

func ModellessRouting(ep *catgen.Endpoint) bool {
	if ep == nil || RequiresModelName(ep) {
		return false
	}
	return ResourceEndpointType(ep.EndpointType) || StoredConversationOperation(ep)
}

func StoredConversationOperation(ep *catgen.Endpoint) bool {
	return ep.EndpointType == catgen.EndpointTypeIDConversation && conversationStateSource(ep) == catgen.RequestFeatureSourcePathParam
}

func conversationStateSource(ep *catgen.Endpoint) catgen.RequestFeatureSource {
	for _, f := range ep.RequestFeatures {
		if f.Feature == catgen.RequestFeatureFeaturePreviousResponseID {
			return f.Source
		}
	}
	return ""
}

// ResourceFamily handles resource family.
func ResourceFamily(ep *catgen.Endpoint) []*catgen.Endpoint {
	if ep == nil {
		return nil
	}
	var member func(other *catgen.Endpoint) bool
	switch {
	case ResourceEndpointType(ep.EndpointType):
		member = func(*catgen.Endpoint) bool { return true }
	case ep.EndpointType == catgen.EndpointTypeIDConversation && conversationStateSource(ep) != "":
		member = func(other *catgen.Endpoint) bool {
			return other.Format == ep.Format && conversationStateSource(other) != ""
		}
	default:
		return nil
	}
	family, version := VersionVariantFamily(ep), EndpointVersion(ep)
	out := make([]*catgen.Endpoint, 0, 8)
	picked := map[string]int{}
	for i := range catgen.Endpoints {
		other := &catgen.Endpoints[i]
		if other.Operation == ep.Operation || other.Provider != ep.Provider || VersionVariantFamily(other) != family ||
			other.EndpointType != ep.EndpointType || !other.Eligibility.ProviderOutbound || !other.Runtime.Supported || !member(other) {
			continue
		}
		otherVersion := EndpointVersion(other)
		if otherVersion != version && otherVersion != "" {
			continue
		}
		if j, seen := picked[other.Operation]; seen {

			if otherVersion == version {
				out[j] = other
			}
			continue
		}
		picked[other.Operation] = len(out)
		out = append(out, other)
	}
	return out
}

func ResourceFamilyOperation(endpointKey, operation string) bool {
	ep, ok := Endpoint(endpointKey)
	if !ok {
		ep, ok = EndpointByID(endpointKey)
	}
	if !ok {
		return false
	}
	for _, member := range ResourceFamily(ep) {
		if SameOperation(member.Operation, operation) {
			return true
		}
	}
	return false
}

func BindsInAnswers(ep *catgen.Endpoint, kind catgen.ResourceIDType) bool {
	if ep == nil {
		return false
	}
	for _, ref := range ep.ResourceRefs {
		if ref.Type == kind && ref.Unknown == catgen.ResourceRefUnknownBind &&
			(ref.Source == catgen.ResourceRefSourceResponse || ref.Source == catgen.ResourceRefSourceStream) {
			return true
		}
	}
	return false
}

// ResourceRefsOf handles resource refs of.
func ResourceRefsOf(ep *catgen.Endpoint, source catgen.ResourceRefSource) []catgen.ResourceRef {
	if ep == nil {
		return nil
	}
	var out []catgen.ResourceRef
	for _, ref := range ep.ResourceRefs {
		if ref.Source == source {
			out = append(out, ref)
		}
	}
	return out
}

// StreamResourceRefs handles stream resource refs.
func StreamResourceRefs(ep *catgen.Endpoint, event string) []catgen.ResourceRef {
	if ep == nil {
		return nil
	}
	var out []catgen.ResourceRef
	for _, ref := range ep.ResourceRefs {
		if ref.Source == catgen.ResourceRefSourceStream && slices.Contains(ref.Events, event) {
			out = append(out, ref)
		}
	}
	return out
}

func DeletesAddressedResource(ep *catgen.Endpoint) bool {
	if ep == nil || ep.SideEffect.Effect != catgen.SideEffectEffectDelete || ep.ResourceID == nil {
		return false
	}
	if ep.ResourceID.Source != catgen.ResourceIDSourcePathParam {
		return true
	}
	last := ""
	for _, seg := range ep.Template.Segments {
		if seg.Kind != catgen.PathSegmentKindLiteral {
			last = seg.Var
		}
	}
	return last == ep.ResourceID.Param
}

type RefSlot struct {
	Path string

	Value string

	Start, End int
}

// RefSlots handles ref slots.
func RefSlots(doc []byte, p catgen.Path) []RefSlot {
	idx := jsondoc.Scan(doc)
	if !idx.Valid() {
		return nil
	}
	return RefSlotsIn(jsondoc.NewIndexed(doc, idx).Root(), []catgen.Path{p})[0]
}

// RefSlotsIn handles ref slots in.
func RefSlotsIn(root jsondoc.Value, paths []catgen.Path) [][]RefSlot {
	trie := &refTrie{}
	for i, p := range paths {
		if checksHold(root, p.Checks) {
			trie.add(splitGJSON(p.GJSON), i)
		}
	}
	out := make([][]RefSlot, len(paths))
	trie.walk([]jsondoc.Value{root}, "", out)
	return out
}

type RefSlotVisitor struct {
	walk []jsondoc.Path

	refs     []int
	segments [][]string
	slots    [][]RefSlot
}

// NewRefSlotVisitor constructs and initializes a ref slot visitor.
func NewRefSlotVisitor(root jsondoc.Value, paths []catgen.Path) *RefSlotVisitor {
	v := &RefSlotVisitor{slots: make([][]RefSlot, len(paths))}
	for i, p := range paths {
		if !checksHold(root, p.Checks) {
			continue
		}
		segments := splitGJSON(p.GJSON)
		walk := make(jsondoc.Path, len(segments))
		for j, segment := range segments {
			if segment == "#" {
				walk[j] = jsondoc.AnyElementStep()
				continue
			}
			if key, value, ok := parseSelect(segment); ok {
				walk[j] = jsondoc.MatchingElementStep(func(elem jsondoc.Value) bool {
					return stringAt([]jsondoc.Value{elem}, key, value)
				})
				continue
			}
			walk[j] = jsondoc.MemberStep(segment)
		}
		v.walk = append(v.walk, walk)
		v.refs = append(v.refs, i)
		v.segments = append(v.segments, segments)
	}
	return v
}

// Paths handles paths.
func (v *RefSlotVisitor) Paths() []jsondoc.Path { return v.walk }

// Visit handles visit.
func (v *RefSlotVisitor) Visit(int, jsondoc.Value) {
	panic("catalog: RefSlotVisitor needs the array indices of its matches")
}

// VisitAt handles visit at.
func (v *RefSlotVisitor) VisitAt(path int, value jsondoc.Value, indices []int) {
	if !value.IsString() {
		return
	}

	s := gjson.ParseBytes(value.Raw()).String()
	if s == "" {
		return
	}
	var b strings.Builder
	next := 0
	for j, segment := range v.segments[path] {
		if j > 0 {
			b.WriteByte('.')
		}
		if segment == "#" || strings.HasPrefix(segment, "#(") {
			b.WriteString(strconv.Itoa(indices[next]))
			next++
			continue
		}
		b.WriteString(segment)
	}
	start, end := value.Span()
	ref := v.refs[path]
	v.slots[ref] = append(v.slots[ref], RefSlot{Path: b.String(), Value: s, Start: start, End: end})
}

// Slots handles slots.
func (v *RefSlotVisitor) Slots() [][]RefSlot { return v.slots }

func checksHold(root jsondoc.Value, checks []catgen.PathCheck) bool {
	for _, ch := range checks {
		if !stringAt([]jsondoc.Value{root}, splitGJSON(ch.GJSON), ch.Value) {
			return false
		}
	}
	return true
}

func stringAt(values []jsondoc.Value, parts []string, want string) bool {
	v, ok := firstAt(values, parts)
	return ok && v.IsString() && gjson.ParseBytes(v.Raw()).String() == want
}

func firstAt(values []jsondoc.Value, parts []string) (jsondoc.Value, bool) {
	for _, v := range values {
		if len(parts) == 0 {
			return v, true
		}
		if !v.IsObject() {
			continue
		}
		if found, ok := firstAt(appendMembers(nil, v, parts[0]), parts[1:]); ok {
			return found, true
		}
	}
	return jsondoc.Value{}, false
}

type refTrie struct {
	leaves []int

	names    []string
	children []*refTrie

	each *refTrie

	selects []refSelect
}

type refSelect struct {
	segment string
	key     []string
	value   string
	child   *refTrie
}

func parseSelect(part string) (key []string, value string, ok bool) {
	inner, found := strings.CutPrefix(part, "#(")
	if !found {
		return nil, "", false
	}
	if inner, found = strings.CutSuffix(inner, ")#"); !found {
		return nil, "", false
	}
	k, quoted, found := strings.Cut(inner, "==")
	if !found || k == "" {
		return nil, "", false
	}
	unquoted, err := strconv.Unquote(quoted)
	if err != nil {
		return nil, "", false
	}
	return splitGJSON(k), unquoted, true
}

func (t *refTrie) add(parts []string, index int) {
	if len(parts) == 0 {
		t.leaves = append(t.leaves, index)
		return
	}
	part := parts[0]
	if part == "#" {
		if t.each == nil {
			t.each = &refTrie{}
		}
		t.each.add(parts[1:], index)
		return
	}
	if key, value, ok := parseSelect(part); ok {
		for _, s := range t.selects {
			if s.segment == part {
				s.child.add(parts[1:], index)
				return
			}
		}
		child := &refTrie{}
		t.selects = append(t.selects, refSelect{segment: part, key: key, value: value, child: child})
		child.add(parts[1:], index)
		return
	}
	for i, name := range t.names {
		if name == part {
			t.children[i].add(parts[1:], index)
			return
		}
	}
	child := &refTrie{}
	t.names = append(t.names, part)
	t.children = append(t.children, child)
	child.add(parts[1:], index)
}

func (t *refTrie) walk(matches []jsondoc.Value, path string, out [][]RefSlot) {
	if len(matches) == 0 {
		return
	}
	first := matches[0]
	if len(t.leaves) > 0 && first.IsString() {

		if s := gjson.ParseBytes(first.Raw()).String(); s != "" {
			start, end := first.Span()
			for _, i := range t.leaves {
				out[i] = append(out[i], RefSlot{Path: path, Value: s, Start: start, End: end})
			}
		}
	}
	if (t.each != nil || len(t.selects) > 0) && first.IsArray() {
		n := first.Len()
		elements := make([][]jsondoc.Value, len(matches))
		for j, m := range matches {
			if m.IsArray() {
				elements[j] = slices.Collect(m.Elements())
			}
		}
		for i := range n {
			index := strconv.Itoa(i)
			var next []jsondoc.Value
			for j, m := range matches {
				switch {
				case m.IsArray():
					if i < len(elements[j]) {
						next = append(next, elements[j][i])
					}
				case m.IsObject():

					next = appendMembers(next, m, index)
				}
			}
			at := joinGJSON(path, index)
			if t.each != nil {
				t.each.walk(next, at, out)
			}
			for _, s := range t.selects {
				if stringAt(next, s.key, s.value) {
					s.child.walk(next, at, out)
				}
			}
		}
	}
	if len(t.names) > 0 {
		children := make([][]jsondoc.Value, len(t.names))
		for _, m := range matches {
			for key, value := range m.Members() {
				for i, name := range t.names {
					if key == name {
						children[i] = append(children[i], value)
					}
				}
			}
		}
		for i, child := range t.children {
			child.walk(children[i], joinGJSON(path, t.names[i]), out)
		}
	}
}

func appendMembers(dst []jsondoc.Value, v jsondoc.Value, name string) []jsondoc.Value {
	for key, value := range v.Members() {
		if key == name {
			dst = append(dst, value)
		}
	}
	return dst
}

type SlotEdit struct {
	Slot  RefSlot
	Value string
}

// ReplaceSlots handles replace slots.
func ReplaceSlots(doc []byte, edits []SlotEdit) ([]byte, error) {
	ordered := slices.Clone(edits)
	slices.SortFunc(ordered, func(a, b SlotEdit) int { return a.Slot.Start - b.Slot.Start })
	literals := make([][]byte, len(ordered))
	size := len(doc)
	for i, e := range ordered {
		if i > 0 && e.Slot.Start < ordered[i-1].Slot.End {
			return nil, fmt.Errorf("catalog: resource reference %s overlaps %s", e.Slot.Path, ordered[i-1].Slot.Path)
		}
		literal, err := stringLiteral(e.Value)
		if err != nil {
			return nil, err
		}
		literals[i] = literal
		size += len(literal) - (e.Slot.End - e.Slot.Start)
	}
	out := make([]byte, 0, size)
	last := 0
	for i, e := range ordered {
		out = append(out, doc[last:e.Slot.Start]...)
		out = append(out, literals[i]...)
		last = e.Slot.End
	}
	return append(out, doc[last:]...), nil
}

func stringLiteral(s string) ([]byte, error) {
	wrapped, err := sjson.SetBytes([]byte("[]"), "0", s)
	if err != nil {
		return nil, fmt.Errorf("catalog: encode resource reference: %w", err)
	}
	return wrapped[1 : len(wrapped)-1], nil
}

func joinGJSON(prefix, part string) string {
	if prefix == "" {
		return part
	}
	return prefix + "." + part
}
