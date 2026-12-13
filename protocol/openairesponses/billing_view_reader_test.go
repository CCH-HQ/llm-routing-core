package openairesponses

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"reflect"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol/protocoltest"
)

type billingField struct {
	name  string
	wrong string

	valid, other string
}

func billingFields(t *testing.T, typ reflect.Type) []billingField {
	t.Helper()
	rawMessage := reflect.TypeFor[json.RawMessage]()
	var out []billingField
	for i := range typ.NumField() {
		field := typ.Field(i)
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "" || name == "-" {
			t.Fatalf("%s.%s has no json name", typ.Name(), field.Name)
		}
		switch {
		case field.Type == rawMessage:
			out = append(out, billingField{name: name, valid: `{"type":"auto","memory_limit":"4g"}`, other: `"cntr_1"`})
		case field.Type.Kind() == reflect.String:
			out = append(out, billingField{name: name, wrong: `1`, valid: `"high"`, other: `"low"`})
		default:
			t.Fatalf("%s.%s: unsupported field type %s", typ.Name(), field.Name, field.Type)
		}
	}
	return out
}

func fieldVariants(f billingField) []string {
	upper := strings.ToUpper(f.name)
	out := []string{
		fmt.Sprintf(`"%s":%s`, f.name, f.valid),
		fmt.Sprintf(`"%s":%s,"%s":%s`, upper, f.other, f.name, f.valid),
	}
	if f.wrong != "" {
		out = append(out,
			fmt.Sprintf(`"%s":%s`, f.name, f.wrong),
			fmt.Sprintf(`"%s":%s,"%s":%s`, upper, f.wrong, f.name, f.valid),
		)
	}
	return out
}

func billingCases(t *testing.T) []string {
	t.Helper()
	var cases []string
	for _, f := range billingFields(t, reflect.TypeFor[responsesBillingItem]()) {
		for _, member := range fieldVariants(f) {
			cases = append(cases, fmt.Sprintf(`{"id":"r","status":"completed","tools":[{"type":"image_generation","size":"1024x1024","quality":"high"}],"output":[{"type":"image_generation_call",%s}]}`, member))
		}
	}
	for _, f := range billingFields(t, reflect.TypeFor[responsesBillingTool]()) {
		for _, member := range fieldVariants(f) {
			cases = append(cases, fmt.Sprintf(`{"id":"r","status":"completed","tools":[{"type":"image_generation",%s}],"output":[{"type":"image_generation_call"}]}`, member))
		}
	}
	return cases
}

func pngBase64(t *testing.T, width, height int) string {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func billingValueCases(t *testing.T) map[string]string {
	t.Helper()
	return map[string]string{
		"tool quality and size": `{"id":"r","status":"completed","tools":[{"type":"image_generation","model":"gpt-image-2","size":"1024x1024","quality":"high"}],"output":[{"type":"image_generation_call"}]}`,
		"item quality and result": fmt.Sprintf(`{"id":"r","status":"completed","tools":[{"type":"image_generation","size":"1024x1024","quality":"high"}],"output":[{"type":"image_generation_call","quality":"low","result":%q}]}`,
			pngBase64(t, 64, 32)),
	}
}

func TestResponseFactsBillingViewMatchesDecode(t *testing.T) {
	adapter := NewAdapter()
	for _, body := range billingCases(t) {
		t.Run(body, func(t *testing.T) {
			if _, diff := protocoltest.CompareResponseFacts(adapter, []byte(body), nil); diff != "" {
				t.Fatal(diff)
			}
		})
	}
	want := map[string]func(canonical.Usage) int64{
		"tool quality and size":   func(u canonical.Usage) int64 { return u.ImageOutputCount1024pxHigh },
		"item quality and result": func(u canonical.Usage) int64 { return u.ImageOutputCount512pxLow },
	}
	for name, body := range billingValueCases(t) {
		t.Run(name, func(t *testing.T) {
			handled, diff := protocoltest.CompareResponseFacts(adapter, []byte(body), nil)
			if diff != "" {
				t.Fatal(diff)
			}
			if !handled {
				t.Fatal("well-formed billing view must be read without falling back to DecodeResponse")
			}
			resp, _, err := adapter.ReadResponseFacts([]byte(body), nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := want[name](resp.Usage); got != 1 {
				t.Fatalf("image output bucket = %d, want 1; usage %+v", got, resp.Usage)
			}
		})
	}
}

func compareCompletedFrame(t *testing.T, response string) bool {
	t.Helper()
	adapter := NewAdapter()
	data := []byte(`{"type":"response.completed","response":` + response + `}`)
	decoded, decErr := adapter.NewStreamDecoder().DecodeStreamEvent("response.completed", bytes.Clone(data))
	env, handled := adapter.NewStreamFrameReader().ReadStreamFrame("response.completed", bytes.Clone(data))
	if decErr != nil {
		if handled {
			t.Fatalf("reader handled a frame that DecodeStreamEvent rejects: %v", decErr)
		}
		return false
	}
	if !handled {
		return false
	}
	var done *canonical.StreamEvent
	for _, evt := range decoded {
		if evt.Type == canonical.StreamEventDone {
			done = evt
		}
	}
	if done == nil {
		t.Fatalf("decoded events carry no done event: %+v", decoded)
	}
	if !reflect.DeepEqual(env.Usage, done.Usage) {
		t.Fatalf("envelope usage %+v, want %+v", env.Usage, done.Usage)
	}
	return true
}

func TestStreamFrameReaderBillingViewMatchesDecode(t *testing.T) {
	for _, response := range billingCases(t) {
		t.Run(response, func(t *testing.T) {
			compareCompletedFrame(t, response)
		})
	}
	for name, response := range billingValueCases(t) {
		t.Run(name, func(t *testing.T) {
			if !compareCompletedFrame(t, response) {
				t.Fatal("well-formed billing view must be read without falling back to DecodeStreamEvent")
			}
		})
	}
}
