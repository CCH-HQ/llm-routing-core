// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

import (
	"net/http"
	"testing"
	"time"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func TestProviderOutboundRuntimeCatalogHasBuiltinSupport(t *testing.T) {
	t.Parallel()

	registry := NewRegistry()
	covered := 0
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		if !ep.Eligibility.ProviderOutbound || !ep.Runtime.Supported {
			continue
		}
		covered++

		adapterName := catalog.AdapterFor(ep)
		adapter, ok := NewAdapter(adapterName)
		if !ok || adapter == nil {
			t.Errorf("runtime-supported endpoint %q adapter %q has no builtin factory", ep.Key, adapterName)
		}
		if registered, ok := registry.Get(adapterName); !ok || registered == nil {
			t.Errorf("runtime-supported endpoint %q adapter %q is absent from NewRegistry", ep.Key, adapterName)
		}

		cred := catalog.Credential(ep)
		if cred.HeaderName == "" {
			t.Errorf("runtime-supported endpoint %q has no credential header", ep.Key)
			continue
		}
		if cred.Scheme != catgen.CredentialSchemeAPIKey {
			continue
		}
		headers := make(http.Header)
		if err := catalog.ApplyCredential(headers, cred, "catalog-probe-secret", time.Now()); err != nil {
			t.Errorf("endpoint %q apply credential: %v", ep.Key, err)
			continue
		}
		if got, want := headers.Get(cred.HeaderName), cred.ValuePrefix+"catalog-probe-secret"; got != want {
			t.Errorf("endpoint %q credential header %q = %q, want %q", ep.Key, cred.HeaderName, got, want)
		}
	}
	if covered == 0 {
		t.Fatal("endpoint catalog has no runtime-supported Provider-outbound endpoints")
	}
}

func TestBuiltinRuntimeRejectsUnknownAdapter(t *testing.T) {
	t.Parallel()

	if adapter, ok := NewAdapter("future-unknown-adapter"); ok || adapter != nil {
		t.Fatalf("NewAdapter(unknown) = (%T, %v), want (nil, false)", adapter, ok)
	}
}

func TestGoogleEndpointsCarryDistinctCredentials(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		endpoint string
		want     catgen.Credential
	}{
		{
			name:     "Gemini Developer API key",
			endpoint: "google.conversation.gemini_generate_content.create",
			want:     catgen.Credential{HeaderName: "x-goog-api-key", Scheme: catgen.CredentialSchemeAPIKey},
		},
		{
			name:     "Vertex bearer",
			endpoint: "google.batch.cancel~vertex",
			want:     catgen.Credential{HeaderName: "Authorization", ValuePrefix: "Bearer ", Scheme: catgen.CredentialSchemeAPIKey},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := catalog.Credential(catalog.MustEndpoint(tt.endpoint)); got != tt.want {
				t.Fatalf("Credential(%q) = %#v, want %#v", tt.endpoint, got, tt.want)
			}
		})
	}
}
