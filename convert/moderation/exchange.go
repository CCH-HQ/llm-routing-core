// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package moderation

import (
	"fmt"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	rulesgen "github.com/CCH-HQ/llm-routing-core/convert/rules/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var formats = map[string]string{
	"openai_moderation":       FormatOpenAI,
	"mistral_moderation":      FormatMistral,
	"mistral_chat_moderation": FormatMistralChat,
	"google_model_armor":      FormatModelArmor,
	"azure_content_safety":    FormatAzureContentSafety,
}

// Register handles register.
func Register(r *structure.Registry, codecID string) {
	idx, ok := rulesgen.CodecIndex[codecID]
	if !ok {
		panic(fmt.Sprintf("moderation: codec %s is not declared in the conversion codecs", codecID))
	}
	format, ok := formats[codecID]
	if !ok {
		panic(fmt.Sprintf("moderation: codec %s is not a moderation format", codecID))
	}
	info := &rulesgen.Codecs[idx]
	prefix := info.GoPackage + "."
	bound := func(x *structure.Exchange) error {
		ep, ok := catalog.EndpointByID(x.Call.Endpoint)
		if !ok {
			return fmt.Errorf("moderation: %s: endpoint %q is not in the catalog", codecID, x.Call.Endpoint)
		}
		if ep.Codec != codecID {
			return fmt.Errorf("moderation: endpoint %s is not of format %s", ep.Key, codecID)
		}
		return nil
	}
	r.Func(prefix+"EncodeRequest", func(x *structure.Exchange) error {
		if err := bound(x); err != nil {
			return err
		}
		req, err := composite.DecodeRequest(composite.KindModeration, x.Call.Model, x.Canonical.JSON)
		if err != nil {
			return err
		}
		view, err := RequestFromComposite(req)
		if err != nil {
			return err
		}
		body, err := EncodeRequest(format, x.Call.Model, view)
		if err != nil {
			return err
		}
		x.Wire.Body = body
		return nil
	})
	r.Func(prefix+"DecodeRequest", func(x *structure.Exchange) error {
		if err := bound(x); err != nil {
			return err
		}
		view, err := DecodeRequest(format, x.Wire.Body)
		if err != nil {
			return err
		}
		payload, err := RequestToComposite(view, x.Call.Model).MarshalPayload()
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
		view, err := DecodeResponseForFormat(format, x.Wire.Body)
		if err != nil {
			return err
		}
		payload, err := ResponseToComposite(view).MarshalPayload()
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
		resp, err := composite.DecodeResponse(composite.KindModeration, x.Canonical.JSON)
		if err != nil {
			return err
		}
		view, err := ResponseFromComposite(resp)
		if err != nil {
			return err
		}
		body, err := EncodeResponse(format, view)
		if err != nil {
			return err
		}
		x.Wire.Body = body
		return nil
	})
}
