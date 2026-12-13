// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package retrieval

import (
	"encoding/json"
	"fmt"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
)

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func int64Ptr(p *int) *int64 {
	if p == nil {
		return nil
	}
	v := int64(*p)
	return &v
}

func intPtr(p *int64) *int {
	if p == nil {
		return nil
	}
	v := int(*p)
	return &v
}

func boolPtr(b bool) *bool {
	if !b {
		return nil
	}
	return &b
}

func extrasJSON(extras Extras) (json.RawMessage, error) {
	if len(extras) == 0 {
		return nil, nil
	}
	return marshal(extras)
}

func extrasOf(raw json.RawMessage) (Extras, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var out Extras
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("extras: %w", err)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func auditOf(audit *DecodeAudit, endpoint string) *ext.Audit {
	if audit == nil || (len(audit.UnknownFields) == 0 && len(audit.Presence) == 0 && len(audit.DecodeLossy) == 0) {
		return nil
	}
	out := &ext.Audit{}
	for _, f := range audit.UnknownFields {
		out.UnknownFields = append(out.UnknownFields, ext.AuditUnknownFields{
			EndpointKey: strPtr(endpoint),
			Surface:     strPtr("request"),
			WirePath:    f.WirePath,
			WireName:    strPtr(f.WireName),
			Reason:      strPtr("sdk_unknown"),
			Value:       f.Value,
		})
	}
	for _, p := range audit.Presence {
		out.Presence = append(out.Presence, ext.AuditPresence{SemanticField: p.Mapping, WirePath: p.WirePath, Kind: ext.AuditPresenceKind(p.Kind)})
	}
	for _, e := range audit.DecodeLossy {
		class := ext.AuditFieldAuditFieldClassPublic
		out.FieldAudit = append(out.FieldAudit, ext.AuditFieldAudit{
			Direction:   strPtr("request"),
			EndpointKey: strPtr(endpoint),
			Kind:        strPtr(e.Kind),
			WirePath:    e.WirePath,
			Reason:      strPtr(e.Reason),
			FieldClass:  &class,
		})
	}
	return out
}

func embeddingPartsToExt(parts []Part) []ext.EmbeddingPart {
	if parts == nil {
		return nil
	}
	out := make([]ext.EmbeddingPart, len(parts))
	for i, p := range parts {
		out[i] = ext.EmbeddingPart{Type: ext.EmbeddingPartType(p.Type), Text: strPtr(p.Text), URL: strPtr(p.URL), Data: strPtr(p.Data), MediaType: strPtr(p.MediaType), Detail: strPtr(p.Detail)}
		out[i].GoogleMedia = p.GoogleMedia
		out[i].FunctionResponse = p.FunctionResponse
	}
	return out
}

func embeddingPartsFromExt(parts []ext.EmbeddingPart) []Part {
	if parts == nil {
		return nil
	}
	out := make([]Part, len(parts))
	for i, p := range parts {
		out[i] = Part{Type: PartType(p.Type), Text: str(p.Text), URL: str(p.URL), Data: str(p.Data), MediaType: str(p.MediaType), Detail: str(p.Detail)}
		out[i].GoogleMedia = p.GoogleMedia
		out[i].FunctionResponse = p.FunctionResponse
	}
	return out
}

func rerankItemToExt(it RerankItem) ext.RerankItem {
	var parts []ext.RerankPart
	for _, p := range it.Parts {
		parts = append(parts, ext.RerankPart{Type: ext.RerankPartType(p.Type), Text: strPtr(p.Text), URL: strPtr(p.URL), Data: strPtr(p.Data), MediaType: strPtr(p.MediaType)})
	}
	return ext.RerankItem{Parts: parts}
}

func rerankItemFromExt(it ext.RerankItem) RerankItem {
	var parts []Part
	for _, p := range it.Parts {
		parts = append(parts, Part{Type: PartType(p.Type), Text: str(p.Text), URL: str(p.URL), Data: str(p.Data), MediaType: str(p.MediaType)})
	}
	return RerankItem{Parts: parts}
}

func valueTypeNames[T ~string](types []ValueType) []T {
	if types == nil {
		return nil
	}
	out := make([]T, len(types))
	for i, t := range types {
		out[i] = T(t)
	}
	return out
}

func valueTypesOf[T ~string](types []T) []ValueType {
	if types == nil {
		return nil
	}
	out := make([]ValueType, len(types))
	for i, t := range types {
		out[i] = ValueType(t)
	}
	return out
}

// EmbeddingToComposite handles embedding to composite.
func EmbeddingToComposite(emb *EmbeddingRequest, audit *DecodeAudit, endpoint string) (*composite.Request, error) {
	opts := &ext.EmbeddingOptions{
		InputType:  strPtr(string(emb.InputType)),
		Title:      strPtr(emb.Title),
		Dimensions: int64Ptr(emb.Dimensions),
		MaxTokens:  int64Ptr(emb.MaxTokens),
		User:       strPtr(emb.User),
		ValueTypes: valueTypeNames[ext.EmbeddingOptionsValueTypes](emb.ValueTypes),
	}
	opts.Inputs = make([]ext.EmbeddingInput, len(emb.Inputs))
	for i, in := range emb.Inputs {
		opts.Inputs[i] = ext.EmbeddingInput{Parts: embeddingPartsToExt(in.Parts), TokenIDs: in.TokenIDs, InputType: strPtr(string(in.InputType))}
	}
	if emb.WireEncoding != "" {
		w := ext.EmbeddingOptionsWireEncoding(emb.WireEncoding)
		opts.WireEncoding = &w
	}
	if emb.Truncate != "" {
		t := ext.EmbeddingOptionsTruncate(emb.Truncate)
		opts.Truncate = &t
	}
	extras, err := extrasJSON(emb.Extras)
	if err != nil {
		return nil, err
	}
	opts.Extras = extras
	for _, n := range emb.ChunkGroups {
		opts.ChunkGroups = append(opts.ChunkGroups, int64(n))
	}
	payload := &composite.EmbeddingRequest{
		EmbeddingModelCallOptions: v4.EmbeddingModelCallOptions{Values: emb.TextInputs()},
		Ext:                       &composite.RequestExt{EmbeddingOptions: opts, Audit: auditOf(audit, endpoint)},
	}
	return &composite.Request{Kind: composite.KindEmbedding, Model: emb.Model, Embedding: payload}, nil
}

// EmbeddingFromComposite handles embedding from composite.
func EmbeddingFromComposite(req *composite.Request, namespace string) (*EmbeddingRequest, error) {
	if req.Kind != composite.KindEmbedding || req.Embedding == nil {
		return nil, fmt.Errorf("retrieval: request kind %s carries no embedding payload", req.Kind)
	}
	p := req.Embedding
	emb := &EmbeddingRequest{Model: req.Model}
	if p.Ext == nil || p.Ext.EmbeddingOptions == nil {
		emb.Inputs = TextEmbeddingInputs(p.Values...)
		if err := embeddingProviderOptions(emb, p.ProviderOptions, namespace); err != nil {
			return nil, err
		}
		return emb, nil
	}
	o := p.Ext.EmbeddingOptions
	if len(o.Inputs) != len(p.Values) {
		return nil, fmt.Errorf("retrieval: ext.EmbeddingOptions has %d inputs for %d values", len(o.Inputs), len(p.Values))
	}
	emb.Inputs = make([]EmbeddingInput, len(o.Inputs))
	for i, in := range o.Inputs {
		emb.Inputs[i] = EmbeddingInput{Parts: embeddingPartsFromExt(in.Parts), TokenIDs: in.TokenIDs, InputType: InputType(str(in.InputType))}
	}
	emb.InputType = InputType(str(o.InputType))
	emb.Title = str(o.Title)
	emb.Dimensions = intPtr(o.Dimensions)
	emb.MaxTokens = intPtr(o.MaxTokens)
	emb.User = str(o.User)
	emb.ValueTypes = valueTypesOf(o.ValueTypes)
	if o.WireEncoding != nil {
		emb.WireEncoding = WireEncoding(*o.WireEncoding)
	}
	if o.Truncate != nil {
		emb.Truncate = Truncate(*o.Truncate)
	}
	extras, err := extrasOf(o.Extras)
	if err != nil {
		return nil, err
	}
	emb.Extras = extras
	for _, n := range o.ChunkGroups {
		emb.ChunkGroups = append(emb.ChunkGroups, int(n))
	}
	return emb, nil
}

func embeddingProviderOptions(emb *EmbeddingRequest, po map[string]json.RawMessage, namespace string) error {
	raw, ok := po[namespace]
	if !ok {
		return nil
	}
	o := gjson.ParseBytes(raw)
	dims := func(key string) {
		if v := o.Get(key); v.Type == gjson.Number {
			n := int(v.Int())
			emb.Dimensions = &n
		}
	}
	switch namespace {
	case "openai":
		dims("dimensions")
		emb.User = o.Get("user").Str
	case "google":
		dims("outputDimensionality")
		if task := o.Get("taskType").Str; task != "" {
			for t, wire := range geminiTaskTypes {
				if wire == task {
					emb.InputType = t
				}
			}
			if emb.InputType == "" {
				return fmt.Errorf("providerOptions.google.taskType %q is not supported", task)
			}
		}
		for i, extra := range o.Get("content").Array() {
			if i >= len(emb.Inputs) {
				return fmt.Errorf("providerOptions.google.content has more entries than values")
			}
			if len(extra.Array()) == 0 {
				continue
			}
			input, err := geminiContentParts(extra)
			if err != nil {
				return err
			}
			emb.Inputs[i].Parts = append(emb.Inputs[i].Parts, input.Parts...)
		}
	case "cohere":
		dims("outputDimension")
		if wire := o.Get("inputType").Str; wire != "" {
			for t, v := range cohereInputTypes {
				if v == wire {
					emb.InputType = t
				}
			}
			if emb.InputType == "" {
				return fmt.Errorf("providerOptions.cohere.inputType %q is not supported", wire)
			}
		}
		if wire := o.Get("truncate").Str; wire != "" {
			for t, v := range cohereTruncate {
				if v == wire {
					emb.Truncate = t
				}
			}
		}
		for _, t := range o.Get("embeddingType").Array() {
			emb.ValueTypes = append(emb.ValueTypes, ValueType(t.Str))
		}
		if t := o.Get("embeddingType"); t.Type == gjson.String {
			emb.ValueTypes = []ValueType{ValueType(t.Str)}
		}
	}
	return nil
}

const internalRerankRecordIDsKey = "_cchp_record_ids"

// RerankToComposite handles rerank to composite.
func RerankToComposite(rr *RerankRequest, audit *DecodeAudit, endpoint string) (*composite.Request, error) {
	texts, err := marshal(rr.DocumentTexts())
	if err != nil {
		return nil, err
	}
	opts := &ext.RerankOptions{
		Query:           rerankItemToExt(rr.Query),
		Documents:       make([]ext.RerankItem, len(rr.Documents)),
		ReturnDocuments: boolPtr(rr.ReturnDocuments),
		MaxTokensPerDoc: int64Ptr(rr.MaxTokensPerDoc),
		Instruction:     strPtr(rr.Instruction),
		Truncate:        rr.Truncate,
	}
	for i, doc := range rr.Documents {
		opts.Documents[i] = rerankItemToExt(doc)
	}
	extraMap := rr.Extras
	if len(rr.RecordIDs) > 0 {
		rawIDs, err := json.Marshal(rr.RecordIDs)
		if err != nil {
			return nil, err
		}
		extraMap = make(Extras, len(rr.Extras)+1)
		for k, v := range rr.Extras {
			extraMap[k] = v
		}
		extraMap[internalRerankRecordIDsKey] = rawIDs
	}
	extras, err := extrasJSON(extraMap)
	if err != nil {
		return nil, err
	}
	opts.Extras = extras
	payload := &composite.RerankingRequest{
		RerankingModelCallOptions: v4.RerankingModelCallOptions{
			Query:     rr.Query.Text(),
			Documents: v4.RerankingModelCallOptionsDocuments{Type: v4.RerankingModelCallOptionsDocumentsTypeText, Values: texts},
			TopN:      int64Ptr(rr.TopN),
		},
		Ext: &composite.RequestExt{RerankOptions: opts, Audit: auditOf(audit, endpoint)},
	}
	return &composite.Request{Kind: composite.KindReranking, Model: rr.Model, Reranking: payload}, nil
}

// RerankFromComposite handles rerank from composite.
func RerankFromComposite(req *composite.Request, namespace string) (*RerankRequest, error) {
	if req.Kind != composite.KindReranking || req.Reranking == nil {
		return nil, fmt.Errorf("retrieval: request kind %s carries no reranking payload", req.Kind)
	}
	p := req.Reranking
	rr := &RerankRequest{Model: req.Model, TopN: intPtr(p.TopN)}
	if p.Ext == nil || p.Ext.RerankOptions == nil {

		rr.Query = TextRerankItem(p.Query)
		var docs []json.RawMessage
		if err := json.Unmarshal(p.Documents.Values, &docs); err != nil {
			return nil, fmt.Errorf("retrieval: reranking documents: %w", err)
		}
		for _, doc := range docs {
			text := string(doc)
			if p.Documents.Type == v4.RerankingModelCallOptionsDocumentsTypeText {
				if err := json.Unmarshal(doc, &text); err != nil {
					return nil, fmt.Errorf("retrieval: text reranking document: %w", err)
				}
			}
			rr.Documents = append(rr.Documents, TextRerankItem(text))
		}
		if raw, ok := p.ProviderOptions[namespace]; ok && namespace == "cohere" {
			o := gjson.ParseBytes(raw)
			if v := o.Get("maxTokensPerDoc"); v.Type == gjson.Number {
				n := int(v.Int())
				rr.MaxTokensPerDoc = &n
			}
			if v := o.Get("priority"); v.Exists() {
				rr.Extras = Extras{"priority": json.RawMessage(v.Raw)}
			}
		}
		return rr, nil
	}
	o := p.Ext.RerankOptions
	rr.Query = rerankItemFromExt(o.Query)
	for _, doc := range o.Documents {
		rr.Documents = append(rr.Documents, rerankItemFromExt(doc))
	}
	rr.ReturnDocuments = o.ReturnDocuments != nil && *o.ReturnDocuments
	rr.MaxTokensPerDoc = intPtr(o.MaxTokensPerDoc)
	rr.Instruction = str(o.Instruction)
	rr.Truncate = o.Truncate
	extras, err := extrasOf(o.Extras)
	if err != nil {
		return nil, err
	}
	if rawIDs, ok := extras[internalRerankRecordIDsKey]; ok {
		_ = json.Unmarshal(rawIDs, &rr.RecordIDs)
		delete(extras, internalRerankRecordIDsKey)
		if len(extras) == 0 {
			extras = nil
		}
	}
	rr.Extras = extras
	return rr, nil
}

// ResponseToComposite handles response to composite.
func ResponseToComposite(resp *Response, operation string) (*composite.Response, error) {
	facts := &ext.ResponseFacts{FinalModel: strPtr(resp.FinalModel), ProviderResponseID: strPtr(resp.ProviderResponseID), ServiceTier: strPtr(resp.ServiceTier)}
	var gw *ext.GatewayFacts
	if resp.Timestamp != "" {
		gw = &ext.GatewayFacts{Resource: &ext.GatewayFactsResource{Timestamp: strPtr(resp.Timestamp)}}
	}
	var out *composite.Response
	switch operation {
	case OperationEmbeddingCreate:
		facts.ResponseID, facts.ModelID = strPtr(resp.ID), strPtr(resp.Model)
		payload := &composite.EmbeddingResponse{EmbeddingModelResult: v4.EmbeddingModelResult{Embeddings: [][]float64{}, Warnings: []v4.SharedWarning{}}}
		x := &composite.ResponseExt{ResponseFacts: facts, GatewayFacts: gw}
		if r := resp.Embedding; r != nil {
			vectors := &ext.EmbeddingVectors{Vectors: make([]ext.EmbeddingVector, len(r.Vectors)), ValueTypes: valueTypeNames[ext.EmbeddingVectorsValueTypes](r.ValueTypes)}
			if r.WireEncoding != "" {
				w := ext.EmbeddingVectorsWireEncoding(r.WireEncoding)
				vectors.WireEncoding = &w
			}
			for _, n := range r.ChunkGroups {
				vectors.ChunkGroups = append(vectors.ChunkGroups, int64(n))
			}
			vectors.InputKinds = r.InputKinds
			for i, v := range r.Vectors {
				payload.Embeddings = append(payload.Embeddings, nonNilFloats(v.Float))
				vectors.Vectors[i] = vectorToExt(v)
			}
			x.EmbeddingVectors = vectors
		}
		payload.Ext = x
		out = &composite.Response{Kind: composite.KindEmbedding, Embedding: payload}
	case OperationRerankCreate:
		payload := &composite.RerankingResponse{RerankingModelResult: v4.RerankingModelResult{
			Ranking:  []v4.RerankingModelResultRanking{},
			Response: &v4.RerankingModelResultResponse{ID: strPtr(resp.ID), ModelID: strPtr(resp.Model)},
		}}
		x := &composite.ResponseExt{ResponseFacts: facts, GatewayFacts: gw}
		if r := resp.Rerank; r != nil {
			result := &ext.RerankResult{ID: strPtr(r.ID), ReturnDocuments: boolPtr(r.ReturnDocuments), Hits: make([]ext.RerankResultHit, len(r.Results))}
			for i, hit := range r.Results {
				payload.Ranking = append(payload.Ranking, v4.RerankingModelResultRanking{Index: int64(hit.Index), RelevanceScore: hit.Score})
				result.Hits[i].RecordID = strPtr(hit.ID)
				for _, span := range hit.RelevantSpans {
					result.Hits[i].RelevantSpans = append(result.Hits[i].RelevantSpans, ext.RerankRelevantSpan{Start: int64(span.Start), End: int64(span.End), Score: span.Score})
				}
				if hit.Document != nil {
					result.Hits[i].Document = &ext.RerankResultHitDocument{}
					for _, p := range hit.Document.Parts {
						result.Hits[i].Document.Parts = append(result.Hits[i].Document.Parts, ext.RerankResultPart{
							Type: ext.RerankResultPartType(p.Type), Text: strPtr(p.Text), URL: strPtr(p.URL), Data: strPtr(p.Data), MediaType: strPtr(p.MediaType),
						})
					}
				}
			}
			x.RerankResult = result
		}
		payload.Ext = x
		out = &composite.Response{Kind: composite.KindReranking, Reranking: payload}
	default:
		return nil, fmt.Errorf("retrieval: operation %q is neither embedding nor rerank", operation)
	}
	if err := out.SetUsage(resp.Usage.CompositeUsage()); err != nil {
		return nil, err
	}
	return out, nil
}

func nonNilFloats(v []float64) []float64 {
	if v == nil {
		return []float64{}
	}
	return v
}

func vectorToExt(v EmbeddingVector) ext.EmbeddingVector {
	out := ext.EmbeddingVector{Index: int64(v.Index), Multi: v.Multi, FloatAbsent: boolPtr(v.Float == nil), TokenizedInput: v.TokenizedInput}
	if v.InputKind != "" {
		out.InputKind = &v.InputKind
	}
	for _, a := range []struct {
		kind  ext.EmbeddingVectorEmptyArrays
		empty bool
	}{
		{ext.EmbeddingVectorEmptyArraysInt8, v.Int8 != nil && len(v.Int8) == 0},
		{ext.EmbeddingVectorEmptyArraysUint8, v.Uint8 != nil && len(v.Uint8) == 0},
		{ext.EmbeddingVectorEmptyArraysBinary, v.Binary != nil && len(v.Binary) == 0},
		{ext.EmbeddingVectorEmptyArraysUbinary, v.Ubinary != nil && len(v.Ubinary) == 0},
		{ext.EmbeddingVectorEmptyArraysMulti, v.Multi != nil && len(v.Multi) == 0},
	} {
		if a.empty {
			out.EmptyArrays = append(out.EmptyArrays, a.kind)
		}
	}
	for _, n := range v.Int8 {
		out.Int8 = append(out.Int8, int64(n))
	}
	for _, n := range v.Uint8 {
		out.Uint8 = append(out.Uint8, int64(n))
	}
	for _, n := range v.Binary {
		out.Binary = append(out.Binary, int64(n))
	}
	for _, n := range v.Ubinary {
		out.Ubinary = append(out.Ubinary, int64(n))
	}
	if v.Sparse != nil {
		out.Sparse = &ext.EmbeddingVectorSparse{Indices: make([]int64, len(v.Sparse.Indices)), Values: v.Sparse.Values, Tokens: v.Sparse.Tokens}
		for i, n := range v.Sparse.Indices {
			out.Sparse.Indices[i] = int64(n)
		}
		if out.Sparse.Values == nil {
			out.Sparse.Values = []float64{}
		}
	}
	return out
}

func int8s(values []int64) ([]int8, error) {
	if values == nil {
		return nil, nil
	}
	out := make([]int8, len(values))
	for i, n := range values {
		if n < -128 || n > 127 {
			return nil, fmt.Errorf("vector element %d (%d) is not an int8 value", i, n)
		}
		out[i] = int8(n)
	}
	return out, nil
}

func uint8s(values []int64) ([]uint8, error) {
	if values == nil {
		return nil, nil
	}
	out := make([]uint8, len(values))
	for i, n := range values {
		if n < 0 || n > 255 {
			return nil, fmt.Errorf("vector element %d (%d) is not a uint8 value", i, n)
		}
		out[i] = uint8(n)
	}
	return out, nil
}

func vectorFromExt(float []float64, x ext.EmbeddingVector) (EmbeddingVector, error) {
	v := EmbeddingVector{Index: int(x.Index), Multi: x.Multi, TokenizedInput: x.TokenizedInput, InputKind: str(x.InputKind)}
	if x.FloatAbsent == nil || !*x.FloatAbsent {
		v.Float = float
	}
	var err error
	if v.Int8, err = int8s(x.Int8); err != nil {
		return v, err
	}
	if v.Uint8, err = uint8s(x.Uint8); err != nil {
		return v, err
	}
	if v.Binary, err = int8s(x.Binary); err != nil {
		return v, err
	}
	if v.Ubinary, err = uint8s(x.Ubinary); err != nil {
		return v, err
	}
	for _, kind := range x.EmptyArrays {
		switch kind {
		case ext.EmbeddingVectorEmptyArraysInt8:
			v.Int8 = []int8{}
		case ext.EmbeddingVectorEmptyArraysUint8:
			v.Uint8 = []uint8{}
		case ext.EmbeddingVectorEmptyArraysBinary:
			v.Binary = []int8{}
		case ext.EmbeddingVectorEmptyArraysUbinary:
			v.Ubinary = []uint8{}
		case ext.EmbeddingVectorEmptyArraysMulti:
			v.Multi = [][]float64{}
		}
	}
	if s := x.Sparse; s != nil {
		weights := len(s.Indices) == 0 && len(s.Tokens) != 0
		switch {
		case weights && len(s.Tokens) != len(s.Values):
			return v, fmt.Errorf("sparse vector has %d tokens and %d values", len(s.Tokens), len(s.Values))
		case !weights && len(s.Indices) != len(s.Values):
			return v, fmt.Errorf("sparse vector has %d indices and %d values", len(s.Indices), len(s.Values))
		case !weights && len(s.Tokens) != 0 && len(s.Tokens) != len(s.Indices):
			return v, fmt.Errorf("sparse vector has %d indices and %d tokens", len(s.Indices), len(s.Tokens))
		}
		v.Sparse = &SparseEmbedding{Tokens: s.Tokens}
		if weights {
			v.Sparse.Values = append(v.Sparse.Values, s.Values...)
		}
		for i, n := range s.Indices {
			v.Sparse.Indices = append(v.Sparse.Indices, int(n))
			v.Sparse.Values = append(v.Sparse.Values, s.Values[i])
		}
	}
	return v, nil
}

// ResponseFromComposite handles response from composite.
func ResponseFromComposite(r *composite.Response) (*Response, error) {
	cu, err := r.Usage()
	if err != nil {
		return nil, err
	}
	out := &Response{Usage: UsageFromComposite(cu)}
	x, err := r.Ext()
	if err != nil {
		return nil, err
	}
	if f := x.ResponseFacts; f != nil {
		out.FinalModel, out.ProviderResponseID = str(f.FinalModel), str(f.ProviderResponseID)
		out.ID, out.Model = str(f.ResponseID), str(f.ModelID)
		out.ServiceTier = str(f.ServiceTier)
	}
	if gw := x.GatewayFacts; gw != nil && gw.Resource != nil {
		out.Timestamp = str(gw.Resource.Timestamp)
	}
	switch r.Kind {
	case composite.KindEmbedding:
		p := r.Embedding
		vectors := x.EmbeddingVectors
		if vectors == nil {

			result := &EmbeddingResult{}
			for i, e := range p.Embeddings {
				result.Vectors = append(result.Vectors, EmbeddingVector{Index: i, Float: e})
			}
			out.Embedding = result
			return out, nil
		}
		if len(vectors.Vectors) != len(p.Embeddings) {
			return nil, fmt.Errorf("retrieval: ext.EmbeddingVectors has %d vectors for %d embeddings", len(vectors.Vectors), len(p.Embeddings))
		}
		result := &EmbeddingResult{ValueTypes: valueTypesOf(vectors.ValueTypes)}
		if vectors.WireEncoding != nil {
			result.WireEncoding = WireEncoding(*vectors.WireEncoding)
		}
		for _, n := range vectors.ChunkGroups {
			result.ChunkGroups = append(result.ChunkGroups, int(n))
		}
		result.InputKinds = vectors.InputKinds
		for i, xv := range vectors.Vectors {
			v, err := vectorFromExt(p.Embeddings[i], xv)
			if err != nil {
				return nil, fmt.Errorf("retrieval: vector %d: %w", i, err)
			}
			result.Vectors = append(result.Vectors, v)
		}
		out.Embedding = result
	case composite.KindReranking:
		p := r.Reranking
		if p.Response != nil {
			out.ID, out.Model = str(p.Response.ID), str(p.Response.ModelID)
		}
		result := &RerankResult{}
		rr := x.RerankResult
		if rr != nil {
			if len(rr.Hits) != len(p.Ranking) {
				return nil, fmt.Errorf("retrieval: ext.RerankResult has %d hits for %d rankings", len(rr.Hits), len(p.Ranking))
			}
			result.ID = str(rr.ID)
			result.ReturnDocuments = rr.ReturnDocuments != nil && *rr.ReturnDocuments
		}
		for i, rank := range p.Ranking {
			hit := RerankHit{Index: int(rank.Index), Score: rank.RelevanceScore}
			if rr != nil {
				hit.ID = str(rr.Hits[i].RecordID)
				for _, span := range rr.Hits[i].RelevantSpans {
					hit.RelevantSpans = append(hit.RelevantSpans, RerankSpan{Start: int(span.Start), End: int(span.End), Score: span.Score})
				}
			}
			if rr != nil && rr.Hits[i].Document != nil {
				doc := RerankItem{}
				for _, part := range rr.Hits[i].Document.Parts {
					doc.Parts = append(doc.Parts, Part{Type: PartType(part.Type), Text: str(part.Text), URL: str(part.URL), Data: str(part.Data), MediaType: str(part.MediaType)})
				}
				hit.Document = &doc
			}
			result.Results = append(result.Results, hit)
		}
		out.Rerank = result
	default:
		return nil, fmt.Errorf("retrieval: response kind %s is neither embedding nor reranking", r.Kind)
	}
	return out, nil
}
