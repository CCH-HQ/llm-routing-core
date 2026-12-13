// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"mime"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

type RewriteTarget struct {
	Body        []byte
	ContentType string
	PathVars    map[string]string
	Query       url.Values
}

// ModelRedirect handles model redirect.
func ModelRedirect(ep *catgen.Endpoint) *catgen.InPlaceRewrite {
	return InPlaceRewrite(ep, catgen.InPlaceRewriteIDModelRedirect)
}

// InPlaceRewrite handles in place rewrite.
func InPlaceRewrite(ep *catgen.Endpoint, id catgen.InPlaceRewriteID) *catgen.InPlaceRewrite {
	if ep == nil {
		return nil
	}
	for i := range ep.InPlaceRewrites {
		if ep.InPlaceRewrites[i].ID == id {
			return &ep.InPlaceRewrites[i]
		}
	}
	return nil
}

// RewritePaths handles rewrite paths.
func RewritePaths(rw *catgen.InPlaceRewrite) []string {
	if rw.Path != nil {
		return []string{rw.Path.Path}
	}
	if rw.Param != "" {
		return []string{rw.Param}
	}
	out := make([]string, len(rw.Paths))
	for i, p := range rw.Paths {
		out[i] = p.Path
	}
	return out
}

// ModelValue handles model value.
func ModelValue(rw *catgen.InPlaceRewrite, model string) any {
	if rw.Value == catgen.InPlaceRewriteValueUpstreamModelList {
		return []string{model}
	}
	return model
}

func BodyCarriedInForm(ep *catgen.Endpoint, contentType string) bool {
	if ep == nil || ep.RequestBodyKind != catgen.EndpointRequestBodyKindJSONOrMultipart {
		return false
	}
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(contentType)), "multipart/")
}

// ApplyModelRedirect handles apply model redirect.
func ApplyModelRedirect(ep *catgen.Endpoint, in RewriteTarget, model string) (out RewriteTarget, changed bool, err error) {
	rw := ModelRedirect(ep)
	if rw == nil {
		return in, false, nil
	}
	out = in
	target := rw.Target
	if target == catgen.InPlaceRewriteTargetBody && rw.Path != nil && BodyCarriedInForm(ep, in.ContentType) {
		target = catgen.InPlaceRewriteTargetForm
	}
	switch target {
	case catgen.InPlaceRewriteTargetBody:
		if rw.Path == nil {
			return in, false, fmt.Errorf("catalog: endpoint %s body rewrite has no path", ep.Key)
		}
		path, value := rw.Path.GJSON, ModelValue(rw, model)
		if current := gjson.GetBytes(in.Body, path); rw.Value == catgen.InPlaceRewriteValueUpstreamModelList && current.IsArray() && len(current.Array()) > 0 {
			index := 0
			for i, element := range current.Array() {
				if element.Type != gjson.Null {
					index = i
					break
				}
			}
			path, value = path+"."+strconv.Itoa(index), model
		}
		body, err := sjson.SetBytes(in.Body, path, value)
		if err != nil {
			return in, false, fmt.Errorf("catalog: endpoint %s rewrite %s: %w", ep.Key, rw.Path.Path, err)
		}
		out.Body = body
	case catgen.InPlaceRewriteTargetForm:
		field := rw.Param
		if rw.Path != nil {
			field = UnescapeName(rw.Path.Path)
		}
		body, err := SetFormField(in.Body, in.ContentType, field, model)
		if err != nil {
			return in, false, fmt.Errorf("catalog: endpoint %s rewrite form field %s: %w", ep.Key, field, err)
		}
		out.Body = body
	case catgen.InPlaceRewriteTargetPathParam:
		vars := make(map[string]string, len(in.PathVars)+1)
		for k, v := range in.PathVars {
			vars[k] = v
		}
		vars[rw.Param] = model
		out.PathVars = vars
	case catgen.InPlaceRewriteTargetQuery:
		q := url.Values{}
		for k, v := range in.Query {
			q[k] = append([]string(nil), v...)
		}
		q.Set(rw.Param, model)
		out.Query = q
	default:
		return in, false, fmt.Errorf("catalog: endpoint %s rewrite target %q", ep.Key, rw.Target)
	}
	return out, true, nil
}

// ErrMalformedMultipart indicates malformed multipart.
var ErrMalformedMultipart = errors.New("catalog: malformed multipart body")

var formNameEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`)

// SetFormField handles set form field.
func SetFormField(body []byte, contentType, field, value string) ([]byte, error) {
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return nil, fmt.Errorf("parse content type: %w", err)
	}
	boundary := params["boundary"]
	if boundary == "" {
		return nil, errors.New("multipart content type has no boundary")
	}
	delim := []byte("--" + boundary)

	pos := 0
	for {
		idx := indexDelimiter(body, delim, pos)
		if idx < 0 {
			return nil, fmt.Errorf("%w: missing closing boundary", ErrMalformedMultipart)
		}
		lineEnd := idx + len(delim)
		if bytes.HasPrefix(body[lineEnd:], []byte("--")) {

			part := "--" + boundary + "\r\nContent-Disposition: form-data; name=\"" + formNameEscaper.Replace(field) + "\"\r\n\r\n" + value + "\r\n"
			out := make([]byte, 0, len(body)+len(part))
			out = append(out, body[:idx]...)
			out = append(out, part...)
			out = append(out, body[idx:]...)
			return out, nil
		}
		headerStart := bytes.Index(body[lineEnd:], []byte("\r\n"))
		if headerStart < 0 {
			return nil, ErrMalformedMultipart
		}
		headerStart += lineEnd + 2
		var contentStart int
		if bytes.HasPrefix(body[headerStart:], []byte("\r\n")) {

			contentStart = headerStart + 2
		} else {
			headerEnd := bytes.Index(body[headerStart:], []byte("\r\n\r\n"))
			if headerEnd < 0 {
				return nil, fmt.Errorf("%w: incomplete part header", ErrMalformedMultipart)
			}
			contentStart = headerStart + headerEnd + 4
		}
		next := indexDelimiter(body, delim, contentStart)
		if next < 0 {
			return nil, fmt.Errorf("%w: missing closing boundary", ErrMalformedMultipart)
		}
		contentEnd := next - 2
		if contentEnd < contentStart {
			contentEnd = contentStart
		}
		hdr, err := textproto.NewReader(bufio.NewReader(bytes.NewReader(body[headerStart:contentStart]))).ReadMIMEHeader()
		if err != nil && len(hdr) == 0 {
			return nil, fmt.Errorf("parse multipart part header: %w", err)
		}
		if name, isFile := formPartName(hdr); name == field && !isFile {
			out := make([]byte, 0, len(body)-(contentEnd-contentStart)+len(value))
			out = append(out, body[:contentStart]...)
			out = append(out, value...)
			out = append(out, body[contentEnd:]...)
			return out, nil
		}
		pos = next
	}
}

func indexDelimiter(body, delim []byte, from int) int {
	for from <= len(body) {
		i := bytes.Index(body[from:], delim)
		if i < 0 {
			return -1
		}
		at := from + i
		if at == 0 || (at >= 2 && body[at-2] == '\r' && body[at-1] == '\n') {
			return at
		}
		from = at + 1
	}
	return -1
}

func formPartName(h textproto.MIMEHeader) (string, bool) {
	_, params, err := mime.ParseMediaType(h.Get("Content-Disposition"))
	if err != nil {
		return "", false
	}
	_, isFile := params["filename"]
	return params["name"], isFile
}
