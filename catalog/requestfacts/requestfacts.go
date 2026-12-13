// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package requestfacts extracts normalized routing and admission facts from raw inbound requests without full payload deserialization.
package requestfacts

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/big"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/catalog/jsonfacts"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
)

type Prober func(ctx context.Context, data []byte) (int64, error)

type Request struct {
	Endpoint    *catgen.Endpoint
	ContentType string
	Body        []byte

	Doc *jsondoc.Doc

	Matches    *BodyMatches
	BodyStream io.Reader
	PathVars   map[string]string
	Query      url.Values
	Header     http.Header
}

type Options struct {
	MeasureMedia bool

	Prober Prober

	MaxFieldBytes int64

	MaxProbeBytes int64
}

type File struct {
	Field    string
	Filename string
	MIME     string
	Bytes    int64
	SHA256   string

	DurationMillis int64
	HasDuration    bool

	ProbeErr error
}

type Result struct {
	Facts catalog.Facts

	Form map[string][]string

	Files []File

	Stream bool
}

var (
	ErrFieldTooLarge    = errors.New("requestfacts: multipart field exceeds the size limit")
	ErrUnsupportedMode  = errors.New("requestfacts: extract mode does not apply to the feature source")
	ErrNoProber         = errors.New("requestfacts: media duration requested without a prober")
	ErrMalformedRequest = errors.New("requestfacts: malformed request body")
)

type FieldTypeError struct {
	Path string

	Want catgen.RequestFeatureValueType
	Got  string
}

func (e *FieldTypeError) Error() string {
	return fmt.Sprintf("requestfacts: %s must be %s, got %s", e.Path, valueTypeText[e.Want], e.Got)
}

var valueTypeText = map[catgen.RequestFeatureValueType]string{
	catgen.RequestFeatureValueTypeString:         "a string",
	catgen.RequestFeatureValueTypeInteger:        "an integer",
	catgen.RequestFeatureValueTypeNumber:         "a number",
	catgen.RequestFeatureValueTypeBoolean:        "a boolean",
	catgen.RequestFeatureValueTypeArray:          "an array",
	catgen.RequestFeatureValueTypeObject:         "an object",
	catgen.RequestFeatureValueTypeStringOrObject: "a string or an object",
	catgen.RequestFeatureValueTypeStringOrArray:  "a string or an array",
	catgen.RequestFeatureValueTypeStringMap:      "an object of strings",
}

func (e *FieldTypeError) Is(target error) bool { return target == ErrMalformedRequest }

type FieldValueError struct {
	Path    string
	Value   string
	Allowed []string
}

func (e *FieldValueError) Error() string {
	return fmt.Sprintf("requestfacts: %s must be one of %s, got %s", e.Path, strings.Join(e.Allowed, ", "), e.Value)
}

func (e *FieldValueError) Is(target error) bool { return target == ErrMalformedRequest }

// FieldProblem handles field problem.
func FieldProblem(err error) (path, text string, ok bool) {
	var te *FieldTypeError
	if errors.As(err, &te) {
		return te.Path, fmt.Sprintf("%s must be %s, got %s", te.Path, valueTypeText[te.Want], te.Got), true
	}
	var ve *FieldValueError
	if errors.As(err, &ve) {
		return ve.Path, fmt.Sprintf("%s must be one of %s", ve.Path, strings.Join(ve.Allowed, ", ")), true
	}
	var me *jsonfacts.MixedDuplicateError
	if errors.As(err, &me) {
		return me.Path, fmt.Sprintf("duplicate member %s has values of different types (%s)", me.Path, strings.Join(me.Kinds, ", ")), true
	}
	return "", "", false
}

func readsBodyMembers(ep *catgen.Endpoint) bool {
	for i := range ep.RequestFeatures {
		if f := &ep.RequestFeatures[i]; f.Source == catgen.RequestFeatureSourceBody && f.ValueType != "" {
			return true
		}
	}
	return false
}

func checkValueType(f *catgen.RequestFeature, paths *BodyMatches) error {
	if f.ValueType == "" || !paths.root.Exists() {
		return nil
	}
	for _, p := range f.Paths {
		matches, err := paths.of(p)
		if err != nil {
			return err
		}
		for _, m := range matches {
			if m.Kind() == jsondoc.Null || valueHasType(m, f.ValueType) {
				continue
			}
			if f.ValueType == catgen.RequestFeatureValueTypeStringMap && m.IsObject() {

				for key, member := range m.Members() {
					if member.Kind() != jsondoc.String && member.Kind() != jsondoc.Null {
						return &FieldTypeError{Path: p.Path + "." + key, Want: catgen.RequestFeatureValueTypeString, Got: jsonKind(member)}
					}
				}
			}
			got := jsonKind(m)
			if f.ValueType == catgen.RequestFeatureValueTypeInteger && m.Kind() == jsondoc.Number {

				got = "a number with a fractional part"
				if r, ok := new(big.Rat).SetString(string(m.Raw())); ok && r.IsInt() {
					got = "a number outside the 64-bit integer range"
				}
			}
			return &FieldTypeError{Path: p.Path, Want: f.ValueType, Got: got}
		}
	}
	return nil
}

func checkStringElements(f *catgen.RequestFeature, paths *BodyMatches) error {
	for _, p := range f.Paths {
		matches, err := paths.of(p)
		if err != nil {
			return err
		}
		for _, m := range matches {
			for item := range m.Elements() {
				if item.Kind() != jsondoc.String && item.Kind() != jsondoc.Null {
					return &FieldTypeError{Path: p.Path + "[]", Want: catgen.RequestFeatureValueTypeString, Got: jsonKind(item)}
				}
			}
		}
	}
	return nil
}

func valueHasType(v jsondoc.Value, want catgen.RequestFeatureValueType) bool {
	switch want {
	case catgen.RequestFeatureValueTypeString:
		return v.IsString()
	case catgen.RequestFeatureValueTypeInteger:

		if v.Kind() != jsondoc.Number {
			return false
		}
		r, ok := new(big.Rat).SetString(string(v.Raw()))
		return ok && r.IsInt() && r.Num().IsInt64()
	case catgen.RequestFeatureValueTypeNumber:
		return v.Kind() == jsondoc.Number
	case catgen.RequestFeatureValueTypeBoolean:
		return v.Kind() == jsondoc.True || v.Kind() == jsondoc.False
	case catgen.RequestFeatureValueTypeArray:
		return v.IsArray()
	case catgen.RequestFeatureValueTypeObject:
		return v.IsObject()
	case catgen.RequestFeatureValueTypeStringOrObject:
		return v.IsString() || v.IsObject()
	case catgen.RequestFeatureValueTypeStringOrArray:
		return v.IsString() || v.IsArray()
	case catgen.RequestFeatureValueTypeStringMap:
		if !v.IsObject() {
			return false
		}
		for _, member := range v.Members() {
			if member.Kind() != jsondoc.String && member.Kind() != jsondoc.Null {
				return false
			}
		}
		return true
	}
	return false
}

func jsonKind(v jsondoc.Value) string {
	switch v.Kind() {
	case jsondoc.String:
		return "a string"
	case jsondoc.Number:
		return "a number"
	case jsondoc.True, jsondoc.False:
		return "a boolean"
	case jsondoc.Array:
		return "an array"
	case jsondoc.Object:
		return "an object"
	}
	return "null"
}

const (
	defaultMaxFieldBytes = 1 << 20
	defaultMaxProbeBytes = 64 << 20
)

func jsonBodyDoc(req Request) *jsondoc.Doc {
	if req.Doc != nil {
		return req.Doc
	}
	idx := jsondoc.Scan(req.Body)
	if !idx.Valid() {
		return nil
	}
	return jsondoc.NewIndexed(req.Body, idx)
}

// Extract handles extract.
func Extract(ctx context.Context, req Request, opt Options) (Result, error) {
	ep := req.Endpoint
	if opt.MaxFieldBytes <= 0 {
		opt.MaxFieldBytes = defaultMaxFieldBytes
	}
	if opt.MaxProbeBytes <= 0 {
		opt.MaxProbeBytes = defaultMaxProbeBytes
	}
	out := Result{Facts: catalog.Facts{}}
	isMultipart := strings.HasPrefix(strings.ToLower(strings.TrimSpace(req.ContentType)), "multipart/")
	if isMultipart {
		if err := readMultipart(ctx, req, opt, &out); err != nil {
			return Result{}, err
		}
	}
	var doc gjson.Result

	var shapes jsondoc.Value
	var paths *BodyMatches

	var bodyDoc *jsondoc.Doc
	if !isMultipart {
		bodyDoc = jsonBodyDoc(req)
	}

	byteBody := ep.RequestBodyKind == catgen.EndpointRequestBodyKindBinary || ep.RequestBodyKind == catgen.EndpointRequestBodyKindOptionalBinary
	binaryBody := !isMultipart && byteBody && bodyDoc == nil
	if binaryBody {
		if err := measureBinaryBody(ctx, req, opt, &out); err != nil {
			return Result{}, err
		}
	} else if !isMultipart && len(req.Body) > 0 {
		if bodyDoc == nil {
			return Result{}, fmt.Errorf("%w: body is not JSON", ErrMalformedRequest)
		}

		body := req.Body
		shapes = bodyDoc.Root()
		paths = req.Matches
		if bodyDoc.Index().Duplicate() {
			deduped, err := jsonfacts.RewriteLastOccurrences(req.Body)
			if err != nil {
				return Result{}, fmt.Errorf("%w: %w", ErrMalformedRequest, err)
			}
			body, shapes, paths = deduped, jsondoc.NewTrusted(deduped).Root(), nil
		}
		doc = gjson.Parse(jsonview.Of(body))
		if !doc.IsObject() && readsBodyMembers(ep) {
			return Result{}, fmt.Errorf("%w: body is not a JSON object", ErrMalformedRequest)
		}
	}
	if paths == nil {

		paths = NewBodyMatches(ep, catgen.RequestFeatureSourceBody, shapes)
		jsondoc.Walk(shapes, paths)
	}

	src := catalog.NewDocOn(doc, shapes)

	formCarried := catalog.BodyCarriedInForm(ep, req.ContentType)

	var modelScoped struct {
		feature *catgen.RequestFeature
		value   *FieldValueError
	}
	for i := range ep.RequestFeatures {
		f := &ep.RequestFeatures[i]
		if binaryBody && f.Source == catgen.RequestFeatureSourceBody {
			if v, ok := fromBinaryBody(f, &out); ok {
				out.Facts[f.Feature] = v
			}
			continue
		}
		if byteBody && f.Source == catgen.RequestFeatureSourceBody && fileFeature(f) {

			continue
		}
		if !isMultipart && f.Source == catgen.RequestFeatureSourceBody && fileFeature(f) {

			v, ok, err := fromBase64Field(ctx, f, src, opt)
			if err != nil {
				return Result{}, fmt.Errorf("requestfacts: endpoint %s feature %s: %w", ep.Key, f.Feature, err)
			}
			if ok {
				out.Facts[f.Feature] = v
			}
			continue
		}
		var v gjson.Result
		var ok bool
		var err error
		if formCarried && f.Source == catgen.RequestFeatureSourceBody {

			v, ok, err = fromForm(f, &out)
		} else {
			v, ok, err = extractFeature(f, req, src, paths, &out)
		}
		var ve *FieldValueError
		if err != nil && len(f.ModelValues) > 0 && errors.As(err, &ve) {
			if modelScoped.value == nil {
				modelScoped.feature, modelScoped.value = f, ve
			}
			continue
		}
		if err != nil {
			return Result{}, fmt.Errorf("requestfacts: endpoint %s feature %s: %w", ep.Key, f.Feature, err)
		}
		if !ok {
			continue
		}

		if prev, seen := out.Facts[f.Feature]; seen && prev.Type == gjson.True && (v.Type == gjson.True || v.Type == gjson.False) {
			continue
		}
		out.Facts[f.Feature] = v
	}
	if f, ve := modelScoped.feature, modelScoped.value; ve != nil {
		ve.Allowed = valuesForModel(f, out.Facts[catgen.RequestFeatureFeatureModel].String())
		return Result{}, fmt.Errorf("requestfacts: endpoint %s feature %s: %w", ep.Key, f.Feature, ve)
	}
	if err := checkModelValues(ep, out.Facts); err != nil {
		return Result{}, err
	}
	out.Stream = streamSelected(ep, src, out.Form, req.Header, formCarried)
	return out, nil
}

func checkModelValues(ep *catgen.Endpoint, facts catalog.Facts) error {
	model := facts[catgen.RequestFeatureFeatureModel].String()
	for i := range ep.RequestFeatures {
		f := &ep.RequestFeatures[i]
		v, ok := facts[f.Feature]
		if len(f.ModelValues) == 0 || !ok || v.Type != gjson.String {
			continue
		}
		for _, mv := range f.ModelValues {
			if valueListed(v.Str, []string{mv.Value}) && !modelAccepts(model, mv.Models) {
				return fmt.Errorf("requestfacts: endpoint %s feature %s: %w", ep.Key, f.Feature,
					&FieldValueError{Path: f.Paths[0].Path, Value: v.Raw, Allowed: valuesForModel(f, model)})
			}
		}
	}
	return nil
}

func valuesForModel(f *catgen.RequestFeature, model string) []string {
	out := make([]string, 0, len(f.Values))
	for _, value := range f.Values {
		available := true
		for _, mv := range f.ModelValues {
			if strings.EqualFold(mv.Value, value) && !modelAccepts(model, mv.Models) {
				available = false
			}
		}
		if available {
			out = append(out, value)
		}
	}
	return out
}

var vendorModelForm = regexp.MustCompile(`(-\d{8})?(-v\d+(:\d+)?)?(@.*)?$`)

func modelAccepts(model string, ids []string) bool {
	name := strings.ToLower(strings.TrimSpace(model))
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		name = name[i+1:]
	}
	name = vendorModelForm.ReplaceAllString(name, "")
	for _, id := range ids {
		if name == strings.ToLower(id) {
			return true
		}
	}
	return false
}

func streamSelected(ep *catgen.Endpoint, doc catalog.Source, form map[string][]string, header http.Header, formCarried bool) bool {
	s := &ep.Streaming
	if s.Mode == catgen.StreamingModeAlways {
		return true
	}
	if s.Mode != catgen.StreamingModeBodyFlag {
		return false
	}
	if formCarried && s.FlagIn != catgen.StreamingFlagInForm && s.FlagIn != catgen.StreamingFlagInHeader {
		return formStreamFlag(s, form)
	}
	return StreamFlag(s, doc, form, header)
}

func formStreamFlag(s *catgen.Streaming, form map[string][]string) bool {
	if s.FlagPath == nil {
		return false
	}
	values := form[catalog.UnescapeName(s.FlagPath.Path)]
	if len(values) == 0 {
		return false
	}
	want := "true"
	if s.FlagEquals != nil {
		want = gjson.ParseBytes(s.FlagEquals).String()
	}
	return strings.EqualFold(strings.TrimSpace(values[0]), want)
}

func StreamFlag(s *catgen.Streaming, doc catalog.Source, form map[string][]string, header http.Header) bool {
	if s.FlagPath == nil {
		return false
	}
	var v gjson.Result
	switch s.FlagIn {
	case catgen.StreamingFlagInForm:
		values := form[catalog.UnescapeName(s.FlagPath.Path)]
		if len(values) == 0 {
			return false
		}
		v = catalog.FactString(values[0])
	case catgen.StreamingFlagInHeader:
		value := header.Get(catalog.UnescapeName(s.FlagPath.Path))
		if value == "" {
			return false
		}
		v = catalog.FactString(value)
	default:
		v, _ = catalog.First(doc, *s.FlagPath)
	}
	if s.FlagEquals == nil {
		return catalog.Truthy(v)
	}
	want := gjson.ParseBytes(s.FlagEquals)
	if want.Type == gjson.String || s.FlagIn == catgen.StreamingFlagInForm || s.FlagIn == catgen.StreamingFlagInHeader {
		return v.Exists() && strings.EqualFold(v.String(), want.String())
	}
	return v.Exists() && v.Raw == want.Raw
}

func extractFeature(f *catgen.RequestFeature, req Request, doc *catalog.Doc, paths *BodyMatches, res *Result) (gjson.Result, bool, error) {
	switch f.Source {
	case catgen.RequestFeatureSourceBody:
		return fromBody(f, doc, paths)
	case catgen.RequestFeatureSourceForm:
		return fromForm(f, res)
	case catgen.RequestFeatureSourcePathParam:
		v, ok := req.PathVars[f.Param]
		return fromScalar(f, v, ok)
	case catgen.RequestFeatureSourceQuery:
		values, ok := req.Query[f.Param]
		v := ""
		if ok && len(values) > 0 {
			v = values[0]
		}
		return fromScalar(f, v, ok)
	case catgen.RequestFeatureSourceHeader:
		v := ""
		ok := false
		if req.Header != nil {
			if values := req.Header.Values(f.Param); len(values) > 0 {
				v, ok = values[0], true
			}
		}
		return fromScalar(f, v, ok)
	case catgen.RequestFeatureSourceFirstFrame:

		return gjson.Result{}, false, nil
	}
	return gjson.Result{}, false, fmt.Errorf("unknown source %q", f.Source)
}

func HasFirstFrameFeatures(ep *catgen.Endpoint) bool {
	for i := range ep.RequestFeatures {
		if ep.RequestFeatures[i].Source == catgen.RequestFeatureSourceFirstFrame {
			return true
		}
	}
	return false
}

// ExtractFirstFrame handles extract first frame.
func ExtractFirstFrame(ep *catgen.Endpoint, frame []byte) (catalog.Facts, error) {
	idx := jsondoc.Scan(frame)
	if !idx.Valid() {
		return nil, fmt.Errorf("%w: the first frame is not JSON", ErrMalformedRequest)
	}

	body, shapes := frame, jsondoc.NewIndexed(frame, idx).Root()
	if idx.Duplicate() {
		deduped, err := jsonfacts.RewriteLastOccurrences(frame)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrMalformedRequest, err)
		}
		body, shapes = deduped, jsondoc.NewTrusted(deduped).Root()
	}
	doc := catalog.NewDocOn(gjson.Parse(jsonview.Of(body)), shapes)
	paths := NewBodyMatches(ep, catgen.RequestFeatureSourceFirstFrame, shapes)
	jsondoc.Walk(shapes, paths)
	facts := catalog.Facts{}
	for i := range ep.RequestFeatures {
		f := &ep.RequestFeatures[i]
		if f.Source != catgen.RequestFeatureSourceFirstFrame {
			continue
		}
		v, ok, err := fromBody(f, doc, paths)
		if err != nil {
			return nil, fmt.Errorf("requestfacts: endpoint %s feature %s: %w", ep.Key, f.Feature, err)
		}
		if ok {
			facts[f.Feature] = v
		}
	}
	return facts, nil
}

func fromScalar(f *catgen.RequestFeature, v string, present bool) (gjson.Result, bool, error) {
	switch f.Extract {
	case catgen.RequestFeatureExtractValue:
		if !present || v == "" {
			return gjson.Result{}, false, nil
		}
		return catalog.FactString(v), true, nil
	case catgen.RequestFeatureExtractExists:
		return catalog.FactBool(present), true, nil
	case catgen.RequestFeatureExtractNonEmpty, catgen.RequestFeatureExtractTruthy:
		return catalog.FactBool(v != ""), true, nil
	case catgen.RequestFeatureExtractContains:

		return catalog.FactBool(present && valueListed(v, f.Values)), true, nil
	case catgen.RequestFeatureExtractCharCount, catgen.RequestFeatureExtractCharCountHanDouble:
		if !present {
			return gjson.Result{}, false, nil
		}
		n, _ := catalog.CharCount(f.Extract, v)
		return catalog.FactInt(n), true, nil
	}
	return gjson.Result{}, false, fmt.Errorf("%w: %s on %s", ErrUnsupportedMode, f.Extract, f.Source)
}

func fromMatches(f *catgen.RequestFeature, paths *BodyMatches) (gjson.Result, bool, error) {
	var n int64
	found := false
	for _, p := range f.Paths {
		matches, err := paths.of(p)
		if err != nil {
			return gjson.Result{}, false, err
		}
		for _, m := range matches {
			found = true
			switch f.Extract {
			case catgen.RequestFeatureExtractPresent:
				if m.Kind() != jsondoc.Null {
					return catalog.FactBool(true), true, nil
				}
			case catgen.RequestFeatureExtractExists:
				return catalog.FactBool(true), true, nil
			case catgen.RequestFeatureExtractNonEmpty:
				if catalog.NonEmptyView(m) {
					return catalog.FactBool(true), true, nil
				}
			case catgen.RequestFeatureExtractCount:
				if m.Kind() == jsondoc.Array {
					for range m.Elements() {
						n++
					}
				} else if m.Kind() != jsondoc.Null {
					n++
				}
			}
		}
	}
	if f.Extract != catgen.RequestFeatureExtractCount {
		return catalog.FactBool(false), true, nil
	}
	if !found {
		return gjson.Result{}, false, nil
	}
	return catalog.FactInt(n), true, nil
}

func validationOnly(f *catgen.RequestFeature) bool {
	return f.Feature == catgen.RequestFeatureFeatureContainers || f.Feature == catgen.RequestFeatureFeatureDiscriminators
}

func fromBody(f *catgen.RequestFeature, doc *catalog.Doc, paths *BodyMatches) (gjson.Result, bool, error) {
	if validationOnly(f) {
		return gjson.Result{}, false, checkValueType(f, paths)
	}
	if !doc.Exists() {
		switch f.Extract {
		case catgen.RequestFeatureExtractExists, catgen.RequestFeatureExtractNonEmpty, catgen.RequestFeatureExtractTruthy,
			catgen.RequestFeatureExtractPresent, catgen.RequestFeatureExtractContains, catgen.RequestFeatureExtractContainsOther:
			return catalog.FactBool(false), true, nil
		}
		return gjson.Result{}, false, nil
	}
	if err := checkValueType(f, paths); err != nil {
		return gjson.Result{}, false, err
	}
	switch f.Extract {
	case catgen.RequestFeatureExtractPresent, catgen.RequestFeatureExtractExists, catgen.RequestFeatureExtractNonEmpty, catgen.RequestFeatureExtractCount:
		return fromMatches(f, paths)
	case catgen.RequestFeatureExtractContains, catgen.RequestFeatureExtractContainsOther:
		other := f.Extract == catgen.RequestFeatureExtractContainsOther
		if err := checkStringElements(f, paths); err != nil {
			return gjson.Result{}, false, err
		}

		for _, p := range f.Paths {
			matches, err := paths.of(p)
			if err != nil {
				return gjson.Result{}, false, err
			}
			for _, m := range matches {
				if containsView(m, f.Values, other) {
					return catalog.FactBool(true), true, nil
				}
			}
		}
		return catalog.FactBool(false), true, nil
	case catgen.RequestFeatureExtractValue:
		for _, p := range f.Paths {
			v, ok := paths.first(doc, p)
			if ok && v.IsArray() {

				v, ok = firstElement(v)
			}
			if ok && v.Type != gjson.Null {
				if len(f.Values) > 0 {

					if v.Type == gjson.String && strings.TrimSpace(v.Str) == "" {
						return gjson.Result{}, false, nil
					}
					if v.Type != gjson.String || !valueListed(v.Str, f.Values) {
						return gjson.Result{}, false, &FieldValueError{Path: p.Path, Value: v.Raw, Allowed: f.Values}
					}
				}
				return v, true, nil
			}
		}
		return gjson.Result{}, false, nil
	case catgen.RequestFeatureExtractTruthy:
		for _, p := range f.Paths {
			if v, ok := paths.first(doc, p); ok && catalog.Truthy(v) {
				return catalog.FactBool(true), true, nil
			}
		}
		return catalog.FactBool(false), true, nil
	case catgen.RequestFeatureExtractKeyCount:

		var n int64
		found := false
		for _, p := range f.Paths {
			for _, m := range paths.all(doc, p) {
				if !m.IsObject() {
					continue
				}
				found = true
				m.ForEach(func(_, _ gjson.Result) bool {
					n++
					return true
				})
			}
		}
		if !found {
			return gjson.Result{}, false, nil
		}
		return catalog.FactInt(n), true, nil
	case catgen.RequestFeatureExtractCharCount, catgen.RequestFeatureExtractCharCountHanDouble:
		var n int64
		found := false
		for _, p := range f.Paths {
			for _, m := range paths.all(doc, p) {
				c, ok := charCount(f.Extract, m)
				if ok {
					n += c
					found = true
				}
			}
		}
		if !found {
			return gjson.Result{}, false, nil
		}
		return catalog.FactInt(n), true, nil
	}
	return gjson.Result{}, false, fmt.Errorf("%w: %s on %s", ErrUnsupportedMode, f.Extract, f.Source)
}

func valueListed(s string, values []string) bool {
	s = strings.TrimSpace(s)
	for _, v := range values {
		if prefix, ok := strings.CutSuffix(v, "*"); ok {
			if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
				return true
			}
			continue
		}
		if strings.EqualFold(s, v) {
			return true
		}
	}
	return false
}

func textListed(t jsondoc.Text, values []string) bool {
	if !t.Escaped() {
		return valueListed(t.String(), values)
	}
	limit := utf8.UTFMax
	for _, v := range values {
		limit = max(limit, len(v)+utf8.UTFMax)
	}
	var head []byte
	whole := true
	t.TrimSpaceChunks(func(c string) bool {
		if len(head)+len(c) > limit {
			head = append(head, c[:limit-len(head)]...)
			whole = false
			return false
		}
		head = append(head, c...)
		return true
	})
	s := string(head)
	for _, v := range values {
		if prefix, ok := strings.CutSuffix(v, "*"); ok {
			if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
				return true
			}
			continue
		}
		if whole && strings.EqualFold(s, v) {
			return true
		}
	}
	return false
}

func containsView(m jsondoc.Value, values []string, other bool) bool {
	if m.IsString() {
		return textListed(m.Text(), values) != other
	}
	if m.IsArray() {
		for item := range m.Elements() {
			if item.IsString() && textListed(item.Text(), values) != other {
				return true
			}
		}
	}
	return false
}

func firstElement(r gjson.Result) (gjson.Result, bool) {
	for _, item := range r.Array() {
		if item.Type != gjson.Null {
			return item, true
		}
	}
	return gjson.Result{}, false
}

func charCount(extract catgen.RequestFeatureExtract, r gjson.Result) (int64, bool) {
	switch {
	case r.Type == gjson.String:
		return catalog.CharCount(extract, r.Str)
	case r.IsArray():
		var n int64
		found := false
		for _, item := range r.Array() {
			if item.Type == gjson.String {
				c, _ := catalog.CharCount(extract, item.Str)
				n += c
				found = true
			}
		}
		return n, found
	}
	return 0, false
}

func formNames(f *catgen.RequestFeature) []string {
	names := make([]string, 0, len(f.Paths))
	for _, p := range f.Paths {
		names = append(names, catalog.UnescapeName(p.Path))
	}
	return names
}

func fromForm(f *catgen.RequestFeature, res *Result) (gjson.Result, bool, error) {
	names := formNames(f)
	var values []string
	for _, name := range names {
		values = append(values, res.Form[name]...)
	}
	var files []*File
	for i := range res.Files {
		if containsName(names, res.Files[i].Field) {
			files = append(files, &res.Files[i])
		}
	}
	switch f.Extract {
	case catgen.RequestFeatureExtractValue:
		for _, v := range values {
			if v != "" {
				return catalog.FactString(v), true, nil
			}
		}
		return gjson.Result{}, false, nil
	case catgen.RequestFeatureExtractExists:
		return catalog.FactBool(len(values) > 0 || len(files) > 0), true, nil
	case catgen.RequestFeatureExtractNonEmpty:
		for _, v := range values {
			if v != "" {
				return catalog.FactBool(true), true, nil
			}
		}
		for _, file := range files {
			if file.Bytes > 0 {
				return catalog.FactBool(true), true, nil
			}
		}
		return catalog.FactBool(false), true, nil
	case catgen.RequestFeatureExtractTruthy:
		for _, v := range values {
			if v != "" && v != "false" && v != "0" {
				return catalog.FactBool(true), true, nil
			}
		}
		return catalog.FactBool(false), true, nil
	case catgen.RequestFeatureExtractCount:
		if len(values)+len(files) == 0 {
			return gjson.Result{}, false, nil
		}
		return catalog.FactInt(int64(len(values) + len(files))), true, nil
	case catgen.RequestFeatureExtractCharCount, catgen.RequestFeatureExtractCharCountHanDouble:
		if len(values) == 0 {
			return gjson.Result{}, false, nil
		}
		var n int64
		for _, v := range values {
			c, _ := catalog.CharCount(f.Extract, v)
			n += c
		}
		return catalog.FactInt(n), true, nil
	case catgen.RequestFeatureExtractFileBytes:
		if len(files) == 0 {
			return gjson.Result{}, false, nil
		}
		var n int64
		for _, file := range files {
			n += file.Bytes
		}
		return catalog.FactInt(n), true, nil
	case catgen.RequestFeatureExtractMediaDurationMillis:
		if len(files) == 0 {
			return gjson.Result{}, false, nil
		}
		var n int64
		for _, file := range files {
			if !file.HasDuration {
				return gjson.Result{}, false, nil
			}
			n += file.DurationMillis
		}
		return catalog.FactInt(n), true, nil
	}
	return gjson.Result{}, false, fmt.Errorf("%w: %s on %s", ErrUnsupportedMode, f.Extract, f.Source)
}

func containsName(names []string, want string) bool {
	for _, n := range names {
		if n == want {
			return true
		}
	}
	return false
}

func probedFields(ep *catgen.Endpoint) map[string]bool {
	out := map[string]bool{}
	for i := range ep.RequestFeatures {
		f := &ep.RequestFeatures[i]
		if f.Source == catgen.RequestFeatureSourceForm && f.Extract == catgen.RequestFeatureExtractMediaDurationMillis {
			for _, name := range formNames(f) {
				out[name] = true
			}
		}
	}
	return out
}

func readMultipart(ctx context.Context, req Request, opt Options, res *Result) error {
	_, params, err := mime.ParseMediaType(req.ContentType)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrMalformedRequest, err)
	}
	boundary := params["boundary"]
	if boundary == "" {
		return fmt.Errorf("%w: multipart content type has no boundary", ErrMalformedRequest)
	}
	src := req.BodyStream
	if src == nil {
		src = bytes.NewReader(req.Body)
	}
	var probe map[string]bool
	if opt.MeasureMedia {
		probe = probedFields(req.Endpoint)
		if len(probe) > 0 && opt.Prober == nil {
			return ErrNoProber
		}
	}
	res.Form = map[string][]string{}
	mr := multipart.NewReader(src, boundary)
	for {
		part, err := mr.NextRawPart()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%w: %v", ErrMalformedRequest, err)
		}
		name := part.FormName()
		if part.FileName() == "" && !isBinaryPart(part) {
			value, err := io.ReadAll(io.LimitReader(part, opt.MaxFieldBytes+1))
			if err != nil {
				return fmt.Errorf("%w: %v", ErrMalformedRequest, err)
			}
			if int64(len(value)) > opt.MaxFieldBytes {
				return fmt.Errorf("%w: field %q", ErrFieldTooLarge, name)
			}
			res.Form[name] = append(res.Form[name], string(value))
			continue
		}
		file := File{Field: name, Filename: part.FileName(), MIME: part.Header.Get("Content-Type")}
		hash := sha256.New()
		writers := []io.Writer{hash}
		var buf *limitedBuffer
		if probe[name] {
			buf = &limitedBuffer{limit: opt.MaxProbeBytes}
			writers = append(writers, buf)
		}
		n, err := io.Copy(io.MultiWriter(writers...), part)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrMalformedRequest, err)
		}
		file.Bytes = n
		file.SHA256 = hex.EncodeToString(hash.Sum(nil))
		if buf != nil {
			switch {
			case buf.overflow:
				file.ProbeErr = fmt.Errorf("requestfacts: file %q exceeds the measurable size %d", name, opt.MaxProbeBytes)
			default:
				millis, err := opt.Prober(ctx, buf.Bytes())
				if err != nil {
					file.ProbeErr = err
				} else {
					file.DurationMillis, file.HasDuration = millis, true
				}
			}
		}
		res.Files = append(res.Files, file)
	}
}

func measureBinaryBody(ctx context.Context, req Request, opt Options, res *Result) error {
	body := req.Body
	if req.BodyStream != nil {
		data, err := io.ReadAll(req.BodyStream)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrMalformedRequest, err)
		}
		body = data
	}
	sum := sha256.Sum256(body)
	file := File{MIME: req.ContentType, Bytes: int64(len(body)), SHA256: hex.EncodeToString(sum[:])}
	needDuration := false
	for i := range req.Endpoint.RequestFeatures {
		f := &req.Endpoint.RequestFeatures[i]
		if opt.MeasureMedia && f.Source == catgen.RequestFeatureSourceBody && f.Extract == catgen.RequestFeatureExtractMediaDurationMillis {
			needDuration = true
		}
	}
	if needDuration {
		switch {
		case opt.Prober == nil:
			return ErrNoProber
		case int64(len(body)) > opt.MaxProbeBytes:
			file.ProbeErr = fmt.Errorf("requestfacts: request body exceeds the measurable size %d", opt.MaxProbeBytes)
		default:
			millis, err := opt.Prober(ctx, body)
			if err != nil {
				file.ProbeErr = err
			} else {
				file.DurationMillis, file.HasDuration = millis, true
			}
		}
	}
	res.Files = append(res.Files, file)
	return nil
}

func fromBase64Field(ctx context.Context, f *catgen.RequestFeature, src *catalog.Doc, opt Options) (gjson.Result, bool, error) {
	for _, p := range f.Paths {
		v, ok := catalog.First(src, p)
		if !ok || v.Type != gjson.String || v.Str == "" {
			continue
		}
		data, err := base64.StdEncoding.DecodeString(v.Str)
		if err != nil {
			return gjson.Result{}, false, fmt.Errorf("%w: %s is not base64: %v", ErrMalformedRequest, p.Path, err)
		}
		if f.Extract == catgen.RequestFeatureExtractFileBytes {
			return catalog.FactInt(int64(len(data))), true, nil
		}
		if !opt.MeasureMedia {
			return gjson.Result{}, false, nil
		}
		if opt.Prober == nil {
			return gjson.Result{}, false, ErrNoProber
		}
		if int64(len(data)) > opt.MaxProbeBytes {
			return gjson.Result{}, false, nil
		}
		millis, err := opt.Prober(ctx, data)
		if err != nil {
			return gjson.Result{}, false, nil
		}
		return catalog.FactInt(millis), true, nil
	}
	return gjson.Result{}, false, nil
}

func fileFeature(f *catgen.RequestFeature) bool {
	return f.Extract == catgen.RequestFeatureExtractFileBytes || f.Extract == catgen.RequestFeatureExtractMediaDurationMillis
}

func fromBinaryBody(f *catgen.RequestFeature, res *Result) (gjson.Result, bool) {
	file := res.Files[len(res.Files)-1]
	switch f.Extract {
	case catgen.RequestFeatureExtractFileBytes:
		return catalog.FactInt(file.Bytes), true
	case catgen.RequestFeatureExtractMediaDurationMillis:
		if !file.HasDuration {
			return gjson.Result{}, false
		}
		return catalog.FactInt(file.DurationMillis), true
	case catgen.RequestFeatureExtractExists, catgen.RequestFeatureExtractNonEmpty, catgen.RequestFeatureExtractTruthy:
		return catalog.FactBool(file.Bytes > 0), true
	}
	return gjson.Result{}, false
}

func isBinaryPart(p *multipart.Part) bool {
	ct := p.Header.Get("Content-Type")
	if ct == "" {
		return false
	}
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return false
	}
	return !strings.HasPrefix(mt, "text/") && mt != "application/json"
}

type limitedBuffer struct {
	bytes.Buffer
	limit    int64
	overflow bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.overflow {
		return len(p), nil
	}
	if int64(b.Len()+len(p)) > b.limit {
		b.overflow = true
		b.Reset()
		return len(p), nil
	}
	return b.Buffer.Write(p)
}
