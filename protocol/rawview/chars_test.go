package rawview

import (
	"encoding/json"
	"testing"

	"github.com/tidwall/gjson"
)

func TestParametersCharsEqualsCompactJSON(t *testing.T) {
	compact := `{"type":"object","properties":{"path":{"type":"string","description":"文件路径"},"limit":{"type":"integer","minimum":1,"maximum":2.5}},"required":["path"],"additionalProperties":false,"nullable":null}`
	want := int64(len([]rune(compact)))
	spaced := `{ "type" : "object", "properties": {"path": {"type":"string","description":"文件路径"},
		"limit": {"type": "integer", "minimum": 1.0, "maximum": 25e-1}}, "required": [ "path" ], "additionalProperties": false, "nullable": null }`
	if got := ObjectChars(gjson.Parse(compact)); got != want {
		t.Fatalf("compact ObjectChars = %d, want %d", got, want)
	}
	if got := ObjectChars(gjson.Parse(spaced)); got != want {
		t.Fatalf("spaced ObjectChars = %d, want %d", got, want)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(spaced), &decoded); err != nil {
		t.Fatal(err)
	}
	if got := MapChars(decoded); got != want {
		t.Fatalf("MapChars = %d, want %d", got, want)
	}
}

func TestParametersCharsSchemaRules(t *testing.T) {
	dup := `{"a":"xxxxxxxx","a":"y"}`
	if got, want := ObjectChars(gjson.Parse(dup)), int64(len(`{"a":"y"}`)); got != want {
		t.Fatalf("duplicate keys = %d, want %d", got, want)
	}
	schema := `{"type":" OBJECT ","properties":{"p":{"type":[" STRING ","null"]}}}`
	if got, want := SchemaChars(gjson.Parse(schema)), int64(len(`{"type":"OBJECT","properties":{"p":{"type":["STRING","null"]}}}`)); got != want {
		t.Fatalf("SchemaChars = %d, want %d", got, want)
	}
	for _, body := range []string{`{}`, `[]`, `null`, `"x"`, ``} {
		if got := ObjectChars(gjson.Parse(body)); got != 0 {
			t.Fatalf("ObjectChars(%q) = %d, want 0", body, got)
		}
	}
	if got := MapChars(map[string]any{}); got != 0 {
		t.Fatalf("MapChars(empty) = %d, want 0", got)
	}
}
