package schemautil

import "testing"

func TestLowercaseTypesRewritesOnlySchemaTypeValues(t *testing.T) {
	input := map[string]any{
		"type": "OBJECT",
		"properties": map[string]any{
			"location": map[string]any{"type": "STRING", "description": "City"},
			"kind":     map[string]any{"type": []any{"STRING", "NULL"}},
		},
		"enum": []any{"OBJECT"},
	}

	got := LowercaseTypes(input)
	if got["type"] != "object" {
		t.Fatalf("type = %v, want object", got["type"])
	}
	props := got["properties"].(map[string]any)
	location := props["location"].(map[string]any)
	if location["type"] != "string" {
		t.Fatalf("properties.location.type = %v, want string", location["type"])
	}
	kind := props["kind"].(map[string]any)
	kinds := kind["type"].([]any)
	if kinds[0] != "string" || kinds[1] != "null" {
		t.Fatalf("union type = %+v, want string/null", kinds)
	}
	enum := got["enum"].([]any)
	if enum[0] != "OBJECT" {
		t.Fatalf("enum = %+v, want untouched non-type value", enum)
	}
	if input["type"] != "OBJECT" {
		t.Fatalf("input mutated: %+v", input)
	}
}

func TestUppercaseTypesRewritesJSONSchemaTypesForGemini(t *testing.T) {
	got := UppercaseTypes(map[string]any{
		"type":  "object",
		"items": map[string]any{"type": "string"},
	})
	if got["type"] != "OBJECT" {
		t.Fatalf("type = %v, want OBJECT", got["type"])
	}
	items := got["items"].(map[string]any)
	if items["type"] != "STRING" {
		t.Fatalf("items.type = %v, want STRING", items["type"])
	}
}

func TestSchemaTypeRewritePreservesLiteralDefaultConstExamplesAndPropertyNames(t *testing.T) {
	origDefault := map[string]any{"type": "click_event"}
	got := UppercaseTypes(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"type": map[string]any{
				"type":    "string",
				"const":   "user_created",
				"default": "user_updated",
			},
			"default": map[string]any{
				"type": "string",
			},
			"enum": map[string]any{
				"type": "integer",
			},
			"properties": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"x": map[string]any{"type": "string"},
				},
			},
			"payload": map[string]any{
				"type":     "object",
				"default":  map[string]any{"type": "click_event"},
				"const":    map[string]any{"type": "nested_const"},
				"examples": []any{map[string]any{"type": "nested_example"}},
				"enum":     []any{map[string]any{"type": "nested_enum"}},
			},
		},
		"$defs": map[string]any{
			"const": map[string]any{
				"type":    "object",
				"default": map[string]any{"type": "def_default"},
			},
		},
		"default":  origDefault,
		"const":    map[string]any{"type": "literal_const"},
		"examples": []any{map[string]any{"type": "example_item"}},
		"enum":     []any{map[string]any{"type": "enum_member"}},
	})
	if got["type"] != "OBJECT" {
		t.Fatalf("root type = %v, want OBJECT", got["type"])
	}
	props := got["properties"].(map[string]any)
	propType := props["type"].(map[string]any)
	if propType["type"] != "STRING" || propType["const"] != "user_created" || propType["default"] != "user_updated" {
		t.Fatalf("properties.type = %+v", propType)
	}
	if props["default"].(map[string]any)["type"] != "STRING" {
		t.Fatalf("properties.default.type = %+v, want STRING", props["default"])
	}
	if props["enum"].(map[string]any)["type"] != "INTEGER" {
		t.Fatalf("properties.enum.type = %+v, want INTEGER", props["enum"])
	}
	nestedProps := props["properties"].(map[string]any)
	if nestedProps["type"] != "OBJECT" || nestedProps["properties"].(map[string]any)["x"].(map[string]any)["type"] != "STRING" {
		t.Fatalf("properties.properties = %+v", nestedProps)
	}
	payload := props["payload"].(map[string]any)
	if payload["type"] != "OBJECT" {
		t.Fatalf("properties.payload.type = %v, want OBJECT", payload["type"])
	}
	if payload["default"].(map[string]any)["type"] != "click_event" {
		t.Fatalf("properties.payload.default.type rewritten: %+v", payload["default"])
	}
	if payload["const"].(map[string]any)["type"] != "nested_const" {
		t.Fatalf("properties.payload.const.type rewritten: %+v", payload["const"])
	}
	if payload["examples"].([]any)[0].(map[string]any)["type"] != "nested_example" {
		t.Fatalf("properties.payload.examples[0].type rewritten: %+v", payload["examples"])
	}
	if payload["enum"].([]any)[0].(map[string]any)["type"] != "nested_enum" {
		t.Fatalf("properties.payload.enum[0].type rewritten: %+v", payload["enum"])
	}
	defConst := got["$defs"].(map[string]any)["const"].(map[string]any)
	if defConst["type"] != "OBJECT" || defConst["default"].(map[string]any)["type"] != "def_default" {
		t.Fatalf("$defs.const = %+v", defConst)
	}
	if got["default"].(map[string]any)["type"] != "click_event" {
		t.Fatalf("default.type rewritten: %+v", got["default"])
	}
	if got["const"].(map[string]any)["type"] != "literal_const" {
		t.Fatalf("const.type rewritten: %+v", got["const"])
	}
	if got["examples"].([]any)[0].(map[string]any)["type"] != "example_item" {
		t.Fatalf("examples[0].type rewritten: %+v", got["examples"])
	}
	if got["enum"].([]any)[0].(map[string]any)["type"] != "enum_member" {
		t.Fatalf("enum[0].type rewritten: %+v", got["enum"])
	}
}
