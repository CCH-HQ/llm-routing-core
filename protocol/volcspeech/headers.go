package volcspeech

import (
	"net/http"
	"strings"

	"github.com/google/uuid"
)

const (
	HeaderResourceID  = "X-Api-Resource-Id"
	HeaderConnectID   = "X-Api-Connect-Id"
	HeaderRequestID   = "X-Api-Request-Id"
	HeaderUsageReturn = "X-Control-Require-Usage-Tokens-Return"
)

// ConfigureDialHeaders handles configure dial headers.
func ConfigureDialHeaders(h http.Header, model string, usage bool) {
	if model != "" {
		h.Set(HeaderResourceID, model)
	}
	h.Set(HeaderConnectID, uuid.NewString())
	if h.Get(HeaderRequestID) == "" {
		h.Set(HeaderRequestID, uuid.NewString())
	}
	if usage {
		current := h.Get(HeaderUsageReturn)
		if current != "*" && !containsToken(current, "text_words") {
			if current == "" {
				h.Set(HeaderUsageReturn, "text_words")
			} else {
				h.Set(HeaderUsageReturn, current+",text_words")
			}
		}
	}
}

func containsToken(list, token string) bool {
	for _, part := range strings.Split(list, ",") {
		if strings.TrimSpace(part) == token {
			return true
		}
	}
	return false
}
