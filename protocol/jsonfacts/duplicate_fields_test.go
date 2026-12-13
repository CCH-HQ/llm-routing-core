package jsonfacts

import (
	"errors"
	"testing"

	"github.com/tidwall/gjson"
)

func TestValidateDeclinesDuplicateDeclaredFields(t *testing.T) {
	spec := NewSpec(
		F{Name: "model", Kind: KindString},
		F{Name: "thinking", Kind: KindObject},
		F{Name: "content", Kind: KindAny},
	)
	bodies := []string{
		`{"model":5,"model":"a"}`,
		`{"model":"a","model":"b"}`,
		`{"Model":5,"model":"a"}`,
		`{"model":"a","MODEL":"b"}`,
		`{"thinking":{"type":5},"thinking":{"type":"enabled"}}`,
		`{"content":1,"content":"x"}`,
	}
	for _, body := range bodies {
		_, err := Validate(gjson.Parse(body), spec)
		if !errors.Is(err, ErrDuplicateField) {
			t.Errorf("Validate(%s) err = %v, want ErrDuplicateField", body, err)
		}
	}

	f, err := Validate(gjson.Parse(`{"x":1,"x":2,"model":"a"}`), spec)
	if err != nil {
		t.Fatalf("undeclared duplicate key: err = %v", err)
	}
	if got := String(f.Get("model")); got != "a" {
		t.Fatalf("model = %q, want a", got)
	}
}

func TestExactProbeKeepsMapSemanticsOnDuplicates(t *testing.T) {
	probe := ExactNames("type")
	f := Collect(gjson.Parse(`{"type":1,"type":"b"}`), probe)
	if got := String(f.Get("type")); got != "b" {
		t.Fatalf("type = %q, want b (last occurrence)", got)
	}
}
