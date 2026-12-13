// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/oklog/ulid/v2"
	"golang.org/x/text/unicode/norm"
)

// TaskIDPrefix is the canonical gateway asynchronous task identifier prefix.
const TaskIDPrefix = "cchp_"

const taskIDLen = len(TaskIDPrefix) + ulid.EncodedSize

var plainHTTPAllowedHook atomic.Pointer[func() bool]

// SetPlainHTTPAllowed installs or clears (when nil) a policy callback reporting
// whether plain http:// upstream media download URLs are permitted (e.g., in
// explicitly configured insecure intranet test deployments). By default only
// https:// URLs are accepted.
func SetPlainHTTPAllowed(fn func() bool) {
	if fn == nil {
		plainHTTPAllowedHook.Store(nil)
		return
	}
	plainHTTPAllowedHook.Store(&fn)
}

func schemeAllowed(scheme string) bool {
	if strings.EqualFold(scheme, "https") {
		return true
	}
	if !strings.EqualFold(scheme, "http") {
		return false
	}
	p := plainHTTPAllowedHook.Load()
	return p != nil && *p != nil && (*p)()
}

// NewTaskID issues a time-ordered gateway task ID (cchp_<ULID>).
func NewTaskID(now time.Time) (string, error) {
	id, err := ulid.New(ulid.Timestamp(now), rand.Reader)
	if err != nil {
		return "", fmt.Errorf("mediatask: issue task id: %w", err)
	}
	return TaskIDPrefix + id.String(), nil
}

// ParseTaskID extracts the canonical cchp_<ULID> identifier from a bare task ID,
// a format-prefixed ID (such as video_cchp_<ULID>), or a slash-delimited resource
// name (such as models/<model>/operations/cchp_<ULID>).
func ParseTaskID(id string) (string, bool) {
	id = strings.TrimSpace(id)
	if i := strings.LastIndexByte(id, '/'); i >= 0 {
		id = id[i+1:]
	}
	i := strings.LastIndex(id, TaskIDPrefix)
	if i < 0 {
		return "", false
	}
	if i > 0 && id[i-1] != '_' {
		return "", false
	}
	candidate := id[i:]
	if len(candidate) != taskIDLen {
		return "", false
	}
	if _, err := ulid.ParseStrict(candidate[len(TaskIDPrefix):]); err != nil {
		return "", false
	}
	return candidate, true
}

// PromptDigest computes the SHA-256 digest of prompt after NFC normalization and
// whitespace folding, returning nil when prompt contains only whitespace.
func PromptDigest(prompt string) []byte {
	normalized := strings.Join(strings.FieldsFunc(norm.NFC.String(prompt), unicode.IsSpace), " ")
	if normalized == "" {
		return nil
	}
	sum := sha256.Sum256([]byte(normalized))
	return sum[:]
}
