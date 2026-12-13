// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package contextbreakdown provides contextbreakdown primitives.
package contextbreakdown

import (
	"context"
	"fmt"
	"math/bits"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/protocol/tracebuild"
)

type Category string

const (
	CategorySystem       Category = "system"
	CategoryTools        Category = "tools"
	CategoryHistory      Category = "history"
	CategoryCurrentInput Category = "current_input"
	CategoryAttachments  Category = "attachments"
	CategoryThinking     Category = "thinking"
	CategoryOther        Category = "other"
)

var Categories = [...]Category{CategorySystem, CategoryTools, CategoryHistory, CategoryCurrentInput, CategoryAttachments, CategoryThinking, CategoryOther}

type Kind string

const (
	KindSystem         Kind = "system"
	KindTool           Kind = "tool"
	KindResponseFormat Kind = "response_format"
	KindMessage        Kind = "message"
	KindThinking       Kind = "thinking"
	KindAttachment     Kind = "attachment"
	KindCompaction     Kind = "compaction"
	KindAgentMessage   Kind = "agent_message"
	KindCitation       Kind = "citation"
	KindUnknown        Kind = "unknown"
)

type BreakdownItem struct {
	Category Category `json:"category"`
	Kind     Kind     `json:"kind"`

	Role string `json:"role,omitempty"`

	Index int `json:"index,omitempty"`

	Name string `json:"name,omitempty"`

	Preview   string `json:"preview,omitempty"`
	MediaType string `json:"mediaType,omitempty"`

	Bytes int64 `json:"bytes,omitempty"`

	Source string `json:"source,omitempty"`

	Deferred bool `json:"deferred,omitempty"`

	Path string `json:"path"`

	Tokens int64 `json:"tokens"`

	EstimatedTokens int64 `json:"estimatedTokens"`
}

type BreakdownCategory struct {
	Category        Category `json:"category"`
	Tokens          int64    `json:"tokens"`
	EstimatedTokens int64    `json:"estimatedTokens"`
	Items           int      `json:"items"`
}

type Breakdown struct {
	Tokenizer string `json:"tokenizer"`

	Calibrated bool `json:"calibrated"`

	Scale *float64 `json:"scale"`

	EstimatedTotal int64 `json:"estimatedTotal"`

	Total int64 `json:"total"`

	Categories []BreakdownCategory `json:"categories"`

	Items []BreakdownItem `json:"items"`
}

type Input struct {
	Format string

	Request []byte

	Blocks []tracebuild.Block

	ReportedInput int64
}

const previewRunes = 80

// Compute handles compute.
func Compute(ctx context.Context, in Input, counter Counter) (Breakdown, error) {
	b := &builder{ctx: ctx, counter: counter, root: gjson.ParseBytes(in.Request), groups: map[string]int{}, counted: map[string]bool{}, arrays: map[string][]gjson.Result{}}
	last := lastAssistantMessage(in.Blocks)
	for _, block := range in.Blocks {
		if err := b.block(block, last); err != nil {
			return Breakdown{}, err
		}
	}
	if err := b.responseFormat(in.Format); err != nil {
		return Breakdown{}, err
	}
	return b.finish(in.ReportedInput, counter.tokenizerID()), nil
}

func lastAssistantMessage(blocks []tracebuild.Block) int {
	last := -1
	for _, b := range blocks {
		if b.Role != "assistant" && b.Role != "model" {
			continue
		}
		if _, i := messageOf(b.Path); i > last {
			last = i
		}
	}
	return last
}

type builder struct {
	ctx     context.Context
	counter Counter
	root    gjson.Result
	items   []BreakdownItem

	previews []string

	groups map[string]int

	counted map[string]bool

	arrays map[string][]gjson.Result
}

func (b *builder) raw(path string) gjson.Result {
	if key, i, rest, ok := topArrayPath(path); ok {
		elems, cached := b.arrays[key]
		if !cached {
			elems = b.root.Get(key).Array()
			b.arrays[key] = elems
		}
		if i >= len(elems) {
			return gjson.Result{}
		}
		if rest == "" {
			return elems[i]
		}
		return elems[i].Get(rest)
	}
	p := gjsonPath(path)
	if p == "" {
		return b.root
	}
	return b.root.Get(p)
}

func (b *builder) item(key string, init BreakdownItem) int {
	if i, ok := b.groups[key]; ok {
		return i
	}
	b.items = append(b.items, init)
	b.previews = append(b.previews, "")
	b.groups[key] = len(b.items) - 1
	return len(b.items) - 1
}

func (b *builder) add(i int, tokens int64, text string) {
	b.items[i].EstimatedTokens += tokens
	if text == "" || len(b.previews[i]) > 4*previewRunes {
		return
	}
	if cut := 4 * previewRunes; len(text) > cut {

		for !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut]
	}
	b.previews[i] = joinText(b.previews[i], text)
}

func groupKey(c Category, k Kind, key string) string {
	return string(c) + "|" + string(k) + "|" + key
}

func (b *builder) block(block tracebuild.Block, lastAssistant int) error {
	switch block.Type {
	case tracebuild.BlockToolAddition, tracebuild.BlockParameters, tracebuild.BlockMessageFields, tracebuild.BlockResponseFields, tracebuild.BlockCompactionTrigger:

		return nil
	case tracebuild.BlockSystem:
		return b.system(block)
	case tracebuild.BlockToolDefinition:
		return b.tool(block)
	case tracebuild.BlockImage, tracebuild.BlockAudio, tracebuild.BlockVideo, tracebuild.BlockFile:
		return b.attachment(block.Type, block.Path, block.Role, block.Name, block.MediaType, b.raw(block.Path))
	case tracebuild.BlockThinking:
		return b.thinking(block)
	case tracebuild.BlockUserInput, tracebuild.BlockAssistantText, tracebuild.BlockToolCall, tracebuild.BlockToolResult,
		tracebuild.BlockWebSearchCall, tracebuild.BlockWebSearchResult, tracebuild.BlockRefusal, tracebuild.BlockError:
		return b.message(block, lastAssistant)
	default:
		return b.other(block)
	}
}

func (b *builder) system(block tracebuild.Block) error {
	tokens, err := b.counter.text(b.ctx, block.Text)
	if err != nil {
		return err
	}
	_, idx := messageOf(block.Path)
	i := b.item(groupKey(CategorySystem, KindSystem, block.Path), BreakdownItem{Category: CategorySystem, Kind: KindSystem, Role: block.Role, Index: idx + 1, Path: block.Path})
	b.add(i, tokens, block.Text)
	return nil
}

func (b *builder) tool(block tracebuild.Block) error {
	name := block.Name
	if ns, ok := block.Meta["namespace"].(string); ok && ns != "" {
		name = ns + "." + name
	}
	deferred := b.raw(block.Path).Get("defer_loading").Bool()
	i := b.item(groupKey(CategoryTools, KindTool, block.Path), BreakdownItem{Category: CategoryTools, Kind: KindTool, Name: name, Deferred: deferred, Path: block.Path})
	if deferred {
		return nil
	}
	schema := block.Input
	if len(schema) == 0 {
		schema = block.Output
	}
	tokens, err := b.counter.text(b.ctx, joinText(block.Name, block.Text, jsonText(schema)))
	if err != nil {
		return err
	}
	b.add(i, tokens, "")
	return nil
}

func (b *builder) responseFormat(format string) error {
	v, path, name := responseFormatOf(format, b.root)
	if path == "" {
		return nil
	}
	tokens, err := b.counter.text(b.ctx, jsonText([]byte(v.Raw)))
	if err != nil {
		return err
	}
	i := b.item(groupKey(CategoryTools, KindResponseFormat, path), BreakdownItem{Category: CategoryTools, Kind: KindResponseFormat, Name: name, Path: path})
	b.add(i, tokens, "")
	return nil
}

func (b *builder) attachment(typ tracebuild.BlockType, path, role, name, mediaType string, part gjson.Result) error {
	m := mediaOf(part)
	if mediaType == "" {
		mediaType = m.mediaType
	}
	tokens, err := m.tokens(b.ctx, b.counter, typ)
	if err != nil {
		return err
	}
	_, idx := messageOf(path)
	i := b.item(groupKey(CategoryAttachments, KindAttachment, path), BreakdownItem{
		Category: CategoryAttachments, Kind: KindAttachment, Role: role, Index: idx + 1, Name: name,
		MediaType: mediaType, Bytes: m.bytes(), Source: m.source, Path: path,
	})
	b.add(i, tokens, "")
	return nil
}

func (b *builder) thinking(block tracebuild.Block) error {
	tokens, err := b.counter.text(b.ctx, block.Text)
	if err != nil {
		return err
	}
	part := b.raw(block.Path)
	payload := len(part.Get("signature").Str) + len(part.Get("data").Str) + len(part.Get("thoughtSignature").Str)
	key, idx := messageOf(block.Path)
	if key == "" {
		key = block.Path
	}
	if !b.counted[key] {
		b.counted[key] = true
		payload += len(b.raw(key).Get("encrypted_content").Str)
	}
	i := b.thinkingItem(key, idx, block)
	b.add(i, tokens+opaque(payload), block.Text)
	return nil
}

func (b *builder) thinkingItem(key string, idx int, block tracebuild.Block) int {
	return b.item(groupKey(CategoryThinking, KindThinking, key), BreakdownItem{Category: CategoryThinking, Kind: KindThinking, Role: block.Role, Index: idx + 1, Path: block.Path})
}

func (b *builder) message(block tracebuild.Block, lastAssistant int) error {
	key, idx := messageOf(block.Path)
	category := CategoryCurrentInput
	if idx >= 0 && idx <= lastAssistant {
		category = CategoryHistory
	}
	if key == "" {
		key = block.Path
	}
	text, payload := messageText(block)
	tokens, err := b.counter.text(b.ctx, text)
	if err != nil {
		return err
	}
	i := b.item(groupKey(category, KindMessage, key), BreakdownItem{Category: category, Kind: KindMessage, Role: block.Role, Index: idx + 1, Path: block.Path})
	b.add(i, tokens+opaque(payload), messagePreview(block))
	part := b.raw(block.Path)
	if block.Type == tracebuild.BlockToolResult {
		if err := b.toolResultMedia(block, part); err != nil {
			return err
		}
	}
	if sig := part.Get("thoughtSignature").Str; block.Encrypted && sig != "" {
		b.add(b.thinkingItem(key, idx, block), opaque(len(sig)), "")
	}
	return nil
}

func messageText(block tracebuild.Block) (string, int) {
	switch block.Type {
	case tracebuild.BlockToolCall:
		return joinText(strings.TrimSpace(block.Name+" "+jsonText(block.Input)), block.Text), 0
	case tracebuild.BlockToolResult:
		if block.Text != "" {
			return block.Text, 0
		}
		if v := gjson.ParseBytes(block.Output); v.IsArray() {

			return "", 0
		}
		return jsonText(block.Output), 0
	case tracebuild.BlockWebSearchCall:
		return strings.TrimSpace(block.Name + " " + jsonText(block.Input)), 0
	case tracebuild.BlockWebSearchResult:
		return "", len(block.Output)
	default:
		return block.Text, 0
	}
}

func messagePreview(block tracebuild.Block) string {
	switch block.Type {
	case tracebuild.BlockToolCall:
		return block.Name
	case tracebuild.BlockWebSearchCall:
		return block.Query
	default:
		return block.Text
	}
}

func (b *builder) toolResultMedia(block tracebuild.Block, part gjson.Result) error {
	for _, field := range []string{"content", "output"} {
		list := part.Get(field)
		if !list.IsArray() {
			continue
		}
		for k, el := range list.Array() {
			typ, ok := nestedMediaType(el)
			if !ok {
				continue
			}
			path := fmt.Sprintf("%s.%s[%d]", block.Path, field, k)
			name := el.Get("title").String()
			if name == "" {
				name = el.Get("filename").String()
			}
			if err := b.attachment(typ, path, block.Role, name, "", el); err != nil {
				return err
			}
		}
	}
	return nil
}

func (b *builder) other(block tracebuild.Block) error {
	part := b.raw(block.Path)
	kind := KindUnknown
	text, payload := block.Text, 0
	switch block.Type {
	case tracebuild.BlockCompaction:
		kind = KindCompaction
		payload = len(part.Get("encrypted_content").Str)
	case tracebuild.BlockAgentMessage:
		kind = KindAgentMessage
		part.Get("content").ForEach(func(_, p gjson.Result) bool {
			payload += len(p.Get("encrypted_content").Str)
			return true
		})
	case tracebuild.BlockCitation:
		kind = KindCitation
		parts := make([]string, 0, 3*len(block.Sources))
		for _, s := range block.Sources {
			parts = append(parts, s.Title, s.URL, s.Text)
		}
		text = joinText(parts...)
	default:
		if text == "" {
			text = jsonText(block.Output)
		}
	}
	tokens, err := b.counter.text(b.ctx, text)
	if err != nil {
		return err
	}
	_, idx := messageOf(block.Path)
	i := b.item(groupKey(CategoryOther, kind, block.Path), BreakdownItem{Category: CategoryOther, Kind: kind, Role: block.Role, Index: idx + 1, Name: block.Name, Path: block.Path})
	b.add(i, tokens+opaque(payload), block.Text)
	return nil
}

func (b *builder) finish(reported int64, tokenizerID string) Breakdown {
	out := Breakdown{Tokenizer: tokenizerID, Items: b.items, Categories: make([]BreakdownCategory, len(Categories))}
	if out.Items == nil {
		out.Items = []BreakdownItem{}
	}
	members := make([][]int, len(Categories))
	estimates := make([]int64, len(Categories))
	for i := range out.Items {
		it := &out.Items[i]
		it.Preview = preview(b.previews[i])
		c := categoryIndex(it.Category)
		members[c] = append(members[c], i)
		estimates[c] += it.EstimatedTokens
		out.EstimatedTotal += it.EstimatedTokens
		it.Tokens = it.EstimatedTokens
	}
	out.Total = out.EstimatedTotal
	if reported > 0 && out.EstimatedTotal > 0 {
		scale := float64(reported) / float64(out.EstimatedTotal)
		out.Calibrated, out.Scale, out.Total = true, &scale, reported
		totals := largestRemainder(estimates, reported)
		for c, idx := range members {
			values := make([]int64, len(idx))
			for k, i := range idx {
				values[k] = out.Items[i].EstimatedTokens
			}
			for k, v := range largestRemainder(values, totals[c]) {
				out.Items[idx[k]].Tokens = v
			}
		}
	}
	for c, category := range Categories {
		total := BreakdownCategory{Category: category, EstimatedTokens: estimates[c], Items: len(members[c])}
		for _, i := range members[c] {
			total.Tokens += out.Items[i].Tokens
		}
		out.Categories[c] = total
	}
	return out
}

func categoryIndex(c Category) int {
	for i, v := range Categories {
		if v == c {
			return i
		}
	}
	panic("contextbreakdown: unknown category " + string(c))
}

func preview(s string) string {
	runes := []rune(strings.Join(strings.Fields(s), " "))
	if len(runes) > previewRunes {
		runes = runes[:previewRunes]
	}
	return string(runes)
}

func largestRemainder(values []int64, target int64) []int64 {
	if target < 0 {
		panic("contextbreakdown: cannot distribute a negative target")
	}
	out := make([]int64, len(values))
	var sum int64
	for _, v := range values {
		if v < 0 {
			panic("contextbreakdown: cannot distribute over a negative value")
		}
		sum += v
	}
	if sum == 0 {
		if target != 0 {
			panic("contextbreakdown: cannot distribute a nonzero target over zero values")
		}
		return out
	}
	type remainder struct {
		index int
		value uint64
	}
	rems := make([]remainder, len(values))
	var assigned int64
	for i, v := range values {
		hi, lo := bits.Mul64(uint64(v), uint64(target)) // #nosec G115 -- validated or intentional usage
		q, r := bits.Div64(hi, lo, uint64(sum))         // #nosec G115 -- validated or intentional usage

		out[i] = int64(q)    // #nosec G115 -- validated or intentional usage
		assigned += int64(q) // #nosec G115 -- validated or intentional usage
		rems[i] = remainder{index: i, value: r}
	}
	sort.SliceStable(rems, func(a, b int) bool { return rems[a].value > rems[b].value })
	for k := range target - assigned {
		out[rems[k].index]++
	}
	return out
}
