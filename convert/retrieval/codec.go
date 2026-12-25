// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package retrieval

import (
	"fmt"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	googlegeneratecontent "github.com/CCH-HQ/llm-routing-core/convert/google_generate_content"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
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

	valueTypes      []ValueType
	multiValueTypes bool

	inputTypes    bool
	perInputTypes bool

	contextualChunks bool

	multiVectors  bool
	sparseVectors bool

	decodeEmbedding func(body []byte, emb *EmbeddingRequest, audit *DecodeAudit) error
	decodeRerank    func(body []byte, rr *RerankRequest, audit *DecodeAudit) error
	encodeEmbedding func(emb *EmbeddingRequest, audit Auditor) ([]byte, error)
	encodeRerank    func(rr *RerankRequest, audit Auditor) ([]byte, error)
	decodeResponse  func(body []byte, full bool) (*Response, error)
	encodeResponse  func(resp *Response) ([]byte, error)

	responseUsage func(body []byte, u *Usage) error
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
		return nil, fmt.Errorf("retrieval: endpoint %q is not in the catalog", key)
	}
	c, ok := endpointCodecs[ep.Key]
	if !ok {
		return nil, fmt.Errorf("retrieval: endpoint %q has no embedding or rerank codec", ep.Key)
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
		panic(fmt.Sprintf("retrieval: batch endpoint %s of %s must be an outbound %s endpoint of format %s", batch.Key, e.Key, e.ep.EndpointType, e.ep.Format))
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

// DecodeEmbedding decodes embedding from wire format.
func (e *Endpoint) DecodeEmbedding(body []byte, audit *DecodeAudit) (*EmbeddingRequest, error) {
	if e.c.operation != OperationEmbeddingCreate {
		return nil, fmt.Errorf("retrieval: %s is not an embedding endpoint", e.Key)
	}
	if err := structure.CheckUTF8("request body", body); err != nil {
		return nil, err
	}
	emb := &EmbeddingRequest{}
	if err := e.c.decodeEmbedding(body, emb, audit); err != nil {
		return nil, err
	}
	return emb, nil
}

// DecodeRerank decodes rerank from wire format.
func (e *Endpoint) DecodeRerank(body []byte, audit *DecodeAudit) (*RerankRequest, error) {
	if e.c.operation != OperationRerankCreate {
		return nil, fmt.Errorf("retrieval: %s is not a rerank endpoint", e.Key)
	}
	if err := structure.CheckUTF8("request body", body); err != nil {
		return nil, err
	}
	rr := &RerankRequest{}
	if err := e.c.decodeRerank(body, rr, audit); err != nil {
		return nil, err
	}
	return rr, nil
}

// EncodeEmbedding encodes embedding into wire format.
func (e *Endpoint) EncodeEmbedding(emb *EmbeddingRequest, audit Auditor) ([]byte, error) {
	if e.c.operation != OperationEmbeddingCreate {
		return nil, fmt.Errorf("retrieval: encode %s: request has no rerank content", e.Key)
	}
	for _, input := range emb.Inputs {
		for _, part := range input.Parts {
			if part.Detail != "" && e.c != mistralEmbedding {
				return nil, unprocessable(e.Key + " cannot preserve image_url.detail")
			}
			if (part.Type == PartFunctionResponse || len(part.GoogleMedia) > 0) && e.c != googleEmbedding && e.c != googleBatchEmbedding {
				return nil, unprocessable(e.Key + " cannot preserve the Gemini embedding part")
			}
			if strings.HasSuffix(e.Key, "~v1") && !googlegeneratecontent.V1EmbeddingMediaSupported(part.GoogleMedia) {
				return nil, unprocessable(e.Key + " cannot apply beta media settings")
			}
		}
	}
	if err := e.checkValueTypes(emb, audit); err != nil {
		return nil, err
	}
	if reason := contextualOnlyReason(emb); reason != "" && !e.c.contextualChunks {

		return nil, unprocessable(e.Key + " embeds every input independently; " + reason)
	}

	if limit := e.MaxInputsPerCall(emb.Model); limit > 0 && len(emb.Inputs) > limit && !emb.ContextualChunks() {
		return nil, fmt.Errorf("retrieval: encode %s: %d inputs exceed the %d-input limit of one call", e.Key, len(emb.Inputs), limit)
	}
	if err := e.checkInputTypes(emb, audit); err != nil {
		return nil, err
	}
	return e.c.encodeEmbedding(emb, audit)
}

// EncodeRerank encodes rerank into wire format.
func (e *Endpoint) EncodeRerank(rr *RerankRequest, audit Auditor) ([]byte, error) {
	if e.c.operation != OperationRerankCreate {
		return nil, fmt.Errorf("retrieval: encode %s: request has no embedding content", e.Key)
	}
	return e.c.encodeRerank(rr, audit)
}

func (e *Endpoint) checkInputTypes(emb *EmbeddingRequest, audit Auditor) error {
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
		return fmt.Errorf("retrieval: encode %s: inputs with different input types must be sent in separate calls", e.Key)
	case e.c.inputTypes:

		if len(emb.Inputs) > 0 && emb.Inputs[0].InputType != "" {
			emb.InputType = emb.Inputs[0].InputType
			for i := range emb.Inputs {
				emb.Inputs[i].InputType = ""
			}
		}
	case emb.InputType == "" && (mixed || (len(emb.Inputs) > 0 && emb.Inputs[0].InputType != "")):
		audit.AuditLossy("$.input_type", e.Key+" has no input type field")
	}
	return nil
}

func (e *Endpoint) checkValueTypes(emb *EmbeddingRequest, audit Auditor) error {
	want := emb.RequestedValueTypes()
	supported := e.c.valueTypes
	if len(supported) == 0 {
		supported = []ValueType{ValueFloat}
	}
	if len(want) > 1 && !e.c.multiValueTypes {
		return e.lossyValueTypes(want, "requests one value type per call", audit)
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
			return e.lossyValueTypes(want, "cannot return "+string(t)+" vectors", audit)
		}
	}
	return nil
}

func (e *Endpoint) lossyValueTypes(want []ValueType, why string, audit Auditor) error {
	names := make([]string, len(want))
	for i, t := range want {
		names[i] = string(t)
	}
	reason := fmt.Sprintf("%s %s; the gateway does not quantize vectors (requested %s)", e.Key, why, strings.Join(names, ", "))
	audit.AuditLossy("$.embedding.value_types", reason)
	return unprocessable(reason)
}

// DecodeResponse decodes response from wire format.
func (e *Endpoint) DecodeResponse(body []byte) (*Response, error) {
	return e.decode(body, true)
}

// ReadFacts handles read facts.
func (e *Endpoint) ReadFacts(body []byte) (*Response, error) {
	return e.decode(body, false)
}

func (e *Endpoint) decode(body []byte, full bool) (*Response, error) {
	if err := structure.CheckUTF8("response body", body); err != nil {
		return nil, fmt.Errorf("retrieval: decode %s response: %w", e.Key, err)
	}
	resp, err := e.c.decodeResponse(body, full)
	if err != nil {
		return nil, fmt.Errorf("retrieval: decode %s response: %w", e.Key, err)
	}
	usage, err := UsageOf(e.ep, body)
	if err != nil {
		return nil, fmt.Errorf("retrieval: %s usage: %w", e.Key, err)
	}
	if e.c.responseUsage != nil {
		if err := e.c.responseUsage(body, &usage); err != nil {
			return nil, fmt.Errorf("retrieval: %s usage: %w", e.Key, err)
		}
	}
	resp.Usage = usage
	if resp.FinalModel == "" {
		resp.FinalModel = resp.Model
	}
	return resp, nil
}

// EncodeResponse encodes response into wire format.
func (e *Endpoint) EncodeResponse(resp *Response) ([]byte, error) {
	if resp == nil {
		return nil, fmt.Errorf("retrieval: encode %s response: nil response", e.Key)
	}
	switch e.c.operation {
	case OperationEmbeddingCreate:
		if resp.Embedding == nil {
			return nil, fmt.Errorf("retrieval: encode %s response: response has no embedding result", e.Key)
		}

		for i := range resp.Embedding.Vectors {
			v := &resp.Embedding.Vectors[i]
			if v.Multi != nil && !e.c.multiVectors {
				return nil, fmt.Errorf("retrieval: encode %s response: vector %d holds several vectors for one input; the format carries one vector per input", e.Key, v.Index)
			}
			if v.Sparse != nil && !e.c.sparseVectors {
				return nil, fmt.Errorf("retrieval: encode %s response: vector %d is sparse; the format has no sparse vectors", e.Key, v.Index)
			}
		}
	case OperationRerankCreate:
		if resp.Rerank == nil {
			return nil, fmt.Errorf("retrieval: encode %s response: response has no rerank result", e.Key)
		}
	}
	if e.c.encodeResponse == nil {
		return nil, fmt.Errorf("retrieval: %s responses are forwarded only to the same format", e.Key)
	}
	return e.c.encodeResponse(resp)
}
