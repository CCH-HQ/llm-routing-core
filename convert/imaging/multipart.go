// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imaging

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"

	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

type multipartForm struct {
	fields map[string]string
	files  map[string][]Ref
}

func readMultipart(body []byte, contentType string) (multipartForm, error) {
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return multipartForm{}, fmt.Errorf("multipart content type: %w", err)
	}
	boundary := params["boundary"]
	if boundary == "" {
		return multipartForm{}, errors.New("multipart content type has no boundary")
	}
	form := multipartForm{fields: map[string]string{}, files: map[string][]Ref{}}
	reader := multipart.NewReader(bytes.NewReader(body), boundary)
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			return form, nil
		}
		if err != nil {
			return multipartForm{}, fmt.Errorf("multipart part: %w", err)
		}
		name := part.FormName()
		data, err := io.ReadAll(part)
		if err != nil {
			return multipartForm{}, fmt.Errorf("multipart read %s: %w", name, err)
		}
		if err := checkPartUTF8(part, data); err != nil {
			return multipartForm{}, err
		}
		if part.FileName() == "" {
			form.fields[name] = string(data)
			continue
		}
		mediaType := part.Header.Get("Content-Type")
		if mediaType == "" || mediaType == "application/octet-stream" {
			mediaType = http.DetectContentType(data)
		}
		form.files[name] = append(form.files[name], Ref{MIMEType: mediaType, Filename: part.FileName(), Data: data})
	}
}

func checkPartUTF8(part *multipart.Part, data []byte) error {
	text := ""
	if part.FileName() == "" {
		text = string(data)
	}
	return structure.CheckFormUTF8("request body", part.FormName(), part.FileName(), part.Header.Get("Content-Type"), text)
}

func formFile(form *structure.Form, name, baseName string, ref Ref) error {
	data, err := ref.Bytes()
	if err != nil {
		return err
	}
	mediaType := ref.MIMEType
	if mediaType == "" {
		mediaType = "image/png"
	}
	filename := ref.Filename
	if filename == "" {
		filename = baseName + extensionFor(mediaType)
	}
	form.AddFile(name, structure.FormFile{Filename: filename, MediaType: mediaType, Data: data})
	return nil
}

func extensionFor(mediaType string) string {
	switch FormatOf(mediaType) {
	case "jpeg":
		return ".jpg"
	case "webp":
		return ".webp"
	case "gif":
		return ".gif"
	case "svg":
		return ".svg"
	}
	return ".png"
}

func multipartBody(wire *structure.Wire) ([]byte, string, error) {
	if wire.Form == nil {
		return wire.Body, wire.Header.Get("Content-Type"), nil
	}
	return wire.Form.Encode()
}
