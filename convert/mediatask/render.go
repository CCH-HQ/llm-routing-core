// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

// RenderPath handles render path.
func RenderPath(ep *gen.Endpoint, params map[string]string, query url.Values) (string, error) {
	var b strings.Builder
	for _, seg := range ep.Template.Segments {
		b.WriteByte('/')
		switch seg.Kind {
		case gen.PathSegmentKindLiteral:
			b.WriteString(seg.Literal)
		case gen.PathSegmentKindSimple:
			value, ok := params[seg.Var]
			if !ok || value == "" {
				return "", fmt.Errorf("mediatask: endpoint %s needs path parameter %q", ep.Key, seg.Var)
			}
			b.WriteString(seg.Prefix)
			b.WriteString(url.PathEscape(value))
			b.WriteString(seg.Suffix)
		case gen.PathSegmentKindResource:
			value, ok := params[seg.Var]
			if !ok || value == "" {
				return "", fmt.Errorf("mediatask: endpoint %s needs resource name %q", ep.Key, seg.Var)
			}
			parts := strings.Split(value, "/")
			if len(parts) != len(seg.Resource) {
				return "", fmt.Errorf("mediatask: resource name %q does not match the pattern of %s", value, ep.Key)
			}
			for i, part := range parts {
				if part == "" {
					return "", fmt.Errorf("mediatask: resource name %q has an empty segment", value)
				}
				if seg.Resource[i] != "*" && seg.Resource[i] != part {
					return "", fmt.Errorf("mediatask: resource name %q does not match the pattern of %s", value, ep.Key)
				}
				parts[i] = url.PathEscape(part)
			}
			b.WriteString(strings.Join(parts, "/"))
			b.WriteString(seg.Suffix)
		default:
			return "", fmt.Errorf("mediatask: endpoint %s has an unknown path segment kind %q", ep.Key, seg.Kind)
		}
	}
	if len(ep.Template.Segments) == 0 {

		b.WriteByte('/')
	}
	values := url.Values{}
	for _, q := range ep.Template.Query {
		values.Add(q.Name, q.Value)
	}
	for name, vs := range query {
		for _, v := range vs {
			values.Add(name, v)
		}
	}
	if encoded := values.Encode(); encoded != "" {
		b.WriteByte('?')
		b.WriteString(encoded)
	}
	return b.String(), nil
}
