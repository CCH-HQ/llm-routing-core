// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mistral

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime"
)

func languageCode(tag string) string {
	primary, _, _ := strings.Cut(strings.ReplaceAll(strings.TrimSpace(tag), "_", "-"), "-")
	if len(primary) != 2 {
		return ""
	}
	for _, r := range primary {
		if r > unicode.MaxASCII || !unicode.IsLetter(r) {
			return ""
		}
	}
	return strings.ToLower(primary)
}

func spaced(r rune) bool {
	return r != utf8.RuneError && r < 0x2E80 && !unicode.IsSpace(r)
}

func joint(before, next string) string {
	last, _ := utf8.DecodeLastRuneInString(before)
	first, _ := utf8.DecodeRuneInString(next)
	if before == "" || next == "" || !spaced(last) || !spaced(first) {
		return ""
	}
	return " "
}

func (c *Codec) aggregate(ev canonical.RealtimeServerEvent) ([]realtime.Frame, error) {
	delta := func(text string) []realtime.Frame {
		if text == "" {
			return nil
		}
		return []realtime.Frame{realtime.Text(mustJSON(map[string]any{"type": "transcription.text.delta", "text": text}))}
	}
	switch ev.Type {
	case canonical.RealtimeServerInputTranscriptDelta:
		if ev.Text != "" || ev.Delta == "" {

			return nil, nil
		}
		piece := ev.Delta
		if c.sentence == "" {
			piece = joint(c.transcript.String(), ev.Delta) + ev.Delta
		}
		c.sentence += ev.Delta
		return delta(piece), nil
	case canonical.RealtimeServerInputTranscriptDone:
		if ev.HasUsage {
			c.usage, c.hasUsage = canonical.SumUsage(c.usage, ev.Usage), true
		}

		piece := ""
		switch {
		case c.sentence == "":
			piece = joint(c.transcript.String(), ev.Text) + ev.Text
		case strings.HasPrefix(ev.Text, c.sentence):
			piece = ev.Text[len(c.sentence):]
		}
		c.transcript.WriteString(joint(c.transcript.String(), ev.Text))
		c.transcript.WriteString(ev.Text)
		c.sentence = ""
		return delta(piece), nil
	}
	usage := map[string]any{"prompt_tokens": 0, "completion_tokens": 0, "total_tokens": 0}
	if c.hasUsage {
		usage = map[string]any{
			"prompt_tokens": c.usage.InputTokens, "completion_tokens": c.usage.OutputTokens,
			"total_tokens": c.usage.InputTokens + c.usage.OutputTokens, "prompt_audio_seconds": c.usage.AudioInputMillis / 1000,
		}
	}
	return []realtime.Frame{realtime.Text(mustJSON(map[string]any{
		"type": "transcription.done", "model": c.model, "text": c.transcript.String(), "language": nil, "usage": usage,
	}))}, nil
}
