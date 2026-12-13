// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"fmt"
	"sync"

	"github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func HasVendorCodec(endpoint string) bool {
	registryMu.RLock()
	defer registryMu.RUnlock()
	_, ok := registered[EndpointKey(endpoint)]
	return ok
}

// EncodeDelete encodes delete into wire format.
func EncodeDelete(b Bound) (Call, error) {
	submit, err := SubmitEndpoint(b.SubmitEndpoint)
	if err != nil {
		return Call{}, err
	}
	poll, err := bindingEndpoint(submit.AsyncTask.PollEndpoint, submit.Key, "poll")
	if err != nil {
		return Call{}, err
	}
	for i := range gen.Endpoints {
		ep := &gen.Endpoints[i]
		if ep.Provider == submit.Provider && ep.EndpointType == submit.EndpointType && ep.Variant == poll.Variant &&
			ep.TaskBinding != nil && ep.TaskBinding.Role == gen.TaskBindingRoleDelete {
			return bindingCall(ep, b)
		}
	}
	return Call{}, ErrUnsupported
}

// SyncCodec defines the interface for sync codec.
type SyncCodec interface {
	SubmitEndpoint() string

	DecodeResult(resp Response) (Snapshot, error)
}

var (
	syncMu     sync.RWMutex
	syncCodecs = map[string]SyncCodec{}
)

// RegisterSync handles register sync.
func RegisterSync(c SyncCodec) {
	key := c.SubmitEndpoint()
	ep, err := Endpoint(key)
	if err != nil {
		panic(err)
	}
	if ep.AsyncTask != nil {
		panic(fmt.Sprintf("mediatask: %s submits an asynchronous task, it has no synchronous result", key))
	}
	syncMu.Lock()
	defer syncMu.Unlock()
	if _, exists := syncCodecs[key]; exists {
		panic(fmt.Sprintf("mediatask: sync codec for %s registered twice", key))
	}
	syncCodecs[key] = c
}

// LookupSync handles lookup sync.
func LookupSync(endpoint string) (SyncCodec, bool) {
	syncMu.RLock()
	defer syncMu.RUnlock()
	c, ok := syncCodecs[EndpointKey(endpoint)]
	return c, ok
}
