// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
)

func at(base string, segs ...any) string {
	var b strings.Builder
	b.WriteString(base)
	for _, seg := range segs {
		switch v := seg.(type) {
		case int:
			b.WriteByte('[')
			b.WriteString(strconv.Itoa(v))
			b.WriteByte(']')
		case string:
			b.WriteByte('.')
			b.WriteString(v)
		}
	}
	return b.String()
}

func raw(v gjson.Result) json.RawMessage {
	if !v.Exists() || v.Raw == "" {
		return nil
	}
	return json.RawMessage(v.Raw)
}

func textOf(v gjson.Result) string {
	if v.Type == gjson.String {
		return v.Str
	}
	if v.IsArray() {
		var parts []string
		v.ForEach(func(_, item gjson.Result) bool {
			if t := item.Get("text"); t.Exists() {
				parts = append(parts, t.String())
			} else if item.Type == gjson.String {
				parts = append(parts, item.Str)
			}
			return true
		})
		return strings.Join(parts, "\n")
	}
	if v.Exists() && v.Type != gjson.Null {
		return v.Raw
	}
	return ""
}

func each(v gjson.Result, fn func(i int, item gjson.Result)) {
	if !v.IsArray() {
		return
	}
	i := 0
	v.ForEach(func(_, item gjson.Result) bool {
		fn(i, item)
		i++
		return true
	})
}

func mediaBlockType(mime string) BlockType {
	switch {
	case strings.HasPrefix(mime, "image/"):
		return BlockImage
	case strings.HasPrefix(mime, "audio/"):
		return BlockAudio
	case strings.HasPrefix(mime, "video/"):
		return BlockVideo
	default:
		return BlockFile
	}
}

func dataURLMedia(url string) (string, int, bool) {
	rest, ok := strings.CutPrefix(url, "data:")
	if !ok {
		return "", 0, false
	}
	header, payload, ok := strings.Cut(rest, ",")
	if !ok {
		return "", 0, false
	}
	mime, _, _ := strings.Cut(header, ";")
	return mime, len(payload), true
}

func mediaMeta(url string, base64Len int) map[string]any {
	meta := map[string]any{}
	if url != "" {
		if mime, n, ok := dataURLMedia(url); ok {
			meta["source"] = "data_url"
			meta["mediaType"] = mime
			meta["base64Bytes"] = n
		} else {
			meta["source"] = "url"
			meta["url"] = url
		}
	}
	if base64Len > 0 {
		meta["source"] = "base64"
		meta["base64Bytes"] = base64Len
	}
	return meta
}

func roleText(role string) BlockType {
	switch role {
	case "assistant", "model":
		return BlockAssistantText
	case "system", "developer":
		return BlockSystem
	default:
		return BlockUserInput
	}
}

func preview(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}
