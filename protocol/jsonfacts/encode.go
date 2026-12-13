package jsonfacts

import (
	"fmt"

	"github.com/bytedance/sonic"
	"github.com/tidwall/sjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

var Encode = sonic.Config{SortMapKeys: true}.Froze()

type PresenceEdit struct {
	Presence string
	Kind     canonical.PresenceKind
	Path     string
	Raw      string
}

// ApplyPresence handles apply presence.
func ApplyPresence(req *canonical.Request, body []byte, edits []PresenceEdit) ([]byte, error) {
	if req == nil {
		return body, nil
	}
	for _, e := range edits {
		if !req.Presence.ContainsKind(e.Presence, e.Kind) {
			continue
		}
		raw := e.Raw
		if raw == "" {
			raw = emptyValue(e.Kind)
		}
		var err error
		if body, err = sjson.SetRawBytes(body, e.Path, []byte(raw)); err != nil {
			return nil, fmt.Errorf("jsonfacts: write the explicit %s: %w", e.Path, err)
		}
	}
	return body, nil
}

func emptyValue(kind canonical.PresenceKind) string {
	switch kind {
	case canonical.PresenceKindEmptyArray:
		return "[]"
	case canonical.PresenceKindEmptyString:
		return `""`
	case canonical.PresenceKindFalse:
		return "false"
	case canonical.PresenceKindZero:
		return "0"
	case canonical.PresenceKindEmptyObject:
		return "{}"
	case canonical.PresenceKindNull:
		return "null"
	}
	panic(fmt.Sprintf("jsonfacts: presence kind %q has no empty value", kind))
}
