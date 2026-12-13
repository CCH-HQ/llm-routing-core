// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/mediashape"
)

type clientEndpoint struct{ key string }

// SubmitEndpoint handles submit endpoint.
func (c clientEndpoint) SubmitEndpoint() string { return c.key }

var errNotTerminal = errors.New("mediatask: only a terminal task has a client callback")

type clientError struct{ key, msg string }

func (e *clientError) Error() string { return "mediatask: client codec " + e.key + ": " + e.msg }

func jsonAnswer(status int, v any) (ClientAnswer, error) {
	body, err := json.Marshal(v)
	if err != nil {
		return ClientAnswer{}, fmt.Errorf("mediatask: encode the client answer: %w", err)
	}
	return ClientAnswer{Status: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: body}, nil
}

func emptyAnswer(status int) ClientAnswer {
	return ClientAnswer{Status: status, Header: http.Header{}}
}

func jsonCallback(eventType string, standardWebhooks bool, v any) (ClientCallbackMessage, error) {
	body, err := json.Marshal(v)
	if err != nil {
		return ClientCallbackMessage{}, fmt.Errorf("mediatask: encode the client callback: %w", err)
	}
	return ClientCallbackMessage{
		EventType:        eventType,
		Header:           http.Header{"Content-Type": {"application/json"}},
		Body:             body,
		StandardWebhooks: standardWebhooks,
	}, nil
}

func terminalState(s ext.TaskStatusState) bool {
	switch s {
	case ext.TaskStatusStateSucceeded, ext.TaskStatusStateFailed, ext.TaskStatusStateCancelled, ext.TaskStatusStateExpired:
		return true
	}
	return false
}

func failedState(s ext.TaskStatusState) bool {
	return s == ext.TaskStatusStateFailed || s == ext.TaskStatusStateCancelled || s == ext.TaskStatusStateExpired
}

type clientAsset struct {
	index int
	asset ext.MediaAsset
}

func resultAssets(t composite.MediaTask) []clientAsset {
	var out []clientAsset
	for i, a := range t.Assets {
		if a.Role == ext.MediaAssetRoleThumbnail {
			continue
		}
		index := i
		if a.Index != nil {
			index = int(*a.Index)
		}
		out = append(out, clientAsset{index: index, asset: a})
	}
	return out
}

func contentURL(links ClientLinks, index int) string {
	if links.ContentURL == nil {
		return ""
	}
	return links.ContentURL(index)
}

func previewURL(links ClientLinks, index int) string {
	if links.PreviewURL == nil {
		return ""
	}
	return links.PreviewURL(index)
}

func firstPreview(t composite.MediaTask, links ClientLinks) string {
	for _, r := range resultAssets(t) {
		if u := previewURL(links, r.index); u != "" {
			return u
		}
	}
	return ""
}

func videoMillis(t composite.MediaTask) int64 {
	for _, r := range resultAssets(t) {
		if r.asset.DurationMillis != nil && *r.asset.DurationMillis > 0 {
			return *r.asset.DurationMillis
		}
	}
	if t.Task.RequestedDurationMillis != nil {
		return *t.Task.RequestedDurationMillis
	}
	return 0
}

func videoSize(t composite.MediaTask) (int64, int64) {
	for _, r := range resultAssets(t) {
		if r.asset.Width != nil && r.asset.Height != nil && *r.asset.Width > 0 && *r.asset.Height > 0 {
			return *r.asset.Width, *r.asset.Height
		}
	}
	if t.Task.RequestedResolution != nil {
		if w, h, ok := mediashape.SizeOf(*t.Task.RequestedResolution, ""); ok {
			return w, h
		}
	}
	return 0, 0
}

func upperTier(width, height int64) string {
	return strings.ToUpper(mediashape.Tier(width, height))
}

func wholeSeconds(millis int64) int64 {
	if millis <= 0 {
		return 0
	}
	return (millis + 999) / 1000
}

func progressPercent(t composite.MediaTask) int64 {
	if t.Status.State == ext.TaskStatusStateSucceeded {
		return 100
	}
	if t.Status.ProgressPpm == nil {
		return 0
	}
	return min(max(*t.Status.ProgressPpm/10_000, 0), 100)
}

func errorMessage(t composite.MediaTask) string {
	if t.Status.ErrorMessage != nil && strings.TrimSpace(*t.Status.ErrorMessage) != "" {
		return *t.Status.ErrorMessage
	}
	switch t.Status.State {
	case ext.TaskStatusStateCancelled:
		return "The task was cancelled."
	case ext.TaskStatusStateExpired:
		return "The task expired before it finished."
	}
	return "The task failed."
}

func unixSeconds(t *time.Time) int64 {
	if t == nil {
		return 0
	}
	return t.Unix()
}

func unixMillis(t *time.Time) int64 {
	if t == nil {
		return 0
	}
	return t.UnixMilli()
}

func nullableUnix(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.Unix()
}

func rfc3339Of(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

func textOf(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func meshFormatOf(a ext.MediaAsset) string {
	if a.Format != nil && *a.Format != "" {
		return strings.ToLower(*a.Format)
	}
	if format := MeshFormat(textOf(a.MIMEType)); format != "" {
		return format
	}
	return "glb"
}

func fileNameOf(publicID string, r clientAsset) string {
	ext := extensionOf(textOf(r.asset.MIMEType))
	if r.asset.Format != nil && *r.asset.Format != "" {
		ext = *r.asset.Format
	}
	return publicID + "-" + strconv.Itoa(r.index) + "." + ext
}

func extensionOf(mime string) string {
	switch strings.ToLower(mime) {
	case "video/mp4":
		return "mp4"
	case "video/webm":
		return "webm"
	case "video/quicktime":
		return "mov"
	case "image/png":
		return "png"
	case "image/jpeg":
		return "jpg"
	case "image/webp":
		return "webp"
	case "model/gltf-binary":
		return "glb"
	case "audio/mpeg", "audio/mp3":
		return "mp3"
	case "audio/wav", "audio/x-wav", "audio/wave":
		return "wav"
	case "audio/flac", "audio/x-flac":
		return "flac"
	case "audio/ogg", "audio/opus":
		return "ogg"
	case "audio/aac":
		return "aac"
	case "audio/pcm", "audio/l16":
		return "pcm"
	case "application/json":
		return "json"
	}
	return "bin"
}

func gatewayBase(links ClientLinks) string {
	base, _, ok := strings.Cut(contentURL(links, 0), "/v1/cchp/tasks/")
	if !ok {
		return ""
	}
	return base
}

func requireTaskID(key string, links ClientLinks) error {
	if links.TaskID == "" {
		return &clientError{key: key, msg: "the client task id is empty"}
	}
	return nil
}
