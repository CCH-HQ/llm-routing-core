// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

const MaxPathOverrideLength = 512

var (
	ErrPathOverrideMissing     = errors.New("path override must set path or stream_path")
	ErrPathOverrideStream      = errors.New("stream_path cannot be overridden")
	ErrPathOverridePlaceholder = errors.New("unsupported path placeholder")
)

type PathOverride struct {
	Path       string `json:"path,omitempty"`
	StreamPath string `json:"stream_path,omitempty"`
}

type PathOverrides map[string]PathOverride

// For handles for.
func (o PathOverrides) For(ep *catgen.Endpoint) (PathOverride, bool) {
	if override, ok := o[ep.Key]; ok {
		return override, true
	}
	for id, override := range o {
		if found, ok := EndpointByID(id); ok && found == ep {
			return override, true
		}
	}
	return PathOverride{}, false
}

func templateVar(ep *catgen.Endpoint, name string) (catgen.PathSegment, bool) {
	for _, t := range []*catgen.PathTemplate{&ep.Template, ep.Streaming.StreamTemplate} {
		if t == nil {
			continue
		}
		for _, seg := range t.Segments {
			if seg.Kind != catgen.PathSegmentKindLiteral && seg.Var == name {
				return seg, true
			}
		}
	}
	return catgen.PathSegment{}, false
}

// ValidatePathOverride validates validate path override invariants.
func ValidatePathOverride(ep *catgen.Endpoint, override PathOverride) error {
	if override.Path == "" && override.StreamPath == "" {
		return ErrPathOverrideMissing
	}
	if override.StreamPath != "" && ep.Streaming.StreamTemplate == nil {
		return fmt.Errorf("catalog endpoint %q has no stream path: %w", ep.Key, ErrPathOverrideStream)
	}
	for _, path := range []string{override.Path, override.StreamPath} {
		if path == "" {
			continue
		}
		if err := validateOverridePath(ep, path); err != nil {
			return fmt.Errorf("path override %q: %w", path, err)
		}
	}
	return nil
}

func validateOverridePath(ep *catgen.Endpoint, path string) error {
	if len(path) > MaxPathOverrideLength {
		return fmt.Errorf("must be at most %d bytes", MaxPathOverrideLength)
	}
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return errors.New("must start with a single /")
	}
	if strings.ContainsAny(path, " \t\r\n#\\") {
		return errors.New("must not contain whitespace, # or \\")
	}
	pathPart, query, _ := strings.Cut(path, "?")
	literal, err := substitutePlaceholders(pathPart, func(name string) (string, error) {
		if _, ok := templateVar(ep, name); !ok {
			return "", fmt.Errorf("uses path parameter {%s}, which catalog endpoint %q does not declare: %w", name, ep.Key, ErrPathOverridePlaceholder)
		}
		return "p", nil
	})
	if err != nil {
		return err
	}
	for _, segment := range strings.Split(literal, "/") {
		if segment == "." || segment == ".." {
			return errors.New("must not contain . or .. segments")
		}
	}
	if _, err := url.PathUnescape(literal); err != nil {
		return fmt.Errorf("invalid percent escape: %w", err)
	}
	if _, err := url.ParseQuery(query); err != nil {
		return fmt.Errorf("invalid query: %w", err)
	}
	return nil
}

func substitutePlaceholders(path string, value func(name string) (string, error)) (string, error) {
	var out strings.Builder
	for i := 0; i < len(path); {
		switch path[i] {
		case '}':
			return "", errors.New("has an unmatched }")
		case '{':
			end := strings.IndexByte(path[i+1:], '}')
			if end < 0 {
				return "", errors.New("has an unmatched {")
			}
			name, _, _ := strings.Cut(path[i+1:i+1+end], "=")
			v, err := value(strings.TrimSpace(name))
			if err != nil {
				return "", err
			}
			out.WriteString(v)
			i += end + 2
		default:
			out.WriteByte(path[i])
			i++
		}
	}
	return out.String(), nil
}

func renderVar(ep *catgen.Endpoint, name, value string) (string, error) {
	seg, ok := templateVar(ep, name)
	if !ok {
		return "", fmt.Errorf("catalog: endpoint %s has no path variable %q", ep.Key, name)
	}
	if value == "" {
		return "", fmt.Errorf("catalog: endpoint %s path variable %q has no value", ep.Key, name)
	}
	if seg.Kind != catgen.PathSegmentKindResource {
		return url.PathEscape(value), nil
	}
	if !resourceValueMatches(seg.Resource, value) {
		return "", newPathValueError(name, seg.Resource, value)
	}
	parts := strings.Split(value, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/"), nil
}

func resourceValueMatches(pattern []string, value string) bool {
	parts := strings.Split(value, "/")
	if len(parts) != len(pattern) {
		return false
	}
	for i, part := range parts {
		want := pattern[i]
		if (want == "*" && (part == "" || strings.Contains(part, ":"))) || (want != "*" && part != want) {
			return false
		}
	}
	return true
}

func ResourcePathAddressable(ep *catgen.Endpoint, values map[string]string) bool {
	model := ModelPathParam(ep)
	for _, t := range []*catgen.PathTemplate{&ep.Template, ep.Streaming.StreamTemplate} {
		if t == nil {
			continue
		}
		for _, seg := range t.Segments {
			if seg.Kind != catgen.PathSegmentKindResource || seg.Var == model || seg.Var == "model" {
				continue
			}
			if value := values[seg.Var]; value != "" && !resourceValueMatches(seg.Resource, value) {
				return false
			}
		}
	}
	return true
}

// RenderEndpointURL handles render endpoint URL.
func RenderEndpointURL(base string, ep *catgen.Endpoint, overrides PathOverrides, values map[string]string, stream bool) (string, error) {
	override, ok := overrides.For(ep)
	path := override.Path
	if stream && ep.Streaming.Mode == catgen.StreamingModePath && ep.Streaming.StreamTemplate != nil {
		if override.StreamPath != "" {
			path = override.StreamPath
		} else if override.Path != "" {
			if derived, derivedOK := deriveStreamOverridePath(override.Path); derivedOK {
				path = derived
			} else {
				path = ""
			}
		} else {
			path = ""
		}
	}
	if !ok || path == "" {
		return RenderURL(base, ep, values, stream)
	}
	baseURL, err := url.Parse(strings.TrimSpace(base))
	if err != nil {
		return "", fmt.Errorf("catalog: parse base URL: %w", err)
	}
	if baseURL.Scheme == "" || baseURL.Host == "" {
		return "", fmt.Errorf("catalog: base URL %q must include scheme and host", base)
	}
	vals := withDefaults(ep, values)
	pathPart, query, _ := strings.Cut(path, "?")
	rendered, err := substitutePlaceholders(pathPart, func(name string) (string, error) {
		return renderVar(ep, name, vals[name])
	})
	if err != nil {
		return "", fmt.Errorf("catalog: endpoint %s path override: %w", ep.Key, err)
	}
	return joinBase(baseURL, rendered, query), nil
}

func deriveStreamOverridePath(rawPath string) (string, bool) {
	pathPart, rawQuery, _ := strings.Cut(rawPath, "?")
	switch {
	case strings.HasSuffix(pathPart, ":generateContent"):
		derivedPath := strings.TrimSuffix(pathPart, ":generateContent") + ":streamGenerateContent"
		return ensureStreamAltSSE(derivedPath, rawQuery), true
	case strings.HasSuffix(pathPart, ":rawPredict"):
		derivedPath := strings.TrimSuffix(pathPart, ":rawPredict") + ":streamRawPredict"
		if rawQuery != "" {
			return derivedPath + "?" + rawQuery, true
		}
		return derivedPath, true
	case strings.HasSuffix(pathPart, "/converse"):
		derivedPath := strings.TrimSuffix(pathPart, "/converse") + "/converse-stream"
		if rawQuery != "" {
			return derivedPath + "?" + rawQuery, true
		}
		return derivedPath, true
	default:
		return "", false
	}
}

func ensureStreamAltSSE(pathPart, rawQuery string) string {
	if rawQuery == "" {
		return pathPart + "?alt=sse"
	}
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		return pathPart + "?" + rawQuery + "&alt=sse"
	}
	if q.Has("alt") {
		return pathPart + "?" + rawQuery
	}
	return pathPart + "?" + rawQuery + "&alt=sse"
}

// JoinBaseURL handles join base URL.
func JoinBaseURL(base, operationPath string) (string, error) {
	baseURL, err := url.Parse(strings.TrimSpace(base))
	if err != nil {
		return "", fmt.Errorf("catalog: parse base URL: %w", err)
	}
	if baseURL.Scheme == "" || baseURL.Host == "" {
		return "", fmt.Errorf("catalog: base URL %q must include scheme and host", base)
	}
	path, query, _ := strings.Cut(strings.TrimSpace(operationPath), "?")
	return joinBase(baseURL, foldPathPrefix(baseURL, path), query), nil
}

// IsAPIVersionSegment reports whether the condition for is API version segment holds.
func IsAPIVersionSegment(segment string) bool {
	return apiVersionSegment.MatchString(segment)
}

func splitNonEmptySegments(p string) []string {
	trimmed := strings.Trim(p, "/")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "/")
}

func foldPathPrefix(baseURL *url.URL, path string) string {
	baseSegs := splitNonEmptySegments(baseURL.EscapedPath())
	if len(baseSegs) == 0 {
		return path
	}
	pathSegs := splitNonEmptySegments(path)
	if len(pathSegs) == 0 {
		return path
	}
	// Longest contiguous suffix of baseURL.Path matching a prefix of operationPath.
	for k := min(len(baseSegs), len(pathSegs)); k >= 1; k-- {
		matched := true
		for i := range k {
			if baseSegs[len(baseSegs)-k+i] != pathSegs[i] {
				matched = false
				break
			}
		}
		if matched {
			rest := pathSegs[k:]
			if len(rest) == 0 {
				return ""
			}
			return "/" + strings.Join(rest, "/")
		}
	}
	// Fallback: fold differing API version segment (e.g., base=/api/v4 + op=/v1/...).
	if IsAPIVersionSegment(baseSegs[len(baseSegs)-1]) && IsAPIVersionSegment(pathSegs[0]) {
		rest := pathSegs[1:]
		if len(rest) == 0 {
			return ""
		}
		return "/" + strings.Join(rest, "/")
	}
	return path
}

func joinBase(baseURL *url.URL, path, query string) string {
	out := baseURL.Scheme + "://" + baseURL.Host + strings.TrimRight(baseURL.EscapedPath(), "/")
	if suffix := strings.TrimLeft(path, "/"); suffix != "" {
		out += "/" + suffix
	}
	queries := make([]string, 0, 2)
	if baseURL.RawQuery != "" {
		queries = append(queries, baseURL.RawQuery)
	}
	if query != "" {
		queries = append(queries, query)
	}
	if len(queries) > 0 {
		out += "?" + strings.Join(queries, "&")
	}
	return out
}
