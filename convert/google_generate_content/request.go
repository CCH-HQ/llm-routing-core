// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googlegeneratecontent

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/effortlevel"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const thinkingConfigPath = "generationConfig.thinkingConfig"

var thinkingEfforts = append(effortlevel.GeminiGenerate(), "xhigh")

type prepared struct {
	tools      []any
	toolConfig map[string]any
	warnings   []structure.Warning
}

func prepareTools(x *structure.Exchange) (*prepared, error) {
	res := &prepared{}
	raw := x.Canonical.Get("tools")
	var tools []v4.LanguageModelCallOptionsTools
	if raw.Exists() {
		if err := json.Unmarshal([]byte(raw.Raw), &tools); err != nil {
			return nil, fmt.Errorf("canonical tools: %w", err)
		}
	}
	if len(tools) == 0 {
		return res, nil
	}
	var choice *v4.LanguageModelToolChoice
	if tc := x.Canonical.Get("toolChoice"); tc.Exists() {
		choice = &v4.LanguageModelToolChoice{}
		if err := json.Unmarshal([]byte(tc.Raw), choice); err != nil {
			return nil, fmt.Errorf("canonical toolChoice: %w", err)
		}
	}
	caps := modelCapabilities(x.Call.Model)
	vertex := IsVertexEndpoint(x.Call.Endpoint)
	allowed := allowedFunctionNames(x, tools, res)
	var hasFunction, hasProvider bool
	for _, t := range tools {
		hasFunction = hasFunction || t.Type == v4.LanguageModelCallOptionsToolsTypeFunction
		hasProvider = hasProvider || t.Type == v4.LanguageModelCallOptionsToolsTypeProvider
	}
	warn := func(feature, details string) {
		res.warnings = append(res.warnings, structure.Warning{Type: "unsupported", Feature: feature, Details: details})
	}
	if hasFunction && hasProvider && !caps.usesGemini3Features {
		warn("combination of function and provider-defined tools", "keeping function declarations and omitting provider-defined tools for pre-Gemini-3 model")
	}
	if hasProvider && (!hasFunction || caps.usesGemini3Features) {
		var googleTools []any
		for _, t := range tools {
			if t.Type != v4.LanguageModelCallOptionsToolsTypeProvider {
				continue
			}
			args := map[string]json.RawMessage{}
			if len(t.Args) > 0 {
				if err := json.Unmarshal(t.Args, &args); err != nil {
					return nil, fmt.Errorf("provider tool %s args: %w", structure.Deref(t.ID), err)
				}
			}
			id := structure.Deref(t.ID)
			needGemini2 := func(key string, value any) {
				if caps.supportsGemini2Tools {
					googleTools = append(googleTools, map[string]any{key: value})
				} else {
					warn("provider-defined tool "+id, "requires Gemini 2.0 or newer.")
				}
			}
			switch id {
			case "google.google_search":
				if vertex {
					if _, has := args["timeRangeFilter"]; has {
						delete(args, "timeRangeFilter")
						x.AuditLossy("tools.googleSearch.timeRangeFilter", "Vertex AI GoogleSearch has no timeRangeFilter field; omitted")
					}
				} else {
					for _, k := range []string{"excludeDomains", "blockingConfidence"} {
						if _, has := args[k]; has {
							delete(args, k)
							x.AuditLossy("tools.googleSearch."+k, "Gemini Developer API GoogleSearch has no "+k+" field; omitted")
						}
					}
				}
				needGemini2("googleSearch", args)
			case "google.enterprise_web_search":
				if !vertex {
					return nil, &structure.UnsupportedError{Field: "tools", Reason: "google.enterprise_web_search is only supported on Vertex AI"}
				}
				needGemini2("enterpriseWebSearch", map[string]any{})
			case "google.url_context":
				needGemini2("urlContext", map[string]any{})
			case "google.code_execution":
				needGemini2("codeExecution", map[string]any{})
			case "google.computer_use":
				needGemini2("computerUse", args)
			case "google.google_maps":
				if !vertex {
					if _, has := args["groundingTypes"]; has {
						delete(args, "groundingTypes")
						x.AuditLossy("tools.googleMaps.groundingTypes", "Gemini Developer API GoogleMaps has no groundingTypes field; omitted")
					}
				}
				if len(args) > 0 {
					needGemini2("googleMaps", args)
				} else {
					needGemini2("googleMaps", map[string]any{})
				}
			case "google.vertex_rag_store":
				if !vertex {
					return nil, &structure.UnsupportedError{Field: "tools", Reason: "google.vertex_rag_store is only supported on Vertex AI"}
				}
				needGemini2("retrieval", map[string]any{"vertex_rag_store": map[string]any{
					"rag_resources": map[string]any{"rag_corpus": args["ragCorpus"]}, "similarity_top_k": args["topK"],
				}})
			case "google.file_search":
				if vertex {
					return nil, &structure.UnsupportedError{Field: "tools", Reason: "google.file_search is only supported on the Gemini Developer API"}
				}
				if caps.supportsFileSearch {
					googleTools = append(googleTools, map[string]any{"fileSearch": args})
				} else {
					warn("provider-defined tool "+id, "The file search tool is only supported with Gemini 2.5 models and Gemini 3 models.")
				}
			case "google.mcp_servers":
				if vertex {
					return nil, &structure.UnsupportedError{Field: "tools", Reason: "google.mcp_servers is only supported on the Gemini Developer API"}
				}
				googleTools = append(googleTools, map[string]any{"mcpServers": args["mcpServers"]})
			default:
				warn("provider-defined tool "+id, "")
			}
		}
		if hasFunction && caps.usesGemini3Features && len(googleTools) > 0 {
			fcc := map[string]any{"mode": "VALIDATED"}
			if choice != nil {
				switch choice.Type {
				case v4.LanguageModelToolChoiceTypeNone:
					fcc = map[string]any{"mode": "NONE"}
				case v4.LanguageModelToolChoiceTypeRequired:
					fcc = map[string]any{"mode": "ANY"}
				case v4.LanguageModelToolChoiceTypeTool:
					fcc = map[string]any{"mode": "ANY", "allowedFunctionNames": []string{structure.Deref(choice.ToolName)}}
				}
			}
			restrictFunctionCalling(fcc, allowed)
			res.toolConfig = map[string]any{"functionCallingConfig": fcc}
			if !vertex {
				res.toolConfig["includeServerSideToolInvocations"] = true
			}
			res.tools = append(googleTools, map[string]any{"functionDeclarations": functionDeclarations(tools)})
			return res, nil
		}
		res.tools = googleTools
		return res, nil
	}
	strict := false
	for _, t := range tools {
		if t.Type == v4.LanguageModelCallOptionsToolsTypeFunction && structure.Deref(t.Strict) {
			strict = true
		}
	}
	res.tools = []any{map[string]any{"functionDeclarations": functionDeclarations(tools)}}
	var fcc map[string]any
	switch {
	case choice == nil:
		if strict || len(allowed) > 0 {
			fcc = map[string]any{"mode": "VALIDATED"}
		}
	case choice.Type == v4.LanguageModelToolChoiceTypeAuto:
		fcc = map[string]any{"mode": "AUTO"}
		if strict {
			fcc["mode"] = "VALIDATED"
		}
	case choice.Type == v4.LanguageModelToolChoiceTypeNone:
		fcc = map[string]any{"mode": "NONE"}
	case choice.Type == v4.LanguageModelToolChoiceTypeRequired:
		fcc = map[string]any{"mode": "ANY"}
	case choice.Type == v4.LanguageModelToolChoiceTypeTool:
		fcc = map[string]any{"mode": "ANY", "allowedFunctionNames": []string{structure.Deref(choice.ToolName)}}
	default:
		return nil, &structure.UnsupportedError{Field: "tool_choice", Reason: "tool choice type " + string(choice.Type)}
	}
	if fcc != nil {
		restrictFunctionCalling(fcc, allowed)
		res.toolConfig = map[string]any{"functionCallingConfig": fcc}
	}
	return res, nil
}

func allowedFunctionNames(x *structure.Exchange, tools []v4.LanguageModelCallOptionsTools, res *prepared) []string {
	names := x.Canonical.Get("providerOptions." + namespace + ".allowedFunctionNames").Array()
	if len(names) == 0 {
		return nil
	}
	out := make([]string, 0, len(names))
	for _, n := range names {
		name := n.String()
		for _, t := range tools {
			if t.Type == v4.LanguageModelCallOptionsToolsTypeFunction && t.Name == name {
				if !slices.Contains(out, name) {
					out = append(out, name)
				}
				break
			}
		}
	}
	if len(out) == 0 {
		res.warnings = append(res.warnings, structure.Warning{
			Type: "unsupported", Feature: structure.FeatureFieldAuditLossy, Details: "$.toolConfig.functionCallingConfig.allowedFunctionNames",
			Message: "none of the allowed function names is declared; every declared function stays callable",
		})
	}
	return out
}

func restrictFunctionCalling(fcc map[string]any, allowed []string) {
	if len(allowed) == 0 {
		return
	}
	if _, named := fcc["allowedFunctionNames"]; named {
		return
	}
	switch fcc["mode"] {
	case "AUTO":
		fcc["mode"] = "VALIDATED"
	case "VALIDATED", "ANY":
	default:
		return
	}
	fcc["allowedFunctionNames"] = allowed
}

func functionDeclarations(tools []v4.LanguageModelCallOptionsTools) []map[string]any {
	out := []map[string]any{}
	for _, t := range tools {
		if t.Type != v4.LanguageModelCallOptionsToolsTypeFunction {
			continue
		}
		out = append(out, map[string]any{"name": t.Name, "description": structure.Deref(t.Description), "parametersJsonSchema": t.InputSchema})
	}
	return out
}

// PrepareTools handles prepare tools.
func PrepareTools(x *structure.Exchange) error {
	res, err := prepareTools(x)
	if err != nil {
		return err
	}
	for _, w := range res.warnings {
		x.Warn(w)
	}
	if res.tools == nil {
		return nil
	}
	return x.Wire.Set("tools", res.tools)
}

// PrepareToolChoice handles prepare tool choice.
func PrepareToolChoice(x *structure.Exchange) error {
	res, err := prepareTools(x)
	if err != nil {
		return err
	}
	cfg := res.toolConfig
	if rc := x.Canonical.Get("providerOptions." + namespace + ".retrievalConfig"); rc.Exists() {
		if cfg == nil {
			cfg = map[string]any{}
		}
		cfg["retrievalConfig"] = json.RawMessage(rc.Raw)
	}
	if cfg == nil {
		return nil
	}
	return x.Wire.Set("toolConfig", cfg)
}

var providerToolIDs = map[string]string{
	"googleSearch":        "google.google_search",
	"enterpriseWebSearch": "google.enterprise_web_search",
	"urlContext":          "google.url_context",
	"codeExecution":       "google.code_execution",
	"computerUse":         "google.computer_use",
	"googleMaps":          "google.google_maps",
	"fileSearch":          "google.file_search",
}

var snakeToolKeys = map[string]string{
	"function_declarations": "functionDeclarations",
	"google_search":         "googleSearch",
	"enterprise_web_search": "enterpriseWebSearch",
	"url_context":           "urlContext",
	"code_execution":        "codeExecution",
	"google_maps":           "googleMaps",
	"file_search":           "fileSearch",
}

// DecodeTools decodes tools from wire format.
func DecodeTools(x *structure.Exchange) error {
	raw := x.Wire.Get("tools")
	if !raw.IsArray() {
		return nil
	}
	var out []v4.LanguageModelCallOptionsTools
	for i, t := range raw.Array() {
		t.ForEach(func(k, v gjson.Result) bool {
			key := k.String()
			if camel, ok := snakeToolKeys[key]; ok {
				key = camel
			}
			if key == "functionDeclarations" {
				for j, fd := range v.Array() {
					schema := fd.Get("parametersJsonSchema")
					if !schema.Exists() || schema.Type == gjson.Null {
						schema = fd.Get("parameters")
					}
					schema = normalizeOpenAPISchemaTypes(schema)
					js, dropped := structure.DecodeToolSchema(schema)
					for _, field := range dropped {
						x.Tolerate(fmt.Sprintf("tools[%d].functionDeclarations[%d].parameters.%s", i, j, field), structure.TolerateSchemaFieldsDropped)
					}
					ft := v4.LanguageModelCallOptionsTools{Type: v4.LanguageModelCallOptionsToolsTypeFunction, Name: fd.Get("name").String(), InputSchema: js}
					if d := fd.Get("description"); d.Exists() {
						ft.Description = structure.Ptr(d.String())
					}
					out = append(out, ft)
				}
				return true
			}
			args := json.RawMessage(v.Raw)
			if !v.IsObject() {
				args = json.RawMessage("{}")
			}
			id, ok := providerToolIDs[key]
			if !ok {

				x.Tolerate(fmt.Sprintf("tools[%d].%s", i, key), structure.TolerateProviderTool)
				id = namespace + "." + key
			}
			out = append(out, v4.LanguageModelCallOptionsTools{Type: v4.LanguageModelCallOptionsToolsTypeProvider, ID: structure.Ptr(id), Name: strings.TrimPrefix(id, "google."), Args: args})
			return true
		})
	}
	if len(out) == 0 {
		return nil
	}
	b, err := structure.MarshalRaw(out)
	if err != nil {
		return err
	}
	return x.Canonical.SetRaw("tools", b)
}

// DecodeToolChoice decodes tool choice from wire format.
func DecodeToolChoice(x *structure.Exchange) error {
	if rc := x.Wire.Get("toolConfig.retrievalConfig"); rc.Exists() {
		if err := x.Canonical.SetRaw("providerOptions."+namespace+".retrievalConfig", []byte(rc.Raw)); err != nil {
			return err
		}
	}
	fcc := x.Wire.Get("toolConfig.functionCallingConfig")
	if !fcc.Exists() {
		return nil
	}
	tc := v4.LanguageModelToolChoice{}
	names := fcc.Get("allowedFunctionNames").Array()
	switch mode := fcc.Get("mode").String(); mode {
	case "", "AUTO", "VALIDATED", "MODE_UNSPECIFIED":
		tc.Type = v4.LanguageModelToolChoiceTypeAuto
	case "NONE":
		tc.Type = v4.LanguageModelToolChoiceTypeNone
		names = nil
	case "ANY":
		if len(names) == 1 {
			tc.Type = v4.LanguageModelToolChoiceTypeTool
			tc.ToolName = structure.Ptr(names[0].String())
			names = nil
		} else {
			tc.Type = v4.LanguageModelToolChoiceTypeRequired
		}
	default:

		x.Tolerate("toolConfig.functionCallingConfig.mode", structure.TolerateDefaultValue)
		tc.Type = v4.LanguageModelToolChoiceTypeAuto
	}
	if len(names) > 0 {
		allowed := make([]string, len(names))
		for i, n := range names {
			allowed[i] = n.String()
		}
		if err := x.Canonical.Set("providerOptions."+namespace+".allowedFunctionNames", allowed); err != nil {
			return err
		}
	}
	b, err := structure.MarshalRaw(tc)
	if err != nil {
		return err
	}
	return x.Canonical.SetRaw("toolChoice", b)
}

func sanitizeSchema(v gjson.Result) any {
	if !v.IsObject() {
		return json.RawMessage(v.Raw)
	}
	out := map[string]any{}
	v.ForEach(func(k, val gjson.Result) bool {
		switch key := k.String(); key {
		case "const":
			out["enum"] = []json.RawMessage{json.RawMessage(val.Raw)}
		case "properties", "$defs":
			m := map[string]any{}
			val.ForEach(func(name, def gjson.Result) bool {
				m[name.String()] = sanitizeSchema(def)
				return true
			})
			out[key] = m
		case "items":
			if val.IsArray() {
				var items []any
				for _, e := range val.Array() {
					items = append(items, sanitizeSchema(e))
				}
				out[key] = items
			} else {
				out[key] = sanitizeSchema(val)
			}
		case "additionalProperties":
			out[key] = sanitizeSchema(val)
		case "anyOf", "oneOf":
			var items []any
			for _, e := range val.Array() {
				items = append(items, sanitizeSchema(e))
			}
			out[key] = items
		default:
			out[key] = json.RawMessage(val.Raw)
		}
		return true
	})
	return out
}

// ConvertResponseFormat handles convert response format.
func ConvertResponseFormat(x *structure.Exchange) error {
	rf := x.Canonical.Get("responseFormat")
	if rf.Get("type").String() != "json" {
		return nil
	}
	if err := x.Wire.Set("generationConfig.responseMimeType", "application/json"); err != nil {
		return err
	}
	schema := rf.Get("schema")
	so := x.Canonical.Get("providerOptions." + namespace + ".structuredOutputs")
	if !schema.Exists() || (so.Exists() && !so.Bool()) {
		return nil
	}
	return x.Wire.Set("generationConfig.responseJsonSchema", sanitizeSchema(schema))
}

// DecodeResponseFormat decodes response format from wire format.
func DecodeResponseFormat(x *structure.Exchange) error {
	gc := x.Wire.Get("generationConfig")
	if gc.Get("responseMimeType").String() != "application/json" {
		return nil
	}
	rf := map[string]any{"type": "json"}
	if s := gc.Get("responseJsonSchema"); s.Exists() && s.Type != gjson.Null {
		rf["schema"] = json.RawMessage(normalizeOpenAPISchemaTypes(s).Raw)
	} else if s := gc.Get("responseSchema"); s.Exists() && s.Type != gjson.Null {
		rf["schema"] = json.RawMessage(normalizeOpenAPISchemaTypes(s).Raw)
	}
	return x.Canonical.Set("responseFormat", rf)
}

func openAPITypeToJSONSchema(raw string) (lower string, omit bool, changed bool) {
	trimmed := strings.TrimSpace(raw)
	switch strings.ToUpper(trimmed) {
	case "STRING", "NUMBER", "INTEGER", "BOOLEAN", "ARRAY", "OBJECT", "NULL":
		lower = strings.ToLower(trimmed)
		return lower, false, lower != raw
	case "TYPE_UNSPECIFIED":
		return "", true, true
	default:
		return raw, false, false
	}
}

func normalizeOpenAPISchemaTypes(v gjson.Result) gjson.Result {
	if !v.IsObject() {
		return v
	}
	normalized, changed := normalizeOpenAPISchemaObject(v)
	if !changed {
		return v
	}
	b, err := structure.MarshalRaw(normalized)
	if err != nil {
		return v
	}
	return gjson.ParseBytes(b)
}

func normalizeOpenAPISchemaObject(v gjson.Result) (map[string]any, bool) {
	out := map[string]any{}
	changed := false
	v.ForEach(func(k, val gjson.Result) bool {
		key := k.String()
		switch key {
		case "type":
			switch {
			case val.Type == gjson.String:
				lower, omit, c := openAPITypeToJSONSchema(val.Str)
				if c {
					changed = true
				}
				if !omit {
					out[key] = lower
				}
			case val.IsArray():
				arr := val.Array()
				items := make([]any, 0, len(arr))
				for _, elem := range arr {
					if elem.Type == gjson.String {
						lower, omit, c := openAPITypeToJSONSchema(elem.Str)
						if c {
							changed = true
						}
						if !omit {
							items = append(items, lower)
						}
						continue
					}
					items = append(items, json.RawMessage(elem.Raw))
				}
				if len(arr) == 0 || len(items) > 0 {
					out[key] = items
				} else {
					changed = true
				}
			default:
				out[key] = json.RawMessage(val.Raw)
			}
		case "enum", "const", "default", "examples", "example":
			out[key] = json.RawMessage(val.Raw)
		case "properties", "patternProperties", "$defs", "definitions", "dependentSchemas":
			if !val.IsObject() {
				out[key] = json.RawMessage(val.Raw)
				return true
			}
			mapped := map[string]any{}
			val.ForEach(func(name, sub gjson.Result) bool {
				if sub.IsObject() {
					n, c := normalizeOpenAPISchemaObject(sub)
					if c {
						changed = true
					}
					mapped[name.String()] = n
				} else {
					mapped[name.String()] = json.RawMessage(sub.Raw)
				}
				return true
			})
			out[key] = mapped
		case "dependencies":
			if !val.IsObject() {
				out[key] = json.RawMessage(val.Raw)
				return true
			}
			mapped := map[string]any{}
			val.ForEach(func(name, sub gjson.Result) bool {
				if sub.IsObject() {
					n, c := normalizeOpenAPISchemaObject(sub)
					if c {
						changed = true
					}
					mapped[name.String()] = n
				} else {
					mapped[name.String()] = json.RawMessage(sub.Raw)
				}
				return true
			})
			out[key] = mapped
		case "anyOf", "oneOf", "allOf", "prefixItems":
			if !val.IsArray() {
				out[key] = json.RawMessage(val.Raw)
				return true
			}
			arr := val.Array()
			items := make([]any, 0, len(arr))
			for _, elem := range arr {
				if elem.IsObject() {
					n, c := normalizeOpenAPISchemaObject(elem)
					if c {
						changed = true
					}
					items = append(items, n)
				} else {
					items = append(items, json.RawMessage(elem.Raw))
				}
			}
			out[key] = items
		case "items", "additionalProperties", "additionalItems", "not", "if", "then", "else", "contains", "propertyNames", "unevaluatedProperties", "unevaluatedItems":
			switch {
			case val.IsObject():
				n, c := normalizeOpenAPISchemaObject(val)
				if c {
					changed = true
				}
				out[key] = n
			case val.IsArray():
				arr := val.Array()
				items := make([]any, 0, len(arr))
				for _, elem := range arr {
					if elem.IsObject() {
						n, c := normalizeOpenAPISchemaObject(elem)
						if c {
							changed = true
						}
						items = append(items, n)
					} else {
						items = append(items, json.RawMessage(elem.Raw))
					}
				}
				out[key] = items
			default:
				out[key] = json.RawMessage(val.Raw)
			}
		default:
			out[key] = json.RawMessage(val.Raw)
		}
		return true
	})
	return out, changed
}

// These Discovery settings have no portable generation option. Store individual
// members so restoring them cannot overwrite a caller's edited voice or schema.
var discoveryOptions = []string{
	"cacheControl.mode", "generationConfig.audioTranscriptionConfig.sourceText",
	"generationConfig.imageConfig.background", "generationConfig.imageConfig.task",
	"generationConfig.responseFormat.image.mimeType", "generationConfig.speechConfig.textNormalization",
}

func discoveryOptionSupported(endpoint, path string, value gjson.Result) bool {
	vertex := IsVertexEndpoint(endpoint)
	if !vertex && !strings.HasSuffix(endpoint, "~v1") {
		return true
	}
	switch path {
	case "cacheControl.mode":
		return !vertex
	case "generationConfig.responseFormat.image.mimeType":
		return value.String() != "IMAGE_PNG"
	default:
		return false
	}
}

func transferDiscoveryOptions(x *structure.Exchange, decode bool) error {
	for _, path := range discoveryOptions {
		option := "providerOptions.google." + strings.TrimPrefix(path, "generationConfig.")
		if decode {
			if v := x.Wire.Get(path); v.Exists() {
				if err := x.Canonical.SetRaw(option, []byte(v.Raw)); err != nil {
					return err
				}
			}
			continue
		}
		v := x.Canonical.Get(option)
		if !v.Exists() {
			continue
		}
		if !discoveryOptionSupported(x.Call.Endpoint, path, v) {
			x.AuditLossy(path, "the target endpoint does not support this Developer API setting")
			continue
		}
		if err := x.Wire.SetRaw(path, []byte(v.Raw)); err != nil {
			return err
		}
	}
	if !decode && strings.EqualFold(x.Wire.Get("generationConfig.imageConfig.background").String(), "TRANSPARENT") {
		mime := strings.TrimSpace(x.Wire.Get("generationConfig.responseFormat.image.mimeType").String())
		switch {
		case strings.EqualFold(mime, "IMAGE_JPEG"):
			if err := x.Wire.Set("generationConfig.responseFormat.image.mimeType", "IMAGE_PNG"); err != nil {
				return err
			}
			x.AuditLossy("generationConfig.responseFormat.image.mimeType", "gemini background=TRANSPARENT requires IMAGE_PNG; coerced IMAGE_JPEG to IMAGE_PNG")
		case mime == "":
			if discoveryOptionSupported(x.Call.Endpoint, "generationConfig.responseFormat.image.mimeType", gjson.Parse(`"IMAGE_PNG"`)) {
				if err := x.Wire.Set("generationConfig.responseFormat.image.mimeType", "IMAGE_PNG"); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func minimumThinkingLevel(model string) string {
	name := strings.ToLower(model[strings.LastIndex(model, "/")+1:])
	if name == "gemini-flash-latest" {
		return "low"
	}
	m := flashVersionPattern.FindStringSubmatch(name)
	if m == nil {
		return "minimal"
	}

	if rest := m[3]; rest == "lite" || strings.HasPrefix(rest, "lite-") {
		return "minimal"
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	if major > 3 || (major == 3 && minor >= 7) {
		return "low"
	}
	return "minimal"
}

// XHighAllowed reports whether an xhigh effort may reach Google as the xhigh thinking level.
// Google rejects a thinking level the model does not offer, so xhigh is kept only when the
// model's effort data declares it or the client named that Google thinking level itself;
// otherwise it is sent as high.
func XHighAllowed(x *structure.Exchange) bool {
	if slices.Contains(x.Call.ReasoningEfforts, "xhigh") {
		return true
	}
	for _, option := range []string{"thinkingLevel", "thinkingConfig.thinkingLevel"} {
		if strings.EqualFold(x.Canonical.Get("providerOptions."+namespace+"."+option).String(), "xhigh") {
			return true
		}
	}
	return false
}

func resolveThinkingConfig(x *structure.Exchange, level string) map[string]any {
	if resolved, ok := x.ResolveReasoningEffort(thinkingConfigPath, level, thinkingEfforts); ok {
		level = resolved
	}
	model := x.Call.Model
	if modelCapabilities(model).usesGemini3Features && !strings.Contains(model, "gemini-3-pro-image") {
		minimum := minimumThinkingLevel(model)
		if level == "none" {
			return map[string]any{"thinkingLevel": minimum}
		}
		levels := map[string]string{"minimal": minimum, "low": "low", "medium": "medium", "high": "high", "xhigh": "high"}
		if XHighAllowed(x) {
			levels["xhigh"] = "xhigh"
		}
		mapped, ok := levels[level]
		if !ok {
			x.Warn(structure.Warning{Type: "unsupported", Feature: "reasoning", Details: fmt.Sprintf("reasoning %q is not supported by this model.", level)})
			return nil
		}
		if mapped != level {
			x.Warn(structure.Warning{Type: "compatibility", Feature: "reasoning", Details: fmt.Sprintf("reasoning %q is not directly supported by this model. mapped to effort %q.", level, mapped)})
		}
		return map[string]any{"thinkingLevel": mapped}
	}
	if level == "none" {
		return map[string]any{"thinkingBudget": 0}
	}
	pct := map[string]float64{"minimal": 0.02, "low": 0.1, "medium": 0.3, "high": 0.6, "xhigh": 0.9}
	p, ok := pct[level]
	if !ok {
		x.Warn(structure.Warning{Type: "unsupported", Feature: "reasoning", Details: fmt.Sprintf("reasoning %q is not supported by this model.", level)})
		return nil
	}
	maxBudget := int64(24576)
	if id := strings.ToLower(model); strings.Contains(id, "2.5-pro") || strings.Contains(id, "gemini-3-pro-image") {
		maxBudget = 32768
	}
	return map[string]any{"thinkingBudget": min(maxBudget, int64(math.Round(65536*p)))}
}

// ApplyThinkingConfig handles apply thinking config.
// See https://protobuf.dev/programming-guides/json/
func ApplyThinkingConfig(x *structure.Exchange) error {
	var cfg map[string]any
	level := x.Canonical.Get("reasoning").String()
	if level != "" && level != string(v4.LanguageModelCallOptionsReasoningProviderDefault) {
		cfg = resolveThinkingConfig(x, level)
	}
	if po := x.Canonical.Get("providerOptions." + namespace + ".thinkingConfig"); po.IsObject() {
		if cfg == nil {
			cfg = map[string]any{}
		}
		po.ForEach(func(k, v gjson.Result) bool {
			cfg[k.String()] = json.RawMessage(v.Raw)
			return true
		})
	}
	if cfg == nil {
		rc := x.Canonical.Get("ext.ReasoningConfig")
		if !rc.Exists() {
			return nil
		}
		cfg = map[string]any{}
		if l := rc.Get("thinkingLevel"); l.Exists() {
			cfg["thinkingLevel"] = l.String()

			if resolved, ok := x.ResolveReasoningEffort(thinkingConfigPath, l.String(), thinkingEfforts); ok && resolved != "none" && resolved != strings.ToLower(l.String()) {
				cfg["thinkingLevel"] = resolved
			}
		} else if e := rc.Get("effort"); e.Exists() {
			if tc := resolveThinkingConfig(x, e.String()); tc != nil {
				cfg = tc
			}
		}
		enabled := rc.Get("enabled")
		switch {
		case rc.Get("budgetTokens").Exists():
			cfg["thinkingBudget"] = rc.Get("budgetTokens").Int()
		case enabled.Exists() && !enabled.Bool() && x.HasReasoningEfforts(thinkingEfforts):

			maps.Copy(cfg, resolveThinkingConfig(x, "none"))
		case enabled.Exists() && !enabled.Bool():
			cfg["thinkingBudget"] = 0
		}
		if it := rc.Get("includeThoughts"); it.Exists() {
			cfg["includeThoughts"] = it.Bool()
		} else if enabled.Bool() {
			cfg["includeThoughts"] = true
		}
		if len(cfg) == 0 {
			return nil
		}
	}
	switch l := cfg["thinkingLevel"].(type) {
	case string:
		cfg["thinkingLevel"] = strings.ToUpper(l)
	case json.RawMessage:
		if v := gjson.ParseBytes(l); v.Type == gjson.String {
			cfg["thinkingLevel"] = strings.ToUpper(v.Str)
		}
	}
	if IsVertexEndpoint(x.Call.Endpoint) && cfg["thinkingLevel"] == "XHIGH" {
		cfg["thinkingLevel"] = "HIGH"
		x.AuditTransformed("generationConfig.thinkingConfig.thinkingLevel", "Vertex AI ThinkingLevel supports up to HIGH; XHIGH was lowered to HIGH")
	}
	return x.Wire.Set("generationConfig.thinkingConfig", cfg)
}

// DecodeThinkingConfig decodes thinking config from wire format.
func DecodeThinkingConfig(x *structure.Exchange) error {
	tc := x.Wire.Get("generationConfig.thinkingConfig")
	if !tc.IsObject() {
		return nil
	}
	if err := x.Canonical.SetRaw("providerOptions."+namespace+".thinkingConfig", []byte(tc.Raw)); err != nil {
		return err
	}
	cfg := ext.ReasoningConfig{}
	if b := tc.Get("thinkingBudget"); b.Exists() {
		cfg.BudgetTokens = structure.Ptr(b.Int())
		cfg.Enabled = structure.Ptr(b.Int() != 0)
		if b.Int() == 0 {
			if err := x.Canonical.Set("reasoning", "none"); err != nil {
				return err
			}
		}
	}
	if it := tc.Get("includeThoughts"); it.Exists() {
		cfg.IncludeThoughts = structure.Ptr(it.Bool())
	}
	if l := tc.Get("thinkingLevel"); l.Exists() {
		level := strings.ToLower(l.String())
		cfg.ThinkingLevel = structure.Ptr(l.String())
		switch level {
		case "minimal", "low", "medium", "high", "xhigh":
			e := ext.ReasoningConfigEffort(level)
			cfg.Effort = &e
			if err := x.Canonical.Set("reasoning", level); err != nil {
				return err
			}
		}
	}
	return x.Canonical.Set("ext.ReasoningConfig", cfg)
}

// ApplyHeaders handles apply headers.
func ApplyHeaders(x *structure.Exchange) error {
	for k, v := range x.Canonical.Get("headers").Map() {
		x.Wire.Header.Set(k, v.String())
	}
	if err := ApplyEndpointOptions(x); err != nil {
		return err
	}
	if !x.Wire.Get("generationConfig").Exists() {
		return x.Wire.SetRaw("generationConfig", []byte("{}"))
	}
	return nil
}
