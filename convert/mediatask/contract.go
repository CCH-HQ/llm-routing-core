// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package mediatask provides mediatask primitives.
package mediatask

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/bodyref"
	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

// ErrUnsupported indicates unsupported.
var ErrUnsupported = errors.New("mediatask: the upstream does not support this operation")

type Call struct {
	EndpointKey string
	PathParams  map[string]string
	Query       url.Values

	URL       string
	Authorize bool

	Method string
	Header http.Header
	Body   []byte
}

type Response struct {
	Status int
	Header http.Header
	Body   []byte

	Request http.Header

	Inline map[string]*bodyref.BodyRef
}

// InlineStatus defines the interface for inline status.
type InlineStatus interface {
	StatusLimit() int64

	InlineLimit() int64

	InlinePaths(doc gjson.Result) []string
}

// ErrSubmitRejected indicates submit rejected.
var ErrSubmitRejected = errors.New("mediatask: the upstream rejected the submission")

type Bound struct {
	PublicID string

	SubmitEndpoint string

	UpstreamTaskID string

	UpstreamModel string

	SubmittedAt time.Time

	PromptSHA256 []byte
}

type Snapshot struct {
	Status        ext.TaskStatus
	LowPolyFailed bool

	Assets []ext.MediaAsset

	Usage *composite.Usage

	UpstreamStatus string

	FilteredAssets int64

	UpstreamCharge *UpstreamCharge
}

type UpstreamCharge struct {
	Amount string `json:"amount"`

	Currency string `json:"currency"`
}

func (s Snapshot) Terminal() bool {
	switch s.Status.State {
	case ext.TaskStatusStateSucceeded, ext.TaskStatusStateFailed, ext.TaskStatusStateCancelled, ext.TaskStatusStateExpired:
		return true
	}
	return false
}

// Codec defines the interface for codec.
type Codec interface {
	SubmitEndpoint() string

	DecodeSubmit(resp Response) (upstreamID string, snap Snapshot, err error)

	ClientTaskID(upstreamID, publicID string) string

	RewriteResponse(endpointKey string, body []byte, upstreamID, clientID string) ([]byte, error)

	EncodeStatus(b Bound) (Call, error)

	DecodeStatus(b Bound, resp Response) (Snapshot, error)

	EncodeCancel(b Bound) (Call, error)

	ResolveContent(b Bound, index int, asset ext.MediaAsset) (Call, error)

	PollInterval() time.Duration
}

// ContentLocator defines the interface for content locator.
type ContentLocator interface {
	LocateContent(b Bound, index int, asset ext.MediaAsset, resp Response) (Call, error)
}

// ResultFetcher defines the interface for result fetcher.
type ResultFetcher interface {
	EncodeResult(b Bound) (Call, error)
	DecodeResult(b Bound, resp Response) (Snapshot, error)
}

// DetailReader defines the interface for detail reader.
type DetailReader interface {
	DetailEndpoint() string
	EncodeDetail(b Bound) (Call, error)
	DecodeDetail(b Bound, snap Snapshot, resp Response) (Snapshot, error)
}

// UpstreamIDMapper defines the interface for upstream ID mapper.
type UpstreamIDMapper interface {
	UpstreamIDFor(endpointKey, upstreamID string) (string, error)
}

// Continuer defines the interface for continuer.
type Continuer interface {
	ContinuesFrom(upstreamStatus string) bool
}

// CallbackInjector defines the interface for callback injector.
type CallbackInjector interface {
	InjectCallback(body []byte, callbackURL string) (out []byte, client *ext.ClientCallback, err error)
}

// CallbackVerifier defines the interface for callback verifier.
type CallbackVerifier interface {
	VerifyCallback(ctx context.Context, in CallbackRequest, keys CallbackKeys) (CallbackVerification, error)
}

// CallbackAnswerer defines the interface for callback answerer.
type CallbackAnswerer interface {
	CallbackAnswer(header http.Header, body []byte) (answer []byte, contentType string, ok bool)
}

// CallbackBinder defines the interface for callback binder.
type CallbackBinder interface {
	CallbackUpstreamTaskID(header http.Header, body []byte) (string, bool)
}

const (
	ReconcileWindowBefore = time.Minute
	ReconcileWindowAfter  = 5 * time.Minute
)

// ReconcileWindow handles reconcile window.
func ReconcileWindow(b Bound) (from, to time.Time) {
	return b.SubmittedAt.Add(-ReconcileWindowBefore), b.SubmittedAt.Add(ReconcileWindowAfter)
}

// Reconciler defines the interface for reconciler.
type Reconciler interface {
	EncodeReconcile(b Bound, from, to time.Time) (Call, error)

	MatchReconcile(b Bound, resp Response) (upstreamID string, found bool, err error)
}
