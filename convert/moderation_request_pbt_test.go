// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var pbtModerationSpecs = []pbtEndpointSpec{
	{codec: "openai_moderation", endpoint: "openai.moderation.create", model: "omni-moderation-latest"},
	{codec: "mistral_moderation", endpoint: "mistral.moderation.create", model: "mistral-moderation-latest"},
	{codec: "mistral_chat_moderation", endpoint: "mistral.moderation.create~chat", model: "mistral-moderation-latest"},
}

func pbtModerationTexts(rt *rapid.T) (texts []string, single bool) {
	single = rapid.Bool().Draw(rt, "single")
	n := 1
	if !single {
		n = rapid.IntRange(1, 4).Draw(rt, "inputs")
	}
	for i := range n {
		texts = append(texts, pbtText(rt, "text"+string(rune('a'+i))))
	}
	return texts, single
}

func pbtModerationBody(spec pbtEndpointSpec, texts []string, single bool) []byte {
	var input any = texts
	switch {
	case spec.codec == "mistral_chat_moderation" && single:
		input = []map[string]string{{"role": "user", "content": texts[0]}}
	case spec.codec == "mistral_chat_moderation":
		conversations := make([][]map[string]string, len(texts))
		for i, text := range texts {
			conversations[i] = []map[string]string{{"role": "user", "content": text}}
		}
		input = conversations
	case single:
		input = texts[0]
	}
	body, _ := json.Marshal(map[string]any{"model": spec.model, "input": input})
	return body
}

func pbtModerationConvert(rt *rapid.T, src, dst pbtEndpointSpec, body []byte) (*structure.Wire, error) {
	req, _, err := pbtCodec(rt, src.codec).DecodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, pbtWire(body))
	if err != nil {
		rt.Fatalf("decode %s request %s: %v", src.codec, body, err)
	}
	if err := req.Validate(); err != nil {
		rt.Fatalf("decoded %s request is invalid: %v", src.codec, err)
	}
	wire, _, err := pbtCodec(rt, dst.codec).EncodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: src.codec}, req)
	return wire, err
}

func TestPropertyModerationRequestWire(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		src := rapid.SampledFrom(pbtModerationSpecs).Draw(rt, "src")
		dst := rapid.SampledFrom(pbtModerationSpecs).Draw(rt, "dst")
		texts, single := pbtModerationTexts(rt)
		wire, err := pbtModerationConvert(rt, src, dst, pbtModerationBody(src, texts, single))
		if err != nil {
			rt.Fatalf("%s -> %s: %v", src.codec, dst.codec, err)
		}
		root := gjson.ParseBytes(wire.Body)
		if root.Get("inputs").Exists() {
			rt.Fatalf("%s -> %s wrote inputs: %s", src.codec, dst.codec, wire.Body)
		}
		input := root.Get("input")
		var got []string
		switch {
		case dst.codec == "mistral_chat_moderation":
			conversations := input.Array()
			if single {
				conversations = []gjson.Result{input}
			}
			for _, conversation := range conversations {
				messages := conversation.Array()
				if !conversation.IsArray() || len(messages) != 1 || messages[0].Get("role").Str != "user" || messages[0].Get("content").Type != gjson.String {
					rt.Fatalf("%s -> %s: a conversation is not one user text message: %s", src.codec, dst.codec, wire.Body)
				}
				got = append(got, messages[0].Get("content").Str)
			}
		case single:
			if input.Type != gjson.String {
				rt.Fatalf("%s -> %s: a single input must stay a string: %s", src.codec, dst.codec, wire.Body)
			}
			got = []string{input.Str}
		default:
			for _, item := range input.Array() {
				if item.Type != gjson.String {
					rt.Fatalf("%s -> %s: input items must be strings: %s", src.codec, dst.codec, wire.Body)
				}
				got = append(got, item.Str)
			}
		}
		if len(got) != len(texts) {
			rt.Fatalf("%s -> %s: %d inputs became %d: %s", src.codec, dst.codec, len(texts), len(got), wire.Body)
		}
		for i := range texts {
			if got[i] != texts[i] {
				rt.Fatalf("%s -> %s: input %d is %q, want %q", src.codec, dst.codec, i, got[i], texts[i])
			}
		}
	})
}

func TestPropertyModerationOpenAIMultimodalKept(t *testing.T) {
	openai := pbtModerationSpecs[0]
	rapid.Check(t, func(rt *rapid.T) {
		n := rapid.IntRange(1, 4).Draw(rt, "parts")
		images := 0
		parts := make([]map[string]any, 0, n)
		for i := range n {
			if rapid.Bool().Draw(rt, "image") {
				images++
				parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]string{"url": "https://example.com/lamp-" + string(rune('a'+i)) + ".png"}})
				continue
			}
			parts = append(parts, map[string]any{"type": "text", "text": pbtText(rt, "part")})
		}
		body, _ := json.Marshal(map[string]any{"model": openai.model, "input": parts})
		want, _ := json.Marshal(parts)

		wire, err := pbtModerationConvert(rt, openai, openai, body)
		if err != nil {
			rt.Fatalf("openai -> openai: %v", err)
		}
		if got := gjson.GetBytes(wire.Body, "input").Raw; !jsonEqual(got, string(want)) {
			rt.Fatalf("multimodal input changed:\n got %s\nwant %s", got, want)
		}
		for _, dst := range pbtModerationSpecs[1:] {
			wire, err := pbtModerationConvert(rt, openai, dst, body)
			var unsupported *structure.UnsupportedError
			switch {
			case images > 0 && !errors.As(err, &unsupported):
				rt.Fatalf("openai -> %s with %d images: err = %v, want conversion_unsupported", dst.codec, images, err)
			case images == 0 && err != nil:
				rt.Fatalf("openai -> %s text parts: %v", dst.codec, err)
			case images == 0 && gjson.GetBytes(wire.Body, "input").IsArray() && dst.codec == "mistral_moderation":
				rt.Fatalf("openai -> %s: text parts are one input, got %s", dst.codec, wire.Body)
			}
		}
	})
}

func TestPropertyModerationConversationContext(t *testing.T) {
	chat := pbtModerationSpecs[2]
	rapid.Check(t, func(rt *rapid.T) {
		n := rapid.IntRange(1, 3).Draw(rt, "conversations")
		contextual := rapid.IntRange(0, n-1).Draw(rt, "contextual")
		conversations := make([][]map[string]any, n)
		for i := range conversations {
			conversations[i] = []map[string]any{{"role": "user", "content": pbtText(rt, "turn")}}
			if i != contextual {
				continue
			}
			switch rapid.SampledFrom([]string{"history", "assistant", "chunks"}).Draw(rt, "kind") {
			case "history":
				conversations[i] = append(conversations[i],
					map[string]any{"role": "assistant", "content": pbtText(rt, "reply")},
					map[string]any{"role": "user", "content": pbtText(rt, "next")})
			case "assistant":
				conversations[i][0]["role"] = "assistant"
			case "chunks":
				conversations[i][0]["content"] = []map[string]string{{"type": "text", "text": "ceramic teapot"}, {"type": "text", "text": "brass lamp"}}
			}
		}
		var input any = conversations
		if n == 1 && rapid.Bool().Draw(rt, "flat") {
			input = conversations[0]
		}
		body, _ := json.Marshal(map[string]any{"model": chat.model, "input": input})
		want, _ := json.Marshal(input)

		for _, dst := range pbtModerationSpecs[:2] {
			_, err := pbtModerationConvert(rt, chat, dst, body)
			var unsupported *structure.UnsupportedError
			if !errors.As(err, &unsupported) || unsupported.Field != "input" {
				rt.Fatalf("chat -> %s: err = %v, want conversion_unsupported on input", dst.codec, err)
			}
		}
		wire, err := pbtModerationConvert(rt, chat, chat, body)
		if err != nil {
			rt.Fatalf("chat -> chat: %v", err)
		}
		if got := gjson.GetBytes(wire.Body, "input").Raw; !jsonEqual(got, string(want)) {
			rt.Fatalf("conversations changed:\n got %s\nwant %s", got, want)
		}
	})
}
