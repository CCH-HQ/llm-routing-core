// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

var (
	registryMu sync.RWMutex
	registered = map[string]Codec{}

	declaredMu sync.Mutex
	declared   = map[string]Codec{}
)

// Register handles register.
func Register(c Codec) {
	key := c.SubmitEndpoint()
	if _, err := SubmitEndpoint(key); err != nil {
		panic(err)
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, exists := registered[key]; exists {
		panic(fmt.Sprintf("mediatask: codec for %s registered twice", key))
	}
	registered[key] = c
}

// Lookup handles lookup.
func Lookup(endpoint string) (Codec, error) {
	key := EndpointKey(endpoint)
	registryMu.RLock()
	c, ok := registered[key]
	registryMu.RUnlock()
	if ok {
		return c, nil
	}
	declaredMu.Lock()
	defer declaredMu.Unlock()
	if c, ok := declared[key]; ok {
		return c, nil
	}
	d, err := NewDeclarative(key)
	if err != nil {
		return nil, err
	}
	declared[key] = d
	return d, nil
}

type EndpointRole string

const (
	RoleSubmit EndpointRole = "submit"
	RoleStatus EndpointRole = "status"
	RoleResult EndpointRole = "result"
	RoleDetail EndpointRole = "detail"
)

type TaskEndpoint struct {
	Codec Codec
	Role  EndpointRole

	Submit *gen.Endpoint
}

var taskEndpoints = sync.OnceValue(func() map[string]struct {
	submit string
	role   EndpointRole
} {
	out := map[string]struct {
		submit string
		role   EndpointRole
	}{}
	set := func(key, submit string, role EndpointRole) {
		if _, seen := out[key]; !seen {
			out[key] = struct {
				submit string
				role   EndpointRole
			}{submit, role}
		}
	}
	endpointType := func(key string) string {
		if i, ok := gen.EndpointIndex[key]; ok {
			return gen.Endpoints[i].EndpointType
		}
		return ""
	}
	for _, pass := range []struct{ sameType, generate bool }{{true, true}, {true, false}, {false, true}, {false, false}} {
		for i := range gen.Endpoints {
			ep := &gen.Endpoints[i]
			if ep.AsyncTask == nil || strings.HasSuffix(ep.Operation, ".generate") != pass.generate {
				continue
			}
			set(ep.Key, ep.Key, RoleSubmit)
			if poll := ep.AsyncTask.PollEndpoint; poll != "" && (endpointType(poll) == ep.EndpointType) == pass.sameType {
				set(poll, ep.Key, RoleStatus)
			}
		}
	}

	registryMu.RLock()
	submits := make([]string, 0, len(registered))
	for key := range registered {
		submits = append(submits, key)
	}
	sort.Strings(submits)
	for _, key := range submits {
		if reader, ok := registered[key].(DetailReader); ok {
			set(reader.DetailEndpoint(), key, RoleDetail)
		}
	}
	registryMu.RUnlock()
	for i := range gen.Endpoints {
		ep := &gen.Endpoints[i]
		if ep.TaskBinding == nil || ep.TaskBinding.Role != gen.TaskBindingRoleGet {
			continue
		}
		if _, known := out[ep.Key]; known {
			continue
		}
		for j := range gen.Endpoints {
			submit := &gen.Endpoints[j]
			if submit.AsyncTask != nil && submit.Provider == ep.Provider && submit.EndpointType == ep.EndpointType {
				set(ep.Key, submit.Key, RoleResult)
				break
			}
		}
	}
	return out
})

// ForEndpoint handles for endpoint.
func ForEndpoint(endpoint string) (TaskEndpoint, bool, error) {
	entry, ok := taskEndpoints()[EndpointKey(endpoint)]
	if !ok {
		return TaskEndpoint{}, false, nil
	}
	codec, err := Lookup(entry.submit)
	if err != nil {
		return TaskEndpoint{}, false, err
	}
	if _, fetches := codec.(ResultFetcher); entry.role == RoleResult && !fetches {
		return TaskEndpoint{}, false, nil
	}
	submit, err := SubmitEndpoint(entry.submit)
	if err != nil {
		return TaskEndpoint{}, false, err
	}
	return TaskEndpoint{Codec: codec, Role: entry.role, Submit: submit}, true, nil
}

func IsSubmitEndpoint(endpoint string) bool {
	_, err := SubmitEndpoint(endpoint)
	return err == nil
}

// SubmitEndpoint handles submit endpoint.
func SubmitEndpoint(endpoint string) (*gen.Endpoint, error) {
	ep, err := Endpoint(endpoint)
	if err != nil {
		return nil, err
	}
	if ep.AsyncTask == nil {
		return nil, fmt.Errorf("mediatask: endpoint %s does not submit an asynchronous task", ep.Key)
	}
	return ep, nil
}

// Endpoint handles endpoint.
func Endpoint(endpoint string) (*gen.Endpoint, error) {
	key := EndpointKey(endpoint)
	i, ok := gen.EndpointIndex[key]
	if !ok {
		return nil, fmt.Errorf("mediatask: endpoint %q is not in the catalog", endpoint)
	}
	return &gen.Endpoints[i], nil
}

// EndpointKey handles endpoint key.
func EndpointKey(endpoint string) string {
	endpoint = strings.TrimSpace(endpoint)
	if _, ok := gen.EndpointIndex[endpoint]; ok {
		return endpoint
	}
	if i, ok := gen.LegacyEndpointIDIndex[endpoint]; ok && gen.LegacyEndpointIDs[i].New != "" {
		return gen.LegacyEndpointIDs[i].New
	}
	return endpoint
}

// LegacyEndpointID handles legacy endpoint ID.
func LegacyEndpointID(key string) (string, bool) {
	for _, id := range gen.LegacyEndpointIDs {
		if id.New == key {
			return id.Old, true
		}
	}
	return "", false
}
