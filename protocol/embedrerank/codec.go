// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package embedrerank provides embedrerank primitives.
package embedrerank

import (
	"fmt"
	"slices"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	googlegeneratecontent "github.com/CCH-HQ/llm-routing-core/convert/google_generate_content"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/routingerr"
)

const (
	OperationEmbeddingCreate = "embedding.create"
	OperationRerankCreate    = "rerank.create"
)

type codec struct {
	id        string
	operation string

	maxInputs        int
	maxInputsByModel []modelLimit

	valueTypes      []canonical.EmbeddingValueType
	multiValueTypes bool

	inputTypes    bool
	perInputTypes bool

	contextualChunks bool

	multiVectors  bool
	sparseVectors bool

	inputKinds      bool
	tokenizedInputs bool
	relevantSpans   bool

	decodeRequest  func(body []byte, req *canonical.Request) error
	encodeRequest  func(req *canonical.Request) ([]byte, error)
	decodeResponse func(body []byte, full bool) (*canonical.Response, error)
	encodeResponse func(resp *canonical.Response) ([]byte, error)

	responseUsage func(body []byte, u *canonical.Usage) error
}

type modelLimit struct {
	prefix string
	limit  int
}

type Endpoint struct {
	Key string
	ep  *catgen.Endpoint
	c   *codec
}

var endpointCodecs = map[string]*codec{
	"openai.embedding.create":                      openAIEmbedding,
	"azure.embedding.create":                       openAIEmbedding,
	"azure.embedding.create~dated":                 openAIEmbedding,
	"azure_inference.embedding.create":             azureInferenceEmbedding,
	"mistral.embedding.create":                     mistralEmbedding,
	"jina.embedding.create":                        jinaEmbedding,
	"voyage.embedding.create":                      voyageEmbedding,
	"voyage.embedding.create~multimodal":           voyageMultimodalEmbedding,
	"voyage.embedding.create~contextualized":       voyageContextualizedEmbedding,
	"ark.embedding.create":                         arkEmbedding,
	"ark.embedding.create~multimodal":              arkMultimodalEmbedding,
	"dashscope.embedding.create":                   dashScopeEmbedding,
	"dashscope.embedding.create~multimodal":        dashScopeMultimodalEmbedding,
	"dashscope.embedding.create~compatible":        dashScopeCompatibleEmbedding,
	"hunyuan.embedding.create":                     hunyuanCompatibleEmbedding,
	"tokenhub.embedding.create":                    tokenHubEmbedding,
	"siliconflow.embedding.create":                 siliconFlowEmbedding,
	"infiniai.embedding.create":                    infiniAIEmbedding,
	"modelscope.embedding.create":                  compatTextEmbedding,
	"google.embedding.create":                      googleEmbedding,
	"google.embedding.create~v1":                   googleEmbedding,
	"google.embedding.create~openai":               compatTextEmbedding,
	"google.embedding.create~vertex":               vertexEmbedding,
	"google.embedding.batch_create":                googleBatchEmbedding,
	"google.embedding.batch_create~v1":             googleBatchEmbedding,
	"google.embedding.create~vertex_predict":       vertexPredictEmbedding,
	"cohere.embedding.create":                      cohereEmbed,
	"cohere.rerank.create":                         cohereRerankV2,
	"cohere.rerank.create~v1":                      cohereRerankV1,
	"cohere.rerank.create~unversioned":             cohereRerankV1,
	"jina.rerank.create":                           jinaRerank,
	"voyage.rerank.create":                         voyageRerank,
	"dashscope.rerank.create":                      dashScopeRerank,
	"dashscope.rerank.create~compatible":           dashScopeCompatibleRerank,
	"tei.rerank.create":                            teiRerank,
	"siliconflow.rerank.create":                    siliconFlowRerank,
	"infiniai.rerank.create":                       infiniAIRerank,
	"google.rerank.create~discovery_engine":        googleDiscoveryEngineRerank,
	"zhipu.embedding.create":                       zhipuEmbedding,
	"zhipu.rerank.create":                          zhipuRerank,
	"qianfan.embedding.create":                     qianfanEmbedding,
	"qianfan.rerank.create":                        qianfanRerank,
	"groq.embedding.create":                        groqEmbedding,
	"deepinfra.embedding.create":                   deepinfraEmbedding,
	"fireworks.embedding.create":                   fireworksEmbedding,
	"nvidia_nim.embedding.create":                  nvidiaNIMEmbedding,
	"openrouter.embedding.create":                  openrouterEmbedding,
	"together.embedding.create":                    togetherEmbedding,
	"vllm.embedding.create":                        compatTextEmbedding,
	"openrouter.rerank.create":                     cohereRerankV1,
	"together.rerank.create":                       cohereRerankV1,
	"vllm.rerank.create":                           jinaRerank,
	"ollama.embedding.create":                      ollamaEmbed,
	"ollama.embedding.create~compat":               compatTextEmbedding,
	"amazon_bedrock.embedding.create~mantle":       compatTextEmbedding,
	"amazon_bedrock.embedding.create~mantle_sigv4": compatTextEmbedding,
}

var batchEndpoints = map[string]string{
	"google.embedding.create":    "google.embedding.batch_create",
	"google.embedding.create~v1": "google.embedding.batch_create~v1",
}

// EndpointKeys handles endpoint keys.
func EndpointKeys() []string {
	out := make([]string, 0, len(endpointCodecs))
	for key := range endpointCodecs {
		out = append(out, key)
	}
	return out
}

// ForEndpoint handles for endpoint.
func ForEndpoint(key string) (*Endpoint, error) {
	ep, ok := catalog.EndpointByID(strings.TrimSpace(key))
	if !ok {
		return nil, fmt.Errorf("embedrerank: endpoint %q is not in the catalog", key)
	}
	c, ok := endpointCodecs[ep.Key]
	if !ok {
		return nil, fmt.Errorf("embedrerank: endpoint %q has no embedding or rerank codec", ep.Key)
	}
	return &Endpoint{Key: ep.Key, ep: ep, c: c}, nil
}

// CodecIDOf handles codec ID of.
func CodecIDOf(key string) string {
	ep, ok := catalog.EndpointByID(strings.TrimSpace(key))
	if !ok {
		return ""
	}
	c, ok := endpointCodecs[ep.Key]
	if !ok {
		return ""
	}
	return c.id
}

func Handles(key string) bool {
	ep, ok := catalog.EndpointByID(strings.TrimSpace(key))
	if !ok {
		return false
	}
	_, ok = endpointCodecs[ep.Key]
	return ok
}

// CodecID handles codec ID.
func (e *Endpoint) CodecID() string { return e.c.id }

// Format handles format.
func (e *Endpoint) Format() string { return e.ep.Format }

// Operation handles operation.
func (e *Endpoint) Operation() string { return e.c.operation }

// BatchEndpoint handles batch endpoint.
func (e *Endpoint) BatchEndpoint(inputs int) string {
	key, ok := batchEndpoints[e.Key]
	if !ok || inputs <= 1 {
		return ""
	}
	batch := catalog.MustEndpoint(key)
	if !batch.Eligibility.ProviderOutbound || batch.Format != e.ep.Format || batch.EndpointType != e.ep.EndpointType {
		panic(fmt.Sprintf("embedrerank: batch endpoint %s of %s must be an outbound %s endpoint of format %s", batch.Key, e.Key, e.ep.EndpointType, e.ep.Format))
	}
	return batch.Key
}

func (e *Endpoint) SupportsInputTypes() bool { return e.c.inputTypes }

func (e *Endpoint) SplitsByInputType() bool { return e.c.inputTypes && !e.c.perInputTypes }

// MaxInputsPerCall handles max inputs per call.
func (e *Endpoint) MaxInputsPerCall(model string) int {
	for _, override := range e.c.maxInputsByModel {
		if strings.HasPrefix(model, override.prefix) {
			return override.limit
		}
	}
	return e.c.maxInputs
}

// DecodeRequest decodes request from wire format.
func (e *Endpoint) DecodeRequest(body []byte, req *canonical.Request) error {
	if err := structure.CheckUTF8("request body", body); err != nil {
		return routingerr.BuildWrap(routingerr.KindInvalidParam, "decode "+e.Key+" request", err).WithAllowFailover(false).Err()
	}
	if err := e.c.decodeRequest(body, req); err != nil {
		return routingerr.BuildWrap(routingerr.KindInvalidParam, "decode "+e.Key+" request", err).WithAllowFailover(false).Err()
	}
	return nil
}

// EncodeRequest encodes request into wire format.
func (e *Endpoint) EncodeRequest(req *canonical.Request) ([]byte, error) {
	if req == nil {
		return nil, fmt.Errorf("embedrerank: encode %s: nil request", e.Key)
	}
	switch e.c.operation {
	case OperationEmbeddingCreate:
		if req.Embedding == nil {
			return nil, fmt.Errorf("embedrerank: encode %s: request has no embedding content", e.Key)
		}
		if err := e.checkValueTypes(req); err != nil {
			return nil, err
		}
		emb := req.Embedding
		for _, input := range emb.Inputs {
			for _, part := range input.Parts {
				if part.Image != nil && part.Image.Detail != "" && e.c != mistralEmbedding {
					return nil, unprocessable(e.Key + " cannot preserve image_url.detail")
				}
				if (part.Type == canonical.ContentTypeToolResult || part.ProviderScopedFields[geminiMediaField] != nil) && e.c != googleEmbedding && e.c != googleBatchEmbedding {
					return nil, unprocessable(e.Key + " cannot preserve the Gemini embedding part")
				}
				if media, ok := part.ProviderScopedFields[geminiMediaField].(string); ok && strings.HasSuffix(e.Key, "~v1") && !googlegeneratecontent.V1EmbeddingMediaSupported([]byte(media)) {
					return nil, unprocessable(e.Key + " cannot apply beta media settings")
				}
			}
		}
		if reason := contextualOnlyReason(emb); reason != "" && !e.c.contextualChunks {

			return nil, unprocessable(e.Key + " embeds every input independently; " + reason)
		}

		if limit := e.MaxInputsPerCall(req.Model); limit > 0 && len(emb.Inputs) > limit && !emb.ContextualChunks() {
			return nil, fmt.Errorf("embedrerank: encode %s: %d inputs exceed the %d-input limit of one call", e.Key, len(emb.Inputs), limit)
		}
		if err := e.checkInputTypes(req); err != nil {
			return nil, err
		}
	case OperationRerankCreate:
		if req.Rerank == nil {
			return nil, fmt.Errorf("embedrerank: encode %s: request has no rerank content", e.Key)
		}
	}
	return e.c.encodeRequest(req)
}

func (e *Endpoint) checkInputTypes(req *canonical.Request) error {
	emb := req.Embedding
	mixed := false
	for i := range emb.Inputs {
		if emb.Inputs[i].InputType != "" && emb.EffectiveInputType(i) != emb.EffectiveInputType(0) {
			mixed = true
			break
		}
	}
	switch {
	case e.c.perInputTypes:
		return nil
	case e.c.inputTypes && mixed:
		return fmt.Errorf("embedrerank: encode %s: inputs with different input types must be sent in separate calls", e.Key)
	case e.c.inputTypes:

		if len(emb.Inputs) > 0 && emb.Inputs[0].InputType != "" {
			emb.InputType = emb.Inputs[0].InputType
			for i := range emb.Inputs {
				emb.Inputs[i].InputType = ""
			}
		}
	case emb.InputType == "" && (mixed || (len(emb.Inputs) > 0 && emb.Inputs[0].InputType != "")):
		auditLossyField(req, "$.input_type", e.Key+" has no input type field")
	}
	return nil
}

func (e *Endpoint) checkValueTypes(req *canonical.Request) error {
	want := req.Embedding.RequestedValueTypes()
	supported := e.c.valueTypes
	if len(supported) == 0 {
		supported = []canonical.EmbeddingValueType{canonical.EmbeddingValueFloat}
	}
	if len(want) > 1 && !e.c.multiValueTypes {
		return e.lossyValueTypes(req, want, "requests one value type per call")
	}
	for _, t := range want {
		found := false
		for _, s := range supported {
			if s == t {
				found = true
				break
			}
		}
		if !found {
			return e.lossyValueTypes(req, want, "cannot return "+string(t)+" vectors")
		}
	}
	return nil
}

func (e *Endpoint) lossyValueTypes(req *canonical.Request, want []canonical.EmbeddingValueType, why string) error {
	names := make([]string, len(want))
	for i, t := range want {
		names[i] = string(t)
	}
	reason := fmt.Sprintf("%s %s; the gateway does not quantize vectors (requested %s)", e.Key, why, strings.Join(names, ", "))
	req.AddFieldAudit(canonical.FieldAuditEntry{
		Direction:  "request",
		Kind:       auditLossy,
		WirePath:   "$.embedding.value_types",
		Reason:     reason,
		FieldClass: canonical.FieldClassPublic,
	})
	return routingerr.Build(routingerr.KindUnprocessable, reason).WithAllowFailover(true).Err()
}

// DecodeResponse decodes response from wire format.
func (e *Endpoint) DecodeResponse(body []byte) (*canonical.Response, error) {
	return e.decode(body, true)
}

// ReadFacts handles read facts.
func (e *Endpoint) ReadFacts(body []byte) (*canonical.Response, error) {
	return e.decode(body, false)
}

func (e *Endpoint) decode(body []byte, full bool) (*canonical.Response, error) {
	if err := structure.CheckUTF8("response body", body); err != nil {
		return nil, fmt.Errorf("embedrerank: decode %s response: %w", e.Key, err)
	}
	resp, err := e.c.decodeResponse(body, full)
	if err != nil {
		return nil, fmt.Errorf("embedrerank: decode %s response: %w", e.Key, err)
	}
	usage, err := UsageOf(e.ep, body)
	if err != nil {
		return nil, fmt.Errorf("embedrerank: %s usage: %w", e.Key, err)
	}
	if e.c.responseUsage != nil {
		if err := e.c.responseUsage(body, &usage); err != nil {
			return nil, fmt.Errorf("embedrerank: %s usage: %w", e.Key, err)
		}
	}
	resp.Usage = usage
	resp.Shallow = !full
	resp.Resource.OperationID = e.c.operation
	if resp.FinalModel == "" {
		resp.FinalModel = resp.Model
	}
	return resp, nil
}

// EncodeResponse encodes response into wire format.
func (e *Endpoint) EncodeResponse(resp *canonical.Response) ([]byte, error) {
	if resp == nil {
		return nil, fmt.Errorf("embedrerank: encode %s response: nil response", e.Key)
	}
	switch e.c.operation {
	case OperationEmbeddingCreate:
		if resp.Embedding == nil {
			return nil, fmt.Errorf("embedrerank: encode %s response: response has no embedding result", e.Key)
		}

		for i := range resp.Embedding.Vectors {
			v := &resp.Embedding.Vectors[i]
			if v.Multi != nil && !e.c.multiVectors {
				return nil, fmt.Errorf("embedrerank: encode %s response: vector %d holds several vectors for one input; the format carries one vector per input", e.Key, v.Index)
			}
			if v.Sparse != nil && !e.c.sparseVectors {
				return nil, fmt.Errorf("embedrerank: encode %s response: vector %d is sparse; the format has no sparse vectors", e.Key, v.Index)
			}
		}
		if !e.c.inputKinds && slices.ContainsFunc(resp.Embedding.Vectors, func(v canonical.EmbeddingVector) bool { return v.InputKind != "" }) {
			auditLossyResponseField(resp, "$.output.embeddings[].type", e.Key+" has no member for the input kind of a vector")
		}
		if !e.c.tokenizedInputs && slices.ContainsFunc(resp.Embedding.Vectors, func(v canonical.EmbeddingVector) bool { return v.TokenizedInput != nil }) {
			auditLossyResponseField(resp, "$.data[].tokenized_input", e.Key+" has no member for the tokens of a multi-vector embedding")
		}
	case OperationRerankCreate:
		if resp.Rerank == nil {
			return nil, fmt.Errorf("embedrerank: encode %s response: response has no rerank result", e.Key)
		}
		if !e.c.relevantSpans && slices.ContainsFunc(resp.Rerank.Results, func(hit canonical.RerankHit) bool { return hit.RelevantSpans != nil }) {
			auditLossyResponseField(resp, "$.results[].relevant_spans", e.Key+" has no member for the relevant spans of a document")
		}
	}
	if e.c.encodeResponse == nil {
		return nil, fmt.Errorf("embedrerank: %s responses are forwarded only to the same format", e.Key)
	}
	return e.c.encodeResponse(resp)
}

func unprocessable(msg string) error {
	return routingerr.Build(routingerr.KindUnprocessable, msg).WithAllowFailover(true).Err()
}

const (
	auditLossy       = "lossy"
	auditTransformed = "transformed"
)

func auditLossyField(req *canonical.Request, path, reason string) {
	req.AddFieldAudit(canonical.FieldAuditEntry{
		Direction:  "request",
		Kind:       auditLossy,
		WirePath:   path,
		Reason:     reason,
		FieldClass: canonical.FieldClassPublic,
	})
}

func auditLossyResponseField(resp *canonical.Response, path, reason string) {
	for _, entry := range resp.FieldAudit {
		if entry.Direction == "response" && entry.Kind == auditLossy && entry.WirePath == path {
			return
		}
	}
	resp.AddFieldAudit(canonical.FieldAuditEntry{
		Direction:  "response",
		Kind:       auditLossy,
		WirePath:   path,
		Reason:     reason,
		FieldClass: canonical.FieldClassObserved,
	})
}

func auditTransformedField(req *canonical.Request, path, reason string) {
	req.AddFieldAudit(canonical.FieldAuditEntry{
		Direction:  "request",
		Kind:       auditTransformed,
		WirePath:   path,
		Reason:     reason,
		FieldClass: canonical.FieldClassPublic,
	})
}
