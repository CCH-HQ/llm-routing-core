// Package realtime provides realtime primitives.
package realtime

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"

	"github.com/coder/websocket"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

type Frame struct {
	Type websocket.MessageType
	Data []byte

	Audio []AudioChunk
}

type AudioChunk struct {
	Data   []byte
	Format canonical.RealtimeAudioFormat
}

// AnnotateClientAudio handles annotate client audio.
func AnnotateClientAudio(ev canonical.RealtimeClientEvent, frames []Frame, format canonical.RealtimeAudioFormat) []Frame {
	if ev.Type != canonical.RealtimeClientInputAudioAppend || len(frames) != 1 || frames[0].Audio != nil {
		return frames
	}
	if !ev.AudioFormat.IsZero() {
		format = ev.AudioFormat
	}
	frames[0].Audio = []AudioChunk{{Data: ev.Audio, Format: format}}
	return frames
}

// AnnotateServerAudio handles annotate server audio.
func AnnotateServerAudio(ev canonical.RealtimeServerEvent, frames []Frame, format canonical.RealtimeAudioFormat) []Frame {
	if ev.Type != canonical.RealtimeServerAudioDelta || len(frames) == 0 {
		return frames
	}
	if !ev.AudioFormat.IsZero() {
		format = ev.AudioFormat
	}
	last := len(frames) - 1
	frames[last].Audio = []AudioChunk{{Data: ev.Audio, Format: format}}
	return frames
}

// GeneratedID handles generated ID.
func GeneratedID(prefix string) string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic(err)
	}
	return prefix + "_cchp_" + hex.EncodeToString(raw[:])
}

// Text handles text.
func Text(data []byte) Frame { return Frame{Type: websocket.MessageText, Data: data} }

// Binary handles binary.
func Binary(data []byte) Frame { return Frame{Type: websocket.MessageBinary, Data: data} }

// ErrUnrepresentable indicates unrepresentable.
var ErrUnrepresentable = errors.New("realtime: event has no representation in the target format")

// ErrMalformedFrame indicates malformed frame.
var ErrMalformedFrame = errors.New("realtime: malformed frame")

// Codec defines the interface for codec.
type Codec interface {
	Format() string

	DefaultAudioFormats() (in, out canonical.RealtimeAudioFormat)

	EncodeSessionInit(cfg canonical.RealtimeSessionConfig) ([]Frame, error)

	ParseHandshake(r *http.Request, first []byte) (cfg canonical.RealtimeSessionConfig, needFirstFrame bool, err error)

	RewriteModel(frame []byte, upstreamModel string) ([]byte, error)

	DecodeClient(t websocket.MessageType, frame []byte) ([]canonical.RealtimeClientEvent, error)

	EncodeClient(ev canonical.RealtimeClientEvent) ([]Frame, error)

	DecodeServer(t websocket.MessageType, frame []byte) ([]canonical.RealtimeServerEvent, error)

	EncodeServer(ev canonical.RealtimeServerEvent) ([]Frame, error)

	IsReady(t websocket.MessageType, frame []byte) bool

	ResponseModel(t websocket.MessageType, frame []byte) string

	IsError(t websocket.MessageType, frame []byte) (isError, fatal bool)

	CloseStatus(code string) websocket.StatusCode

	NewUsageObserver() UsageObserver
}

type Dial struct {
	Model string

	Config *canonical.RealtimeSessionConfig

	PathParams map[string]string
	Query      url.Values
	Header     http.Header
}

// DialConfigurer defines the interface for dial configurer.
type DialConfigurer interface {
	ConfigureDial(d *Dial) error
}

// Greeter defines the interface for greeter.
type Greeter interface {
	Greeting() []Frame

	IsGreeting(t websocket.MessageType, frame []byte) bool
}

// HandshakeResponder defines the interface for handshake responder.
type HandshakeResponder interface {
	RespondBeforeReady(t websocket.MessageType, frame []byte) ([]Frame, error)
}

// ReadyOnOpen defines the interface for ready on open.
type ReadyOnOpen interface {
	ReadyOnOpen()
}

// SingleUpstream defines the interface for single upstream.
type SingleUpstream interface {
	SingleUpstream()
}

// DeferredConfig defines the interface for deferred config.
type DeferredConfig interface {
	DeferredConfig()
}

// SessionKindAware defines the interface for session kind aware.
type SessionKindAware interface {
	SessionKind() canonical.RealtimeSessionKind

	SetSessionKind(kind canonical.RealtimeSessionKind)
}

// FirstFrameCredential defines the interface for first frame credential.
type FirstFrameCredential interface {
	ClientCredential(t websocket.MessageType, frame []byte) (credential string, cleaned []byte, err error)
}

// FirstFrameEvents defines the interface for codecs whose initial handshake frame can also carry client events.
type FirstFrameEvents interface {
	FirstFrameEvents(t websocket.MessageType, frame []byte) ([]canonical.RealtimeClientEvent, error)
}

// UsageObserver defines the interface for usage observer.
type UsageObserver interface {
	Observe(t websocket.MessageType, frame []byte) (canonical.Usage, bool, error)

	Total() canonical.Usage

	Reported() bool
}

const (
	// ErrorInsufficientQuota indicates or insufficient quota.
	ErrorInsufficientQuota = "insufficient_quota"
	// ErrorSessionExpiring indicates or session expiring.
	ErrorSessionExpiring = "session_expiring"
	// ErrorSessionExpired indicates or session expired.
	ErrorSessionExpired = "session_expired"
	// ErrorIdleTimeout indicates or idle timeout.
	ErrorIdleTimeout = "idle_timeout"
	// ErrorUpstreamUnavailable indicates or upstream unavailable.
	ErrorUpstreamUnavailable = "upstream_unavailable"
	// ErrorUpstreamFailover indicates or upstream failover.
	ErrorUpstreamFailover = "upstream_failover"
	// ErrorSubscriberOverflow indicates or subscriber overflow.
	ErrorSubscriberOverflow = "subscriber_overflow"
	// ErrorInvalidRequest indicates or invalid request.
	ErrorInvalidRequest = "invalid_request_error"
	// ErrorInvalidAPIKey indicates or invalid API key.
	ErrorInvalidAPIKey = "invalid_api_key"
	// ErrorPermissionDenied indicates or permission denied.
	ErrorPermissionDenied = "permission_denied"
	// ErrorRateLimited indicates or rate limited.
	ErrorRateLimited = "rate_limit_exceeded"
	// ErrorInternal indicates or internal.
	ErrorInternal = "server_error"
)

// DefaultCloseStatus handles default close status.
func DefaultCloseStatus(code string) websocket.StatusCode {
	switch code {
	case ErrorInsufficientQuota, ErrorSessionExpired, ErrorInvalidRequest, ErrorInvalidAPIKey, ErrorPermissionDenied:
		return websocket.StatusPolicyViolation
	case ErrorRateLimited:
		return websocket.StatusTryAgainLater
	case ErrorSubscriberOverflow:
		return websocket.StatusTryAgainLater
	case ErrorIdleTimeout:
		return websocket.StatusNormalClosure
	case "":
		return websocket.StatusNormalClosure
	}
	return websocket.StatusInternalError
}
