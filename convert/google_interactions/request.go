// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googleinteractions

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	googlegeneratecontent "github.com/CCH-HQ/llm-routing-core/convert/google_generate_content"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const thinkingConfigPath = "generation_config.thinking_level"

var thinkingEffortsV1 = []string{"minimal", "low", "medium", "high", "xhigh"}

var providerToolTypes = map[string]string{
	"google.google_search":  "google_search",
	"google.code_execution": "code_execution",
	"google.url_context":    "url_context",
	"google.file_search":    "file_search",
	"google.google_maps":    "google_maps",
	"google.computer_use":   "computer_use",
	"google.mcp_server":     "mcp_server",
	"google.retrieval":      "retrieval",
}

type prepared struct {
	tools      []any
	toolChoice any
	warnings   []structure.Warning
}

func readTools(x *structure.Exchange) ([]v4.LanguageModelCallOptionsTools, *v4.LanguageModelToolChoice, error) {
	var tools []v4.LanguageModelCallOptionsTools
	if raw := x.Canonical.Get("tools"); raw.Exists() {
		if err := json.Unmarshal([]byte(raw.Raw), &tools); err != nil {
			return nil, nil, fmt.Errorf("canonical tools: %w", err)
		}
	}
	var choice *v4.LanguageModelToolChoice
	if tc := x.Canonical.Get("toolChoice"); tc.Exists() {
		choice = &v4.LanguageModelToolChoice{}
		if err := json.Unmarshal([]byte(tc.Raw), choice); err != nil {
			return nil, nil, fmt.Errorf("canonical toolChoice: %w", err)
		}
	}
	return tools, choice, nil
}

func prepareTools(x *structure.Exchange) (*prepared, error) {
	tools, choice, err := readTools(x)
	if err != nil {
		return nil, err
	}
	res := &prepared{}
	if len(tools) == 0 {
		return res, nil
	}
	hasFunction := false
	for _, t := range tools {
		switch t.Type {
		case v4.LanguageModelCallOptionsToolsTypeFunction:
			hasFunction = true
			res.tools = append(res.tools, map[string]any{"type": "function", "name": t.Name, "description": structure.Deref(t.Description), "parameters": t.InputSchema})
		case v4.LanguageModelCallOptionsToolsTypeProvider:
			tool, ok := providerTool(structure.Deref(t.ID), gjson.ParseBytes(t.Args), x.Call.Endpoint)
			if !ok {
				id := structure.Deref(t.ID)
				res.warnings = append(res.warnings, structure.Warning{Type: "unsupported", Feature: "provider-defined tool " + id, Details: "provider-defined tool " + id + " is not supported by google.interactions; tool dropped."})
				continue
			}
			res.tools = append(res.tools, tool)
		default:
			res.warnings = append(res.warnings, structure.Warning{Type: "unsupported", Feature: "tool of type " + string(t.Type), Details: "Only function tools and google.* provider-defined tools are supported by google.interactions; tool dropped."})
		}
	}
	if choice == nil || !hasFunction {
		return res, nil
	}
	switch choice.Type {
	case v4.LanguageModelToolChoiceTypeAuto:
		res.toolChoice = "auto"
	case v4.LanguageModelToolChoiceTypeRequired:
		res.toolChoice = "any"
	case v4.LanguageModelToolChoiceTypeNone:
		res.toolChoice = "none"
	case v4.LanguageModelToolChoiceTypeTool:
		res.toolChoice = map[string]any{"allowed_tools": map[string]any{"mode": "validated", "tools": []string{structure.Deref(choice.ToolName)}}}
	}
	return res, nil
}

func providerTool(id string, args gjson.Result, endpoint string) (map[string]any, bool) {
	typ, ok := providerToolTypes[id]
	if !ok {
		return nil, false
	}
	tool := map[string]any{"type": typ}
	copyArg := func(from, to string) {
		if v := args.Get(from); v.Exists() && v.Type != gjson.Null {
			tool[to] = json.RawMessage(v.Raw)
		}
	}
	switch typ {
	case "google_search":
		st := args.Get("searchTypes")
		var types []string
		if st.Get("webSearch").Exists() {
			types = append(types, "web_search")
		}
		if st.Get("imageSearch").Exists() {
			types = append(types, "image_search")
		}
		if len(types) > 0 {
			tool["search_types"] = types
		}
	case "file_search":
		copyArg("fileSearchStoreNames", "file_search_store_names")
		copyArg("topK", "top_k")
		copyArg("metadataFilter", "metadata_filter")
	case "google_maps":
		copyArg("latitude", "latitude")
		copyArg("longitude", "longitude")
		copyArg("enableWidget", "enable_widget")
	case "computer_use":
		tool["environment"] = "browser"
		copyArg("environment", "environment")
		if isBetaEndpoint(endpoint) {
			copyArg("excludedPredefinedFunctions", "excludedPredefinedFunctions")
			break
		}
		copyArg("excludedPredefinedFunctions", "excluded_predefined_functions")
		copyArg("enablePromptInjectionDetection", "enable_prompt_injection_detection")
		copyArg("disabledSafetyPolicies", "disabled_safety_policies")
	case "mcp_server":
		copyArg("name", "name")
		copyArg("url", "url")
		copyArg("headers", "headers")
		copyArg("allowedTools", "allowed_tools")
	case "retrieval":
		tool["retrieval_types"] = []string{"vertex_ai_search"}
		copyArg("retrievalTypes", "retrieval_types")
		copyArg("vertexAiSearchConfig", "vertex_ai_search_config")
	}
	return tool, true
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
	if len(res.tools) == 0 {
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
	if res.toolChoice == nil {
		return nil
	}
	return x.Wire.Set("generation_config.tool_choice", res.toolChoice)
}

var builtinToolIDs = func() map[string]string {
	out := make(map[string]string, len(providerToolTypes))
	for id, typ := range providerToolTypes {
		out[typ] = id
	}
	return out
}()

var providerToolArgs = map[string][][2]string{
	"file_search":  {{"file_search_store_names", "fileSearchStoreNames"}, {"top_k", "topK"}, {"metadata_filter", "metadataFilter"}},
	"google_maps":  {{"latitude", "latitude"}, {"longitude", "longitude"}, {"enable_widget", "enableWidget"}},
	"computer_use": {{"environment", "environment"}, {"excludedPredefinedFunctions", "excludedPredefinedFunctions"}, {"excluded_predefined_functions", "excludedPredefinedFunctions"}, {"enable_prompt_injection_detection", "enablePromptInjectionDetection"}, {"disabled_safety_policies", "disabledSafetyPolicies"}},
	"mcp_server":   {{"name", "name"}, {"url", "url"}, {"headers", "headers"}, {"allowed_tools", "allowedTools"}},
	"retrieval":    {{"retrieval_types", "retrievalTypes"}, {"vertex_ai_search_config", "vertexAiSearchConfig"}},
}

// DecodeTools decodes tools from wire format.
func DecodeTools(x *structure.Exchange) error {
	out, err := ToolDefinitions(x.Wire.Get("tools"), x.Tolerate)
	if err != nil || len(out) == 0 {
		return err
	}
	b, err := structure.MarshalRaw(out)
	if err != nil {
		return err
	}
	return x.Canonical.SetRaw("tools", b)
}

// ToolDefinitions handles tool definitions.
func ToolDefinitions(raw gjson.Result, tolerate func(path, how string)) ([]v4.LanguageModelCallOptionsTools, error) {
	if !raw.IsArray() {
		return nil, nil
	}
	var out []v4.LanguageModelCallOptionsTools
	for i, t := range raw.Array() {
		typ := t.Get("type").String()
		if typ == "function" {
			schema, dropped := structure.DecodeToolSchema(t.Get("parameters"))
			for _, field := range dropped {
				tolerate(fmt.Sprintf("tools[%d].parameters.%s", i, field), structure.TolerateSchemaFieldsDropped)
			}
			ft := v4.LanguageModelCallOptionsTools{Type: v4.LanguageModelCallOptionsToolsTypeFunction, Name: t.Get("name").String(), InputSchema: schema}
			if d := t.Get("description"); d.Exists() {
				ft.Description = structure.Ptr(d.String())
			}
			out = append(out, ft)
			continue
		}
		id, ok := builtinToolIDs[typ]
		args := map[string]json.RawMessage{}
		switch {
		case !ok:
			tolerate(fmt.Sprintf("tools[%d].type", i), structure.TolerateProviderTool)
			id = namespace + "." + typ
			t.ForEach(func(k, v gjson.Result) bool {
				if k.String() != "type" {
					args[k.String()] = json.RawMessage(v.Raw)
				}
				return true
			})
		case typ == "google_search":
			search := map[string]json.RawMessage{}
			for _, st := range t.Get("search_types").Array() {
				switch st.String() {
				case "web_search":
					search["webSearch"] = json.RawMessage("{}")
				case "image_search":
					search["imageSearch"] = json.RawMessage("{}")
				}
			}
			if len(search) > 0 {
				b, err := structure.MarshalRaw(search)
				if err != nil {
					return nil, err
				}
				args["searchTypes"] = b
			}
		default:
			for _, kv := range providerToolArgs[typ] {
				if v := t.Get(kv[0]); v.Exists() {
					args[kv[1]] = json.RawMessage(v.Raw)
				}
			}
		}
		b, err := structure.MarshalRaw(args)
		if err != nil {
			return nil, err
		}
		out = append(out, v4.LanguageModelCallOptionsTools{Type: v4.LanguageModelCallOptionsToolsTypeProvider, ID: structure.Ptr(id), Name: strings.TrimPrefix(id, namespace+"."), Args: b})
	}
	return out, nil
}

// DecodeToolChoice decodes tool choice from wire format.
func DecodeToolChoice(x *structure.Exchange) error {
	tc := x.Wire.Get("generation_config.tool_choice")
	if !tc.Exists() || tc.Type == gjson.Null {
		return nil
	}
	choice := v4.LanguageModelToolChoice{}
	mode := tc.String()
	if tc.IsObject() {
		allowed := tc.Get("allowed_tools")
		mode = allowed.Get("mode").String()
		if names := allowed.Get("tools").Array(); len(names) == 1 {
			choice.Type, choice.ToolName = v4.LanguageModelToolChoiceTypeTool, structure.Ptr(names[0].String())
		}
	}
	if choice.Type == "" {
		switch mode {
		case "", "auto", "validated":
			choice.Type = v4.LanguageModelToolChoiceTypeAuto
		case "any":
			choice.Type = v4.LanguageModelToolChoiceTypeRequired
		case "none":
			choice.Type = v4.LanguageModelToolChoiceTypeNone
		default:
			x.Tolerate("generation_config.tool_choice", structure.TolerateDefaultValue)
			choice.Type = v4.LanguageModelToolChoiceTypeAuto
		}
	}
	b, err := structure.MarshalRaw(choice)
	if err != nil {
		return err
	}
	return x.Canonical.SetRaw("toolChoice", b)
}

var responseFormatKeys = [][2]string{
	{"mimeType", "mime_type"}, {"schema", "schema"}, {"aspectRatio", "aspect_ratio"}, {"imageSize", "image_size"},
	{"background", "background"}, {"resolution", "resolution"}, {"duration", "duration"}, {"delivery", "delivery"}, {"gcsUri", "gcs_uri"},
}

// ConvertResponseFormat handles convert response format.
func ConvertResponseFormat(x *structure.Exchange) error {
	var entries []map[string]any
	if rf := x.Canonical.Get("responseFormat"); rf.Get("type").String() == "json" {
		entry := map[string]any{"type": "text", "mime_type": "application/json"}
		if s := rf.Get("schema"); s.Exists() {
			entry["schema"] = json.RawMessage(s.Raw)
		}
		entries = append(entries, entry)
	}
	hasImage, hasAudio := false, false
	for _, e := range x.Canonical.Get("providerOptions." + namespace + ".responseFormat").Array() {
		typ := e.Get("type").String()
		switch typ {
		case "text", "image", "audio", "video":
		default:
			continue
		}
		entry := map[string]any{"type": typ}
		for _, kv := range responseFormatKeys {
			if v := e.Get(kv[0]); v.Exists() && v.Type != gjson.Null {
				entry[kv[1]] = json.RawMessage(v.Raw)
			}
		}
		if typ == "image" && strings.EqualFold(strings.TrimSpace(e.Get("background").String()), "transparent") {
			switch strings.ToLower(strings.TrimSpace(e.Get("mimeType").String())) {
			case "image/jpeg", "image/jpg":
				entry["mime_type"] = "image/png"
				x.AuditLossy("response_format.mime_type", "google interactions background=transparent requires image/png; coerced image/jpeg to image/png")
			case "":
				entry["mime_type"] = "image/png"
			}
		}
		hasImage = hasImage || typ == "image"
		hasAudio = hasAudio || typ == "audio"
		entries = append(entries, entry)
	}
	if audio := x.Canonical.Get("ext.AudioOutputRequest"); !hasAudio && audioModality(audio) {
		entries = append(entries, map[string]any{"type": "audio"})
		if audio.Get("voice").String() != "" {
			x.Warn(structure.Warning{Type: "unsupported", Feature: "voice", Details: "google.interactions has no voice setting on the audio response format; the voice was dropped."})
		}
	}
	if ic := x.Canonical.Get("providerOptions." + namespace + ".imageConfig"); ic.IsObject() && (ic.Get("aspectRatio").Exists() || ic.Get("imageSize").Exists() || !ic.Get("task").Exists()) {
		if hasImage {
			x.Warn(structure.Warning{Type: "other", Message: "google.interactions: providerOptions.google.imageConfig is deprecated and was ignored because providerOptions.google.responseFormat already supplies an image entry. Use responseFormat exclusively."})
		} else {
			x.Warn(structure.Warning{Type: "other", Message: `google.interactions: providerOptions.google.imageConfig is deprecated. Use providerOptions.google.responseFormat with a { type: "image", ... } entry instead.`})
			entry := map[string]any{"type": "image", "mime_type": "image/png"}
			if v := ic.Get("aspectRatio"); v.Exists() {
				entry["aspect_ratio"] = json.RawMessage(v.Raw)
			}
			if v := ic.Get("imageSize"); v.Exists() {
				entry["image_size"] = json.RawMessage(v.Raw)
			}
			entries = append(entries, entry)
		}
	}
	if len(entries) == 0 {
		return nil
	}
	return x.Wire.Set("response_format", entries)
}

func audioModality(req gjson.Result) bool {
	for _, m := range req.Get("modalities").Array() {
		if m.String() == string(ext.AudioOutputRequestModalitiesAudio) {
			return true
		}
	}
	return false
}

// DecodeResponseFormat decodes response format from wire format.
func DecodeResponseFormat(x *structure.Exchange) error {
	rf := x.Wire.Get("response_format")
	var items []gjson.Result
	switch {
	case rf.IsArray():
		items = rf.Array()
	case rf.IsObject():
		items = []gjson.Result{rf}
	default:
		return nil
	}
	var rest []map[string]any
	for _, e := range items {
		typ := e.Get("type").String()
		if typ == "text" && e.Get("mime_type").String() == "application/json" {
			out := map[string]any{"type": "json"}
			if s := e.Get("schema"); s.Exists() {
				out["schema"] = json.RawMessage(s.Raw)
			}
			if err := x.Canonical.Set("responseFormat", out); err != nil {
				return err
			}
			continue
		}
		entry := map[string]any{"type": typ}
		for _, kv := range responseFormatKeys {
			if v := e.Get(kv[1]); v.Exists() {
				entry[kv[0]] = json.RawMessage(v.Raw)
			}
		}
		if typ == "audio" {
			audio := ext.AudioOutputRequest{Modalities: []ext.AudioOutputRequestModalities{ext.AudioOutputRequestModalitiesText, ext.AudioOutputRequestModalitiesAudio}}
			if err := x.Canonical.Set("ext.AudioOutputRequest", audio); err != nil {
				return err
			}
		}
		rest = append(rest, entry)
	}
	if len(rest) == 0 {
		return nil
	}
	return x.Canonical.Set("providerOptions."+namespace+".responseFormat", rest)
}

// ApplyThinking handles apply thinking.
func ApplyThinking(x *structure.Exchange) error {
	level := strings.ToLower(x.Canonical.Get("providerOptions." + namespace + ".thinkingLevel").String())
	rc := x.Canonical.Get("ext.ReasoningConfig")
	if level == "" {
		if r := x.Canonical.Get("reasoning").String(); r != "" && r != string(v4.LanguageModelCallOptionsReasoningProviderDefault) {
			level = r
		}
	}
	if level == "" {
		if l := rc.Get("thinkingLevel").String(); l != "" {
			level = strings.ToLower(l)
		} else if e := rc.Get("effort").String(); e != "" {
			level = e
		} else if en := rc.Get("enabled"); en.Exists() && !en.Bool() {
			level = "none"
		}
	}
	if level != "" {
		efforts := thinkingEffortsV1
		if x.Call.Endpoint != createV1Endpoint {
			efforts = efforts[:len(efforts)-1]
		}
		if resolved, ok := x.ResolveReasoningEffort(thinkingConfigPath, level, efforts); ok {
			level = resolved
		}
		mapped := map[string]string{"none": "minimal", "minimal": "minimal", "low": "low", "medium": "medium", "high": "high", "xhigh": "high"}[level]
		if level == "xhigh" && x.Call.Endpoint == createV1Endpoint && googlegeneratecontent.XHighAllowed(x) {
			mapped = level
		}
		if mapped == "" {
			x.Warn(structure.Warning{Type: "unsupported", Feature: "reasoning", Details: fmt.Sprintf("reasoning %q is not supported by google.interactions.", level)})
		} else {
			if mapped != level {
				x.Warn(structure.Warning{Type: "compatibility", Feature: "reasoning", Details: fmt.Sprintf("reasoning %q is not directly supported by google.interactions. mapped to thinking level %q.", level, mapped)})
			}
			if err := x.Wire.Set(thinkingConfigPath, mapped); err != nil {
				return err
			}
		}
	}
	summaries := x.Canonical.Get("providerOptions." + namespace + ".thinkingSummaries").String()
	if summaries == "" {
		if it := rc.Get("includeThoughts"); it.Exists() {
			summaries = "none"
			if it.Bool() {
				summaries = "auto"
			}
		}
	}
	if summaries == "" {
		return nil
	}
	return x.Wire.Set("generation_config.thinking_summaries", summaries)
}

// DecodeThinking decodes thinking from wire format.
func DecodeThinking(x *structure.Exchange) error {
	gc := x.Wire.Get("generation_config")
	level, summaries := gc.Get("thinking_level"), gc.Get("thinking_summaries")
	if !level.Exists() && !summaries.Exists() {
		return nil
	}
	cfg := ext.ReasoningConfig{}
	if level.Exists() {
		l := strings.ToLower(level.String())
		cfg.ThinkingLevel = structure.Ptr(level.String())
		if err := x.Canonical.Set("providerOptions."+namespace+".thinkingLevel", level.String()); err != nil {
			return err
		}
		switch l {
		case "minimal", "low", "medium", "high", "xhigh":
			e := ext.ReasoningConfigEffort(l)
			cfg.Effort = &e
			if err := x.Canonical.Set("reasoning", l); err != nil {
				return err
			}
		default:
			x.Tolerate("generation_config.thinking_level", structure.TolerateDefaultValue)
		}
	}
	if summaries.Exists() {
		cfg.IncludeThoughts = structure.Ptr(summaries.String() == "auto")
		if err := x.Canonical.Set("providerOptions."+namespace+".thinkingSummaries", summaries.String()); err != nil {
			return err
		}
	}
	return x.Canonical.Set("ext.ReasoningConfig", cfg)
}

var sessionOptions = [][2]string{
	{"responseModalities", "response_modalities"}, {"previousInteractionId", "previous_interaction_id"},
	{"serviceTier", "service_tier"}, {"store", "store"}, {"continuationToken", "continuation_token"},
}

var sessionFactKeys = map[string]string{"previousInteractionId": "previousResponseId", "store": "store"}

func sessionOption(x *structure.Exchange, key string) gjson.Result {
	if v := x.Canonical.Get("providerOptions." + namespace + "." + key); v.Exists() && v.Type != gjson.Null {
		return v
	}
	if fact, ok := sessionFactKeys[key]; ok {
		if v := x.Canonical.Get("ext.SessionFacts." + fact); v.Exists() && v.Type != gjson.Null {
			return v
		}
	}
	return gjson.Result{}
}

// ApplySessionOptions handles apply session options.
func ApplySessionOptions(x *structure.Exchange) error {
	for _, kv := range sessionOptions {
		if kv[1] == "continuation_token" && isBetaEndpoint(x.Call.Endpoint) {
			continue
		}
		if v := sessionOption(x, kv[0]); v.Exists() {
			if err := x.Wire.SetRaw(kv[1], []byte(v.Raw)); err != nil {
				return err
			}
		}
	}
	if !x.Wire.Get("service_tier").Exists() {
		switch tier := x.Canonical.Get("ext.GatewayFacts.serviceTier").String(); tier {
		case "flex", "standard", "priority":
			if err := x.Wire.Set("service_tier", tier); err != nil {
				return err
			}
		}
	}
	if vc := x.Canonical.Get("providerOptions." + namespace + ".videoConfig"); vc.IsObject() {
		if t := vc.Get("task"); t.Exists() {
			if err := x.Wire.SetRaw("generation_config.video_config.task", []byte(t.Raw)); err != nil {
				return err
			}
		}
	}
	if ic := x.Canonical.Get("providerOptions." + namespace + ".imageConfig"); ic.IsObject() {
		if t := ic.Get("task"); t.Exists() {
			if err := x.Wire.SetRaw("generation_config.image_config.task", []byte(t.Raw)); err != nil {
				return err
			}
		}
	}
	return nil
}

// DecodeSessionOptions decodes session options from wire format.
func DecodeSessionOptions(x *structure.Exchange) error {
	for _, kv := range sessionOptions {
		if v := x.Wire.Get(kv[1]); v.Exists() && v.Type != gjson.Null {
			if err := x.Canonical.SetRaw("providerOptions."+namespace+"."+kv[0], []byte(v.Raw)); err != nil {
				return err
			}
			if fact, ok := sessionFactKeys[kv[0]]; ok {
				if err := x.Canonical.SetRaw("ext.SessionFacts."+fact, []byte(v.Raw)); err != nil {
					return err
				}
			}
		}
	}
	if t := x.Wire.Get("service_tier"); t.Type == gjson.String {
		if err := x.Canonical.Set("ext.GatewayFacts.serviceTier", t.Str); err != nil {
			return err
		}
	}
	if t := x.Wire.Get("generation_config.video_config.task"); t.Exists() {
		if err := x.Canonical.SetRaw("providerOptions."+namespace+".videoConfig.task", []byte(t.Raw)); err != nil {
			return err
		}
	}
	if t := x.Wire.Get("generation_config.image_config.task"); t.Exists() {
		if err := x.Canonical.SetRaw("providerOptions."+namespace+".imageConfig.task", []byte(t.Raw)); err != nil {
			return err
		}
	}
	return nil
}

// WarnUnsupportedSettings handles warn unsupported settings.
func WarnUnsupportedSettings(x *structure.Exchange) error {
	for _, key := range []string{"frequencyPenalty", "presencePenalty"} {
		if v := x.Canonical.Get(key); v.Exists() && v.Type != gjson.Null {
			x.Warn(structure.Warning{Type: "unsupported", Feature: key})
		}
	}
	return nil
}

// ApplyHeaders handles apply headers.
func ApplyHeaders(x *structure.Exchange) error {
	for k, v := range x.Canonical.Get("headers").Map() {
		x.Wire.Header.Set(k, v.String())
	}
	return nil
}
