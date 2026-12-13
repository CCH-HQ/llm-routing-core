// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package taskformat provides taskformat primitives.
package taskformat

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/vendorformat"
)

const (
	FormatLuma      = "luma"
	FormatMeshy     = "meshy"
	FormatTripo     = "tripo"
	FormatHunyuan3D = "hunyuan3d"
	FormatRodin     = "rodin"
)

var errorEncoders = map[string]func(statusCode int, clientError protocol.ClientError) ([]byte, error){
	FormatHunyuan3D: func(_ int, clientError protocol.ClientError) ([]byte, error) {
		return json.Marshal(map[string]any{"Response": map[string]any{"Error": map[string]string{"Code": clientError.Type, "Message": clientError.Message}}})
	},
	FormatRodin: func(_ int, clientError protocol.ClientError) ([]byte, error) {
		return json.Marshal(map[string]string{"error": clientError.Message})
	},
	FormatLuma: vendorformat.EncodeDetailError,
	FormatTripo: func(statusCode int, clientError protocol.ClientError) ([]byte, error) {
		return json.Marshal(map[string]any{"code": statusCode, "message": clientError.Message})
	},
	FormatMeshy: func(_ int, clientError protocol.ClientError) ([]byte, error) {
		return json.Marshal(map[string]string{"message": clientError.Message})
	},
}

// FormatNames handles format names.
func FormatNames() []string {
	names := make([]string, 0, len(errorEncoders))
	for name := range errorEncoders {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

type Adapter struct {
	vendorformat.Base
}

var _ protocol.Adapter = (*Adapter)(nil)

// NewAdapter constructs and initializes a adapter.
func NewAdapter(format string) *Adapter {
	if _, ok := errorEncoders[format]; !ok {
		return nil
	}
	return &Adapter{Base: vendorformat.Base{FormatName: format}}
}

// DecodeResponse decodes response from wire format.
func (a *Adapter) DecodeResponse(body []byte, headers http.Header) (*canonical.Response, error) {
	return decodeTaskObject(a.FormatName, body, headers)
}

func decodeTaskObject(format string, body []byte, headers http.Header) (*canonical.Response, error) {
	if !gjson.ValidBytes(body) || !gjson.ParseBytes(body).IsObject() {
		return nil, fmt.Errorf("%s decode response: body is not a JSON object", format)
	}
	return &canonical.Response{Shallow: true, RawHeaders: headers.Clone()}, nil
}

// EncodeResponse encodes response into wire format.
func (a *Adapter) EncodeResponse(_ *canonical.Response) ([]byte, error) {
	return nil, fmt.Errorf("%s encode response: task objects are written by the client task codec", a.FormatName)
}

// EncodeError encodes error into wire format.
func (a *Adapter) EncodeError(statusCode int, clientError protocol.ClientError) ([]byte, error) {
	if err := protocol.CheckErrorStatus(statusCode); err != nil {
		return nil, err
	}
	return errorEncoders[a.FormatName](statusCode, clientError)
}
