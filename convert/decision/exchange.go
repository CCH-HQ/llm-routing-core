// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package decision

import (
	"fmt"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	rulesgen "github.com/CCH-HQ/llm-routing-core/convert/rules/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var formats = map[string]string{
	"openai_decisions":   FormatDecisions,
	"typesafe_systemone": FormatSystemOne,
	"google_decisions":   FormatGoogle,
	"cloudflare_clef":    FormatCloudflareClef,
}

// Register handles register.
func Register(r *structure.Registry, codecID string) {
	idx, ok := rulesgen.CodecIndex[codecID]
	if !ok {
		panic(fmt.Sprintf("decision: codec %s is not declared in the conversion codecs", codecID))
	}
	format, ok := formats[codecID]
	if !ok {
		panic(fmt.Sprintf("decision: codec %s is not an evaluation format", codecID))
	}
	prefix := rulesgen.Codecs[idx].GoPackage + "."
	bound := func(x *structure.Exchange) error {
		ep, ok := catalog.EndpointByID(x.Call.Endpoint)
		if !ok {
			return fmt.Errorf("decision: %s: endpoint %q is not in the catalog", codecID, x.Call.Endpoint)
		}
		if ep.Codec != codecID {
			return fmt.Errorf("decision: endpoint %s is not of format %s", ep.Key, codecID)
		}
		return nil
	}
	r.Func(prefix+"EncodeRequest", func(x *structure.Exchange) error {
		if err := bound(x); err != nil {
			return err
		}
		req, err := composite.DecodeRequest(composite.KindDecision, x.Call.Model, x.Canonical.JSON)
		if err != nil {
			return err
		}
		if format == FormatSystemOne {
			if err := CheckSystemOneEndpoint(x.Call.Endpoint, req.Decision); err != nil {
				return err
			}
		}
		body, err := EncodeRequest(format, x.Call.Model, req.Decision)
		if err != nil {
			return err
		}
		x.Wire.Body = body
		if format == FormatSystemOne && x.Call.Endpoint != DashScopeSystemOneEndpoint {
			for name, values := range SystemOneHeaders(req.Decision) {
				x.Wire.Header[name] = values
			}
		}
		return nil
	})
	r.Func(prefix+"DecodeRequest", func(x *structure.Exchange) error {
		if err := bound(x); err != nil {
			return err
		}
		req, _, err := DecodeRequest(format, x.Wire.Body)
		if err != nil {
			return err
		}
		PreserveStateText(req)
		payload, err := (&composite.Request{Kind: composite.KindDecision, Model: x.Call.Model, Decision: req}).MarshalPayload()
		if err != nil {
			return err
		}
		x.Canonical.JSON = payload
		return nil
	})
	r.Func(prefix+"DecodeResponse", func(x *structure.Exchange) error {
		if err := bound(x); err != nil {
			return err
		}
		req, err := callRequest(x)
		if err != nil {
			return err
		}
		resp, err := DecodeResponse(format, x.Wire.Body, req)
		if err != nil {
			return err
		}
		payload, err := (&composite.Response{Kind: composite.KindDecision, Decision: resp}).MarshalPayload()
		if err != nil {
			return err
		}
		x.Canonical.JSON = payload
		return nil
	})
	r.Func(prefix+"EncodeResponse", func(x *structure.Exchange) error {
		if err := bound(x); err != nil {
			return err
		}
		req, err := callRequest(x)
		if err != nil {
			return err
		}
		resp, err := composite.DecodeResponse(composite.KindDecision, x.Canonical.JSON)
		if err != nil {
			return err
		}
		body, err := EncodeResponse(format, ResponseInputOf(resp.Decision, req))
		if err != nil {
			return err
		}
		x.Wire.Body = body
		return nil
	})
}

func callRequest(x *structure.Exchange) (*composite.DecisionRequest, error) {
	if len(x.Call.CanonicalRequest) == 0 {
		return nil, fmt.Errorf("decision: the evaluation response conversion needs the request questions (Call.CanonicalRequest)")
	}
	req, err := composite.DecodeRequest(composite.KindDecision, x.Call.Model, x.Call.CanonicalRequest)
	if err != nil {
		return nil, err
	}
	return req.Decision, nil
}

// DecodeResponse decodes response from wire format.
func DecodeResponse(format string, body []byte, req *composite.DecisionRequest) (*composite.DecisionResponse, error) {
	facts, err := ReadFormatFacts(format, body)
	if err != nil {
		return nil, err
	}
	resp, err := DecodeAnswers(format, body, req)
	if err != nil {
		return nil, err
	}
	if facts.ID != "" || facts.Model != "" {
		resp.Response = &v4.DecisionModelResultResponse{}
		if facts.ID != "" {
			resp.Response.ID = &facts.ID
		}
		if facts.Model != "" {
			resp.Response.ModelID = &facts.Model
		}
	}
	if facts.InputTokens != 0 {
		in := facts.InputTokens
		resp.Usage = &v4.DecisionModelResultUsage{InputTokens: &in}
	}
	if facts.Unbilled != nil {
		if resp.Ext == nil {
			resp.Ext = &composite.ResponseExt{}
		}
		resp.Ext.UsageExtension = &ext.UsageExtension{Unbilled: facts.Unbilled}
	}
	return resp, nil
}

// ResponseInputOf handles response input of.
func ResponseInputOf(resp *composite.DecisionResponse, req *composite.DecisionRequest) ResponseInput {
	in := ResponseInput{Request: req, Result: resp}
	if r := resp.Response; r != nil && r.ModelID != nil {
		in.Model = *r.ModelID
	}
	if u := resp.Usage; u != nil {
		if u.InputTokens != nil {
			in.Usage.InputTokens = *u.InputTokens
		}
		if u.OutputTokens != nil {
			in.Usage.OutputTokens = *u.OutputTokens
		}
	}
	if resp.Ext != nil && resp.Ext.UsageExtension != nil {
		in.Usage.Unbilled = resp.Ext.UsageExtension.Unbilled
	}
	return in
}
