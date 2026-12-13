// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package retrieval

import (
	"fmt"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	rulesgen "github.com/CCH-HQ/llm-routing-core/convert/rules/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// Register handles register.
func Register(r *structure.Registry, codecID string) {
	idx, ok := rulesgen.CodecIndex[codecID]
	if !ok {
		panic(fmt.Sprintf("retrieval: codec %s is not declared in the conversion codecs", codecID))
	}
	info := &rulesgen.Codecs[idx]
	prefix := info.GoPackage + "."
	r.Func(prefix+"EncodeRequest", func(x *structure.Exchange) error { return encodeRequest(x, info) })
	r.Func(prefix+"DecodeRequest", func(x *structure.Exchange) error { return decodeRequest(x, info) })
	r.Func(prefix+"DecodeResponse", func(x *structure.Exchange) error { return decodeResponse(x, info) })
	r.Func(prefix+"EncodeResponse", func(x *structure.Exchange) error { return encodeResponse(x, info) })
}

func kindOf(ep *Endpoint) composite.ModelKind {
	if ep.Operation() == OperationRerankCreate {
		return composite.KindReranking
	}
	return composite.KindEmbedding
}

func bound(x *structure.Exchange, info *rulesgen.Codec) (*Endpoint, error) {
	if x.Call.Endpoint == "" {
		return nil, fmt.Errorf("retrieval: %s: the conversion needs the endpoint key", info.ID)
	}
	ep, err := ForEndpoint(x.Call.Endpoint)
	if err != nil {
		return nil, err
	}
	if ep.ep.Codec != info.ID {
		return nil, fmt.Errorf("retrieval: endpoint %s is not of format %s", ep.Key, info.ID)
	}
	return ep, nil
}

func encodeRequest(x *structure.Exchange, info *rulesgen.Codec) error {
	ep, err := bound(x, info)
	if err != nil {
		return err
	}
	namespace := info.ProviderNamespace
	req, err := composite.DecodeRequest(kindOf(ep), x.Call.Model, x.Canonical.JSON)
	if err != nil {
		return err
	}
	var body []byte
	switch req.Kind {
	case composite.KindReranking:
		rr, err := RerankFromComposite(req, namespace)
		if err != nil {
			return err
		}
		body, err = ep.EncodeRerank(rr, x)
		if err != nil {
			return err
		}
	default:
		emb, err := EmbeddingFromComposite(req, namespace)
		if err != nil {
			return err
		}
		body, err = ep.EncodeEmbedding(emb, x)
		if err != nil {
			return err
		}
	}
	x.Wire.Body = body
	return nil
}

func decodeRequest(x *structure.Exchange, info *rulesgen.Codec) error {
	ep, err := bound(x, info)
	if err != nil {
		return err
	}
	audit := &DecodeAudit{}
	var req *composite.Request
	switch ep.Operation() {
	case OperationRerankCreate:
		rr, err := ep.DecodeRerank(x.Wire.Body, audit)
		if err != nil {
			return err
		}
		rr.Model = x.Call.Model
		if req, err = RerankToComposite(rr, audit, ep.Key); err != nil {
			return err
		}
	default:
		emb, err := ep.DecodeEmbedding(x.Wire.Body, audit)
		if err != nil {
			return err
		}
		emb.Model = x.Call.Model
		if req, err = EmbeddingToComposite(emb, audit, ep.Key); err != nil {
			return err
		}
	}
	payload, err := req.MarshalPayload()
	if err != nil {
		return err
	}
	x.Canonical.JSON = payload
	return nil
}

func rerankRecordIDsFromCall(call structure.Call, namespace string) []string {
	if call.Request != nil && len(call.Request.Body) > 0 {
		var rr RerankRequest
		if err := decodeGoogleRank(call.Request.Body, &rr, &DecodeAudit{}); err == nil && len(rr.RecordIDs) > 0 {
			return rr.RecordIDs
		}
	}
	if len(call.CanonicalRequest) > 0 {
		if req, err := composite.DecodeRequest(composite.KindReranking, call.Model, call.CanonicalRequest); err == nil {
			if rr, err := RerankFromComposite(req, namespace); err == nil && len(rr.RecordIDs) > 0 {
				return rr.RecordIDs
			}
		}
	}
	return nil
}

func decodeResponse(x *structure.Exchange, info *rulesgen.Codec) error {
	ep, err := bound(x, info)
	if err != nil {
		return err
	}
	resp, err := ep.DecodeResponse(x.Wire.Body)
	if err != nil {
		return err
	}
	if resp.Rerank != nil {
		if ids := rerankRecordIDsFromCall(x.Call, info.ProviderNamespace); len(ids) > 0 {
			ResolveRerankRecordIDs(ids, resp.Rerank)
			SortHits(resp.Rerank.Results)
		}
	}
	out, err := ResponseToComposite(resp, ep.Operation())
	if err != nil {
		return err
	}
	payload, err := out.MarshalPayload()
	if err != nil {
		return err
	}
	x.Canonical.JSON = payload
	return nil
}

func encodeResponse(x *structure.Exchange, info *rulesgen.Codec) error {
	ep, err := bound(x, info)
	if err != nil {
		return err
	}
	r, err := composite.DecodeResponse(kindOf(ep), x.Canonical.JSON)
	if err != nil {
		return err
	}
	resp, err := ResponseFromComposite(r)
	if err != nil {
		return err
	}
	if resp.Rerank != nil && len(resp.Rerank.RecordIDs) == 0 {
		if ids := rerankRecordIDsFromCall(x.Call, info.ProviderNamespace); len(ids) > 0 {
			resp.Rerank.RecordIDs = ids
		}
	}
	body, err := ep.EncodeResponse(resp)
	if err != nil {
		return err
	}
	x.Wire.Body = body
	return nil
}
