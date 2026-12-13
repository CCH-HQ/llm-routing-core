// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func init() {
	Register(&dashscopeTranscription{Declarative: vendorDeclarative("dashscope.audio.transcribe")})
	Register(&volcTranscription{Declarative: vendorDeclarative("volcspeech.audio.transcribe")})
	Register(&assemblyAITranscription{Declarative: vendorDeclarative("assemblyai.audio.transcribe")})
	Register(&minimaxSpeechAsync{Declarative: vendorDeclarative("minimax.audio.speech~async")})
}

func audioInputUsage(millis int64) *composite.Usage {
	if millis <= 0 {
		return nil
	}
	return &composite.Usage{Ext: ext.UsageExtension{AudioInputMillis: &millis}}
}

func transcriptAsset(link string) ext.MediaAsset {
	mime, format := "application/json", "json"
	return ext.MediaAsset{Role: ext.MediaAssetRoleTranscript, MIMEType: &mime, Format: &format, UpstreamURL: &link}
}

type dashscopeTranscription struct{ *Declarative }

var _ Reconciler = (*dashscopeTranscription)(nil)

// DecodeSubmit decodes submit from wire format.
func (c *dashscopeTranscription) DecodeSubmit(resp Response) (string, Snapshot, error) {
	doc, err := jsonOf(c.submit.Key, "submit", resp.Body)
	if err != nil {
		return "", Snapshot{}, err
	}
	id := scalar(doc.Get("output.task_id"))
	if id == "" {
		return "", Snapshot{}, errNoTaskID(c.submit.Key)
	}
	return id, c.decode(doc), nil
}

// DecodeStatus decodes status from wire format.
func (c *dashscopeTranscription) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
	doc, err := jsonOf(c.poll.Key, "status", resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	if !doc.Get("output.task_status").Exists() {
		return Snapshot{}, errNoStatus(c.poll.Key, "output.task_status")
	}
	return c.decode(doc), nil
}

func (c *dashscopeTranscription) decode(doc gjson.Result) Snapshot {
	out := doc.Get("output")
	raw := out.Get("task_status").String()
	switch raw {
	case "PENDING", "":
		return state(ext.TaskStatusStateQueued, raw)
	case "SUCCEEDED":
		result := out.Get("results.0")
		if result.Get("subtask_status").String() == "FAILED" {
			return failedSnapshot(raw, result.Get("code").String(), result.Get("message").String())
		}
		link := result.Get("transcription_url").String()
		if link == "" {
			return failedSnapshot(raw, "", "the upstream finished the task without a transcription URL")
		}
		var millis int64
		if m := secondsMillis(doc.Get("usage.duration")); m != nil {
			millis = *m
		}
		return succeededSnapshot(raw, []ext.MediaAsset{transcriptAsset(link)}, audioInputUsage(millis))
	case "FAILED":
		return failedSnapshot(raw, out.Get("code").String(), out.Get("message").String())
	case "CANCELED":
		return cancelledSnapshot(raw)
	case "UNKNOWN":
		return expiredSnapshot(raw, "the upstream no longer knows the task")
	}
	return state(ext.TaskStatusStateRunning, raw)
}

// EncodeCancel encodes cancel into wire format.
func (c *dashscopeTranscription) EncodeCancel(b Bound) (Call, error) {
	if b.UpstreamTaskID == "" {
		return Call{}, fmt.Errorf("mediatask: task %s has no upstream task id", b.PublicID)
	}
	return Call{EndpointKey: "dashscope.video.cancel", PathParams: map[string]string{"task_id": b.UpstreamTaskID}}, nil
}

// EncodeReconcile encodes reconcile into wire format.
func (c *dashscopeTranscription) EncodeReconcile(b Bound, from, to time.Time) (Call, error) {
	return (&dashscopeVideo{Declarative: c.Declarative}).EncodeReconcile(b, from, to)
}

// MatchReconcile handles match reconcile.
func (c *dashscopeTranscription) MatchReconcile(b Bound, resp Response) (string, bool, error) {
	return (&dashscopeVideo{Declarative: c.Declarative}).MatchReconcile(b, resp)
}

const (
	volcStatusHeader     = "X-Api-Status-Code"
	volcMessageHeader    = "X-Api-Message"
	volcResourceHeader   = "X-Api-Resource-Id"
	volcStatusOK         = "20000000"
	volcStatusProcessing = "20000001"
	volcStatusQueued     = "20000002"
	volcStatusSilent     = "20000003"
)

type volcTranscription struct{ *Declarative }

var (
	_ CallbackInjector = (*volcTranscription)(nil)
)

const volcTaskIDPath = "task_id"

// DecodeSubmit decodes submit from wire format.
// See https://www.volcengine.com/docs/6561/2606791
func (c *volcTranscription) DecodeSubmit(resp Response) (string, Snapshot, error) {
	if status := resp.Header.Get(volcStatusHeader); status != volcStatusOK {
		return "", Snapshot{}, fmt.Errorf("%w: %s %s: %s", ErrSubmitRejected, c.submit.Key, status, resp.Header.Get(volcMessageHeader))
	}
	if gjson.ValidBytes(resp.Body) {
		if id := strings.TrimSpace(gjson.GetBytes(resp.Body, volcTaskIDPath).String()); id != "" {
			return id, Snapshot{Status: ext.TaskStatus{State: ext.TaskStatusStateQueued}}, nil
		}
	}
	return c.Declarative.DecodeSubmit(resp)
}

// RewriteResponse handles rewrite response.
func (c *volcTranscription) RewriteResponse(endpointKey string, body []byte, upstreamID, clientID string) ([]byte, error) {
	if !gjson.ValidBytes(body) || gjson.GetBytes(body, volcTaskIDPath).String() != upstreamID {
		return body, nil
	}
	out, err := sjson.SetBytes(body, volcTaskIDPath, clientID)
	if err != nil {
		return nil, fmt.Errorf("mediatask: rewrite the task id of %s: %w", endpointKey, err)
	}
	return out, nil
}

// EncodeStatus encodes status into wire format.
func (c *volcTranscription) EncodeStatus(b Bound) (Call, error) {
	call, err := c.Declarative.EncodeStatus(b)
	if err != nil {
		return Call{}, err
	}
	if b.UpstreamModel != "" {
		call.Header.Set(volcResourceHeader, b.UpstreamModel)
	}
	return call, nil
}

// DecodeStatus decodes status from wire format.
func (c *volcTranscription) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
	raw := strings.TrimSpace(resp.Header.Get(volcStatusHeader))
	if raw == "" {
		return Snapshot{}, errNoStatus(c.poll.Key, "header "+volcStatusHeader)
	}
	switch {
	case raw == volcStatusQueued:
		return state(ext.TaskStatusStateQueued, raw), nil
	case raw == volcStatusProcessing:
		return state(ext.TaskStatusStateRunning, raw), nil
	case raw == volcStatusOK, raw == volcStatusSilent:
		body := resp.Body
		if len(body) == 0 || !gjson.ValidBytes(body) {
			body = []byte("{}")
		}
		millis := gjson.GetBytes(body, "audio_info.duration").Int()
		return succeededSnapshot(raw, []ext.MediaAsset{InlineAsset(ext.MediaAssetRoleTranscript, string(body))}, audioInputUsage(millis)), nil
	case strings.HasPrefix(raw, "45"):
		snap := failedSnapshot(raw, raw, resp.Header.Get(volcMessageHeader))
		class := ext.TaskStatusFailureClassInvalidRequest
		snap.Status.FailureClass = &class
		return snap, nil
	}
	snap := failedSnapshot(raw, raw, resp.Header.Get(volcMessageHeader))
	class := ext.TaskStatusFailureClassUpstreamServerError
	snap.Status.FailureClass = &class
	return snap, nil
}

// InjectCallback handles inject callback.
func (c *volcTranscription) InjectCallback(body []byte, callbackURL string) ([]byte, *ext.ClientCallback, error) {
	return replaceCallback(body, "callback", "callback", callbackURL, asString)
}

type assemblyAITranscription struct{ *Declarative }

var (
	_ CallbackInjector = (*assemblyAITranscription)(nil)
	_ CallbackBinder   = (*assemblyAITranscription)(nil)
)

// DecodeStatus decodes status from wire format.
func (c *assemblyAITranscription) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
	doc, err := jsonOf(c.poll.Key, "status", resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	raw := doc.Get("status").String()
	switch raw {
	case "queued", "":
		return state(ext.TaskStatusStateQueued, raw), nil
	case "processing":
		return state(ext.TaskStatusStateRunning, raw), nil
	case "completed":
		var millis int64
		if m := secondsMillis(doc.Get("audio_duration")); m != nil {
			millis = *m
		}
		return succeededSnapshot(raw, []ext.MediaAsset{InlineAsset(ext.MediaAssetRoleTranscript, doc.Raw)}, audioInputUsage(millis)), nil
	case "error":
		return failedSnapshot(raw, "", doc.Get("error").String()), nil
	}
	return state(ext.TaskStatusStateRunning, raw), nil
}

// InjectCallback handles inject callback.
func (c *assemblyAITranscription) InjectCallback(body []byte, callbackURL string) ([]byte, *ext.ClientCallback, error) {
	out, client, err := replaceCallback(body, "webhook_url", "webhook_url", callbackURL, asString)
	if err != nil {
		return nil, nil, err
	}
	for _, field := range []string{"webhook_auth_header_name", "webhook_auth_header_value"} {
		if gjson.GetBytes(out, field).Exists() {
			if out, err = sjson.DeleteBytes(out, field); err != nil {
				return nil, nil, fmt.Errorf("mediatask: remove %s from the submit body: %w", field, err)
			}
		}
	}
	return out, client, nil
}

// CallbackUpstreamTaskID handles callback upstream task ID.
func (c *assemblyAITranscription) CallbackUpstreamTaskID(_ http.Header, body []byte) (string, bool) {
	if !gjson.ValidBytes(body) {
		return "", false
	}
	id := scalar(gjson.GetBytes(body, "transcript_id"))
	return id, id != ""
}

type minimaxSpeechAsync struct{ *Declarative }

var _ ContentLocator = (*minimaxSpeechAsync)(nil)

// DecodeSubmit decodes submit from wire format.
func (c *minimaxSpeechAsync) DecodeSubmit(resp Response) (string, Snapshot, error) {
	doc, err := jsonOf(c.submit.Key, "submit", resp.Body)
	if err != nil {
		return "", Snapshot{}, err
	}
	if code := doc.Get("base_resp.status_code").Int(); code != 0 {
		return "", Snapshot{}, fmt.Errorf("%w: %s %d: %s", ErrSubmitRejected, c.submit.Key, code, doc.Get("base_resp.status_msg").String())
	}
	id := scalar(doc.Get("task_id"))
	if id == "" {
		return "", Snapshot{}, errNoTaskID(c.submit.Key)
	}
	return id, state(ext.TaskStatusStateQueued, "queued"), nil
}

// DecodeStatus decodes status from wire format.
func (c *minimaxSpeechAsync) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
	doc, err := jsonOf(c.poll.Key, "status", resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	if code := doc.Get("base_resp.status_code").Int(); code != 0 {
		return failedSnapshot("", doc.Get("base_resp.status_code").String(), doc.Get("base_resp.status_msg").String()), nil
	}
	raw := doc.Get("status").String()
	switch strings.ToLower(raw) {
	case "":
		return Snapshot{}, errNoStatus(c.poll.Key, "status")
	case "success":
		fileID := scalar(doc.Get("file_id"))
		if fileID == "" {
			return failedSnapshot(raw, "", "the upstream finished the task without a file id"), nil
		}
		asset := ext.MediaAsset{Role: ext.MediaAssetRoleAudio, UpstreamFileID: &fileID}
		return succeededSnapshot(raw, []ext.MediaAsset{asset}, nil), nil
	case "failed":
		return failedSnapshot(raw, "", doc.Get("base_resp.status_msg").String()), nil
	case "expired":
		return expiredSnapshot(raw, "the upstream task expired"), nil
	}
	return state(ext.TaskStatusStateRunning, raw), nil
}

// ResolveContent resolves content.
func (c *minimaxSpeechAsync) ResolveContent(_ Bound, _ int, asset ext.MediaAsset) (Call, error) {
	if asset.UpstreamFileID == nil || *asset.UpstreamFileID == "" {
		return Call{}, &codecError{key: c.submit.Key, msg: "the audio has no file id"}
	}
	return Call{EndpointKey: c.content.Key, Query: url.Values{"file_id": {*asset.UpstreamFileID}}}, nil
}

// LocateContent handles locate content.
func (c *minimaxSpeechAsync) LocateContent(b Bound, index int, asset ext.MediaAsset, resp Response) (Call, error) {
	return (&minimaxV1{minimaxCallbacks{Declarative: c.Declarative}}).LocateContent(b, index, asset, resp)
}
