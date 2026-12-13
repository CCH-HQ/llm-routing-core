// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package docrules

import (
	"fmt"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
)

const anthropicSpecFile = "spec/.cache/vendor/anthropic/428eb71aa1e1a24d7df4a6c7ab2c6501ab7a5ed0b325f535ed64e9a43b42c144/openapi.json"

const anthropicXAISpecFile = "spec/.cache/vendor/xai/592b360ae23c430da1461f6cadcab06ccc85a577134893ff1f73c4c7879d116b/openapi.json"

const anthropicDocsBase = "https://platform.claude.com/docs/en/"

func anthropicSpec(pointer string) string {
	return anthropicSpecFile + "#" + pointer
}

func anthropicXAISpec(pointer string) string {
	return anthropicXAISpecFile + "#" + pointer
}

func anthropicDoc(page string) string {
	return anthropicDocsBase + page
}

var anthropicMessagesEndpoints = []string{AnthropicMessages}

var anthropicSharedEndpoints = []string{AnthropicMessages, AnthropicCountTokens}

var anthropicCountEndpoints = []string{AnthropicCountTokens}

var anthropicXAIEndpoints = []string{XAIMessages}

func anthropicRule(id, source, quote string, endpoints []string, check func(Request) error, valid, invalid []Example) Rule {
	return Rule{ID: id, Source: source, Quote: quote, Endpoints: endpoints, Check: check, Valid: valid, Invalid: invalid}
}

func anthropicBodies(bodies ...string) []Example {
	out := make([]Example, 0, len(bodies))
	for _, b := range bodies {
		out = append(out, Example{Body: b})
	}
	return out
}

func anthropicHeaderExample(body string, kv ...string) Example {
	h := make(map[string]string, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		h[kv[i]] = kv[i+1]
	}
	return Example{Header: h, Body: body}
}

func anthropicRepeated(prefix, item, suffix string, n int) string {
	var sb strings.Builder
	sb.Grow(len(prefix) + len(suffix) + n*(len(item)+1))
	sb.WriteString(prefix)
	for i := range n {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(item)
	}
	sb.WriteString(suffix)
	return sb.String()
}

func anthropicSet(v gjson.Result) bool {
	return v.Exists() && v.Type != gjson.Null
}

func anthropicIsInteger(v gjson.Result) bool {
	return v.Type == gjson.Number && v.Num == math.Trunc(v.Num)
}

func anthropicMissingField(obj gjson.Result, fields ...string) string {
	for _, f := range fields {
		if !anthropicSet(obj.Get(f)) {
			return f
		}
	}
	return ""
}

func anthropicUnknownField(obj gjson.Result, allowed []string) string {
	unknown := ""
	if !obj.IsObject() {
		return unknown
	}
	obj.ForEach(func(k, _ gjson.Result) bool {
		if slices.Contains(allowed, k.String()) {
			return true
		}
		unknown = k.String()
		return false
	})
	return unknown
}

func anthropicCheckRange(body gjson.Result, field string, lo, hi float64) error {
	v := body.Get(field)
	if !anthropicSet(v) {
		return nil
	}
	if v.Type != gjson.Number || v.Num < lo || v.Num > hi {
		return fmt.Errorf("%s %s is outside [%g, %g]", field, v.Raw, lo, hi)
	}
	return nil
}

type anthropicMessage struct {
	index  int
	role   string
	text   string
	isText bool
	blocks []gjson.Result
}

func anthropicMessageList(body gjson.Result) []anthropicMessage {
	raw := body.Get("messages")
	if !raw.IsArray() {
		return nil
	}
	items := raw.Array()
	out := make([]anthropicMessage, 0, len(items))
	for i, m := range items {
		msg := anthropicMessage{index: i, role: m.Get("role").String()}
		content := m.Get("content")
		switch {
		case content.IsArray():
			msg.blocks = content.Array()
		case content.Type == gjson.String:
			msg.text, msg.isText = content.Str, true
		}
		out = append(out, msg)
	}
	return out
}

func (m anthropicMessage) carriesContent() bool {
	return (m.isText && m.text != "") || len(m.blocks) > 0
}

func (m anthropicMessage) blockValues(typ, field string) []string {
	var out []string
	for _, b := range m.blocks {
		if b.Get("type").String() == typ {
			out = append(out, b.Get(field).String())
		}
	}
	return out
}

func (m anthropicMessage) lastBlockType() string {
	if len(m.blocks) == 0 {
		return ""
	}
	return m.blocks[len(m.blocks)-1].Get("type").String()
}

type anthropicBlock struct {
	path   string
	role   string
	nested bool
	value  gjson.Result
}

func (b anthropicBlock) kind() string {
	return b.value.Get("type").String()
}

func anthropicEachBlock(body gjson.Result, visit func(anthropicBlock) error) error {
	if system := body.Get("system"); system.IsArray() {
		for i, b := range system.Array() {
			block := anthropicBlock{path: "system." + strconv.Itoa(i), role: "system", value: b}
			if err := anthropicVisitBlock(block, visit); err != nil {
				return err
			}
		}
	}
	for _, m := range anthropicMessageList(body) {
		for i, b := range m.blocks {
			block := anthropicBlock{path: fmt.Sprintf("messages.%d.content.%d", m.index, i), role: m.role, value: b}
			if err := anthropicVisitBlock(block, visit); err != nil {
				return err
			}
		}
	}
	return nil
}

func anthropicVisitBlock(b anthropicBlock, visit func(anthropicBlock) error) error {
	if err := visit(b); err != nil {
		return err
	}
	var content gjson.Result
	switch b.kind() {
	case "tool_result", "search_result":
		content = b.value.Get("content")
	case "document":
		content = b.value.Get("source.content")
	}
	if !content.IsArray() {
		return nil
	}
	for i, c := range content.Array() {
		child := anthropicBlock{path: b.path + ".content." + strconv.Itoa(i), role: b.role, nested: true, value: c}
		if err := anthropicVisitBlock(child, visit); err != nil {
			return err
		}
	}
	return nil
}

func anthropicEachCustomTool(body gjson.Result, visit func(i int, tool gjson.Result) error) error {
	tools := body.Get("tools")
	if !tools.IsArray() {
		return nil
	}
	for i, t := range tools.Array() {
		if typ := t.Get("type"); anthropicSet(typ) && typ.String() != "custom" {
			continue
		}
		if err := visit(i, t); err != nil {
			return err
		}
	}
	return nil
}

func anthropicBetas(h http.Header) []string {
	var out []string
	for _, v := range h.Values("anthropic-beta") {
		for name := range strings.SplitSeq(v, ",") {
			if name = strings.TrimSpace(name); name != "" {
				out = append(out, name)
			}
		}
	}
	return out
}

func anthropicHasBeta(h http.Header, betas ...string) bool {
	sent := anthropicBetas(h)
	for _, b := range betas {
		if slices.Contains(sent, b) {
			return true
		}
	}
	return false
}

func anthropicNeedsBeta(feature string, uses func(gjson.Result) bool, betas ...string) func(Request) error {
	return func(req Request) error {
		if req.Header == nil || !uses(req.Body) || anthropicHasBeta(req.Header, betas...) {
			return nil
		}
		return fmt.Errorf("%s is sent without the anthropic-beta header %s", feature, strings.Join(betas, " or "))
	}
}

var anthropicSnapshotSuffix = regexp.MustCompile(`^-\d{8}$`)

func anthropicModelIs(model string, ids []string) bool {
	for _, id := range ids {
		if rest, ok := strings.CutPrefix(model, id); ok && (rest == "" || anthropicSnapshotSuffix.MatchString(rest)) {
			return true
		}
	}
	return false
}

func anthropicThinkingOn(body gjson.Result) bool {
	switch body.Get("thinking.type").String() {
	case "enabled", "adaptive", "between_tools":
		return true
	}
	return false
}

func anthropicForcedToolChoice(body gjson.Result) bool {
	switch body.Get("tool_choice.type").String() {
	case "any", "tool":
		return true
	}
	return false
}

func anthropicPrefill(body gjson.Result) (text string, ok bool) {
	msgs := anthropicMessageList(body)
	if len(msgs) == 0 {
		return "", false
	}
	last := msgs[len(msgs)-1]
	switch {
	case last.role != "assistant":
		return "", false
	case last.isText:
		return last.text, true
	case last.lastBlockType() != "text":
		return "", false
	}
	return last.blocks[len(last.blocks)-1].Get("text").String(), true
}

type anthropicStrictSchema struct {
	path   string
	schema gjson.Result
}

func anthropicStrictSchemas(body gjson.Result) []anthropicStrictSchema {
	var out []anthropicStrictSchema
	if schema := body.Get("output_config.format.schema"); schema.IsObject() {
		out = append(out, anthropicStrictSchema{path: "output_config.format.schema", schema: schema})
	}
	if tools := body.Get("tools"); tools.IsArray() {
		for i, t := range tools.Array() {
			if schema := t.Get("input_schema"); t.Get("strict").Type == gjson.True && schema.IsObject() {
				out = append(out, anthropicStrictSchema{path: fmt.Sprintf("tools.%d.input_schema", i), schema: schema})
			}
		}
	}
	return out
}

func anthropicWalkSchema(path string, schema gjson.Result, visit func(path string, schema gjson.Result) error) error {
	if !schema.IsObject() {
		return nil
	}
	if err := visit(path, schema); err != nil {
		return err
	}
	fields := schema.Map()
	for _, key := range []string{"properties", "$defs", "definitions"} {
		group := fields[key]
		if !group.IsObject() {
			continue
		}
		var err error
		group.ForEach(func(name, child gjson.Result) bool {
			err = anthropicWalkSchema(path+"."+key+"."+name.String(), child, visit)
			return err == nil
		})
		if err != nil {
			return err
		}
	}
	for _, key := range []string{"items", "additionalProperties"} {
		if err := anthropicWalkSchema(path+"."+key, fields[key], visit); err != nil {
			return err
		}
	}
	for _, key := range []string{"anyOf", "allOf", "oneOf", "prefixItems", "items"} {
		list := fields[key]
		if !list.IsArray() {
			continue
		}
		for i, child := range list.Array() {
			if err := anthropicWalkSchema(path+"."+key+"."+strconv.Itoa(i), child, visit); err != nil {
				return err
			}
		}
	}
	return nil
}

func anthropicCheckStrictSchemas(body gjson.Result, visit func(path string, schema gjson.Result) error) error {
	for _, s := range anthropicStrictSchemas(body) {
		if err := anthropicWalkSchema(s.path, s.schema, visit); err != nil {
			return err
		}
	}
	return nil
}
