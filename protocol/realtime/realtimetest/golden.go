// Package realtimetest provides realtimetest primitives.
package realtimetest

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"regexp"
	"testing"

	"github.com/coder/websocket"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime"
)

type Sides struct {
	Client realtime.Codec

	Upstream realtime.Codec

	ClientPeer realtime.Codec

	UpstreamPeer realtime.Codec
}

type File struct {
	Sources []string `json:"sources"`
	Cases   []Case   `json:"cases"`
}

const (
	DirClient = "client"
	DirServer = "server"
)

type Case struct {
	Name string `json:"name"`

	Source string `json:"source"`

	Dir string `json:"dir"`

	Init bool `json:"init,omitempty"`

	Binary      bool            `json:"binary,omitempty"`
	Frame       json.RawMessage `json:"frame,omitempty"`
	FrameBase64 string          `json:"frameBase64,omitempty"`

	Lossy string `json:"lossy,omitempty"`

	Events json.RawMessage `json:"events"`

	Encoded []Encoded `json:"encoded"`

	Redecoded json.RawMessage `json:"redecoded,omitempty"`
}

type Encoded struct {
	Event int `json:"event"`

	Unrepresentable bool   `json:"unrepresentable,omitempty"`
	Frames          []Wire `json:"frames,omitempty"`
}

type Wire struct {
	Binary      bool            `json:"binary,omitempty"`
	Frame       json.RawMessage `json:"frame,omitempty"`
	FrameBase64 string          `json:"frameBase64,omitempty"`
}

// Load handles load.
func Load(t *testing.T, path string) File {
	t.Helper()
	data, err := os.ReadFile(path) // #nosec G304 -- validated or intentional usage
	if err != nil {
		t.Fatal(err)
	}
	var f File
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	if len(f.Sources) == 0 {
		t.Fatalf("%s lists no source URLs", path)
	}
	return f
}

// Wire handles wire.
func (c Case) Wire() (websocket.MessageType, []byte, error) {
	if c.FrameBase64 != "" {
		data, err := base64.StdEncoding.DecodeString(c.FrameBase64)
		return websocket.MessageBinary, data, err
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, c.Frame); err != nil {
		return 0, nil, err
	}
	if c.Binary {
		return websocket.MessageBinary, buf.Bytes(), nil
	}
	return websocket.MessageText, buf.Bytes(), nil
}

// Run handles run.
func Run(t *testing.T, path string, sides Sides, update bool) {
	t.Helper()
	f := Load(t, path)
	for i := range f.Cases {
		c := &f.Cases[i]
		if c.Source == "" {
			t.Fatalf("case %s has no source URL", c.Name)
		}
		got := roundTrip(t, c, sides)
		if update {
			c.Events, c.Encoded, c.Redecoded = got.Events, got.Encoded, got.Redecoded
			continue
		}
		if !jsonEqual(t, c.Events, got.Events) {
			t.Errorf("%s: decoded events differ from golden\n got: %s\nwant: %s", c.Name, got.Events, c.Events)
		}
		gotEncoded, wantEncoded := mustMarshal(t, got.Encoded), mustMarshal(t, c.Encoded)
		if !jsonEqual(t, wantEncoded, gotEncoded) {
			t.Errorf("%s: encoded frames differ from golden\n got: %s\nwant: %s", c.Name, gotEncoded, wantEncoded)
		}
		if !jsonEqual(t, c.Redecoded, got.Redecoded) {
			t.Errorf("%s: redecoded events differ from golden\n got: %s\nwant: %s", c.Name, got.Redecoded, c.Redecoded)
		}
		if c.Lossy == "" && len(got.Redecoded) > 0 {
			t.Errorf("%s: the peer decodes the re-encoded frames differently but the case is not marked lossy", c.Name)
		}
		if c.Lossy != "" && len(got.Redecoded) == 0 {
			t.Errorf("%s: the case is marked lossy but the round trip keeps every canonical field", c.Name)
		}
	}
	if update {
		out, err := json.MarshalIndent(f, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(out, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

type result struct {
	Events    json.RawMessage
	Encoded   []Encoded
	Redecoded json.RawMessage
}

func roundTrip(t *testing.T, c *Case, sides Sides) result {
	t.Helper()
	typ, frame, err := c.Wire()
	if err != nil {
		t.Fatalf("%s: frame: %v", c.Name, err)
	}
	var out result
	switch c.Dir {
	case DirClient:
		events, err := sides.Client.DecodeClient(typ, frame)
		if err != nil {
			t.Fatalf("%s: DecodeClient: %v", c.Name, err)
		}
		var again []canonical.RealtimeClientEvent
		for i, ev := range events {
			var frames []realtime.Frame
			if c.Init && ev.Type == canonical.RealtimeClientSessionUpdate {
				frames, err = sides.Upstream.EncodeSessionInit(*ev.Config)
			} else {
				frames, err = sides.Upstream.EncodeClient(ev)
			}
			enc, ok := encodedOf(t, c.Name, i, frames, err)
			out.Encoded = append(out.Encoded, enc)
			if !ok {
				continue
			}
			for _, fr := range frames {
				decoded, err := sides.UpstreamPeer.DecodeClient(fr.Type, fr.Data)
				if err != nil {
					t.Fatalf("%s: peer DecodeClient %s: %v", c.Name, fr.Data, err)
				}
				again = append(again, decoded...)
			}
		}
		out.Events = Canonical(t, events, false)
		out.Redecoded = redecoded(t, events, again)
	case DirServer:
		events, err := sides.Upstream.DecodeServer(typ, frame)
		if err != nil {
			t.Fatalf("%s: DecodeServer: %v", c.Name, err)
		}
		var again []canonical.RealtimeServerEvent
		for i, ev := range events {
			frames, err := sides.Client.EncodeServer(ev)
			enc, ok := encodedOf(t, c.Name, i, frames, err)
			out.Encoded = append(out.Encoded, enc)
			if !ok {
				continue
			}
			for _, fr := range frames {
				decoded, err := sides.ClientPeer.DecodeServer(fr.Type, fr.Data)
				if err != nil {
					t.Fatalf("%s: peer DecodeServer %s: %v", c.Name, fr.Data, err)
				}
				again = append(again, decoded...)
			}
		}
		out.Events = Canonical(t, events, false)
		out.Redecoded = redecoded(t, events, again)
	default:
		t.Fatalf("%s: dir must be client or server, got %q", c.Name, c.Dir)
	}
	return out
}

func redecoded[E any](t *testing.T, events, again []E) json.RawMessage {
	t.Helper()
	if jsonEqual(t, Canonical(t, events, true), Canonical(t, again, true)) {
		return nil
	}
	return Canonical(t, again, false)
}

func encodedOf(t *testing.T, name string, i int, frames []realtime.Frame, err error) (Encoded, bool) {
	t.Helper()
	if errors.Is(err, realtime.ErrUnrepresentable) {
		return Encoded{Event: i, Unrepresentable: true}, false
	}
	if err != nil {
		t.Fatalf("%s: encode event %d: %v", name, i, err)
	}
	enc := Encoded{Event: i}
	for _, fr := range frames {
		w := Wire{Binary: fr.Type == websocket.MessageBinary}
		if json.Valid(fr.Data) {
			w.Frame = json.RawMessage(normalizeGenerated(fr.Data))
		} else {
			w.FrameBase64 = base64.StdEncoding.EncodeToString(fr.Data)
		}
		enc.Frames = append(enc.Frames, w)
	}
	return enc, true
}

var (
	generatedID     = regexp.MustCompile(`([a-z]+)_cchp_[0-9a-f]{16}`)
	generatedTaskID = regexp.MustCompile(`"task_id":"[0-9a-f]{32}"`)
)

func normalizeGenerated(data []byte) []byte {
	data = generatedID.ReplaceAll(data, []byte("${1}_cchp_<generated>"))
	return generatedTaskID.ReplaceAll(data, []byte(`"task_id":"<generated>"`))
}

// Canonical handles canonical.
func Canonical[E any](t *testing.T, events []E, forCompare bool) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(events)
	if err != nil {
		t.Fatal(err)
	}
	if forCompare {
		raw = generatedID.ReplaceAll(raw, nil)
	} else {
		raw = normalizeGenerated(raw)
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	drop := map[string]bool{"Raw": true}
	if forCompare {
		drop["EventID"] = true
	}
	pruned := prune(v, drop)
	if pruned == nil {
		pruned = []any{}
	}
	return mustMarshal(t, pruned)
}

func prune(v any, drop map[string]bool) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, val := range x {
			if drop[k] {
				continue
			}
			if p := prune(val, drop); p != nil {
				out[k] = p
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	case []any:
		out := make([]any, 0, len(x))
		for _, val := range x {
			p := prune(val, drop)
			if p == nil {
				p = map[string]any{}
			}
			out = append(out, p)
		}
		if len(out) == 0 {
			return nil
		}
		return out
	case string:
		if x == "" {
			return nil
		}
	case bool:
		if !x {
			return nil
		}
	case json.Number:
		if x.String() == "0" {
			return nil
		}
	case nil:
		return nil
	}
	return v
}

func mustMarshal(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func jsonEqual(t *testing.T, a, b json.RawMessage) bool {
	t.Helper()
	if len(a) == 0 || len(b) == 0 {
		return len(a) == len(b)
	}
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatalf("decode %s: %v", a, err)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatalf("decode %s: %v", b, err)
	}
	return reflect.DeepEqual(x, y)
}
