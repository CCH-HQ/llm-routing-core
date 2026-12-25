// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

//go:build !race

package structure

import (
	"bytes"
	"encoding/json"
	"unicode/utf8"

	"github.com/bytedance/sonic"
	sonicencoder "github.com/bytedance/sonic/encoder"
)

var jsEncoder = sonic.Config{
	SortMapKeys:      true,
	CompactMarshaler: true,
	NoEncoderNewline: true,
}.Froze()

var trustedEncoder = sonic.Config{
	EscapeHTML:              true,
	SortMapKeys:             true,
	NoValidateJSONMarshaler: true,
	NoEncoderNewline:        true,
}.Froze()

var rawEncoder = sonic.Config{
	EscapeHTML:       true,
	SortMapKeys:      true,
	CompactMarshaler: true,
	NoEncoderNewline: true,
}.Froze()

func encodeJSFallback(v any) ([]byte, error) {
	out, err := jsEncoder.Marshal(v)
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(out) || bytes.Contains(out, lineSeparator) || bytes.Contains(out, paragraphSeparator) {
		return stdEncodeJS(v)
	}
	return out, nil
}

func encodeRawFallback(v any) ([]byte, error) {
	out, err := rawEncoder.Marshal(v)
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(out) {
		return json.Marshal(v)
	}
	return out, nil
}

func encodeTrustedFallback(v any) ([]byte, error) {
	out, err := trustedEncoder.Marshal(v)
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(out) {
		return json.Marshal(v)
	}
	return out, nil
}

const promptOptions = sonicencoder.SortMapKeys | sonicencoder.NoValidateJSONMarshaler | sonicencoder.NoEncoderNewline

func encodePromptFallback(v any, size int) ([]byte, error) {
	buf := make([]byte, 0, size+size/8+4096)
	if err := sonicencoder.EncodeInto(&buf, v, promptOptions); err != nil {
		return nil, err
	}
	if !utf8.Valid(buf) {
		return json.Marshal(v)
	}
	return buf, nil
}
