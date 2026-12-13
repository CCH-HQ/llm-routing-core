// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package jsondoc

type Step struct {
	Name  string
	Any   bool
	Match func(elem Value) bool
}

// MemberStep handles member step.
func MemberStep(name string) Step { return Step{Name: name} }

// AnyElementStep handles any element step.
func AnyElementStep() Step { return Step{Any: true} }

// MatchingElementStep handles matching element step.
func MatchingElementStep(match func(elem Value) bool) Step { return Step{Match: match} }

type Path []Step

// Visitor defines the interface for visitor.
type Visitor interface {
	Paths() []Path
	Visit(path int, v Value)
}

// IndexedVisitor defines the interface for indexed visitor.
type IndexedVisitor interface {
	Visitor
	VisitAt(path int, v Value, indices []int)
}

// Walk handles walk.
func Walk(root Value, visitors ...Visitor) {
	tree := &walkNode{}
	for _, v := range visitors {
		indexed, _ := v.(IndexedVisitor)
		for i, p := range v.Paths() {
			tree.add(p, walkHit{visitor: v, indexed: indexed, path: i})
		}
	}
	var indices []int
	tree.walk(root, &indices)
}

type walkNode struct {
	members []walkMember
	anyElem *walkNode
	matched []walkMatched

	hits []walkHit
}

type walkMember struct {
	name string
	node *walkNode
}

type walkMatched struct {
	match func(Value) bool
	node  *walkNode
}

type walkHit struct {
	visitor Visitor
	indexed IndexedVisitor
	path    int
}

func (n *walkNode) add(p Path, h walkHit) {
	if len(p) == 0 {
		n.hits = append(n.hits, h)
		return
	}
	step := p[0]
	var child *walkNode
	switch {
	case step.Any:
		if n.anyElem == nil {
			n.anyElem = &walkNode{}
		}
		child = n.anyElem
	case step.Match != nil:

		child = &walkNode{}
		n.matched = append(n.matched, walkMatched{match: step.Match, node: child})
	default:
		for _, m := range n.members {
			if m.name == step.Name {
				child = m.node
			}
		}
		if child == nil {
			child = &walkNode{}
			n.members = append(n.members, walkMember{name: step.Name, node: child})
		}
	}
	child.add(p[1:], h)
}

func (n *walkNode) walk(v Value, indices *[]int) {
	for _, h := range n.hits {
		if h.indexed != nil {
			h.indexed.VisitAt(h.path, v, *indices)
			continue
		}
		h.visitor.Visit(h.path, v)
	}
	switch {
	case len(n.members) > 0 && v.kind == Object:
		n.walkMembers(v, indices)
	case (n.anyElem != nil || len(n.matched) > 0) && v.kind == Array:
		depth := len(*indices)
		*indices = append(*indices, 0)
		i := 0
		for elem := range v.Elements() {
			(*indices)[depth] = i
			i++
			if n.anyElem != nil {
				n.anyElem.walk(elem, indices)
			}
			for _, m := range n.matched {
				if m.match(elem) {
					m.node.walk(elem, indices)
				}
			}
		}
		*indices = (*indices)[:depth]
	}
}

func (n *walkNode) walkMembers(obj Value, indices *[]int) {
	var seenSmall [16]bool
	var seen []bool
	if len(n.members) > len(seenSmall) {
		seen = make([]bool, len(n.members))
	} else {
		seen = seenSmall[:len(n.members)]
	}
	left := len(n.members)
	for name, value := range obj.Members() {
		for i, m := range n.members {
			if !seen[i] && m.name == name {
				seen[i] = true
				left--
				m.node.walk(value, indices)
				break
			}
		}
		if left == 0 {
			return
		}
	}
}
