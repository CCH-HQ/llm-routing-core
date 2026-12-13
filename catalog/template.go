// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

type PathValueError struct {
	Var     string
	Pattern string
	Value   string
}

func (e *PathValueError) Error() string {
	return fmt.Sprintf("catalog: path variable %q value does not match %s", e.Var, e.Pattern)
}

func newPathValueError(name string, resource []string, value string) *PathValueError {
	return &PathValueError{Var: name, Pattern: strings.Join(resource, "/"), Value: value}
}

// MatchTemplate handles match template.
func MatchTemplate(t *catgen.PathTemplate, path string, query url.Values) (map[string]string, bool) {
	vars, ok := matchTemplatePath(t, path)
	if !ok {
		return nil, false
	}
	for _, q := range t.Query {
		if query == nil || !containsValue(query[q.Name], q.Value) {
			return nil, false
		}
	}
	return vars, true
}

func matchTemplatePath(t *catgen.PathTemplate, path string) (map[string]string, bool) {
	if t == nil || t.Pattern == nil {
		return nil, false
	}
	m := t.Pattern.FindStringSubmatch(path)
	if m == nil {
		return matchTrailingResourceName(t, path)
	}
	vars := make(map[string]string, len(m)-1)
	for i, name := range t.Pattern.SubexpNames() {
		if i == 0 || name == "" {
			continue
		}
		value, err := url.PathUnescape(m[i])
		if err != nil || hasDotSegment(value) {
			return nil, false
		}
		vars[name] = value
	}
	return vars, true
}

func hasDotSegment(value string) bool {
	for _, part := range strings.Split(value, "/") {
		if part == "." || part == ".." {
			return true
		}
	}
	return false
}

func matchTrailingResourceName(t *catgen.PathTemplate, path string) (map[string]string, bool) {
	n := len(t.Segments)
	if n == 0 {
		return nil, false
	}
	last := t.Segments[n-1]
	if last.Kind != catgen.PathSegmentKindSimple || !strings.HasPrefix(last.Suffix, ":") {
		return nil, false
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(parts) <= n {
		return nil, false
	}
	vars := make(map[string]string, n)
	for i, seg := range t.Segments[:n-1] {
		switch seg.Kind {
		case catgen.PathSegmentKindLiteral:
			if parts[i] != seg.Literal {
				return nil, false
			}
		case catgen.PathSegmentKindSimple:
			value, ok := segmentValue(parts[i], seg.Prefix, seg.Suffix)
			if !ok {
				return nil, false
			}
			vars[seg.Var] = value
		default:
			return nil, false
		}
	}
	name := parts[n-1:]
	tail := name[len(name)-1]
	if !strings.HasSuffix(tail, last.Suffix) {
		return nil, false
	}
	name[len(name)-1] = strings.TrimSuffix(tail, last.Suffix)
	if !strings.HasPrefix(name[0], last.Prefix) {
		return nil, false
	}
	name[0] = strings.TrimPrefix(name[0], last.Prefix)
	for i, part := range name {
		decoded, err := url.PathUnescape(part)
		if err != nil || decoded == "" || decoded == "." || decoded == ".." || strings.ContainsAny(decoded, "/:") {
			return nil, false
		}
		name[i] = decoded
	}
	vars[last.Var] = strings.Join(name, "/")
	return vars, true
}

func segmentValue(part, prefix, suffix string) (string, bool) {
	if !strings.HasPrefix(part, prefix) || !strings.HasSuffix(part, suffix) || len(part) <= len(prefix)+len(suffix) {
		return "", false
	}
	value, err := url.PathUnescape(part[len(prefix) : len(part)-len(suffix)])
	if err != nil || value == "" || strings.Contains(value, "/") {
		return "", false
	}
	return value, true
}

func containsValue(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

// MatchEndpoint handles match endpoint.
func MatchEndpoint(ep *catgen.Endpoint, path string, query url.Values) (vars map[string]string, stream bool, ok bool) {
	if st := ep.Streaming.StreamTemplate; st != nil && len(st.Query) > 0 && samePathPattern(st, &ep.Template) {
		if vars, ok := MatchTemplate(st, path, query); ok {
			return vars, true, true
		}
	}
	if vars, ok := MatchTemplate(&ep.Template, path, query); ok {
		return vars, false, true
	}
	if vars, ok := matchTemplatePath(ep.Streaming.StreamTemplate, path); ok {
		return vars, true, true
	}
	return nil, false, false
}

func samePathPattern(a, b *catgen.PathTemplate) bool {
	return a.Pattern != nil && b.Pattern != nil && a.Pattern.String() == b.Pattern.String()
}

// TemplateFor handles template for.
func TemplateFor(ep *catgen.Endpoint, stream bool) *catgen.PathTemplate {
	if stream && ep.Streaming.Mode == catgen.StreamingModePath && ep.Streaming.StreamTemplate != nil {
		return ep.Streaming.StreamTemplate
	}
	return &ep.Template
}

// RenderPath handles render path.
func RenderPath(t *catgen.PathTemplate, values map[string]string) (path, query string, err error) {
	var b strings.Builder
	for _, seg := range t.Segments {
		b.WriteByte('/')
		switch seg.Kind {
		case catgen.PathSegmentKindLiteral:
			b.WriteString(seg.Literal)
		case catgen.PathSegmentKindSimple:
			value, ok := values[seg.Var]
			if !ok || value == "" {
				return "", "", fmt.Errorf("catalog: path variable %q has no value", seg.Var)
			}
			b.WriteString(seg.Prefix)
			b.WriteString(url.PathEscape(value))
			b.WriteString(seg.Suffix)
		case catgen.PathSegmentKindResource:
			value, ok := values[seg.Var]
			if !ok || value == "" {
				return "", "", fmt.Errorf("catalog: path variable %q has no value", seg.Var)
			}
			if !resourceValueMatches(seg.Resource, value) {
				return "", "", newPathValueError(seg.Var, seg.Resource, value)
			}
			for i, part := range strings.Split(value, "/") {
				if i > 0 {
					b.WriteByte('/')
				}
				b.WriteString(url.PathEscape(part))
			}
			b.WriteString(seg.Suffix)
		default:
			return "", "", fmt.Errorf("catalog: unknown path segment kind %q", seg.Kind)
		}
	}
	if len(t.Segments) == 0 {

		b.WriteByte('/')
	}
	q := make([]string, 0, len(t.Query))
	for _, p := range t.Query {
		q = append(q, url.QueryEscape(p.Name)+"="+url.QueryEscape(p.Value))
	}
	return b.String(), strings.Join(q, "&"), nil
}

var apiVersionSegment = regexp.MustCompile(`^v[0-9]+(?:[a-z]+[0-9]*)?$`)

// RenderURL handles render URL.
func RenderURL(base string, ep *catgen.Endpoint, values map[string]string, stream bool) (string, error) {
	baseURL, err := url.Parse(strings.TrimSpace(base))
	if err != nil {
		return "", fmt.Errorf("catalog: parse base URL: %w", err)
	}
	if baseURL.Scheme == "" || baseURL.Host == "" {
		return "", fmt.Errorf("catalog: base URL %q must include scheme and host", base)
	}
	path, query, err := RenderPath(TemplateFor(ep, stream), withDefaults(ep, values))
	if err != nil {
		return "", fmt.Errorf("catalog: endpoint %s: %w", ep.Key, err)
	}
	return joinBase(baseURL, foldVersion(baseURL, path), query), nil
}

func withDefaults(ep *catgen.Endpoint, values map[string]string) map[string]string {
	out := make(map[string]string, len(values)+len(ep.Parameters))
	for _, p := range ep.Parameters {
		if p.In != catgen.ParameterInPath {
			continue
		}
		if p.HasDefault {
			out[p.Name] = p.Default
		}
		if value, ok := fixedPathValue(ep, p.Name); ok {
			out[p.Name] = value
		}
	}
	for k, v := range values {
		out[k] = v
	}
	return out
}

// ModelPathParam handles model path param.
func ModelPathParam(ep *catgen.Endpoint) string {
	for _, p := range ep.Parameters {
		if p.In == catgen.ParameterInPath && p.ModelBinding {
			return p.Name
		}
	}
	return ""
}
