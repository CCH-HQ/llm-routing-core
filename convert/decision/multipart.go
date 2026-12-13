// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package decision

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/CCH-HQ/llm-routing-core/routingerr"
)

const systemOneRequestPart = "request"

// NormalizeSystemOneMultipart handles normalize system one multipart.
func NormalizeSystemOneMultipart(contentType string, body []byte) ([]byte, error) {
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil || !strings.EqualFold(mediaType, "multipart/form-data") || params["boundary"] == "" {
		return nil, multipartError("the SystemOne request is not multipart/form-data with a boundary")
	}
	reader := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	var request []byte
	images := map[string][]byte{}
	var order []string
	for index := 0; ; index++ {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, multipartError("the multipart body is malformed: " + err.Error())
		}
		name := part.FormName()
		data, err := io.ReadAll(part)
		if err != nil {
			return nil, multipartError("the multipart body is malformed: " + err.Error())
		}
		switch {
		case index == 0:
			if name != systemOneRequestPart {
				return nil, multipartError(`the first part must be named "request" and hold the JSON request`)
			}
			request = data
		case name == "" || name == systemOneRequestPart:
			return nil, multipartError(fmt.Sprintf("image part %d needs a unique, non-empty name other than request", index))
		default:
			if _, dup := images[name]; dup {
				return nil, multipartError(fmt.Sprintf("part name %q is used twice", name))
			}
			if !imagePartContentType(part.Header.Get("Content-Type")) {
				return nil, multipartError(fmt.Sprintf("part %q has content type %q; image parts are image/png, image/jpeg, image/jpg or application/octet-stream", name, part.Header.Get("Content-Type")))
			}
			images[name] = data
			order = append(order, name)
		}
	}
	if request == nil {
		return nil, multipartError(`the multipart body has no "request" part`)
	}
	if !gjson.ValidBytes(request) || !gjson.ParseBytes(request).IsObject() {
		return nil, multipartError(`the "request" part is not a JSON object`)
	}
	assets := gjson.GetBytes(request, "assets")
	if !assets.IsObject() {
		for _, name := range order {
			return nil, multipartError(fmt.Sprintf("part %q is not used by any asset", name))
		}
		return request, nil
	}
	claimed := map[string]bool{}
	rebuilt := &orderedObject{}
	var assetErr error
	assets.ForEach(func(reference, asset gjson.Result) bool {
		partName := asset.Get("part")
		if !partName.Exists() {
			rebuilt.set(reference.Str, rawJSON(asset.Raw))
			return true
		}
		data, ok := images[partName.Str]
		if !ok {
			assetErr = multipartError(fmt.Sprintf("assets[%q] names part %q, which the request does not have", reference.Str, partName.Str))
			return false
		}
		if claimed[partName.Str] {
			assetErr = multipartError(fmt.Sprintf("part %q is used by more than one asset", partName.Str))
			return false
		}
		claimed[partName.Str] = true
		format, ok := systemOneFormat(http.DetectContentType(data))
		if !ok {
			assetErr = multipartError(fmt.Sprintf("part %q is not a PNG or JPEG image", partName.Str))
			return false
		}
		entry := &orderedObject{}
		entry.set("type", "image")
		entry.set("format", format)
		entry.set("data_base64", base64.StdEncoding.EncodeToString(data))
		rebuilt.set(reference.Str, entry)
		return true
	})
	if assetErr != nil {
		return nil, assetErr
	}
	for _, name := range order {
		if !claimed[name] {
			return nil, multipartError(fmt.Sprintf("part %q is not used by any asset", name))
		}
	}
	encoded, err := rebuilt.MarshalJSON()
	if err != nil {
		return nil, err
	}
	return sjson.SetRawBytes(request, "assets", encoded)
}

type rawJSON string

// MarshalJSON handles marshal JSON.
func (r rawJSON) MarshalJSON() ([]byte, error) { return []byte(r), nil }

func imagePartContentType(contentType string) bool {
	if contentType == "" {
		return true
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}
	switch strings.ToLower(mediaType) {
	case "image/png", "image/jpeg", "image/jpg", "application/octet-stream":
		return true
	}
	return false
}

func multipartError(message string) error {
	return routingerr.New(routingerr.KindInvalidParam, "TypeSafe SystemOne multipart request: "+message)
}
