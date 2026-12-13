// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imaging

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
		panic(fmt.Sprintf("imaging: codec %s is not declared in the conversion codecs", codecID))
	}
	info := &rulesgen.Codecs[idx]
	prefix := info.GoPackage + "."
	r.Func(prefix+"EncodeRequest", func(x *structure.Exchange) error { return encodeRequest(x, info) })
	r.Func(prefix+"DecodeRequest", func(x *structure.Exchange) error { return decodeRequest(x, info) })
	r.Func(prefix+"DecodeResponse", func(x *structure.Exchange) error { return decodeResponse(x, info) })
	r.Func(prefix+"EncodeResponse", func(x *structure.Exchange) error { return encodeResponse(x, info) })
	sc, ok := streamCodecs[info.FormatKey]
	if !ok {
		return
	}
	r.Decoder(prefix+"DecodeStream", func(call structure.Call) structure.StreamDecoder {
		ep, err := boundKey(call.Endpoint, info)
		if err != nil {
			return failedDecoder{err: err}
		}
		return sc.newStreamDecoder(ep.ep)
	})
	r.Encoder(prefix+"EncodeStream", func(call structure.Call) structure.StreamEncoder {
		ep, err := boundKey(call.Endpoint, info)
		if err != nil {
			return failedEncoder{err: err}
		}
		return sc.newStreamEncoder(ep.ep)
	})
}

func bound(x *structure.Exchange, info *rulesgen.Codec) (*Endpoint, error) {
	return boundKey(x.Call.Endpoint, info)
}

func boundKey(key string, info *rulesgen.Codec) (*Endpoint, error) {
	if key == "" {
		return nil, fmt.Errorf("imaging: %s: the conversion needs the endpoint key", info.ID)
	}
	ep, err := ForEndpoint(key)
	if err != nil {
		return nil, err
	}
	if ep.ep.Codec != info.ID {
		return nil, fmt.Errorf("imaging: endpoint %s is not of format %s", ep.Key, info.ID)
	}
	return ep, nil
}

func clientFormat(x *structure.Exchange, ep *Endpoint) string {
	if idx, ok := rulesgen.CodecIndex[x.Call.ClientCodec]; ok {
		return clientFormatOfKey(rulesgen.Codecs[idx].FormatKey)
	}
	return ClientFormatOf(ep.ep)
}

func encodeRequest(x *structure.Exchange, info *rulesgen.Codec) error {
	ep, err := bound(x, info)
	if err != nil {
		return err
	}
	req, err := composite.DecodeRequest(composite.KindImage, x.Call.Model, x.Canonical.JSON)
	if err != nil {
		return err
	}
	view, err := RequestFromComposite(req, info.ProviderNamespace, clientFormat(x, ep), x.Call.Streaming)
	if err != nil {
		return err
	}
	wire, err := ep.EncodeRequest(view, x)
	if err != nil {
		return err
	}
	x.Wire.Body, x.Wire.Form = wire.Body, wire.Form
	for name, values := range wire.Header {
		x.Wire.Header[name] = values
	}
	if len(wire.Query) > 0 {
		if x.Wire.Query == nil {
			x.Wire.Query = make(map[string][]string, len(wire.Query))
		}
		for name, values := range wire.Query {
			x.Wire.Query[name] = append([]string(nil), values...)
		}
	}
	return nil
}

func decodeRequest(x *structure.Exchange, info *rulesgen.Codec) error {
	ep, err := bound(x, info)
	if err != nil {
		return err
	}
	body, contentType, err := multipartBody(x.Wire)
	if err != nil {
		return err
	}
	header := x.Wire.Header.Clone()
	if contentType != "" {
		header.Set("Content-Type", contentType)
	}
	req, err := ep.DecodeRequest(body, header, x.Call.Model)
	if err != nil {
		return err
	}
	out, err := RequestToComposite(req, ep.Key)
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

func decodeResponse(x *structure.Exchange, info *rulesgen.Codec) error {
	ep, err := bound(x, info)
	if err != nil {
		return err
	}
	resp, err := ep.DecodeResponse(x.Wire.Body, x.Wire.Header)
	if err != nil {
		return err
	}
	out, err := ResponseToComposite(resp)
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
	resp, err := composite.DecodeResponse(composite.KindImage, x.Canonical.JSON)
	if err != nil {
		return err
	}
	view, err := ResponseFromComposite(resp, x.Call.CanonicalRequest)
	if err != nil {
		return err
	}
	body, mediaType, err := ep.EncodeResponse(view)
	if err != nil {
		return err
	}
	x.Wire.Body = body
	if mediaType != "" {
		x.Wire.Header.Set("Content-Type", mediaType)
	}
	return nil
}
