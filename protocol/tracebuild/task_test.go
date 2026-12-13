// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"testing"

	"github.com/tidwall/gjson"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	taskcodec "github.com/CCH-HQ/llm-routing-core/convert/mediatask"
)

func TestEveryTaskTraceEndpointHasATaskCodec(t *testing.T) {
	checked := 0
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		kind := structuredKindOf(ep.Operation, ep.Key)
		if kind != kindVideo && kind != kindModel3D {
			continue
		}
		checked++
		_, ok, err := taskcodec.ForEndpoint(ep.Key)
		if err != nil {
			t.Fatalf("%s: %v", ep.Key, err)
		}
		if !ok && ep.ResponseBodyKind != catgen.EndpointResponseBodyKindBinary {
			t.Errorf("%s (%s) has no task codec and its answer is not a model file", ep.Key, ep.Operation)
		}
	}
	if checked == 0 {
		t.Fatal("no video or 3D endpoint in the catalog")
	}
}

func TestTaskAnswerThatCannotBeRead(t *testing.T) {
	trace, err := Build(Input{CatalogEndpointID: "meshy.model3d.get", ResponseContentType: jsonCT, StatusCode: 200, Response: []byte(`{"id":"m-1"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if len(trace.Response) != 1 || trace.Response[0].Type != BlockUnknown || trace.Response[0].Text == "" {
		t.Fatalf("response blocks = %+v", trace.Response)
	}
}

func TestLocateString(t *testing.T) {
	root := gjson.Parse(`{"a":[{"u":"x"},{"u":"y"}],"b":{"c":"y"}}`)
	for value, want := range map[string]string{"x": "response.a[0].u", "y": "response.a[1].u"} {
		got, ok := locateString(root, "response", value)
		if !ok || got != want {
			t.Fatalf("locateString(%s) = %q %v, want %q", value, got, ok, want)
		}
	}
	if _, ok := locateString(root, "response", "z"); ok {
		t.Fatal("a missing value must not be located")
	}
}
