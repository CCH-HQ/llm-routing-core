// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package requestsign implements upstream request signing schemes (such as AWS SigV4 and vendor HMAC).
package requestsign

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

// AuthorizeRequest handles authorize request.
func AuthorizeRequest(ctx context.Context, req *http.Request, body []byte, ep *catgen.Endpoint, key string, now time.Time) error {
	if catalog.SignsRequest(ep.Credential) {
		return SignRequest(req, body, ep, key, now)
	}
	return catalog.ApplyCredentialContext(ctx, req.Header, ep.Credential, key, now)
}

// SignRequest handles sign request.
func SignRequest(req *http.Request, body []byte, ep *catgen.Endpoint, key string, now time.Time) error {
	if req.Host != "" && req.Host != req.URL.Host {
		return fmt.Errorf("requestsign: request host %q differs from its URL host %q", req.Host, req.URL.Host)
	}
	return SignHeaders(ep, key, req.Method, req.URL.String(), req.Header, body, now)
}

// SignHeaders handles sign headers.
func SignHeaders(ep *catgen.Endpoint, key, method, target string, header http.Header, body []byte, now time.Time) error {
	return SignHeadersPayload(ep, key, method, target, header, bytes.NewReader(body), now)
}

// SignHeadersPayload handles sign headers payload.
func SignHeadersPayload(ep *catgen.Endpoint, key, method, target string, header http.Header, payload io.WriterTo, now time.Time) error {
	if key == "" {
		return nil
	}
	switch ep.Credential.Scheme {
	case catgen.CredentialSchemeTc3HmacSha256:
		return catalog.SignTC3(ep, key, method, target, header, payload, now)
	case catgen.CredentialSchemeBceAuthV1:
		return signBCE(ep, key, method, target, header, now)
	case catgen.CredentialSchemeAwsSigv4:
		return signAWSSigV4(ep, key, method, target, header, payload, now)
	case catgen.CredentialSchemeAcs3HmacSha256:
		return signACS3(ep, key, method, target, header, payload, now)
	}
	return fmt.Errorf("requestsign: endpoint %s does not sign whole requests", ep.Key)
}
