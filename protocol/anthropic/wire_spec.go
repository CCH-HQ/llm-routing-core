package anthropic

import (
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
)

var (
	anthropicToolSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "type", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "name", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "description", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "input_schema", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "max_uses", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "allowed_domains", Kind: jsonfacts.KindStringSlice},
		jsonfacts.F{Name: "blocked_domains", Kind: jsonfacts.KindStringSlice},
		jsonfacts.F{Name: "allowed_callers", Kind: jsonfacts.KindStringSlice},
		jsonfacts.F{Name: "user_location", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "defer_loading", Kind: jsonfacts.KindBool},
		jsonfacts.F{Name: "strict", Kind: jsonfacts.KindBool},
	)
	anthropicContentBlockSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "type", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "text", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "thinking", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "signature", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "data", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "source", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "id", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "name", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "tool_use_id", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "is_error", Kind: jsonfacts.KindBool},

		jsonfacts.F{Name: "input", Kind: jsonfacts.KindAny},
		jsonfacts.F{Name: "content", Kind: jsonfacts.KindAny},
	)
	anthropicSourceSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "type", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "media_type", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "data", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "url", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "file_id", Kind: jsonfacts.KindString},
	)
	anthropicOutputConfigSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "effort", Kind: jsonfacts.KindString},
	)
	anthropicMessageSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "role", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "content", Kind: jsonfacts.KindAny},
		jsonfacts.F{Name: "clear_at", Kind: jsonfacts.KindAny},
		jsonfacts.F{Name: "output_config", Kind: jsonfacts.KindAny},
	)
)

func validateAnthropicBlock(block gjson.Result) (string, error) {
	if err := jsonfacts.ObjectElement(block); err != nil {
		return "", err
	}
	bf, err := jsonfacts.Validate(block, anthropicContentBlockSpec)
	if err != nil {
		return "", err
	}
	if _, err := jsonfacts.Validate(bf.Get("source"), anthropicSourceSpec); err != nil {
		return "", err
	}
	return jsonfacts.String(bf.Get("type")), nil
}
