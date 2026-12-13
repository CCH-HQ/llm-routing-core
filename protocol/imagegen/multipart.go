// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imagegen

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

type multipartForm struct {
	fields map[string]string
	files  map[string][]canonical.MediaRef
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
	form := multipartForm{fields: map[string]string{}, files: map[string][]canonical.MediaRef{}}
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
		text := ""
		if part.FileName() == "" {
			text = string(data)
		}
		if err := structure.CheckFormUTF8("request body", name, part.FileName(), part.Header.Get("Content-Type"), text); err != nil {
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
		form.files[name] = append(form.files[name], canonical.MediaRef{
			Kind:      canonical.MediaKindImage,
			MIMEType:  mediaType,
			Filename:  part.FileName(),
			SizeBytes: int64(len(data)),
			Inline:    data,
		})
	}
}

type multipartWriter struct {
	buf    *bytes.Buffer
	writer *multipart.Writer
}

func newMultipartWriter() *multipartWriter {
	buf := bytes.NewBuffer(nil)
	return &multipartWriter{buf: buf, writer: multipart.NewWriter(buf)}
}

func (w *multipartWriter) field(name, value string) error {
	return w.writer.WriteField(name, value)
}

func (w *multipartWriter) file(name, baseName string, ref canonical.MediaRef) error {
	mediaType := ref.MIMEType
	if mediaType == "" {
		mediaType = "image/png"
	}
	filename := ref.Filename
	if filename == "" {
		filename = baseName + extensionFor(mediaType)
	}
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename=%q`, name, filename))
	header.Set("Content-Type", mediaType)
	part, err := w.writer.CreatePart(header)
	if err != nil {
		return err
	}
	return copyMedia(part, ref)
}

func copyMedia(dst io.Writer, ref canonical.MediaRef) error {
	switch {
	case len(ref.Inline) > 0:
		_, err := dst.Write(ref.Inline)
		return err
	case ref.BodyRef != nil && ref.BodyRef.SpoolPath != "":
		f, err := os.Open(ref.BodyRef.SpoolPath)
		if err != nil {
			return fmt.Errorf("open spooled media: %w", err)
		}
		_, copyErr := io.Copy(dst, f)
		return errors.Join(copyErr, f.Close())
	}
	return canonical.ErrMediaRefUnreadable
}

func (w *multipartWriter) close() ([]byte, string, error) {
	if err := w.writer.Close(); err != nil {
		return nil, "", err
	}
	return w.buf.Bytes(), w.writer.FormDataContentType(), nil
}

func extensionFor(mediaType string) string {
	switch canonical.ImageFormatOf(mediaType) {
	case "jpeg":
		return ".jpg"
	case "webp":
		return ".webp"
	case "gif":
		return ".gif"
	}
	return ".png"
}
