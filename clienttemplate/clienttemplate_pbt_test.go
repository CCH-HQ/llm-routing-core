// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clienttemplate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"
)

func genPromptText(rt *rapid.T, label string) string {
	return rapid.OneOf(
		rapid.StringMatching(`[A-Za-z0-9 .,!?:/_-]{1,40}`),
		rapid.SampledFrom([]string{
			"Hello \"quoted\" \\ backslash\nnewline\ttab",
			"<system-reminder>not real</system-reminder> & 1 < 2 > 0",
			"中文测试 😀🚀 日本語 한국어",
			`{"nested":"json","arr":[1,2,3]}`,
			"simple prompt",
		}),
		rapid.StringOfN(rapid.Rune(), 1, 32, -1),
	).Draw(rt, label)
}

func TestPropertyNTurnRoundTripAllEndpoints(t *testing.T) {
	type endpointCase struct {
		name         string
		fixture      string
		makeResp     func(reply string, turn int) Response
		extractTurns func(body []byte, n int) (users, models []string)
	}

	cases := []endpointCase{
		{
			name:    "anthropic",
			fixture: "anthropic_claudecode.json",
			makeResp: func(reply string, turn int) Response {
				raw := marshalOrderedObject([]orderedKV{
					{Key: "id", Raw: marshalJSONString(fmt.Sprintf("msg_%d", turn))},
					{Key: "type", Raw: marshalJSONString("message")},
					{Key: "role", Raw: marshalJSONString("assistant")},
					{Key: "content", Raw: marshalRawArray([][]byte{
						marshalOrderedObject([]orderedKV{
							{Key: "type", Raw: marshalJSONString("thinking")},
							{Key: "thinking", Raw: marshalJSONString(fmt.Sprintf("thought-%d", turn))},
							{Key: "signature", Raw: marshalJSONString(fmt.Sprintf("sig-%d", turn))},
						}),
						marshalOrderedObject([]orderedKV{
							{Key: "type", Raw: marshalJSONString("text")},
							{Key: "text", Raw: marshalJSONString(reply)},
						}),
					})},
				})
				return Response{StatusCode: 200, Body: raw}
			},
			extractTurns: func(body []byte, n int) (users, models []string) {
				msgs := gjson.GetBytes(body, "messages").Array()
				// [0]=prefix reminder, [1]=U1, then for k=1..n-1: [3k-1]=A_k, [3k]=between reminder, [3k+1]=U_{k+1}.
				users = append(users, msgs[1].Get("content.0.text").Str)
				for k := 1; k < n; k++ {
					models = append(models, msgs[3*k-1].Get("content.1.text").Str)
					users = append(users, msgs[3*k+1].Get("content.0.text").Str)
				}
				return users, models
			},
		},
		{
			name:    "responses",
			fixture: "responses_codex.json",
			makeResp: func(reply string, turn int) Response {
				raw := marshalOrderedObject([]orderedKV{
					{Key: "id", Raw: marshalJSONString(fmt.Sprintf("resp_%d", turn))},
					{Key: "object", Raw: marshalJSONString("response")},
					{Key: "status", Raw: marshalJSONString("completed")},
					{Key: "output", Raw: marshalRawArray([][]byte{
						marshalOrderedObject([]orderedKV{
							{Key: "id", Raw: marshalJSONString(fmt.Sprintf("rs_%d", turn))},
							{Key: "type", Raw: marshalJSONString("reasoning")},
							{Key: "summary", Raw: marshalRawArray([][]byte{
								marshalOrderedObject([]orderedKV{
									{Key: "type", Raw: marshalJSONString("summary_text")},
									{Key: "text", Raw: marshalJSONString(fmt.Sprintf("think-%d", turn))},
								}),
							})},
							{Key: "encrypted_content", Raw: marshalJSONString(fmt.Sprintf("enc-%d", turn))},
						}),
						marshalOrderedObject([]orderedKV{
							{Key: "id", Raw: marshalJSONString(fmt.Sprintf("msg_%d", turn))},
							{Key: "type", Raw: marshalJSONString("message")},
							{Key: "role", Raw: marshalJSONString("assistant")},
							{Key: "status", Raw: marshalJSONString("completed")},
							{Key: "content", Raw: marshalRawArray([][]byte{
								marshalOrderedObject([]orderedKV{
									{Key: "type", Raw: marshalJSONString("output_text")},
									{Key: "text", Raw: marshalJSONString(reply)},
									{Key: "annotations", Raw: []byte("[]")},
								}),
							})},
						}),
					})},
				})
				return Response{StatusCode: 200, Body: raw}
			},
			extractTurns: func(body []byte, n int) (users, models []string) {
				inp := gjson.GetBytes(body, "input").Array()
				// [0]=developer, [1]=U1, then for k=1..n-1: [3k-1]=reasoning, [3k]=assistant, [3k+1]=U_{k+1}.
				users = append(users, inp[1].Get("content.0.text").Str)
				for k := 1; k < n; k++ {
					models = append(models, inp[3*k].Get("content.0.text").Str)
					users = append(users, inp[3*k+1].Get("content.0.text").Str)
				}
				return users, models
			},
		},
		{
			name:    "chat",
			fixture: "chat_completions.json",
			makeResp: func(reply string, turn int) Response {
				raw := marshalOrderedObject([]orderedKV{
					{Key: "id", Raw: marshalJSONString(fmt.Sprintf("chat_%d", turn))},
					{Key: "choices", Raw: marshalRawArray([][]byte{
						marshalOrderedObject([]orderedKV{
							{Key: "index", Raw: []byte("0")},
							{Key: "message", Raw: marshalOrderedObject([]orderedKV{
								{Key: "role", Raw: marshalJSONString("assistant")},
								{Key: "content", Raw: marshalJSONString(reply)},
								{Key: "reasoning_content", Raw: marshalJSONString(fmt.Sprintf("r-%d", turn))},
							})},
						}),
					})},
				})
				return Response{StatusCode: 200, Body: raw}
			},
			extractTurns: func(body []byte, n int) (users, models []string) {
				msgs := gjson.GetBytes(body, "messages").Array()
				// [0]=system, [1]=U1, then [2k]=A_k, [2k+1]=U_{k+1}.
				users = append(users, msgs[1].Get("content").Str)
				for k := 1; k < n; k++ {
					models = append(models, msgs[2*k].Get("content").Str)
					users = append(users, msgs[2*k+1].Get("content").Str)
				}
				return users, models
			},
		},
		{
			name:    "gemini",
			fixture: "gemini_generate.json",
			makeResp: func(reply string, turn int) Response {
				raw := marshalOrderedObject([]orderedKV{
					{Key: "candidates", Raw: marshalRawArray([][]byte{
						marshalOrderedObject([]orderedKV{
							{Key: "index", Raw: []byte("0")},
							{Key: "content", Raw: marshalOrderedObject([]orderedKV{
								{Key: "role", Raw: marshalJSONString("model")},
								{Key: "parts", Raw: marshalRawArray([][]byte{
									marshalOrderedObject([]orderedKV{
										{Key: "text", Raw: marshalJSONString(fmt.Sprintf("th-%d", turn))},
										{Key: "thought", Raw: []byte("true")},
										{Key: "thoughtSignature", Raw: marshalJSONString(fmt.Sprintf("sig-%d", turn))},
									}),
									marshalOrderedObject([]orderedKV{
										{Key: "text", Raw: marshalJSONString(reply)},
									}),
								})},
							})},
						}),
					})},
				})
				return Response{StatusCode: 200, Body: raw}
			},
			extractTurns: func(body []byte, n int) (users, models []string) {
				cs := gjson.GetBytes(body, "contents").Array()
				users = append(users, cs[0].Get("parts.0.text").Str)
				for k := 1; k < n; k++ {
					models = append(models, cs[2*k-1].Get("parts.1.text").Str)
					users = append(users, cs[2*k].Get("parts.0.text").Str)
				}
				return users, models
			},
		},
		{
			name:    "interactions",
			fixture: "google_interactions.json",
			makeResp: func(reply string, turn int) Response {
				raw := marshalOrderedObject([]orderedKV{
					{Key: "id", Raw: marshalJSONString(fmt.Sprintf("inter_%d", turn))},
					{Key: "steps", Raw: marshalRawArray([][]byte{
						marshalOrderedObject([]orderedKV{
							{Key: "type", Raw: marshalJSONString("thought")},
							{Key: "summary", Raw: marshalRawArray([][]byte{
								marshalOrderedObject([]orderedKV{
									{Key: "type", Raw: marshalJSONString("text")},
									{Key: "text", Raw: marshalJSONString(fmt.Sprintf("sum-%d", turn))},
								}),
							})},
							{Key: "signature", Raw: marshalJSONString(fmt.Sprintf("sig-%d", turn))},
						}),
						marshalOrderedObject([]orderedKV{
							{Key: "type", Raw: marshalJSONString("model_output")},
							{Key: "content", Raw: marshalRawArray([][]byte{
								marshalOrderedObject([]orderedKV{
									{Key: "type", Raw: marshalJSONString("text")},
									{Key: "text", Raw: marshalJSONString(reply)},
								}),
							})},
						}),
					})},
				})
				return Response{StatusCode: 200, Body: raw}
			},
			extractTurns: func(body []byte, n int) (users, models []string) {
				steps := gjson.GetBytes(body, "input").Array()
				users = append(users, steps[0].Get("content.0.text").Str)
				for k := 1; k < n; k++ {
					models = append(models, steps[3*k-1].Get("content.0.text").Str)
					users = append(users, steps[3*k].Get("content.0.text").Str)
				}
				return users, models
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := loadFixture(t, tc.fixture)
			tpl, _, err := Infer(in)
			if err != nil {
				t.Fatalf("Infer(%s): %v", tc.fixture, err)
			}
			rapid.Check(t, func(rt *rapid.T) {
				turns := rapid.IntRange(1, 10).Draw(rt, "turns")
				seed := rapid.Int64().Draw(rt, "seed")
				sess := NewSession(tpl, seed)

				prompts := make([]string, turns)
				replies := make([]string, turns-1)
				history := make([][]json.RawMessage, turns-1)
				for i := 0; i < turns; i++ {
					prompts[i] = genPromptText(rt, fmt.Sprintf("p%d", i))
				}
				for i := 0; i < turns-1; i++ {
					replies[i] = genPromptText(rt, fmt.Sprintf("r%d", i))
					items, err := HistoryItems(tpl, tc.makeResp(replies[i], i+1))
					if err != nil {
						rt.Fatalf("HistoryItems turn %d: %v", i+1, err)
					}
					history[i] = items
				}

				rendered, err := Render(tpl, RenderInput{
					Prompts: prompts,
					History: history,
					Session: sess,
				})
				if err != nil {
					rt.Fatalf("Render %d turns: %v", turns, err)
				}
				if !json.Valid(rendered.Body) {
					rt.Fatalf("rendered body is invalid JSON: %s", rendered.Body)
				}
				gotUsers, gotModels := tc.extractTurns(rendered.Body, turns)
				if !equalStringSlice(gotUsers, prompts) {
					rt.Fatalf("users mismatch:\n got %#v\nwant %#v", gotUsers, prompts)
				}
				if !equalStringSlice(gotModels, replies) {
					rt.Fatalf("models mismatch:\n got %#v\nwant %#v", gotModels, replies)
				}
			})
		})
	}
}

func TestPropertyUntouchedRawBytesPreserved(t *testing.T) {
	// Include deliberately quirky formatting, non-canonical numeric literals
	// (0.25000, 1e+2), custom indentation, and preserved key order outside dynamic slots.
	const untouchedHead = "{\n  \"custom_preamble\" :  { \"z_key\" : 0.25000 , \"a_key\" : [ 1e+2 ,  false ] } ,\n  \"model\": "
	const untouchedMid = " ,\n  \"tools\" : [\n    { \"name\" : \"bash\" , \"description\" : \"run <shell> & check\" }\n  ] ,\n  \"messages\": "
	const untouchedTail = " ,\n  \"trailing_fixed\" : { \"keep_spaces\" :   true  }\n}"

	body1 := untouchedHead + `"claude-sonnet-4-5"` + untouchedMid + `[{"role":"user","content":[{"type":"text","text":"REC-P1","cache_control":{"type":"ephemeral"}}]}]` + untouchedTail
	body2 := untouchedHead + `"claude-sonnet-4-5"` + untouchedMid + `[{"role":"user","content":[{"type":"text","text":"REC-P1"}]},{"role":"assistant","content":[{"type":"text","text":"REC-R1"}]},{"role":"user","content":[{"type":"text","text":"REC-P2","cache_control":{"type":"ephemeral"}}]}]` + untouchedTail

	in := InferInput{
		Prompt1: "REC-P1",
		Prompt2: "REC-P2",
		Exchanges: []Exchange{
			{
				EndpointID: EndpointAnthropicMessages,
				Method:     "POST",
				Path:       "/v1/messages",
				Body:       []byte(body1),
				Response:   Response{StatusCode: 200, Body: []byte(`{"id":"m1","role":"assistant","content":[{"type":"text","text":"REC-R1"}]}`)},
			},
			{
				EndpointID: EndpointAnthropicMessages,
				Method:     "POST",
				Path:       "/v1/messages",
				Body:       []byte(body2),
				Response:   Response{StatusCode: 200, Body: []byte(`{"id":"m2","role":"assistant","content":[{"type":"text","text":"REC-R2"}]}`)},
			},
		},
	}

	tpl, _, err := Infer(in)
	if err != nil {
		t.Fatalf("Infer: %v", err)
	}

	rapid.Check(t, func(rt *rapid.T) {
		turns := rapid.IntRange(1, 10).Draw(rt, "turns")
		model := rapid.SampledFrom([]string{"", "claude-sonnet-4-5", "claude-opus-4-6", "custom-model-v9"}).Draw(rt, "model")
		prompts := make([]string, turns)
		history := make([][]json.RawMessage, turns-1)
		for i := 0; i < turns; i++ {
			prompts[i] = genPromptText(rt, fmt.Sprintf("p%d", i))
		}
		for i := 0; i < turns-1; i++ {
			reply := genPromptText(rt, fmt.Sprintf("r%d", i))
			resp := Response{StatusCode: 200, Body: marshalOrderedObject([]orderedKV{
				{Key: "role", Raw: marshalJSONString("assistant")},
				{Key: "content", Raw: marshalRawArray([][]byte{
					marshalOrderedObject([]orderedKV{
						{Key: "type", Raw: marshalJSONString("text")},
						{Key: "text", Raw: marshalJSONString(reply)},
					}),
				})},
			})}
			items, err := HistoryItems(tpl, resp)
			if err != nil {
				rt.Fatalf("HistoryItems: %v", err)
			}
			history[i] = items
		}

		rendered, err := Render(tpl, RenderInput{
			Model:   model,
			Prompts: prompts,
			History: history,
		})
		if err != nil {
			rt.Fatalf("Render: %v", err)
		}
		// Every single untouched raw byte segment must survive byte-for-byte!
		if !bytes.HasPrefix(rendered.Body, []byte(untouchedHead)) {
			rt.Fatalf("untouched head mutated in %s", rendered.Body)
		}
		if !bytes.Contains(rendered.Body, []byte(untouchedMid)) {
			rt.Fatalf("untouched middle mutated in %s", rendered.Body)
		}
		if !bytes.HasSuffix(rendered.Body, []byte(untouchedTail)) {
			rt.Fatalf("untouched tail mutated in %s", rendered.Body)
		}
		// Verify 10-turn cache_control is ONLY on the final user message!
		msgs := gjson.GetBytes(rendered.Body, "messages").Array()
		for i, m := range msgs {
			hasCC := m.Get("content.0.cache_control").Exists()
			wantCC := i == len(msgs)-1
			if hasCC != wantCC {
				rt.Fatalf("turn %d msg %d cache_control=%v want %v", turns, i, hasCC, wantCC)
			}
		}
	})
}

func TestPropertySingleDeliveryPreservesOrderAndUntouchedBytes(t *testing.T) {
	in := loadFixture(t, "anthropic_claudecode.json")
	tpl, _, err := Infer(in)
	if err != nil {
		t.Fatalf("Infer: %v", err)
	}
	rapid.Check(t, func(rt *rapid.T) {
		n := rapid.IntRange(1, 8).Draw(rt, "n")
		prompts := make([]string, n)
		for i := 0; i < n; i++ {
			prompts[i] = genPromptText(rt, fmt.Sprintf("sp%d", i))
		}
		rendered, err := Render(tpl, RenderInput{
			Prompts:  prompts,
			Delivery: DeliverySingle,
			Seed:     rapid.Int64().Draw(rt, "seed"),
		})
		if err != nil {
			rt.Fatalf("Render single: %v", err)
		}
		blocks := gjson.GetBytes(rendered.Body, "messages.1.content").Array()
		if len(blocks) != n {
			rt.Fatalf("got %d blocks, want %d", len(blocks), n)
		}
		for i, blk := range blocks {
			if blk.Get("text").Str != prompts[i] {
				rt.Fatalf("block %d text=%q want %q", i, blk.Get("text").Str, prompts[i])
			}
		}
		if !bytes.Contains(rendered.Body, []byte(`"temperature": 1.00,`)) {
			rt.Fatalf("untouched temperature literal mutated")
		}
	})
}

func TestPropertyIdentityEqualityAndSessionScoping(t *testing.T) {
	in := loadFixture(t, "responses_codex.json")
	tpl, _, err := Infer(in)
	if err != nil {
		t.Fatalf("Infer: %v", err)
	}
	rapid.Check(t, func(rt *rapid.T) {
		seedA := rapid.Int64().Draw(rt, "seedA")
		seedB := rapid.Int64().Draw(rt, "seedB")
		sessA := NewSession(tpl, seedA)
		sessB := NewSession(tpl, seedB)

		r1A, err := Render(tpl, RenderInput{Prompts: []string{"p1"}, Session: sessA})
		if err != nil {
			rt.Fatalf("Render 1A: %v", err)
		}
		h1, err := HistoryItems(tpl, Response{StatusCode: 200, Body: []byte(`{"id":"r1","output":[{"id":"m1","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"ok","annotations":[]}]}]}`)})
		if err != nil {
			rt.Fatalf("HistoryItems: %v", err)
		}
		r2A, err := Render(tpl, RenderInput{Prompts: []string{"p1", "p2"}, History: [][]json.RawMessage{h1}, Session: sessA})
		if err != nil {
			rt.Fatalf("Render 2A: %v", err)
		}
		r1B, err := Render(tpl, RenderInput{Prompts: []string{"p1"}, Session: sessB})
		if err != nil {
			rt.Fatalf("Render 1B: %v", err)
		}

		sid1A := headerValues(r1A.Headers, "Session-Id")[0]
		sid2A := headerValues(r2A.Headers, "Session-Id")[0]
		sid1B := headerValues(r1B.Headers, "Session-Id")[0]

		// Within the same session: Session-Id == prompt_cache_key across turns and composite window prefix matches.
		if sid1A != sid2A || sid1A != gjson.GetBytes(r1A.Body, "prompt_cache_key").Str || sid2A != gjson.GetBytes(r2A.Body, "prompt_cache_key").Str {
			rt.Fatalf("session ID equality violated within session")
		}
		if headerValues(r1A.Headers, "X-Codex-Window-Id")[0] != sid1A+":0" || headerValues(r2A.Headers, "X-Codex-Window-Id")[0] != sid2A+":1" {
			rt.Fatalf("composite window ID violated")
		}
		// Across distinct seeds: session IDs differ.
		if seedA != seedB && sid1A == sid1B {
			rt.Fatalf("distinct seeds %d and %d produced same session ID %q", seedA, seedB, sid1A)
		}
		// Per-request IDs differ across turns within the same session.
		if headerValues(r1A.Headers, "X-Client-Request-Id")[0] == headerValues(r2A.Headers, "X-Client-Request-Id")[0] {
			rt.Fatalf("request ID did not rotate between turn 1 and turn 2")
		}
	})
}
