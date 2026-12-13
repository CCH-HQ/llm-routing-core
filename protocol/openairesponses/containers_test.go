package openairesponses

import "testing"

func TestAutoContainers(t *testing.T) {
	body := []byte(`{"tools":[
	  {"type":"code_interpreter","container":{"type":"auto","memory_limit":"4g"}},
	  {"type":"code_interpreter","container":"cntr_1"},
	  {"type":"shell","environment":{"type":"container_auto"}},
	  {"type":"shell","environment":{"type":"container_reference","container_id":"cntr_2"}},
	  {"type":"shell","environment":{"type":"local"}},
	  {"type":"web_search"}]}`)
	got := AutoContainers(body)
	want := []AutoContainer{{Tool: "code_interpreter", MemoryLimit: "4g"}, {Tool: "shell"}}
	if len(got) != len(want) {
		t.Fatalf("auto containers = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("auto containers = %+v, want %+v", got, want)
		}
	}
	for _, body := range []string{`{}`, `{"tools":"x"}`, `not json`} {
		if got := AutoContainers([]byte(body)); len(got) != 0 {
			t.Fatalf("%s: auto containers = %+v", body, got)
		}
	}
}
