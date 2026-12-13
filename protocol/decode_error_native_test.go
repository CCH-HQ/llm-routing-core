//go:build (amd64 && go1.17 && !go1.28) || (arm64 && go1.20 && !go1.28)

package protocol_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/bytedance/sonic"

	"github.com/CCH-HQ/llm-routing-core/protocol"
)

var errDecodeSentinel = errors.New("decode sentinel")

func TestDecodeErrorWithoutContentDropsTheInput(t *testing.T) {
	const token = "untrusted-input-1234567890-abcdef-987654321"
	cases := map[string]string{
		"syntax":   `{"text":"` + token + `\q"}`,
		"mismatch": `{"text":["` + token + `"]}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			var v struct {
				Text string `json:"text"`
			}
			decodeErr := sonic.Unmarshal([]byte(body), &v)
			if decodeErr == nil || !carriesFragment(decodeErr.Error(), token) {
				t.Fatalf("sonic error = %v, want one that carries a piece of the token", decodeErr)
			}
			wrapped := fmt.Errorf("%w: frame: %w", errDecodeSentinel, decodeErr)
			got := protocol.DecodeErrorWithoutContent(wrapped)
			if carriesFragment(got.Error(), token) {
				t.Fatalf("stripped error still carries the input: %q", got.Error())
			}
			if !strings.HasPrefix(got.Error(), "decode sentinel: frame: ") || !strings.Contains(got.Error(), "at index") {
				t.Fatalf("stripped error = %q, want the outer text and the position", got.Error())
			}
			if !errors.Is(got, errDecodeSentinel) {
				t.Fatalf("errors.Is lost the sentinel: %v", got)
			}
			if errors.Unwrap(got) != nil {
				t.Fatalf("the stripped error unwraps to %v", errors.Unwrap(got))
			}
		})
	}
	plain := errors.New("plain")
	if got := protocol.DecodeErrorWithoutContent(plain); got != plain {
		t.Fatalf("an error without a sonic decode error changed: %v", got)
	}
	if protocol.DecodeErrorWithoutContent(nil) != nil {
		t.Fatal("nil error changed")
	}
}

func carriesFragment(text, value string) bool {
	for i := 0; i+8 <= len(value); i++ {
		if strings.Contains(text, value[i:i+8]) {
			return true
		}
	}
	return false
}
