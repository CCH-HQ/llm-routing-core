// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"encoding/base64"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

const defaultPollInterval = 5 * time.Second

type Declarative struct {
	submit  *gen.Endpoint
	poll    *gen.Endpoint
	cancel  *gen.Endpoint
	content *gen.Endpoint
	role    ext.MediaAssetRole
}

var _ Codec = (*Declarative)(nil)

// NewDeclarative constructs and initializes a declarative.
func NewDeclarative(key string) (*Declarative, error) {
	submit, err := SubmitEndpoint(key)
	if err != nil {
		return nil, err
	}
	a := submit.AsyncTask
	poll, err := bindingEndpoint(a.PollEndpoint, submit.Key, "poll")
	if err != nil {
		return nil, err
	}
	d := &Declarative{submit: submit, poll: poll, role: assetRole(submit)}
	if a.ResultEndpoint != "" {
		if d.content, err = bindingEndpoint(a.ResultEndpoint, submit.Key, "result"); err != nil {
			return nil, err
		}
	} else if a.ResultURLPath == nil && a.ResultInlinePath == nil {
		return nil, fmt.Errorf("mediatask: %s declares no result endpoint, result URL path or inline result path", submit.Key)
	}
	d.cancel = cancelEndpoint(submit, poll)
	return d, nil
}

func bindingEndpoint(key, submit, stage string) (*gen.Endpoint, error) {
	i, ok := gen.EndpointIndex[key]
	if !ok {
		return nil, fmt.Errorf("mediatask: %s names %s endpoint %q, which is not in the catalog", submit, stage, key)
	}
	ep := &gen.Endpoints[i]
	if ep.TaskBinding == nil {
		return nil, fmt.Errorf("mediatask: %s endpoint %s of %s has no task binding", stage, key, submit)
	}
	return ep, nil
}

func cancelEndpoint(submit, poll *gen.Endpoint) *gen.Endpoint {
	for i := range gen.Endpoints {
		ep := &gen.Endpoints[i]
		if ep.Provider == submit.Provider && ep.EndpointType == submit.EndpointType && ep.Variant == poll.Variant &&
			ep.TaskBinding != nil && ep.TaskBinding.Role == gen.TaskBindingRoleCancel {
			return ep
		}
	}
	return nil
}

func assetRole(submit *gen.Endpoint) ext.MediaAssetRole {
	if submit.Operation == "audio.transcribe" {
		return ext.MediaAssetRoleTranscript
	}
	switch endpointType := submit.EndpointType; endpointType {
	case "video":
		return ext.MediaAssetRoleVideo
	case "image":
		return ext.MediaAssetRoleImage
	case "audio":
		return ext.MediaAssetRoleAudio
	case "model3d":
		return ext.MediaAssetRoleMesh
	default:
		return ext.MediaAssetRole(endpointType)
	}
}

// SubmitEndpoint handles submit endpoint.
func (d *Declarative) SubmitEndpoint() string { return d.submit.Key }

// PollInterval handles poll interval.
func (d *Declarative) PollInterval() time.Duration {
	if ms := d.submit.AsyncTask.IntervalMillis; ms > 0 {
		return time.Duration(ms) * time.Millisecond
	}
	return defaultPollInterval
}

// DecodeSubmit decodes submit from wire format.
func (d *Declarative) DecodeSubmit(resp Response) (string, Snapshot, error) {
	a := d.submit.AsyncTask
	queued := Snapshot{Status: ext.TaskStatus{State: ext.TaskStatusStateQueued}}
	if a.TaskIDHeader != "" {
		id := strings.TrimSpace(resp.Request.Get(a.TaskIDHeader))
		if id == "" {
			return "", Snapshot{}, fmt.Errorf("mediatask: %s submit request has no task id in header %s", d.submit.Key, a.TaskIDHeader)
		}
		return id, queued, nil
	}
	if !gjson.ValidBytes(resp.Body) {
		return "", Snapshot{}, fmt.Errorf("mediatask: %s submit answer is not JSON", d.submit.Key)
	}
	id := scalar(gjson.GetBytes(resp.Body, a.TaskIDPath.GJSON))
	if id == "" {
		return "", Snapshot{}, fmt.Errorf("mediatask: %s submit answer has no task id at %s", d.submit.Key, a.TaskIDPath.Path)
	}
	if a.StatusHeader == "" {
		if status := gjson.GetBytes(resp.Body, a.StatusPath.GJSON); status.Exists() {
			return id, d.decode(scalar(status), resp.Body), nil
		}
	}
	return id, queued, nil
}

// ClientTaskID handles client task ID.
func (d *Declarative) ClientTaskID(upstreamID, publicID string) string {
	if strings.Contains(upstreamID, "/") {
		return ResourceClientTaskID(upstreamID, publicID)
	}
	if prefix, _, ok := strings.Cut(upstreamID, "_"); ok && prefix != "" && isLowerWord(prefix) {
		return prefix + "_" + publicID
	}
	return publicID
}

func isLowerWord(s string) bool {
	for _, r := range s {
		if r < 'a' || r > 'z' {
			return false
		}
	}
	return true
}

// RewriteResponse handles rewrite response.
func (d *Declarative) RewriteResponse(endpointKey string, body []byte, upstreamID, clientID string) ([]byte, error) {
	path := d.submit.AsyncTask.TaskIDPath
	if path.GJSON == "" || !gjson.ValidBytes(body) {
		return body, nil
	}
	if scalar(gjson.GetBytes(body, path.GJSON)) != upstreamID {
		return body, nil
	}
	out, err := sjson.SetBytes(body, path.Path, clientID)
	if err != nil {
		return nil, fmt.Errorf("mediatask: rewrite the task id of %s: %w", endpointKey, err)
	}
	return out, nil
}

// EncodeStatus encodes status into wire format.
func (d *Declarative) EncodeStatus(b Bound) (Call, error) {
	return bindingCall(d.poll, b)
}

// DecodeStatus decodes status from wire format.
func (d *Declarative) DecodeStatus(_ Bound, resp Response) (Snapshot, error) {
	a := d.submit.AsyncTask
	if a.StatusHeader != "" {
		raw := strings.TrimSpace(resp.Header.Get(a.StatusHeader))
		if raw == "" {
			return Snapshot{}, fmt.Errorf("mediatask: %s status answer has no status header %s", d.poll.Key, a.StatusHeader)
		}
		return d.decode(raw, resp.Body), nil
	}
	if !gjson.ValidBytes(resp.Body) {
		return Snapshot{}, fmt.Errorf("mediatask: %s status answer is not JSON", d.poll.Key)
	}
	status := gjson.GetBytes(resp.Body, a.StatusPath.GJSON)
	if !status.Exists() {
		return Snapshot{}, fmt.Errorf("mediatask: %s status answer has no status at %s", d.poll.Key, a.StatusPath.Path)
	}
	return d.decode(scalar(status), resp.Body), nil
}

func (d *Declarative) decode(raw string, body []byte) Snapshot {
	a := d.submit.AsyncTask
	snap := Snapshot{UpstreamStatus: raw, Status: ext.TaskStatus{State: ext.TaskStatusStateRunning}}
	var message string
	if a.ErrorPath != nil {
		message = strings.TrimSpace(gjson.GetBytes(body, a.ErrorPath.GJSON).String())
	}
	switch {
	case member(a.Succeeded, raw) && message == "":
		snap.Status.State = ext.TaskStatusStateSucceeded
		snap.Assets = d.assets(body)
	case member(a.Succeeded, raw), member(a.Failed, raw):
		snap.Status.State = ext.TaskStatusStateFailed
		if strings.EqualFold(raw, "expired") {
			snap.Status.State = ext.TaskStatusStateExpired
			class := ext.TaskStatusFailureClassUpstreamExpired
			snap.Status.FailureClass = &class
		}
	case member(a.Cancelled, raw):
		snap.Status.State = ext.TaskStatusStateCancelled
		class := ext.TaskStatusFailureClassCancelled
		snap.Status.FailureClass = &class
	}
	if message != "" {
		snap.Status.ErrorMessage = &message
	}
	if a.ProgressPath != nil {
		if p := gjson.GetBytes(body, a.ProgressPath.GJSON); p.Type == gjson.Number {
			ppm := int64(math.Round(math.Max(0, math.Min(100, p.Float())) * 10000))
			snap.Status.ProgressPpm = &ppm
		}
	}
	if snap.Status.State == ext.TaskStatusStateSucceeded {
		full := int64(1_000_000)
		snap.Status.ProgressPpm = &full
	}
	return snap
}

func (d *Declarative) assets(body []byte) []ext.MediaAsset {
	a := d.submit.AsyncTask
	if d.content != nil {
		index := int64(0)
		return []ext.MediaAsset{{Index: &index, Role: d.role}}
	}
	if a.ResultInlinePath != nil {
		return []ext.MediaAsset{InlineAsset(d.role, gjson.GetBytes(body, a.ResultInlinePath.GJSON).Raw)}
	}
	var urls []string
	result := gjson.GetBytes(body, a.ResultURLPath.GJSON)
	if result.IsArray() {
		for _, item := range result.Array() {
			if s := strings.TrimSpace(item.String()); s != "" {
				urls = append(urls, s)
			}
		}
	} else if s := strings.TrimSpace(result.String()); s != "" {
		urls = append(urls, s)
	}
	out := make([]ext.MediaAsset, 0, len(urls))
	for i, u := range urls {
		index, link := int64(i), u
		out = append(out, ext.MediaAsset{Index: &index, Role: d.role, UpstreamURL: &link})
	}
	return out
}

// EncodeCancel encodes cancel into wire format.
func (d *Declarative) EncodeCancel(b Bound) (Call, error) {
	if d.cancel == nil {
		return Call{}, ErrUnsupported
	}
	return bindingCall(d.cancel, b)
}

// ResolveContent resolves content.
func (d *Declarative) ResolveContent(b Bound, index int, asset ext.MediaAsset) (Call, error) {
	if d.content != nil {
		if index != 0 {
			return Call{}, fmt.Errorf("mediatask: %s has a single result, asset %d does not exist", d.content.Key, index)
		}
		return bindingCall(d.content, b)
	}
	if asset.UpstreamURL == nil || *asset.UpstreamURL == "" {
		return Call{}, fmt.Errorf("mediatask: asset %d of %s has no upstream address", index, b.PublicID)
	}
	return Call{URL: *asset.UpstreamURL}, nil
}

func bindingCall(ep *gen.Endpoint, b Bound) (Call, error) {
	if b.UpstreamTaskID == "" {
		return Call{}, fmt.Errorf("mediatask: task %s has no upstream task id", b.PublicID)
	}
	binding := ep.TaskBinding
	call := Call{EndpointKey: ep.Key, PathParams: resourceParams(b.UpstreamTaskID)}
	if b.UpstreamModel != "" {
		if _, ok := call.PathParams["model"]; !ok {
			call.PathParams["model"] = b.UpstreamModel
		}
	}
	switch binding.IDSource {
	case gen.TaskBindingIDSourcePathParam:
		call.PathParams[binding.IDParam] = b.UpstreamTaskID
	case gen.TaskBindingIDSourceQuery:
		call.Query = url.Values{binding.IDParam: {b.UpstreamTaskID}}
	case gen.TaskBindingIDSourceBody:
		if binding.IDPath == nil {
			return Call{}, fmt.Errorf("mediatask: %s binds the task id in the body without a field path", ep.Key)
		}
		body, err := sjson.SetBytes([]byte("{}"), binding.IDPath.Path, b.UpstreamTaskID)
		if err != nil {
			return Call{}, fmt.Errorf("mediatask: encode the task id of %s: %w", ep.Key, err)
		}
		call.Body = body
	case gen.TaskBindingIDSourceHeader:
		call.Header = http.Header{}
		call.Header.Set(binding.IDParam, b.UpstreamTaskID)
		if ep.RequestBodyKind == gen.EndpointRequestBodyKindJSON {

			call.Body = []byte("{}")
		}
	default:
		return Call{}, fmt.Errorf("mediatask: %s has an unknown task id source %q", ep.Key, binding.IDSource)
	}
	return call, nil
}

// InlineAsset handles inline asset.
func InlineAsset(role ext.MediaAssetRole, raw string) ext.MediaAsset {
	index := int64(0)
	mime, format := "application/json", "json"
	return ext.MediaAsset{Index: &index, Role: role, MIMEType: &mime, Format: &format, Data: base64.StdEncoding.EncodeToString([]byte(raw))}
}

func resourceParams(id string) map[string]string {
	params := map[string]string{}
	parts := strings.Split(id, "/")
	for i := 0; i+1 < len(parts); i += 2 {
		collection := parts[i]
		if name, ok := strings.CutSuffix(collection, "s"); ok && name != "" && parts[i+1] != "" {
			params[name] = parts[i+1]
		}
	}
	return params
}

func scalar(v gjson.Result) string {
	switch v.Type {
	case gjson.String:
		return strings.TrimSpace(v.Str)
	case gjson.Number, gjson.True, gjson.False:
		return v.Raw
	default:
		return ""
	}
}

func member(values []string, v string) bool {
	if v == "" {
		return false
	}
	for _, x := range values {
		if x == v {
			return true
		}
	}
	return false
}
