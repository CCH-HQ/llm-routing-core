// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"fmt"
	"net/http"
	"sync"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
)

type AnswerRole string

const (
	AnswerSubmit  AnswerRole = "submit"
	AnswerGet     AnswerRole = "get"
	AnswerCancel  AnswerRole = "cancel"
	AnswerDelete  AnswerRole = "delete"
	AnswerContent AnswerRole = "content"
)

type ClientLinks struct {
	TaskID string

	ContentURL func(index int) string

	PreviewURL func(index int) string
}

type ClientAnswer struct {
	Status int
	Header http.Header
	Body   []byte
}

type ClientCallbackMessage struct {
	EventType string
	Header    http.Header
	Body      []byte

	StandardWebhooks bool
}

// ClientCodec defines the interface for client codec.
type ClientCodec interface {
	SubmitEndpoint() string

	ClientTaskID(publicID, model string) string

	EncodeTask(role AnswerRole, t composite.MediaTask, links ClientLinks) (ClientAnswer, error)

	EncodeCallback(t composite.MediaTask, links ClientLinks) (ClientCallbackMessage, error)
}

var (
	clientMu     sync.RWMutex
	clientCodecs = map[string]ClientCodec{}
)

// RegisterClient handles register client.
func RegisterClient(c ClientCodec) {
	key := c.SubmitEndpoint()
	if _, err := SubmitEndpoint(key); err != nil {
		panic(err)
	}
	clientMu.Lock()
	defer clientMu.Unlock()
	if _, exists := clientCodecs[key]; exists {
		panic(fmt.Sprintf("mediatask: client codec for %s registered twice", key))
	}
	clientCodecs[key] = c
}

// LookupClient handles lookup client.
func LookupClient(endpoint string) (ClientCodec, error) {
	key := EndpointKey(endpoint)
	clientMu.RLock()
	defer clientMu.RUnlock()
	c, ok := clientCodecs[key]
	if !ok {
		return nil, fmt.Errorf("mediatask: endpoint %q has no client task codec", endpoint)
	}
	return c, nil
}
