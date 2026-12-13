//go:build (amd64 && go1.17 && !go1.28) || (arm64 && go1.20 && !go1.28)

package protocol

import (
	"errors"
	"fmt"
	"strings"

	"github.com/bytedance/sonic/decoder"
)

// DecodeErrorWithoutContent decodes error without content from wire format.
func DecodeErrorWithoutContent(err error) error {
	if err == nil {
		return nil
	}
	found := sonicDecodeErrors(err, nil)
	if len(found) == 0 {
		return err
	}
	text := err.Error()
	replaced := false
	for _, f := range found {
		inner := f.err.Error()
		if strings.Contains(text, inner) {
			text = strings.ReplaceAll(text, inner, f.free)
			replaced = true
		}
	}
	if !replaced {

		frees := make([]string, len(found))
		for i, f := range found {
			frees[i] = f.free
		}
		text = strings.Join(frees, "; ")
	}
	return &withoutContent{text: text, err: err}
}

type withoutContent struct {
	text string
	err  error
}

func (e *withoutContent) Error() string { return e.text }

func (e *withoutContent) Is(target error) bool { return errors.Is(e.err, target) }

type sonicDecode struct {
	err  error
	free string
}

func sonicDecodeErrors(err error, out []sonicDecode) []sonicDecode {
	switch e := err.(type) {
	case nil:
		return out
	case decoder.SyntaxError:
		return append(out, sonicDecode{err: e, free: fmt.Sprintf("Syntax error at index %d: %s", e.Pos, e.Message())})
	case *decoder.SyntaxError:
		return append(out, sonicDecode{err: e, free: fmt.Sprintf("Syntax error at index %d: %s", e.Pos, e.Message())})
	case decoder.MismatchTypeError:
		return append(out, sonicDecode{err: e, free: fmt.Sprintf("Mismatch type %s at index %d", e.Type, e.Pos)})
	case *decoder.MismatchTypeError:
		return append(out, sonicDecode{err: e, free: fmt.Sprintf("Mismatch type %s at index %d", e.Type, e.Pos)})
	case interface{ Unwrap() []error }:
		for _, inner := range e.Unwrap() {
			out = sonicDecodeErrors(inner, out)
		}
		return out
	case interface{ Unwrap() error }:
		return sonicDecodeErrors(e.Unwrap(), out)
	}
	return out
}
