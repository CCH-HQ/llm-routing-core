// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

type PathFix string

const (
	PathFixDuplicateSlash    PathFix = "duplicate_slash"
	PathFixDuplicateVersion  PathFix = "duplicate_version"
	PathFixDuplicateSegments PathFix = "duplicate_segments"
	PathFixExtraPrefix       PathFix = "extra_prefix"
	PathFixMissingVersion    PathFix = "missing_version"
	PathFixWrongVersion      PathFix = "wrong_version"
	PathFixSegmentTypo       PathFix = "segment_typo"
)

type PathRepair struct {
	Path string

	Fixes []PathFix
}

const (
	maxRepairPathBytes = 512
	maxRepairSegments  = 16
	maxRepairVariants  = 128

	maxTypoCost = 2
)

type pathTemplate struct {
	endpoint *catgen.Endpoint
	template *catgen.PathTemplate

	lead []string

	literal string

	tail string
}

func (t *pathTemplate) mayMatch(path string) bool {
	return strings.HasSuffix(path, t.tail) && hasLeadingSegments(path, t.lead)
}

func (t *pathTemplate) claims(path string) bool {
	if t.literal != "" {
		return path == t.literal
	}
	if !t.mayMatch(path) {
		return false
	}
	if t.template.Pattern.MatchString(path) {
		return true
	}
	_, ok := matchTrailingResourceName(t.template, path)
	return ok
}

func (t *pathTemplate) accepts(path string) bool {
	if t.literal != "" {
		return path == t.literal
	}
	if !t.claims(path) {
		return false
	}
	_, ok := matchTemplatePath(t.template, path)
	return ok
}

type templateSet struct {
	byLead map[string][]pathTemplate

	short []pathTemplate

	bySegments map[int][]pathTemplate
}

func (s *templateSet) add(t pathTemplate) {
	if !slices.ContainsFunc(t.template.Segments, func(seg catgen.PathSegment) bool { return seg.Kind == catgen.PathSegmentKindResource }) {
		if s.bySegments == nil {
			s.bySegments = map[int][]pathTemplate{}
		}
		s.bySegments[len(t.template.Segments)] = append(s.bySegments[len(t.template.Segments)], t)
	}
	if len(t.lead) < 2 {
		s.short = literalsFirst(s.short, t)
		return
	}
	if s.byLead == nil {
		s.byLead = map[string][]pathTemplate{}
	}
	key := t.lead[0] + "/" + t.lead[1]
	s.byLead[key] = literalsFirst(s.byLead[key], t)
}

func literalsFirst(group []pathTemplate, t pathTemplate) []pathTemplate {
	if t.literal == "" {
		return append(group, t)
	}
	at := 0
	for at < len(group) && group[at].literal != "" {
		at++
	}
	return slices.Insert(group, at, t)
}

func (s *templateSet) groups(path string) [2][]pathTemplate {
	if s == nil {
		return [2][]pathTemplate{}
	}
	return [2][]pathTemplate{s.byLead[leadKey(path)], s.short}
}

func (s *templateSet) claims(path string) bool {
	for _, group := range s.groups(path) {
		for i := range group {
			if group[i].claims(path) {
				return true
			}
		}
	}
	return false
}

func (s *templateSet) endpoints(path string, literalOnly bool) []*catgen.Endpoint {
	var out []*catgen.Endpoint
	for _, group := range s.groups(path) {
		for i := range group {
			t := &group[i]
			if literalOnly && t.literal == "" {
				continue
			}
			if t.accepts(path) && !slices.Contains(out, t.endpoint) {
				out = append(out, t.endpoint)
			}
		}
	}
	return out
}

func leadKey(path string) string {
	if path == "" || path[0] != '/' {
		return ""
	}
	rest := path[1:]
	first := strings.IndexByte(rest, '/')
	if first < 0 {
		return rest
	}
	second := strings.IndexByte(rest[first+1:], '/')
	if second < 0 {
		return rest
	}
	return rest[:first+1+second]
}

func hasLeadingSegments(path string, lead []string) bool {
	rest := path
	for _, want := range lead {
		if len(rest) == 0 || rest[0] != '/' {
			return false
		}
		rest = rest[1:]
		end := strings.IndexByte(rest, '/')
		if end < 0 {
			end = len(rest)
		}
		if rest[:end] != want {
			return false
		}
		rest = rest[end:]
	}
	return true
}

type pathIndex struct {
	inbound map[string]*templateSet

	any templateSet

	versions []string

	conversations [][]string
}

var pathTemplates = sync.OnceValue(func() *pathIndex {
	index := &pathIndex{inbound: map[string]*templateSet{}}
	versions := map[string]bool{}
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		for _, t := range []*catgen.PathTemplate{&ep.Template, ep.Streaming.StreamTemplate} {
			if t == nil || t.Pattern == nil {
				continue
			}
			entry := pathTemplate{endpoint: ep, template: t}
			for _, seg := range t.Segments {
				if seg.Kind != catgen.PathSegmentKindLiteral {
					break
				}
				entry.lead = append(entry.lead, seg.Literal)
			}
			if len(entry.lead) == len(t.Segments) && len(entry.lead) > 0 {
				entry.literal = "/" + strings.Join(entry.lead, "/")
			}
			if n := len(t.Segments); n > 0 {
				switch last := t.Segments[n-1]; last.Kind {
				case catgen.PathSegmentKindLiteral:
					entry.tail = "/" + last.Literal
				case catgen.PathSegmentKindSimple:
					entry.tail = last.Suffix
				}
			}
			if ep.Eligibility.ClientInbound || !ep.Runtime.Supported {
				index.any.add(entry)
			}
			if !ep.Eligibility.ClientInbound {
				continue
			}
			if len(entry.lead) > 0 && IsAPIVersionSegment(entry.lead[0]) {
				versions[entry.lead[0]] = true
			}
			method := string(ep.Method)
			if index.inbound[method] == nil {
				index.inbound[method] = &templateSet{}
			}
			index.inbound[method].add(entry)
			if entry.literal != "" && ep.EndpointType == catgen.EndpointTypeIDConversation && ep.Method == catgen.EndpointMethodPost &&
				!slices.ContainsFunc(index.conversations, func(have []string) bool { return slices.Equal(have, entry.lead) }) {
				index.conversations = append(index.conversations, entry.lead)
			}
		}
	}
	index.versions = sortedKeys(versions)
	return index
})

func InboundPathKnown(method, path string) bool {
	return pathTemplates().inbound[method].claims(path)
}

type pathVariant struct {
	segs  []string
	fixes []PathFix
	cost  int

	literalOnly bool
}

func (v pathVariant) with(segs []string, fix PathFix, cost int) pathVariant {
	fixes := make([]PathFix, 0, len(v.fixes)+1)
	fixes = append(fixes, v.fixes...)
	if !slices.Contains(fixes, fix) {
		fixes = append(fixes, fix)
	}
	return pathVariant{segs: segs, fixes: fixes, cost: v.cost + cost, literalOnly: v.literalOnly}
}

func (v pathVariant) path() string { return "/" + strings.Join(v.segs, "/") }

type repairCandidate struct {
	PathRepair
	endpoints []*catgen.Endpoint
	cost      int
}

// RepairPath handles repair path.
func RepairPath(method, path string) (PathRepair, bool) {
	index := pathTemplates()
	inbound := index.inbound[method]
	if inbound == nil || len(path) > maxRepairPathBytes {
		return PathRepair{}, false
	}
	segs, ok := repairableSegments(path)
	if !ok {
		return PathRepair{}, false
	}
	base := pathVariant{segs: segs}
	doubled := strings.Contains(path, "//")
	if doubled {
		base = base.with(segs, PathFixDuplicateSlash, 1)
	}
	if clean := base.path(); index.any.claims(clean) {

		if !doubled || len(inbound.endpoints(clean, false)) == 0 {
			return PathRepair{}, false
		}
		return PathRepair{Path: clean, Fixes: base.fixes}, true
	}

	found := map[string]repairCandidate{}
	keep := func(v pathVariant) {
		if v.cost == 0 {
			return
		}
		candidate := v.path()
		if prior, ok := found[candidate]; ok && prior.cost <= v.cost {
			return
		}
		if endpoints := inbound.endpoints(candidate, v.literalOnly); len(endpoints) > 0 {
			found[candidate] = repairCandidate{PathRepair: PathRepair{Path: candidate, Fixes: v.fixes}, endpoints: endpoints, cost: v.cost}
		}
	}
	variants := structuralVariants(base, index)
	for _, v := range variants {
		keep(v)
	}
	if len(found) == 0 {

		for _, v := range variants {
			for _, typo := range typoVariants(v, inbound.bySegments[len(v.segs)], index.versions) {
				keep(typo)
			}
		}
	}
	best := -1
	for _, c := range found {
		if best < 0 || c.cost < best {
			best = c.cost
		}
	}
	candidates := make([]repairCandidate, 0, len(found))
	for _, c := range found {
		if c.cost == best {
			candidates = append(candidates, c)
		}
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].Path < candidates[j].Path })
	chosen, ok := chooseRepair(candidates)
	if !ok {
		return PathRepair{}, false
	}
	return chosen.PathRepair, true
}

func repairableSegments(path string) ([]string, bool) {
	var segs []string
	for seg := range strings.SplitSeq(path, "/") {
		if seg == "" {
			continue
		}
		decoded, err := url.PathUnescape(seg)
		if err != nil || decoded == "." || decoded == ".." {
			return nil, false
		}
		if segs = append(segs, seg); len(segs) > maxRepairSegments {
			return nil, false
		}
	}
	return segs, len(segs) > 0
}

func chooseRepair(candidates []repairCandidate) (repairCandidate, bool) {
	switch len(candidates) {
	case 0:
		return repairCandidate{}, false
	case 1:
		return candidates[0], true
	}
	if base := sharedVersionBase(candidates); base != nil {
		for _, c := range candidates {
			if c.endpoints[0] == base {
				return c, true
			}
		}
	}
	if sameTail(candidates) {
		for _, c := range candidates {
			if strings.HasPrefix(c.Path, "/v1/") {
				return c, true
			}
		}
	}
	return repairCandidate{}, false
}

func sharedVersionBase(candidates []repairCandidate) *catgen.Endpoint {
	var base *catgen.Endpoint
	for _, c := range candidates {
		if len(c.endpoints) != 1 {
			return nil
		}
		b := VersionBase(c.endpoints[0])
		if base != nil && b != base {
			return nil
		}
		base = b
	}
	return base
}

func sameTail(candidates []repairCandidate) bool {
	tail := func(p string) string {
		_, rest, _ := strings.Cut(strings.TrimPrefix(p, "/"), "/")
		return rest
	}
	first := tail(candidates[0].Path)
	for _, c := range candidates[1:] {
		if tail(c.Path) != first {
			return false
		}
	}
	return true
}

func structuralVariants(base pathVariant, index *pathIndex) []pathVariant {
	variants := []pathVariant{base}
	add := func(v pathVariant) {
		if len(variants) < maxRepairVariants {
			variants = append(variants, v)
		}
	}
	for i, n := 0, len(variants); i < n; i++ {
		dedupeVersionRun(variants[i], add)
	}
	for i, n := 0, len(variants); i < n; i++ {
		dropRepeatedTail(variants[i], add)
	}
	for i, n := 0, len(variants); i < n; i++ {
		dropExtraPrefix(variants[i], index.conversations, add)
	}
	for i, n := 0, len(variants); i < n; i++ {
		v := variants[i]
		switch {
		case IsAPIVersionSegment(v.segs[0]):
			for _, version := range index.versions {
				if version == v.segs[0] {
					continue
				}
				segs := make([]string, 0, len(v.segs))
				add(v.with(append(append(segs, version), v.segs[1:]...), PathFixWrongVersion, 1))
			}
		case !slices.ContainsFunc(v.segs, IsAPIVersionSegment):
			for _, version := range index.versions {
				segs := make([]string, 0, len(v.segs)+1)
				add(v.with(append(append(segs, version), v.segs...), PathFixMissingVersion, 1))
			}
		}
	}
	return variants
}

func dedupeVersionRun(v pathVariant, add func(pathVariant)) {
	for i := 0; i < len(v.segs); i++ {
		if !IsAPIVersionSegment(v.segs[i]) {
			continue
		}
		j := i + 1
		for j < len(v.segs) && IsAPIVersionSegment(v.segs[j]) {
			j++
		}
		if j-i < 2 {
			continue
		}
		for k := j - 1; k >= i; k-- {
			if slices.Contains(v.segs[k+1:j], v.segs[k]) {
				continue
			}
			cost := j - i - 1
			if k != j-1 {
				cost++
			}
			segs := make([]string, 0, len(v.segs)-(j-i)+1)
			segs = append(append(append(segs, v.segs[:i]...), v.segs[k]), v.segs[j:]...)
			add(v.with(segs, PathFixDuplicateVersion, cost))
		}
		return
	}
}

func dropRepeatedTail(v pathVariant, add func(pathVariant)) {
	total := len(v.segs)
	for n := total / 2; n >= 1; n-- {
		if slices.Equal(v.segs[total-2*n:total-n], v.segs[total-n:]) {
			add(v.with(v.segs[:total-n:total-n], PathFixDuplicateSegments, n))
			return
		}
	}
}

func dropExtraPrefix(v pathVariant, conversations [][]string, add func(pathVariant)) {
	for i := 1; i < len(v.segs); i++ {
		if IsAPIVersionSegment(v.segs[i]) && slices.ContainsFunc(v.segs[:i], func(seg string) bool { return !IsAPIVersionSegment(seg) }) {
			add(v.with(v.segs[i:], PathFixExtraPrefix, i))
		}
	}
	for _, prefix := range conversations {
		n := len(prefix)
		if len(v.segs) <= n || !slices.Equal(v.segs[:n], prefix) || IsAPIVersionSegment(v.segs[n]) || !IsAPIVersionSegment(prefix[0]) {
			continue
		}
		segs := make([]string, 0, len(v.segs)-n+1)
		w := v.with(append(append(segs, prefix[0]), v.segs[n:]...), PathFixExtraPrefix, n-1)
		w.literalOnly = true
		add(w)
	}
	for i := 1; i+2 <= len(v.segs); i++ {
		if slices.ContainsFunc(v.segs[i:], IsAPIVersionSegment) {
			continue
		}
		w := v.with(v.segs[i:], PathFixExtraPrefix, i)

		w.literalOnly = !(len(v.segs) >= i+2 && v.segs[i] == "openai" && v.segs[i+1] == "deployments")
		add(w)
	}
}

func typoVariants(v pathVariant, templates []pathTemplate, versions []string) []pathVariant {
	var out []pathVariant
	for i := range templates {
		segs, cost, ok := alignSegments(v.segs, templates[i].template.Segments, versions)
		if !ok || cost == 0 {
			continue
		}
		if slices.ContainsFunc(out, func(have pathVariant) bool { return slices.Equal(have.segs, segs) }) {
			continue
		}
		out = append(out, v.with(segs, PathFixSegmentTypo, cost))
	}
	return out
}

func alignSegments(segs []string, template []catgen.PathSegment, versions []string) ([]string, int, bool) {
	var out []string
	cost := 0
	for i, t := range template {
		seg, d := segs[i], 0
		switch t.Kind {
		case catgen.PathSegmentKindLiteral:
			var ok bool
			if d, ok = typoDistance(seg, t.Literal, versions); !ok {
				return nil, 0, false
			}
			seg = t.Literal
		case catgen.PathSegmentKindSimple:
			var ok bool
			if seg, d, ok = alignSimpleSegment(seg, t, versions); !ok {
				return nil, 0, false
			}
		default:

			return nil, 0, false
		}
		if cost += d; cost > maxTypoCost {
			return nil, 0, false
		}
		if d > 0 && out == nil {
			out = append(make([]string, 0, len(segs)), segs[:i]...)
		}
		if out != nil {
			out = append(out, seg)
		}
	}
	return out, cost, true
}

func alignSimpleSegment(seg string, t catgen.PathSegment, versions []string) (string, int, bool) {
	if strings.HasPrefix(seg, t.Prefix) && strings.HasSuffix(seg, t.Suffix) && len(seg) > len(t.Prefix)+len(t.Suffix) {
		return seg, 0, true
	}
	if t.Prefix != "" || !strings.HasPrefix(t.Suffix, ":") {
		return "", 0, false
	}
	at := strings.LastIndexByte(seg, ':')
	if at <= 0 {
		return "", 0, false
	}
	d, ok := typoDistance(seg[at:], t.Suffix, versions)
	if !ok {
		return "", 0, false
	}
	return seg[:at] + t.Suffix, d, true
}

func typoDistance(got, want string, versions []string) (int, bool) {
	if got == want {
		return 0, true
	}
	if _, version := slices.BinarySearch(versions, got); version {
		return 0, false
	}
	if strings.EqualFold(got, want) {
		return 1, true
	}
	limit := 0
	switch {
	case len(want) >= 6:
		limit = 2
	case len(want) >= 4:
		limit = 1
	}
	if limit == 0 || len(got)-len(want) > limit || len(want)-len(got) > limit {
		return 0, false
	}
	d := editDistance(got, want, limit)
	if d > limit {
		return 0, false
	}
	return d, true
}

const editDistanceStack = 48

func editDistance(a, b string, limit int) int {
	over := limit + 1
	if len(a)-len(b) > limit || len(b)-len(a) > limit {
		return over
	}
	var stack [3][editDistanceStack + 1]int
	prev2, prev, cur := stack[0][:], stack[1][:], stack[2][:]
	if len(b) > editDistanceStack {
		prev2, prev, cur = make([]int, len(b)+1), make([]int, len(b)+1), make([]int, len(b)+1)
	}
	for j := 0; j <= len(b); j++ {
		prev[j] = min(j, over)
	}
	for i := 1; i <= len(a); i++ {
		lo, hi := max(1, i-limit), min(len(b), i+limit)

		cur[lo-1] = over
		if lo == 1 {
			cur[0] = min(i, over)
		}
		best := cur[lo-1]
		for j := lo; j <= hi; j++ {
			d := prev[j-1]
			if lowerASCII(a[i-1]) != lowerASCII(b[j-1]) {
				d++
			}
			d = min(d, cur[j-1]+1)
			if j < i+limit {

				d = min(d, prev[j]+1)
			}
			if i > 1 && j > 1 && lowerASCII(a[i-1]) == lowerASCII(b[j-2]) && lowerASCII(a[i-2]) == lowerASCII(b[j-1]) {
				d = min(d, prev2[j-2]+1)
			}
			d = min(d, over)
			cur[j] = d
			best = min(best, d)
		}
		if best > limit {
			return over
		}
		prev2, prev, cur = prev, cur, prev2
	}
	return prev[len(b)]
}

func lowerASCII(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}
