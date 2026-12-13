// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package structure

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/textproto"
	"strings"
)

var quoteEscaper = strings.NewReplacer("\\", "\\\\", `"`, "\\\"")

// ReadForm handles read form.
func ReadForm(body []byte, contentType string) (*Form, error) {
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return nil, fmt.Errorf("structure: parse the multipart content type: %w", err)
	}
	if !strings.HasPrefix(mediaType, "multipart/") || params["boundary"] == "" {
		return nil, fmt.Errorf("structure: content type %q is not multipart with a boundary", mediaType)
	}
	reader := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	form := &Form{}
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			return form, nil
		}
		if err != nil {
			return nil, fmt.Errorf("structure: read a multipart field: %w", err)
		}
		data, err := io.ReadAll(part)
		if err != nil {
			return nil, fmt.Errorf("structure: read multipart field %q: %w", part.FormName(), err)
		}
		if part.FileName() == "" {
			form.Add(part.FormName(), string(data))
			continue
		}
		mediaType := part.Header.Get("Content-Type")
		if mediaType == "" {
			mediaType = ExtensionToMediaType(part.FileName())
		}
		form.AddFile(part.FormName(), FormFile{Filename: part.FileName(), MediaType: mediaType, Data: data})
	}
}

// Encode handles encode.
func (f *Form) Encode() ([]byte, string, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, field := range f.Fields {
		if field.File == nil {
			if err := w.WriteField(field.Name, field.Value); err != nil {
				return nil, "", fmt.Errorf("structure: write multipart field %q: %w", field.Name, err)
			}
			continue
		}
		header := make(textproto.MIMEHeader)
		header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`,
			quoteEscaper.Replace(field.Name), quoteEscaper.Replace(field.File.Filename)))
		mediaType := field.File.MediaType
		if mediaType == "" {
			mediaType = "application/octet-stream"
		}
		header.Set("Content-Type", mediaType)
		part, err := w.CreatePart(header)
		if err != nil {
			return nil, "", fmt.Errorf("structure: write multipart file %q: %w", field.Name, err)
		}
		if _, err := part.Write(field.File.Data); err != nil {
			return nil, "", fmt.Errorf("structure: write multipart file %q: %w", field.Name, err)
		}
	}
	if err := w.Close(); err != nil {
		return nil, "", fmt.Errorf("structure: close the multipart body: %w", err)
	}
	return buf.Bytes(), w.FormDataContentType(), nil
}
