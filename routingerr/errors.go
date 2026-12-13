// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package routingerr defines transport-agnostic error classifications for
// protocol detection, payload conversion, and route selection.
//
// Host gateways that maintain their own rich API error envelope can register
// an ErrorHook via SetErrorHook so newly constructed errors conform directly to
// the host's error type while standalone callers inspect *Error via errors.As.
package routingerr

import (
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
)

// Kind classifies a protocol, conversion, or routing error.
type Kind string

const (
	// KindInvalidParam indicates a malformed client payload, invalid parameter
	// type, or unsupported protocol/path combination (HTTP 400).
	KindInvalidParam Kind = "invalid_param"
	// KindUnprocessable indicates a syntactically valid request whose semantics
	// cannot be represented on the target protocol or endpoint (HTTP 422).
	KindUnprocessable Kind = "unprocessable"
	// KindNotImplemented indicates an operation or streaming mode not supported
	// by the selected format adapter (HTTP 501).
	KindNotImplemented Kind = "not_implemented"
	// KindUpstreamError indicates an error envelope or invalid payload returned
	// by an upstream provider (HTTP 502).
	KindUpstreamError Kind = "upstream_error"
	// KindInternal indicates an invariant violation or internal wiring failure (HTTP 500).
	KindInternal Kind = "internal"
)

// Reason identifies a specific failure within a Kind without including request data.
type Reason string

const (
	ReasonEvaluationImageQuestionReference Reason = "evaluation_image_question_reference"
	ReasonEvaluationBoxQuestion            Reason = "evaluation_box_question"
)

// HTTPStatus returns the default HTTP status code associated with k.
func (k Kind) HTTPStatus() int {
	switch k {
	case KindInvalidParam:
		return http.StatusBadRequest
	case KindUnprocessable:
		return http.StatusUnprocessableEntity
	case KindNotImplemented:
		return http.StatusNotImplemented
	case KindUpstreamError:
		return http.StatusBadGateway
	default:
		return http.StatusInternalServerError
	}
}

// ClientResponse carries an optional pre-formatted upstream error status and
// message for client-facing protocol error synthesis.
type ClientResponse struct {
	StatusCode int
	Message    string
	Type       string
	Code       string
}

// Error represents a structured error produced by llm-routing-core.
type Error struct {
	Kind           Kind
	Reason         Reason
	Message        string
	Cause          error
	AllowFailover  *bool
	ClientResponse *ClientResponse
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Cause != nil {
		return fmt.Sprintf("[%s] %s: %v", e.Kind, e.Message, e.Cause)
	}
	return fmt.Sprintf("[%s] %s", e.Kind, e.Message)
}

func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// Builder constructs a structured error with optional failover and client
// response metadata before materializing it into an error value.
type Builder struct {
	spec Error
}

// Build creates a Builder for k and msg.
func Build(k Kind, msg string) Builder {
	return Builder{spec: Error{Kind: k, Message: msg}}
}

// BuildWrap creates a Builder wrapping cause.
func BuildWrap(k Kind, msg string, cause error) Builder {
	return Builder{spec: Error{Kind: k, Message: msg, Cause: cause}}
}

// WithReason identifies the failure for hosts that render it to the caller.
func (b Builder) WithReason(reason Reason) Builder {
	b.spec.Reason = reason
	return b
}

// WithAllowFailover sets an explicit tri-state failover directive.
func (b Builder) WithAllowFailover(allow bool) Builder {
	b.spec.AllowFailover = &allow
	return b
}

// WithClientErrorDetail attaches upstream error detail for client synthesis.
func (b Builder) WithClientErrorDetail(statusCode int, message, errType, code string) Builder {
	b.spec.ClientResponse = &ClientResponse{
		StatusCode: statusCode,
		Message:    message,
		Type:       errType,
		Code:       code,
	}
	return b
}

// Err materializes the configured error, invoking any registered host ErrorHook.
func (b Builder) Err() error {
	e := b.spec
	if hook := loadHook(); hook != nil {
		return hook(&e)
	}
	return &e
}

// New constructs an error with Kind k and message msg.
func New(k Kind, msg string) error {
	return Build(k, msg).Err()
}

// Wrap constructs an error with Kind k, message msg, and underlying cause.
func Wrap(k Kind, msg string, cause error) error {
	return BuildWrap(k, msg, cause).Err()
}

// As extracts *Error from err if present in its unwrap chain.
func As(err error) (*Error, bool) {
	if err == nil {
		return nil, false
	}
	var target *Error
	if errors.As(err, &target) && target != nil {
		return target, true
	}
	return nil, false
}

// FailoverAllowed reports whether err permits failing over to subsequent
// candidates. Any explicit AllowFailover=false in the unwrap tree vetoes failover.
func FailoverAllowed(err error) bool {
	if err == nil {
		return true
	}
	stack := []error{err}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur == nil {
			continue
		}
		if re, ok := cur.(*Error); ok && re != nil && re.AllowFailover != nil && !*re.AllowFailover {
			return false
		}
		switch u := cur.(type) {
		case interface{ Unwrap() error }:
			if next := u.Unwrap(); next != nil {
				stack = append(stack, next)
			}
		case interface{ Unwrap() []error }:
			for _, next := range u.Unwrap() {
				if next != nil {
					stack = append(stack, next)
				}
			}
		}
	}
	return true
}

// ErrorHook transforms a newly constructed *Error into a host-specific error.
// To preserve both host assertions and routingerr.As inspection, hosts may wrap
// or embed e as needed.
type ErrorHook func(e *Error) error

var registeredHook atomic.Pointer[ErrorHook]

// SetErrorHook installs or clears (when nil) the process-wide host error hook.
func SetErrorHook(hook ErrorHook) {
	if hook == nil {
		registeredHook.Store(nil)
		return
	}
	registeredHook.Store(&hook)
}

func loadHook() ErrorHook {
	p := registeredHook.Load()
	if p == nil {
		return nil
	}
	return *p
}
