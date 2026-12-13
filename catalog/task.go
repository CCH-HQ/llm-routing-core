// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"net/http"
	"net/url"
	"slices"
	"sync"

	"github.com/tidwall/gjson"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

// TaskTracking handles task tracking.
func TaskTracking(ep *catgen.Endpoint) catgen.OperationTaskTracking {
	return OperationOf(ep).TaskTracking
}

// TaskFamily handles task family.
func TaskFamily(ep *catgen.Endpoint) []*catgen.Endpoint {
	if ep == nil || ep.AsyncTask == nil {
		return nil
	}
	pollType := ""
	if poll, ok := Endpoint(ep.AsyncTask.PollEndpoint); ok {
		pollType = poll.EndpointType
	}
	var out []*catgen.Endpoint
	for i := range catgen.Endpoints {
		other := &catgen.Endpoints[i]
		if other.Key == ep.Key || !other.Eligibility.ProviderOutbound || !other.Runtime.Supported {
			continue
		}
		declared := other.Key == ep.AsyncTask.PollEndpoint || other.Key == ep.AsyncTask.ResultEndpoint
		addressed := other.TaskBinding != nil && other.Provider == ep.Provider && other.Format == ep.Format &&
			(other.EndpointType == ep.EndpointType || other.EndpointType == pollType) && other.Credential.Scheme == ep.Credential.Scheme
		if declared || addressed {
			out = append(out, other)
		}
	}
	return out
}

type taskSubmitGrant struct {
	endpointType string
	operation    string
}

var taskFollowUpGrants = sync.OnceValue(func() map[string][]taskSubmitGrant {
	out := map[string][]taskSubmitGrant{}
	for i := range catgen.Endpoints {
		submit := &catgen.Endpoints[i]
		if submit.AsyncTask == nil || !submit.Eligibility.ProviderOutbound || !submit.Runtime.Supported {
			continue
		}
		grant := taskSubmitGrant{endpointType: submit.EndpointType, operation: submit.Operation}
		for _, member := range TaskFamily(submit) {
			if !slices.Contains(out[member.Key], grant) {
				out[member.Key] = append(out[member.Key], grant)
			}
		}
	}
	return out
})

func TaskFamilyOperation(endpointKey, endpointType, operation string) bool {
	ep, ok := Endpoint(endpointKey)
	if !ok {
		ep, ok = EndpointByID(endpointKey)
	}
	if !ok {
		return false
	}
	for _, grant := range taskFollowUpGrants()[ep.Key] {
		if grant.endpointType == endpointType && SameOperation(grant.operation, operation) {
			return true
		}
	}
	return false
}

// SubmittedTaskID handles submitted task ID.
func SubmittedTaskID(ep *catgen.Endpoint, body []byte) (string, bool) {
	if ep.AsyncTask == nil || ep.AsyncTask.TaskIDHeader != "" || !gjson.ValidBytes(body) {
		return "", false
	}
	v, ok := First(gjson.ParseBytes(body), ep.AsyncTask.TaskIDPath)
	if !ok || v.String() == "" {
		return "", false
	}
	return v.String(), true
}

type TaskPhase string

const (
	TaskRunning   TaskPhase = "running"
	TaskSucceeded TaskPhase = "succeeded"
	TaskFailed    TaskPhase = "failed"
	TaskCancelled TaskPhase = "cancelled"
)

type TaskPoll struct {
	Phase  TaskPhase
	Status string

	Error    string
	Progress gjson.Result

	Result gjson.Result

	ResultURLs []string
}

// ReadTaskPoll handles read task poll.
func ReadTaskPoll(task *catgen.AsyncTask, header http.Header, body []byte) TaskPoll {
	var doc gjson.Result
	if gjson.ValidBytes(body) {
		doc = gjson.ParseBytes(body)
	}
	out := TaskPoll{Phase: TaskRunning}
	if task.StatusHeader != "" {
		out.Status = header.Get(task.StatusHeader)
	} else if v, ok := First(doc, task.StatusPath); ok {
		out.Status = v.String()
	}
	if task.ErrorPath != nil {
		if v, ok := First(doc, *task.ErrorPath); ok && NonEmpty(v) {
			out.Error = v.String()
		}
	}
	if task.ProgressPath != nil {
		out.Progress, _ = First(doc, *task.ProgressPath)
	}
	if task.ResultPath != nil {
		out.Result, _ = First(doc, *task.ResultPath)
	}
	if task.ResultURLPath != nil {
		for _, m := range Matches(doc, *task.ResultURLPath) {
			if m.String() != "" {
				out.ResultURLs = append(out.ResultURLs, m.String())
			}
		}
	}
	switch {
	case out.Error != "":
		out.Phase = TaskFailed
	case containsValue(task.Succeeded, out.Status):
		out.Phase = TaskSucceeded
	case containsValue(task.Failed, out.Status):
		out.Phase = TaskFailed
	case containsValue(task.Cancelled, out.Status):
		out.Phase = TaskCancelled
	}
	return out
}

type RequestParts struct {
	PathVars map[string]string
	Query    url.Values
	Header   http.Header
	Body     []byte
}

// BoundTaskID handles bound task ID.
func BoundTaskID(ep *catgen.Endpoint, req RequestParts) (id string, role catgen.TaskBindingRole, ok bool) {
	b := ep.TaskBinding
	if b == nil {
		return "", "", false
	}
	switch b.IDSource {
	case catgen.TaskBindingIDSourcePathParam:
		id = req.PathVars[b.IDParam]
	case catgen.TaskBindingIDSourceQuery:
		id = req.Query.Get(b.IDParam)
	case catgen.TaskBindingIDSourceBody:
		if b.IDPath != nil && gjson.ValidBytes(req.Body) {
			if v, found := First(gjson.ParseBytes(req.Body), *b.IDPath); found {
				id = v.String()
			}
		}
	case catgen.TaskBindingIDSourceHeader:
		id = req.Header.Get(b.IDParam)
	}
	return id, b.Role, id != ""
}

// CreatedResourceID handles created resource ID.
func CreatedResourceID(ep *catgen.Endpoint, body []byte) (string, catgen.ResourceIDType, bool) {
	r := ep.ResourceID
	if r == nil || r.Source != catgen.ResourceIDSourceResponse || r.Path == nil || !gjson.ValidBytes(body) {
		return "", "", false
	}
	v, ok := First(gjson.ParseBytes(body), *r.Path)
	if !ok || v.String() == "" {
		return "", "", false
	}
	return v.String(), r.Type, true
}

// HeaderResourceID handles header resource ID.
func HeaderResourceID(ep *catgen.Endpoint, header http.Header) (*url.URL, string, catgen.ResourceIDType, bool) {
	r := ep.ResourceID
	if r == nil || r.Source != catgen.ResourceIDSourceResponseHeader || header == nil {
		return nil, "", "", false
	}
	u, err := url.Parse(header.Get(r.Header))
	if err != nil {
		return nil, "", "", false
	}
	id := u.Query().Get(r.Param)
	if id == "" {
		return nil, "", "", false
	}
	return u, id, r.Type, true
}

// AddressedResourceID handles addressed resource ID.
func AddressedResourceID(ep *catgen.Endpoint, req RequestParts) (string, catgen.ResourceIDType, bool) {
	r := ep.ResourceID
	if r == nil {
		return "", "", false
	}
	var id string
	switch r.Source {
	case catgen.ResourceIDSourcePathParam:
		id = req.PathVars[r.Param]
	case catgen.ResourceIDSourceQuery:
		id = req.Query.Get(r.Param)
	case catgen.ResourceIDSourceBody:
		if r.Path != nil && gjson.ValidBytes(req.Body) {
			if v, ok := First(gjson.ParseBytes(req.Body), *r.Path); ok {
				id = v.String()
			}
		}
	default:
		return "", "", false
	}
	return id, r.Type, id != ""
}
