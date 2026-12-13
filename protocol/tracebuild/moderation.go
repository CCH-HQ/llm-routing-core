// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"strings"

	"github.com/tidwall/gjson"
)

func moderationChatRequest(input gjson.Result, base string) []Block {
	var out []Block
	each(input, func(i int, item gjson.Result) {
		path := at(base, i)
		if !item.IsArray() {
			out = append(out, openAIChatMessage(item, path)...)
			return
		}
		each(item, func(j int, msg gjson.Result) {
			blocks := openAIChatMessage(msg, at(path, j))
			for k := range blocks {
				if blocks[k].Meta == nil {
					blocks[k].Meta = map[string]any{}
				}
				blocks[k].Meta["conversation"] = i
			}
			out = append(out, blocks...)
		})
	})
	return out
}

func moderationResults(root gjson.Result, base string) []Block {
	var out []Block
	each(root.Get("results"), func(i int, r gjson.Result) {
		var hit []string
		r.Get("categories").ForEach(func(k, v gjson.Result) bool {
			if v.Bool() {
				hit = append(hit, k.String())
			}
			return true
		})
		flagged := len(hit) > 0
		if f := r.Get("flagged"); f.IsBool() {
			flagged = f.Bool()
		}
		out = append(out, Block{Type: BlockModerationResult, Role: "assistant", Text: strings.Join(hit, ", "), Output: raw(r.Get("category_scores")), Meta: map[string]any{"flagged": flagged}, Path: at(base, "results", i)})
	})
	return out
}

func detailError(root gjson.Result, status int) (Block, bool) {
	detail := root.Get("detail")
	if !present(detail) {
		return Block{}, false
	}
	var lines []string
	if detail.Type == gjson.String {
		lines = append(lines, detail.Str)
	}
	each(detail, func(_ int, item gjson.Result) {
		var loc []string
		each(item.Get("loc"), func(_ int, seg gjson.Result) {
			loc = append(loc, seg.String())
		})
		line := item.Get("msg").String()
		if len(loc) > 0 {
			line = strings.Join(loc, ".") + ": " + line
		}
		lines = append(lines, line)
	})
	block := Block{Type: BlockError, Text: strings.Join(lines, "\n"), Output: raw(detail), Path: "response.detail"}
	if status > 0 {
		block.Meta = map[string]any{"status": status}
	}
	return block, true
}
