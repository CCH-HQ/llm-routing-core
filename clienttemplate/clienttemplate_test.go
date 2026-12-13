// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clienttemplate

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/clienttemplate/derive"
)

type fixtureFile struct {
	Prompt1   string            `json:"prompt1"`
	Prompt2   string            `json:"prompt2"`
	Exchanges []fixtureExchange `json:"exchanges"`
}

type fixtureExchange struct {
	EndpointID string          `json:"endpointId"`
	Method     string          `json:"method"`
	Path       string          `json:"path"`
	Query      string          `json:"query,omitempty"`
	Headers    []HeaderField   `json:"headers"`
	Body       string          `json:"body"`
	Response   fixtureResponse `json:"response"`
}

type fixtureResponse struct {
	StatusCode  int           `json:"statusCode"`
	ContentType string        `json:"contentType,omitempty"`
	Headers     []HeaderField `json:"headers,omitempty"`
	Body        string        `json:"body,omitempty"`
	Frames      string        `json:"frames,omitempty"`
}

func loadFixture(t *testing.T, name string) InferInput {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	var f fixtureFile
	require.NoError(t, json.Unmarshal(raw, &f))
	exchanges := make([]Exchange, len(f.Exchanges))
	for i, fe := range f.Exchanges {
		exchanges[i] = Exchange{
			EndpointID: fe.EndpointID,
			Method:     fe.Method,
			Path:       fe.Path,
			Query:      fe.Query,
			Headers:    fe.Headers,
			Body:       []byte(fe.Body),
			Response: Response{
				StatusCode:  fe.Response.StatusCode,
				ContentType: fe.Response.ContentType,
				Headers:     fe.Response.Headers,
				Body:        []byte(fe.Response.Body),
				Frames:      []byte(fe.Response.Frames),
			},
		}
	}
	return InferInput{
		Exchanges: exchanges,
		Prompt1:   f.Prompt1,
		Prompt2:   f.Prompt2,
	}
}

func headerValues(hs []HeaderField, name string) []string {
	var out []string
	for _, h := range hs {
		if strings.EqualFold(h.Name, name) {
			out = append(out, h.Value)
		}
	}
	return out
}

func assertTemplateJSONRoundTrip(t *testing.T, tpl *Template, in InferInput) *Template {
	t.Helper()
	b, err := json.Marshal(tpl)
	require.NoError(t, err)
	var roundTripped Template
	require.NoError(t, json.Unmarshal(b, &roundTripped))
	res, err := ReplayCheck(&roundTripped, in)
	require.NoError(t, err)
	require.True(t, res.Passed)
	require.True(t, res.Turn1ByteExact)
	require.True(t, res.Turn2JSONEqual)
	return &roundTripped
}

func TestAnthropicClaudeCodeFullPipeline(t *testing.T) {
	in := loadFixture(t, "anthropic_claudecode.json")
	tpl, rep, err := Infer(in)
	require.NoError(t, err)
	require.NotNil(t, tpl)
	require.NotNil(t, rep)
	require.NotNil(t, rep.Replay)
	require.True(t, rep.Replay.Passed)
	require.True(t, rep.Replay.Turn1ByteExact)
	require.True(t, rep.Replay.Turn2JSONEqual)

	// Auxiliary interference checks: index 1 = turn_1, index 4 = turn_2, indices 0/2/3 = auxiliary.
	require.Equal(t, 1, rep.Turn1Index)
	require.Equal(t, 4, rep.Turn2Index)
	require.Equal(t, RoleAuxiliary, rep.Exchanges[0].Role)
	require.Equal(t, "unsupported_endpoint", rep.Exchanges[0].Reason)
	require.Equal(t, RoleTurn1, rep.Exchanges[1].Role)
	require.Equal(t, RoleAuxiliary, rep.Exchanges[2].Role) // title generator
	require.Equal(t, RoleAuxiliary, rep.Exchanges[3].Role) // quota probe
	require.Equal(t, RoleTurn2, rep.Exchanges[4].Role)

	// Omitted headers reported with exact categories.
	omittedByName := map[string]string{}
	for _, oh := range rep.OmittedHeaders {
		omittedByName[strings.ToLower(oh.Name)] = oh.Category
	}
	require.Equal(t, "credential", omittedByName["x-api-key"])
	require.Equal(t, "credential", omittedByName["authorization"])
	require.Equal(t, "transport", omittedByName["host"])
	require.Equal(t, "transport", omittedByName["content-length"])
	require.Equal(t, "transport", omittedByName["accept-encoding"])
	require.Equal(t, "transport", omittedByName["connection"])
	require.Equal(t, "transport", omittedByName["x-custom-hop"])
	require.Equal(t, "proxy", omittedByName["x-forwarded-for"])
	require.Equal(t, "proxy", omittedByName["cf-ray"])
	require.Equal(t, "proxy", omittedByName["via"])
	require.Equal(t, "proxy", omittedByName["x-real-ip"])
	require.Equal(t, "gateway_internal", omittedByName["x-cch-debug"])
	require.Equal(t, "gateway_internal", omittedByName["traceparent"])

	// JSON round-trip preserves everything byte-exact.
	tpl = assertTemplateJSONRoundTrip(t, tpl, in)

	// Render 3 turns with a new model, new prompts, and a shared SessionState.
	sess := NewSession(tpl, 42)
	r1, err := Render(tpl, RenderInput{
		Model:   "claude-opus-4-6",
		Prompts: []string{"say ok"},
		Session: sess,
	})
	require.NoError(t, err)
	require.Equal(t, "POST", r1.Method)
	require.Equal(t, "/v1/messages", r1.Path)
	require.Equal(t, "beta=true", r1.Query)

	// Multi-value anthropic-beta order preserved.
	require.Equal(t, []string{"claude-code-20250219", "interleaved-thinking-2025-05-14"}, headerValues(r1.Headers, "anthropic-beta"))

	// Session ID regenerated AND identical between x-claude-code-session-id header and metadata.user_id JSON-in-string!
	hdrSess := headerValues(r1.Headers, "x-claude-code-session-id")
	require.Len(t, hdrSess, 1)
	require.NotEqual(t, "550e8400-e29b-41d4-a716-446655449999", hdrSess[0])
	userIDStr := gjson.GetBytes(r1.Body, "metadata.user_id").Str
	require.Equal(t, hdrSess[0], gjson.Get(userIDStr, "session_id").Str)
	// Untouched fields inside metadata.user_id preserved verbatim!
	require.Equal(t, "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", gjson.Get(userIDStr, "device_id").Str)
	require.Equal(t, "11111111-2222-4333-8444-555555555555", gjson.Get(userIDStr, "account_uuid").Str)

	// Claude Code billing fingerprint recomputed for "say ok" (version 2.1.258 -> "59d")!
	wantBilling := "x-anthropic-billing-header: cc_version=2.1.258." + derive.ClaudeCodeBillingFingerprint("say ok", "2.1.258") + "; cc_entrypoint=cli;"
	require.Equal(t, wantBilling, gjson.GetBytes(r1.Body, "system.0.text").Str)
	require.Equal(t, "claude-opus-4-6", gjson.GetBytes(r1.Body, "model").Str)
	// Untouched raw numeric formatting ("temperature": 1.00) preserved verbatim!
	require.True(t, bytes.Contains(r1.Body, []byte(`"temperature": 1.00,`)))

	// History items from Turn 1 & Turn 2 responses (preserving thinking + signature!).
	h1, err := HistoryItems(tpl, Response{
		StatusCode: 200,
		Body:       []byte(`{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"thinking","thinking":"step 1","signature":"sig_live_1"},{"type":"text","text":"ok 1"}]}`),
	})
	require.NoError(t, err)
	h2, err := HistoryItems(tpl, Response{
		StatusCode: 200,
		Body:       []byte(`{"id":"msg_2","type":"message","role":"assistant","content":[{"type":"thinking","thinking":"step 2","signature":"sig_live_2"},{"type":"text","text":"ok 2"}]}`),
	})
	require.NoError(t, err)

	r3, err := Render(tpl, RenderInput{
		Model:   "claude-opus-4-6",
		Prompts: []string{"say ok", "second q", "third q"},
		History: [][]json.RawMessage{h1, h2},
		Session: sess,
	})
	require.NoError(t, err)

	// Session ID unchanged across turns of the same session!
	require.Equal(t, hdrSess, headerValues(r3.Headers, "x-claude-code-session-id"))
	require.Equal(t, hdrSess[0], gjson.Get(gjson.GetBytes(r3.Body, "metadata.user_id").Str, "session_id").Str)

	// Billing fingerprint still matches Turn 1's user prompt ("say ok").
	require.Equal(t, wantBilling, gjson.GetBytes(r3.Body, "system.0.text").Str)

	// Messages layout on Turn 3:
	// [0] prefix system-reminder
	// [1] turn 1 user ("say ok", NO cache_control)
	// [2] turn 1 assistant (thinking+signature + "ok 1")
	// [3] between system-reminder
	// [4] turn 2 user ("second q", NO cache_control)
	// [5] turn 2 assistant (thinking+signature + "ok 2")
	// [6] between system-reminder
	// [7] turn 3 user ("third q", WITH cache_control!)
	msgs := gjson.GetBytes(r3.Body, "messages").Array()
	require.Len(t, msgs, 8)
	require.Equal(t, "<system-reminder>Workspace: /workspace</system-reminder>", msgs[0].Get("content.0.text").Str)
	require.Equal(t, "say ok", msgs[1].Get("content.0.text").Str)
	require.False(t, msgs[1].Get("content.0.cache_control").Exists())
	require.Equal(t, "thinking", msgs[2].Get("content.0.type").Str)
	require.Equal(t, "sig_live_1", msgs[2].Get("content.0.signature").Str)
	require.Equal(t, "ok 1", msgs[2].Get("content.1.text").Str)
	require.Equal(t, "<system-reminder>Turn reminder</system-reminder>", msgs[3].Get("content.0.text").Str)
	require.Equal(t, "second q", msgs[4].Get("content.0.text").Str)
	require.False(t, msgs[4].Get("content.0.cache_control").Exists())
	require.Equal(t, "sig_live_2", msgs[5].Get("content.0.signature").Str)
	require.Equal(t, "ok 2", msgs[5].Get("content.1.text").Str)
	require.Equal(t, "<system-reminder>Turn reminder</system-reminder>", msgs[6].Get("content.0.text").Str)
	require.Equal(t, "third q", msgs[7].Get("content.0.text").Str)
	require.Equal(t, "ephemeral", msgs[7].Get("content.0.cache_control.type").Str)

	// Single delivery repeats the innermost content block in order and places cache_control only on the last block.
	rSingle, err := Render(tpl, RenderInput{
		Prompts:  []string{"p-one", "p-two", "p-three"},
		Delivery: DeliverySingle,
		Session:  sess,
	})
	require.NoError(t, err)
	sMsgs := gjson.GetBytes(rSingle.Body, "messages").Array()
	require.Len(t, sMsgs, 2)
	sBlocks := sMsgs[1].Get("content").Array()
	require.Len(t, sBlocks, 3)
	require.Equal(t, "p-one", sBlocks[0].Get("text").Str)
	require.False(t, sBlocks[0].Get("cache_control").Exists())
	require.Equal(t, "p-two", sBlocks[1].Get("text").Str)
	require.False(t, sBlocks[1].Get("cache_control").Exists())
	require.Equal(t, "p-three", sBlocks[2].Get("text").Str)
	require.Equal(t, "ephemeral", sBlocks[2].Get("cache_control.type").Str)
}

func TestOpenAIResponsesCodexFullPipeline(t *testing.T) {
	in := loadFixture(t, "responses_codex.json")
	tpl, rep, err := Infer(in)
	require.NoError(t, err)
	require.True(t, rep.Replay.Passed)
	require.Equal(t, ModeHistory, tpl.Mode)

	tpl = assertTemplateJSONRoundTrip(t, tpl, in)

	sess := NewSession(tpl, 99)
	r1, err := Render(tpl, RenderInput{Prompts: []string{"hello 1"}, Session: sess})
	require.NoError(t, err)

	h1, err := HistoryItems(tpl, Response{
		StatusCode: 200,
		Body:       []byte(`{"id":"resp_live_1","object":"response","status":"completed","output":[{"id":"rs_live_1","type":"reasoning","summary":[{"type":"summary_text","text":"thinking"}],"encrypted_content":"enc_live_1"},{"id":"msg_live_1","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"reply 1","annotations":[]}]}]}`),
	})
	require.NoError(t, err)
	require.Len(t, h1, 2)

	r2, err := Render(tpl, RenderInput{
		Model:   "gpt-5.3-codex",
		Prompts: []string{"hello 1", "hello 2"},
		History: [][]json.RawMessage{h1},
		Session: sess,
	})
	require.NoError(t, err)

	// Session-Id == prompt_cache_key across both turns, and composite X-Codex-Window-Id == "<Session-Id>:<counter>"!
	sid1 := headerValues(r1.Headers, "Session-Id")[0]
	sid2 := headerValues(r2.Headers, "Session-Id")[0]
	require.Equal(t, sid1, sid2)
	require.NotEqual(t, "019a128b-5678-7000-8000-000000000001", sid1)
	require.Equal(t, sid1, gjson.GetBytes(r1.Body, "prompt_cache_key").Str)
	require.Equal(t, sid2, gjson.GetBytes(r2.Body, "prompt_cache_key").Str)
	require.Equal(t, sid1+":0", headerValues(r1.Headers, "X-Codex-Window-Id")[0])
	require.Equal(t, sid2+":1", headerValues(r2.Headers, "X-Codex-Window-Id")[0])

	// Per-request X-Client-Request-Id differs across turns!
	req1 := headerValues(r1.Headers, "X-Client-Request-Id")[0]
	req2 := headerValues(r2.Headers, "X-Client-Request-Id")[0]
	require.NotEqual(t, req1, req2)

	// JSON-in-header X-Codex-Turn-Metadata keeps fixed installation_id, updates turn_id (UUID v4) and turn_seq (counter)!
	meta1 := headerValues(r1.Headers, "X-Codex-Turn-Metadata")[0]
	meta2 := headerValues(r2.Headers, "X-Codex-Turn-Metadata")[0]
	require.Equal(t, "inst-fixed-01", gjson.Get(meta1, "installation_id").Str)
	require.Equal(t, "inst-fixed-01", gjson.Get(meta2, "installation_id").Str)
	require.NotEqual(t, gjson.Get(meta1, "turn_id").Str, gjson.Get(meta2, "turn_id").Str)
	require.Equal(t, int64(0), gjson.Get(meta1, "turn_seq").Int())
	require.Equal(t, int64(1), gjson.Get(meta2, "turn_seq").Int())

	// Turn 2 input contains developer + turn1 user + reasoning + assistant + turn2 user.
	require.Equal(t, "gpt-5.3-codex", gjson.GetBytes(r2.Body, "model").Str)
	inp := gjson.GetBytes(r2.Body, "input").Array()
	require.Len(t, inp, 5)
	require.Equal(t, "enc_live_1", inp[2].Get("encrypted_content").Str)
	require.Equal(t, "reply 1", inp[3].Get("content.0.text").Str)
	require.Equal(t, "hello 2", inp[4].Get("content.0.text").Str)
}

func TestOpenAIResponsesPreviousResponseIDMode(t *testing.T) {
	in := loadFixture(t, "responses_previous_id.json")
	tpl, rep, err := Infer(in)
	require.NoError(t, err)
	require.True(t, rep.Replay.Passed)
	require.Equal(t, ModeContinuation, tpl.Mode)
	require.Equal(t, "previous_response_id", tpl.ContinuationField)

	tpl = assertTemplateJSONRoundTrip(t, tpl, in)

	r1, err := Render(tpl, RenderInput{Prompts: []string{"first"}})
	require.NoError(t, err)
	require.False(t, gjson.GetBytes(r1.Body, "previous_response_id").Exists())
	require.Equal(t, "first", gjson.GetBytes(r1.Body, "input.0.content.0.text").Str)

	h1, err := HistoryItems(tpl, Response{StatusCode: 200, Body: []byte(`{"id":"resp_live_t1","output":[]}`)})
	require.NoError(t, err)
	require.Len(t, h1, 1)
	require.Equal(t, `"resp_live_t1"`, string(h1[0]))

	h2, err := HistoryItems(tpl, Response{StatusCode: 200, Body: []byte(`{"id":"resp_live_t2","output":[]}`)})
	require.NoError(t, err)

	r3, err := Render(tpl, RenderInput{
		Prompts: []string{"first", "second", "third"},
		History: [][]json.RawMessage{h1, h2},
	})
	require.NoError(t, err)
	require.Equal(t, "resp_live_t2", gjson.GetBytes(r3.Body, "previous_response_id").Str)
	require.Len(t, gjson.GetBytes(r3.Body, "input").Array(), 1)
	require.Equal(t, "third", gjson.GetBytes(r3.Body, "input.0.content.0.text").Str)
}

func TestOpenAIChatCompletionsFullPipeline(t *testing.T) {
	in := loadFixture(t, "chat_completions.json")
	tpl, rep, err := Infer(in)
	require.NoError(t, err)
	require.True(t, rep.Replay.Passed)

	tpl = assertTemplateJSONRoundTrip(t, tpl, in)

	sess := NewSession(tpl, 7)
	r1, err := Render(tpl, RenderInput{Prompts: []string{"q1"}, Session: sess})
	require.NoError(t, err)
	require.False(t, gjson.GetBytes(r1.Body, "followup_mode").Exists())
	require.Empty(t, headerValues(r1.Headers, "X-Followup-Flag"))
	require.Equal(t, int64(1), gjson.GetBytes(r1.Body, "metadata.turn_num").Int())
	require.Equal(t, "1", headerValues(r1.Headers, "X-Turn-Counter")[0])
	// Untouched raw float literal 0.20 preserved!
	require.True(t, bytes.Contains(r1.Body, []byte(`"temperature":0.20`)))

	h1, err := HistoryItems(tpl, Response{StatusCode: 200, Body: []byte(`{"choices":[{"index":0,"message":{"role":"assistant","content":"a1","reasoning_content":"r1"}}]}`)})
	require.NoError(t, err)
	h2, err := HistoryItems(tpl, Response{StatusCode: 200, Body: []byte(`{"choices":[{"index":0,"message":{"role":"assistant","content":"a2","reasoning_content":"r2"}}]}`)})
	require.NoError(t, err)

	r3, err := Render(tpl, RenderInput{
		Model:   "gpt-4.1-mini",
		Prompts: []string{"q1", "q2", "q3"},
		History: [][]json.RawMessage{h1, h2},
		Session: sess,
	})
	require.NoError(t, err)
	require.Equal(t, "gpt-4.1-mini", gjson.GetBytes(r3.Body, "model").Str)
	require.True(t, gjson.GetBytes(r3.Body, "followup_mode").Bool())
	require.Equal(t, []string{"true"}, headerValues(r3.Headers, "X-Followup-Flag"))
	// Arithmetic counters advance to turn 3!
	require.Equal(t, int64(3), gjson.GetBytes(r3.Body, "metadata.turn_num").Int())
	require.Equal(t, "3", headerValues(r3.Headers, "X-Turn-Counter")[0])
	// Session ULID preserved across turns!
	require.Equal(t, headerValues(r1.Headers, "X-Session-Id"), headerValues(r3.Headers, "X-Session-Id"))
	// Timestamps refreshed per turn!
	require.NotEqual(t, headerValues(r1.Headers, "X-Client-Timestamp")[0], headerValues(r3.Headers, "X-Client-Timestamp")[0])
	require.NotEqual(t, gjson.GetBytes(r1.Body, "metadata.client_ts").Int(), gjson.GetBytes(r3.Body, "metadata.client_ts").Int())

	// Single delivery repeats the user message entry (because content is a string, not an array!).
	rSingle, err := Render(tpl, RenderInput{Prompts: []string{"one", "two"}, Delivery: DeliverySingle, Session: sess})
	require.NoError(t, err)
	msgs := gjson.GetBytes(rSingle.Body, "messages").Array()
	require.Len(t, msgs, 3)
	require.Equal(t, "system", msgs[0].Get("role").Str)
	require.Equal(t, "one", msgs[1].Get("content").Str)
	require.Equal(t, "two", msgs[2].Get("content").Str)
}

func TestGeminiGenerateContentFullPipeline(t *testing.T) {
	in := loadFixture(t, "gemini_generate.json")
	tpl, rep, err := Infer(in)
	require.NoError(t, err)
	require.True(t, rep.Replay.Passed)
	require.Equal(t, "path", tpl.Model.Location)
	require.Equal(t, "gemini-2.5-pro", tpl.Model.RecordedModel)

	tpl = assertTemplateJSONRoundTrip(t, tpl, in)

	h1, err := HistoryItems(tpl, Response{
		StatusCode: 200,
		Body:       []byte(`{"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"thought 1","thought":true,"thoughtSignature":"sig_g1"},{"text":"answer 1"}]}}]}`),
	})
	require.NoError(t, err)

	r2, err := Render(tpl, RenderInput{
		Model:   "gemini-2.5-flash",
		Prompts: []string{"ask 1", "ask 2"},
		History: [][]json.RawMessage{h1},
	})
	require.NoError(t, err)
	require.Equal(t, "/v1beta/models/gemini-2.5-flash:streamGenerateContent", r2.Path)
	require.Equal(t, "alt=sse", r2.Query)
	contents := gjson.GetBytes(r2.Body, "contents").Array()
	require.Len(t, contents, 3)
	require.Equal(t, "ask 1", contents[0].Get("parts.0.text").Str)
	require.Equal(t, "sig_g1", contents[1].Get("parts.0.thoughtSignature").Str)
	require.True(t, contents[1].Get("parts.0.thought").Bool())
	require.Equal(t, "answer 1", contents[1].Get("parts.1.text").Str)
	require.Equal(t, "ask 2", contents[2].Get("parts.0.text").Str)

	// Single delivery repeats the parts element!
	rSingle, err := Render(tpl, RenderInput{Model: "gemini-2.5-flash", Prompts: []string{"p1", "p2", "p3"}, Delivery: DeliverySingle})
	require.NoError(t, err)
	require.Equal(t, "/v1beta/models/gemini-2.5-flash:streamGenerateContent", rSingle.Path)
	parts := gjson.GetBytes(rSingle.Body, "contents.0.parts").Array()
	require.Len(t, parts, 3)
	require.Equal(t, "p1", parts[0].Get("text").Str)
	require.Equal(t, "p2", parts[1].Get("text").Str)
	require.Equal(t, "p3", parts[2].Get("text").Str)
}

func TestGoogleInteractionsFullPipelineAndContinuation(t *testing.T) {
	in := loadFixture(t, "google_interactions.json")
	tpl, rep, err := Infer(in)
	require.NoError(t, err)
	require.True(t, rep.Replay.Passed)

	tpl = assertTemplateJSONRoundTrip(t, tpl, in)

	h1, err := HistoryItems(tpl, Response{
		StatusCode: 200,
		Body:       []byte(`{"id":"inter_live_1","steps":[{"type":"thought","summary":[{"type":"text","text":"thinking"}],"signature":"sig_live"},{"type":"model_output","content":[{"type":"text","text":"ans 1"}]}]}`),
	})
	require.NoError(t, err)
	require.Len(t, h1, 2)

	r2, err := Render(tpl, RenderInput{
		Model:   "gemini-3-pro",
		Prompts: []string{"u1", "u2"},
		History: [][]json.RawMessage{h1},
	})
	require.NoError(t, err)
	require.Equal(t, "gemini-3-pro", gjson.GetBytes(r2.Body, "model").Str)
	steps := gjson.GetBytes(r2.Body, "input").Array()
	require.Len(t, steps, 4)
	require.Equal(t, "sig_live", steps[1].Get("signature").Str)
	require.Equal(t, "ans 1", steps[2].Get("content.0.text").Str)
	require.Equal(t, "u2", steps[3].Get("content.0.text").Str)

	// Also test Google Interactions in previous_interaction_id mode with plain string input!
	contIn := InferInput{
		Prompt1: "P1-INTER",
		Prompt2: "P2-INTER",
		Exchanges: []Exchange{
			{
				EndpointID: EndpointGoogleInteractions,
				Method:     "POST",
				Path:       "/v1beta/interactions",
				Headers:    []HeaderField{{Name: "Content-Type", Value: "application/json"}},
				Body:       []byte(`{"model":"gemini-2.5-pro","input":"P1-INTER"}`),
				Response:   Response{StatusCode: 200, Body: []byte(`{"id":"inter_chain_1","steps":[{"type":"model_output","content":[{"type":"text","text":"R1"}]}]}`)},
			},
			{
				EndpointID: EndpointGoogleInteractions,
				Method:     "POST",
				Path:       "/v1beta/interactions",
				Headers:    []HeaderField{{Name: "Content-Type", Value: "application/json"}},
				Body:       []byte(`{"model":"gemini-2.5-pro","previous_interaction_id":"inter_chain_1","input":"P2-INTER"}`),
				Response:   Response{StatusCode: 200, Body: []byte(`{"id":"inter_chain_2","steps":[{"type":"model_output","content":[{"type":"text","text":"R2"}]}]}`)},
			},
		},
	}
	ctpl, crep, err := Infer(contIn)
	require.NoError(t, err)
	require.True(t, crep.Replay.Passed)
	require.Equal(t, ModeContinuation, ctpl.Mode)
	require.Equal(t, "previous_interaction_id", ctpl.ContinuationField)

	ch1, err := HistoryItems(ctpl, Response{StatusCode: 200, Body: []byte(`{"id":"inter_new_1"}`)})
	require.NoError(t, err)
	cr2, err := Render(ctpl, RenderInput{Prompts: []string{"hi", "there"}, History: [][]json.RawMessage{ch1}})
	require.NoError(t, err)
	require.Equal(t, "inter_new_1", gjson.GetBytes(cr2.Body, "previous_interaction_id").Str)
	require.Equal(t, "there", gjson.GetBytes(cr2.Body, "input").Str)
}

func TestTurnFormTransitionsAndDecorations(t *testing.T) {
	t.Run("string_to_blocks_transition", func(t *testing.T) {
		in := InferInput{
			Prompt1: "PROMPT-A",
			Prompt2: "PROMPT-B",
			Exchanges: []Exchange{
				{
					EndpointID: EndpointAnthropicMessages,
					Method:     "POST",
					Path:       "/v1/messages",
					Body:       []byte(`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"PROMPT-A"}]}`),
					Response:   Response{StatusCode: 200, Body: []byte(`{"id":"m1","role":"assistant","content":[{"type":"text","text":"R1"}]}`)},
				},
				{
					EndpointID: EndpointAnthropicMessages,
					Method:     "POST",
					Path:       "/v1/messages",
					Body:       []byte(`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":[{"type":"text","text":"PROMPT-A"}]},{"role":"assistant","content":"R1"},{"role":"user","content":"PROMPT-B"}]}`),
					Response:   Response{StatusCode: 200, Body: []byte(`{"id":"m2","role":"assistant","content":[{"type":"text","text":"R2"}]}`)},
				},
			},
		}
		tpl, rep, err := Infer(in)
		require.NoError(t, err)
		require.True(t, rep.Replay.Passed)

		h1, err := HistoryItems(tpl, Response{StatusCode: 200, Body: []byte(`{"role":"assistant","content":[{"type":"text","text":"ans1"}]}`)})
		require.NoError(t, err)
		h2, err := HistoryItems(tpl, Response{StatusCode: 200, Body: []byte(`{"role":"assistant","content":[{"type":"text","text":"ans2"}]}`)})
		require.NoError(t, err)

		r3, err := Render(tpl, RenderInput{Prompts: []string{"u1", "u2", "u3"}, History: [][]json.RawMessage{h1, h2}})
		require.NoError(t, err)
		// Turn 1 & Turn 2 history are block arrays, Turn 3 current is plain string!
		require.Equal(t, "u1", gjson.GetBytes(r3.Body, "messages.0.content.0.text").Str)
		require.Equal(t, "ans1", gjson.GetBytes(r3.Body, "messages.1.content").Str)
		require.Equal(t, "u2", gjson.GetBytes(r3.Body, "messages.2.content.0.text").Str)
		require.Equal(t, "ans2", gjson.GetBytes(r3.Body, "messages.3.content").Str)
		require.Equal(t, "u3", gjson.GetBytes(r3.Body, "messages.4.content").Str)
	})

	t.Run("constant_block_removed_in_history", func(t *testing.T) {
		in := InferInput{
			Prompt1: "P1-REM",
			Prompt2: "P2-REM",
			Exchanges: []Exchange{
				{
					EndpointID: EndpointAnthropicMessages,
					Method:     "POST",
					Path:       "/v1/messages",
					Body:       []byte(`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":[{"type":"text","text":"<ephemeral-hint/>"},{"type":"text","text":"P1-REM"}]}]}`),
					Response:   Response{StatusCode: 200, Body: []byte(`{"id":"m1","role":"assistant","content":[{"type":"text","text":"R1"}]}`)},
				},
				{
					EndpointID: EndpointAnthropicMessages,
					Method:     "POST",
					Path:       "/v1/messages",
					Body:       []byte(`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":[{"type":"text","text":"P1-REM"}]},{"role":"assistant","content":[{"type":"text","text":"R1"}]},{"role":"user","content":[{"type":"text","text":"<ephemeral-hint/>"},{"type":"text","text":"P2-REM"}]}]}`),
					Response:   Response{StatusCode: 200, Body: []byte(`{"id":"m2","role":"assistant","content":[{"type":"text","text":"R2"}]}`)},
				},
			},
		}
		tpl, _, err := Infer(in)
		require.NoError(t, err)
		h1, _ := HistoryItems(tpl, Response{StatusCode: 200, Body: []byte(`{"role":"assistant","content":[{"type":"text","text":"A1"}]}`)})
		h2, _ := HistoryItems(tpl, Response{StatusCode: 200, Body: []byte(`{"role":"assistant","content":[{"type":"text","text":"A2"}]}`)})
		r3, err := Render(tpl, RenderInput{Prompts: []string{"x1", "x2", "x3"}, History: [][]json.RawMessage{h1, h2}})
		require.NoError(t, err)
		// Turn 1 & Turn 2 history dropped <ephemeral-hint/>; Turn 3 current keeps it!
		require.Len(t, gjson.GetBytes(r3.Body, "messages.0.content").Array(), 1)
		require.Len(t, gjson.GetBytes(r3.Body, "messages.2.content").Array(), 1)
		require.Equal(t, "x2", gjson.GetBytes(r3.Body, "messages.2.content.0.text").Str)
		require.Len(t, gjson.GetBytes(r3.Body, "messages.4.content").Array(), 2)
		require.Equal(t, "<ephemeral-hint/>", gjson.GetBytes(r3.Body, "messages.4.content.0.text").Str)
		require.Equal(t, "x3", gjson.GetBytes(r3.Body, "messages.4.content.1.text").Str)
	})

	t.Run("fixed_plus_sliding_cache_control_and_metadata_prompt", func(t *testing.T) {
		in := InferInput{
			Prompt1: "META-P1",
			Prompt2: "META-P2",
			Exchanges: []Exchange{
				{
					EndpointID: EndpointAnthropicMessages,
					Method:     "POST",
					Path:       "/v1/messages",
					Body:       []byte(`{"model":"claude-sonnet-4-5","metadata":{"preview":"Q: META-P1!","shared_ref":"abcdef0123456789abcdef0123456789"},"extra_tag":"abcdef0123456789abcdef0123456789","messages":[{"role":"user","content":[{"type":"text","text":"pinned","cache_control":{"type":"ephemeral"}}]},{"role":"user","content":[{"type":"text","text":"prefix META-P1 suffix","cache_control":{"type":"ephemeral"}}]}]}`),
					Response:   Response{StatusCode: 200, Body: []byte(`{"id":"m1","role":"assistant","content":[{"type":"thinking","thinking":"dropped thought","signature":"sig"},{"type":"text","text":"R1"}]}`)},
				},
				{
					EndpointID: EndpointAnthropicMessages,
					Method:     "POST",
					Path:       "/v1/messages",
					Body:       []byte(`{"model":"claude-sonnet-4-5","metadata":{"preview":"Q: META-P2!","shared_ref":"abcdef0123456789abcdef0123456789"},"extra_tag":"abcdef0123456789abcdef0123456789","messages":[{"role":"user","content":[{"type":"text","text":"pinned","cache_control":{"type":"ephemeral"}}]},{"role":"user","content":[{"type":"text","text":"prefix META-P1 suffix"}]},{"role":"assistant","content":[{"type":"text","text":"R1"}]},{"role":"user","content":[{"type":"text","text":"prefix META-P2 suffix","cache_control":{"type":"ephemeral"}}]}]}`),
					Response:   Response{StatusCode: 200, Body: []byte(`{"id":"m2","role":"assistant","content":[{"type":"text","text":"R2"}]}`)},
				},
			},
		}
		tpl, rep, err := Infer(in)
		require.NoError(t, err)
		require.True(t, rep.Replay.Passed)

		// Verify thinking block is DROPPED by HistoryItems because Turn 2 omitted it!
		h1, err := HistoryItems(tpl, Response{StatusCode: 200, Body: []byte(`{"role":"assistant","content":[{"type":"thinking","thinking":"should drop","signature":"s"},{"type":"text","text":"live1"}]}`)})
		require.NoError(t, err)
		require.Len(t, gjson.GetBytes(h1[0], "content").Array(), 1)
		require.Equal(t, "live1", gjson.GetBytes(h1[0], "content.0.text").Str)

		sess := NewSession(tpl, 123)
		r2, err := Render(tpl, RenderInput{Prompts: []string{"one", "two"}, History: [][]json.RawMessage{h1}, Session: sess})
		require.NoError(t, err)
		// Surrounding prefix/suffix text preserved on both conversation entry and metadata!
		require.Equal(t, "Q: two!", gjson.GetBytes(r2.Body, "metadata.preview").Str)
		require.Equal(t, "prefix one suffix", gjson.GetBytes(r2.Body, "messages.1.content.0.text").Str)
		require.Equal(t, "prefix two suffix", gjson.GetBytes(r2.Body, "messages.3.content.0.text").Str)
		// Fixed cache_control stays on messages[0], sliding cache_control on messages[3]!
		require.True(t, gjson.GetBytes(r2.Body, "messages.0.content.0.cache_control").Exists())
		require.False(t, gjson.GetBytes(r2.Body, "messages.1.content.0.cache_control").Exists())
		require.True(t, gjson.GetBytes(r2.Body, "messages.3.content.0.cache_control").Exists())
		// Repeated 32-hex ID across metadata.shared_ref and extra_tag promoted to session identity & kept equal!
		ref1 := gjson.GetBytes(r2.Body, "metadata.shared_ref").Str
		ref2 := gjson.GetBytes(r2.Body, "extra_tag").Str
		require.Equal(t, ref1, ref2)
		require.NotEqual(t, "abcdef0123456789abcdef0123456789", ref1)
		require.Len(t, ref1, 32)
	})
}

func TestErrorCodesAndJSONPointers(t *testing.T) {
	t.Run("turn_pair_not_found", func(t *testing.T) {
		in := InferInput{
			Prompt1: "P1",
			Prompt2: "P2",
			Exchanges: []Exchange{
				{
					EndpointID: EndpointOpenAIChat,
					Method:     "POST",
					Path:       "/v1/chat/completions",
					Body:       []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"P1"}]}`),
					Response:   Response{StatusCode: 200, Body: []byte(`{"choices":[{"message":{"role":"assistant","content":"R1"}}]}`)},
				},
				{
					EndpointID: EndpointOpenAIChat,
					Method:     "POST",
					Path:       "/v1/chat/completions",
					Body:       []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"unrelated"}]}`),
					Response:   Response{StatusCode: 200, Body: []byte(`{"choices":[{"message":{"role":"assistant","content":"R2"}}]}`)},
				},
			},
		}
		tpl, rep, err := Infer(in)
		require.Nil(t, tpl)
		require.NotNil(t, rep)
		var ctErr *Error
		require.True(t, errors.As(err, &ctErr))
		require.Equal(t, ErrCodeTurnPairNotFound, ctErr.Code)
		require.Len(t, rep.Exchanges, 2)
		require.Equal(t, "no_matching_turn_2_candidate", rep.Exchanges[0].Reason)
		require.Equal(t, "contains_neither_prompt", rep.Exchanges[1].Reason)
	})

	t.Run("turn_form_unexplained_with_pointer", func(t *testing.T) {
		in := InferInput{
			Prompt1: "P1",
			Prompt2: "P2",
			Exchanges: []Exchange{
				{
					EndpointID: EndpointAnthropicMessages,
					Method:     "POST",
					Path:       "/v1/messages",
					Body:       []byte(`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":[{"type":"text","text":"P1"}]}]}`),
					Response:   Response{StatusCode: 200, Body: []byte(`{"role":"assistant","content":[{"type":"text","text":"R1"}]}`)},
				},
				{
					EndpointID: EndpointAnthropicMessages,
					Method:     "POST",
					Path:       "/v1/messages",
					Body:       []byte(`{"model":"claude-sonnet-4-5","messages":[{"role":"user","unexpected_flag":true,"content":[{"type":"text","text":"P1"}]},{"role":"assistant","content":[{"type":"text","text":"R1"}]},{"role":"user","content":[{"type":"text","text":"P2"}]}]}`),
					Response:   Response{StatusCode: 200, Body: []byte(`{"role":"assistant","content":[{"type":"text","text":"R2"}]}`)},
				},
			},
		}
		_, _, err := Infer(in)
		var ctErr *Error
		require.True(t, errors.As(err, &ctErr))
		require.Equal(t, ErrCodeTurnFormUnexplained, ctErr.Code)
		require.Equal(t, "/messages/0/unexpected_flag", ctErr.Path)
	})

	t.Run("output_shape_unexplained_with_pointer", func(t *testing.T) {
		in := InferInput{
			Prompt1: "P1",
			Prompt2: "P2",
			Exchanges: []Exchange{
				{
					EndpointID: EndpointAnthropicMessages,
					Method:     "POST",
					Path:       "/v1/messages",
					Body:       []byte(`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":[{"type":"text","text":"P1"}]}]}`),
					Response:   Response{StatusCode: 200, Body: []byte(`{"role":"assistant","content":[{"type":"text","text":"R1"}]}`)},
				},
				{
					EndpointID: EndpointAnthropicMessages,
					Method:     "POST",
					Path:       "/v1/messages",
					Body:       []byte(`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":[{"type":"text","text":"P1"}]},{"role":"assistant","content":[{"type":"text","text":"R1","client_secret_hash":"unexplained"}]},{"role":"user","content":[{"type":"text","text":"P2"}]}]}`),
					Response:   Response{StatusCode: 200, Body: []byte(`{"role":"assistant","content":[{"type":"text","text":"R2"}]}`)},
				},
			},
		}
		_, _, err := Infer(in)
		var ctErr *Error
		require.True(t, errors.As(err, &ctErr))
		require.Equal(t, ErrCodeOutputShapeUnexplained, ctErr.Code)
		require.Equal(t, "/messages/1/content/0/client_secret_hash", ctErr.Path)
	})

	t.Run("replay_mismatch_with_first_diff_pointer", func(t *testing.T) {
		in := loadFixture(t, "chat_completions.json")
		tpl, _, err := Infer(in)
		require.NoError(t, err)

		// Tamper with Turn 2's recorded body in the template so Turn 2 JSON value diverges at /followup_mode!
		tampered := *tpl
		tampered.Turn2Body = strings.Replace(tampered.Turn2Body, `"followup_mode":true`, `"followup_mode":false`, 1)
		res, err := ReplayCheck(&tampered, in)
		var ctErr *Error
		require.True(t, errors.As(err, &ctErr))
		require.Equal(t, ErrCodeReplayMismatch, ctErr.Code)
		require.Equal(t, "/followup_mode", ctErr.Path)
		require.False(t, res.Passed)
		require.True(t, res.Turn1ByteExact)
		require.False(t, res.Turn2JSONEqual)
		require.Equal(t, "/followup_mode", res.FirstDiffPath)

		// Tamper with Turn 1 whitespace so Turn 1 fails byte-exact check even though JSON values match!
		tampered1 := *tpl
		tampered1.Turn1Body = strings.Replace(tampered1.Turn1Body, `"temperature":0.20`, `"temperature": 0.20`, 1)
		res1, err := ReplayCheck(&tampered1, in)
		require.True(t, errors.As(err, &ctErr))
		require.Equal(t, ErrCodeReplayMismatch, ctErr.Code)
		require.False(t, res1.Turn1ByteExact)
		require.False(t, res1.Passed)
	})
}

func TestIdentityFormatsGroupingAndTurnPresence(t *testing.T) {
	in := InferInput{
		Prompt1: "Line1\n\"Quoted\" P1",
		Prompt2: "Line1\n\"Quoted\" P2",
		Exchanges: []Exchange{
			{
				EndpointID: EndpointOpenAIChat,
				Method:     "POST",
				Path:       "/v1/chat/completions",
				Headers: []HeaderField{
					{Name: "Content-Type", Value: "application/json"},
					{Name: "X-Shared-Req-Id", Value: "550e8400-e29b-41d4-a716-446655440010"},
					{Name: "X-Hex-Nonce", Value: "deadbeef01234567"},
					{Name: "X-B64-Nonce", Value: "AbCdEf0123456789_-Xy"},
					{Name: "X-Prefixed-Id", Value: "req_01a2B3c4D5e6"},
					{Name: "X-Unix-Ms", Value: "1763805600123"},
					{Name: "X-Turn1-Only-Hdr", Value: "first-only"},
					{Name: "X-Variant-Hdr", Value: "initial-phase"},
					{Name: "X-Claude-Code-Session-Id", Value: "12345678-1234-4123-8123-1234567890ab"},
				},
				Body:     []byte(`{"model":"gpt-4.1","turn1_only":"alpha","variant_mode":"cold","req_mirror":"550e8400-e29b-41d4-a716-446655440010","legacy_uid":"user_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef_account_aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee_session_12345678-1234-4123-8123-1234567890ab","nested":"{\"wrap\":\"{\\\"inner_turn\\\":\\\"019a128b-5678-7000-8000-000000000010\\\"}\"}","messages":[{"role":"user","content":"Line1\n\"Quoted\" P1"}]}`),
				Response: Response{StatusCode: 200, Body: []byte(`{"choices":[{"index":0,"message":{"role":"assistant","content":"R1"}}]}`)},
			},
			{
				EndpointID: EndpointOpenAIChat,
				Method:     "POST",
				Path:       "/v1/chat/completions",
				Headers: []HeaderField{
					{Name: "Content-Type", Value: "application/json"},
					{Name: "X-Shared-Req-Id", Value: "550e8400-e29b-41d4-a716-446655440011"},
					{Name: "X-Hex-Nonce", Value: "cafebabe89abcdef"},
					{Name: "X-B64-Nonce", Value: "ZyXwVu9876543210_-Ab"},
					{Name: "X-Prefixed-Id", Value: "req_99z8Y7x6W5v4"},
					{Name: "X-Unix-Ms", Value: "1763805605456"},
					{Name: "X-Variant-Hdr", Value: "warm-phase"},
					{Name: "X-Turn2-Only-Hdr", Value: "second-plus"},
					{Name: "X-Claude-Code-Session-Id", Value: "12345678-1234-4123-8123-1234567890ab"},
				},
				Body:     []byte(`{"model":"gpt-4.1","turn2_only":"beta","variant_mode":"warm","req_mirror":"550e8400-e29b-41d4-a716-446655440011","legacy_uid":"user_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef_account_aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee_session_12345678-1234-4123-8123-1234567890ab","nested":"{\"wrap\":\"{\\\"inner_turn\\\":\\\"019a128b-5678-7000-8000-000000000011\\\"}\"}","messages":[{"role":"user","content":"Line1\n\"Quoted\" P1"},{"role":"assistant","content":"R1"},{"role":"user","content":"Line1\n\"Quoted\" P2"}]}`),
				Response: Response{StatusCode: 200, Body: []byte(`{"choices":[{"index":0,"message":{"role":"assistant","content":"R2"}}]}`)},
			},
		},
	}

	tpl, rep, err := Infer(in)
	require.NoError(t, err)
	require.True(t, rep.Replay.Passed)

	sess := NewSession(tpl, 555)
	r1, err := Render(tpl, RenderInput{Prompts: []string{"hello"}, Session: sess})
	require.NoError(t, err)
	h1, err := HistoryItems(tpl, Response{StatusCode: 200, Body: []byte(`{"choices":[{"index":0,"message":{"role":"assistant","content":"world"}}]}`)})
	require.NoError(t, err)
	r2, err := Render(tpl, RenderInput{Prompts: []string{"hello", "again"}, History: [][]json.RawMessage{h1}, Session: sess})
	require.NoError(t, err)

	// Grouped request-scoped IDs stay equal within Turn 1, equal within Turn 2, and differ across turns!
	hdrReq1 := headerValues(r1.Headers, "X-Shared-Req-Id")[0]
	bodyReq1 := gjson.GetBytes(r1.Body, "req_mirror").Str
	require.Equal(t, hdrReq1, bodyReq1)
	hdrReq2 := headerValues(r2.Headers, "X-Shared-Req-Id")[0]
	bodyReq2 := gjson.GetBytes(r2.Body, "req_mirror").Str
	require.Equal(t, hdrReq2, bodyReq2)
	require.NotEqual(t, hdrReq1, hdrReq2)

	// Hex, base64url, prefixed, unix_ms regenerated with exact shapes and differ between turns!
	require.Len(t, headerValues(r1.Headers, "X-Hex-Nonce")[0], 16)
	require.NotEqual(t, headerValues(r1.Headers, "X-Hex-Nonce")[0], headerValues(r2.Headers, "X-Hex-Nonce")[0])
	require.Len(t, headerValues(r1.Headers, "X-B64-Nonce")[0], 20)
	require.NotEqual(t, headerValues(r1.Headers, "X-B64-Nonce")[0], headerValues(r2.Headers, "X-B64-Nonce")[0])
	require.True(t, strings.HasPrefix(headerValues(r1.Headers, "X-Prefixed-Id")[0], "req_"))
	require.True(t, strings.HasPrefix(headerValues(r2.Headers, "X-Prefixed-Id")[0], "req_"))
	require.NotEqual(t, headerValues(r1.Headers, "X-Prefixed-Id")[0], headerValues(r2.Headers, "X-Prefixed-Id")[0])
	require.NotEqual(t, headerValues(r1.Headers, "X-Unix-Ms")[0], headerValues(r2.Headers, "X-Unix-Ms")[0])

	// Turn-only and turn-variant fields in both body and headers!
	require.Equal(t, "alpha", gjson.GetBytes(r1.Body, "turn1_only").Str)
	require.False(t, gjson.GetBytes(r1.Body, "turn2_only").Exists())
	require.False(t, gjson.GetBytes(r2.Body, "turn1_only").Exists())
	require.Equal(t, "beta", gjson.GetBytes(r2.Body, "turn2_only").Str)
	require.Equal(t, "cold", gjson.GetBytes(r1.Body, "variant_mode").Str)
	require.Equal(t, "warm", gjson.GetBytes(r2.Body, "variant_mode").Str)
	require.Equal(t, []string{"first-only"}, headerValues(r1.Headers, "X-Turn1-Only-Hdr"))
	require.Empty(t, headerValues(r2.Headers, "X-Turn1-Only-Hdr"))
	require.Empty(t, headerValues(r1.Headers, "X-Turn2-Only-Hdr"))
	require.Equal(t, []string{"second-plus"}, headerValues(r2.Headers, "X-Turn2-Only-Hdr"))
	require.Equal(t, []string{"initial-phase"}, headerValues(r1.Headers, "X-Variant-Hdr"))
	require.Equal(t, []string{"warm-phase"}, headerValues(r2.Headers, "X-Variant-Hdr"))

	// Substring-linked session ID inside legacy_uid stays equal to X-Claude-Code-Session-Id!
	sid := headerValues(r1.Headers, "X-Claude-Code-Session-Id")[0]
	require.NotEqual(t, "12345678-1234-4123-8123-1234567890ab", sid)
	require.True(t, strings.HasSuffix(gjson.GetBytes(r1.Body, "legacy_uid").Str, "_session_"+sid))
	require.True(t, strings.HasSuffix(gjson.GetBytes(r2.Body, "legacy_uid").Str, "_session_"+sid))

	// 2-level nested JSON-in-JSON-in-string inner UUID v7 regenerated per turn!
	inner1 := gjson.Get(gjson.Get(gjson.GetBytes(r1.Body, "nested").Str, "wrap").Str, "inner_turn").Str
	inner2 := gjson.Get(gjson.Get(gjson.GetBytes(r2.Body, "nested").Str, "wrap").Str, "inner_turn").Str
	require.NotEqual(t, inner1, inner2)
	require.NotEqual(t, "019a128b-5678-7000-8000-000000000010", inner1)
}

func TestTwoSlidingCacheControlBreakpointsAndBlocksToString(t *testing.T) {
	in := InferInput{
		Prompt1: "CC-P1",
		Prompt2: "CC-P2",
		Exchanges: []Exchange{
			{
				EndpointID: EndpointAnthropicMessages,
				Method:     "POST",
				Path:       "/v1/messages",
				Body:       []byte(`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":[{"type":"text","text":"CC-P1","cache_control":{"type":"ephemeral"}}]}]}`),
				Response:   Response{StatusCode: 200, Body: []byte(`{"role":"assistant","content":[{"type":"text","text":"R1"}]}`)},
			},
			{
				EndpointID: EndpointAnthropicMessages,
				Method:     "POST",
				Path:       "/v1/messages",
				Body:       []byte(`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"CC-P1"},{"role":"assistant","content":[{"type":"text","text":"R1","cache_control":{"type":"ephemeral"}}]},{"role":"user","content":[{"type":"text","text":"CC-P2","cache_control":{"type":"ephemeral"}}]}]}`),
				Response:   Response{StatusCode: 200, Body: []byte(`{"role":"assistant","content":[{"type":"text","text":"R2"}]}`)},
			},
		},
	}

	tpl, rep, err := Infer(in)
	require.NoError(t, err)
	require.True(t, rep.Replay.Passed)

	h1, err := HistoryItems(tpl, Response{StatusCode: 200, Body: []byte(`{"role":"assistant","content":[{"type":"text","text":"A1"}]}`)})
	require.NoError(t, err)
	h2, err := HistoryItems(tpl, Response{StatusCode: 200, Body: []byte(`{"role":"assistant","content":[{"type":"text","text":"A2"}]}`)})
	require.NoError(t, err)

	r3, err := Render(tpl, RenderInput{Prompts: []string{"U1", "U2", "U3"}, History: [][]json.RawMessage{h1, h2}})
	require.NoError(t, err)

	msgs := gjson.GetBytes(r3.Body, "messages").Array()
	require.Len(t, msgs, 5)
	// Blocks-to-string derived history for U1 and U2!
	require.Equal(t, "U1", msgs[0].Get("content").Str)
	require.Equal(t, "U2", msgs[2].Get("content").Str)
	// Two sliding breakpoints on last assistant (index 3) and last user (index 4), NOT on index 1!
	require.False(t, msgs[1].Get("content.0.cache_control").Exists())
	require.True(t, msgs[3].Get("content.0.cache_control").Exists())
	require.True(t, msgs[4].Get("content.0.cache_control").Exists())
}

func TestHistoryItemsStreamingAllEndpoints(t *testing.T) {
	// Gemini JSON-array streaming response (without SSE framing) via HistoryItems!
	gemIn := loadFixture(t, "gemini_generate.json")
	gemTpl, _, err := Infer(gemIn)
	require.NoError(t, err)
	items, err := HistoryItems(gemTpl, Response{
		StatusCode:  200,
		ContentType: "application/json",
		Body:        []byte(`[{"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"part1","thought":true,"thoughtSignature":"s1"}]}}]},{"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"hello "}]}}]},{"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"world"}]},"finishReason":"STOP"}]}]`),
	})
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "s1", gjson.GetBytes(items[0], "parts.0.thoughtSignature").Str)
	require.Equal(t, "hello world", gjson.GetBytes(items[0], "parts.1.text").Str)
}

func TestMonotonicTimestampsUUIDv7AndULIDAcrossTurns(t *testing.T) {
	in := InferInput{
		Prompt1: "MONO-P1",
		Prompt2: "MONO-P2",
		Exchanges: []Exchange{
			{
				EndpointID: EndpointOpenAIChat,
				Method:     "POST",
				Path:       "/v1/chat/completions",
				Headers: []HeaderField{
					{Name: "Content-Type", Value: "application/json"},
					{Name: "X-Req-RFC3339", Value: "2026-11-22T10:00:00.123Z"},
					{Name: "X-Req-UUIDv7", Value: "019a128b-5678-7000-8000-000000000001"},
					{Name: "X-Req-ULID", Value: "01J8Z9Q2M4N6P8R0S2T4V6W8X0"},
					{Name: "X-Req-UnixMs", Value: "1763805600123"},
				},
				Body:     []byte(`{"model":"gpt-4.1","ts_sec":1763805600,"messages":[{"role":"user","content":"MONO-P1"}]}`),
				Response: Response{StatusCode: 200, Body: []byte(`{"choices":[{"index":0,"message":{"role":"assistant","content":"R1"}}]}`)},
			},
			{
				EndpointID: EndpointOpenAIChat,
				Method:     "POST",
				Path:       "/v1/chat/completions",
				Headers: []HeaderField{
					{Name: "Content-Type", Value: "application/json"},
					{Name: "X-Req-RFC3339", Value: "2026-11-22T10:00:05.456Z"},
					{Name: "X-Req-UUIDv7", Value: "019a128b-6a00-7000-8000-000000000002"},
					{Name: "X-Req-ULID", Value: "01J8Z9Q7M4N6P8R0S2T4V6W8X1"},
					{Name: "X-Req-UnixMs", Value: "1763805605456"},
				},
				Body:     []byte(`{"model":"gpt-4.1","ts_sec":1763805605,"messages":[{"role":"user","content":"MONO-P1"},{"role":"assistant","content":"R1"},{"role":"user","content":"MONO-P2"}]}`),
				Response: Response{StatusCode: 200, Body: []byte(`{"choices":[{"index":0,"message":{"role":"assistant","content":"R2"}}]}`)},
			},
		},
	}

	tpl, rep, err := Infer(in)
	require.NoError(t, err)
	require.True(t, rep.Replay.Passed)

	h1, err := HistoryItems(tpl, Response{StatusCode: 200, Body: []byte(`{"choices":[{"index":0,"message":{"role":"assistant","content":"A1"}}]}`)})
	require.NoError(t, err)
	h2, err := HistoryItems(tpl, Response{StatusCode: 200, Body: []byte(`{"choices":[{"index":0,"message":{"role":"assistant","content":"A2"}}]}`)})
	require.NoError(t, err)

	for _, seed := range []int64{1, 42, 9999, -12345} {
		sess := NewSession(tpl, seed)
		r1, err := Render(tpl, RenderInput{Prompts: []string{"p1"}, Session: sess})
		require.NoError(t, err)
		r2, err := Render(tpl, RenderInput{Prompts: []string{"p1", "p2"}, History: [][]json.RawMessage{h1}, Session: sess})
		require.NoError(t, err)
		r3, err := Render(tpl, RenderInput{Prompts: []string{"p1", "p2", "p3"}, History: [][]json.RawMessage{h1, h2}, Session: sess})
		require.NoError(t, err)

		// unix_sec strictly monotonic
		s1 := gjson.GetBytes(r1.Body, "ts_sec").Int()
		s2 := gjson.GetBytes(r2.Body, "ts_sec").Int()
		s3 := gjson.GetBytes(r3.Body, "ts_sec").Int()
		require.Less(t, s1, s2)
		require.Less(t, s2, s3)

		// unix_ms strictly monotonic
		m1, err := strconv.ParseInt(headerValues(r1.Headers, "X-Req-UnixMs")[0], 10, 64)
		require.NoError(t, err)
		m2, err := strconv.ParseInt(headerValues(r2.Headers, "X-Req-UnixMs")[0], 10, 64)
		require.NoError(t, err)
		m3, err := strconv.ParseInt(headerValues(r3.Headers, "X-Req-UnixMs")[0], 10, 64)
		require.NoError(t, err)
		require.Less(t, m1, m2)
		require.Less(t, m2, m3)

		// rfc3339 strictly monotonic
		t1, err := time.Parse(time.RFC3339Nano, headerValues(r1.Headers, "X-Req-RFC3339")[0])
		require.NoError(t, err)
		t2, err := time.Parse(time.RFC3339Nano, headerValues(r2.Headers, "X-Req-RFC3339")[0])
		require.NoError(t, err)
		t3, err := time.Parse(time.RFC3339Nano, headerValues(r3.Headers, "X-Req-RFC3339")[0])
		require.NoError(t, err)
		require.True(t, t1.Before(t2), "seed %d: t1=%v >= t2=%v", seed, t1, t2)
		require.True(t, t2.Before(t3), "seed %d: t2=%v >= t3=%v", seed, t2, t3)

		// uuid_v7 strictly monotonic (lexicographically & chronologically)
		u1 := headerValues(r1.Headers, "X-Req-UUIDv7")[0]
		u2 := headerValues(r2.Headers, "X-Req-UUIDv7")[0]
		u3 := headerValues(r3.Headers, "X-Req-UUIDv7")[0]
		require.Less(t, u1, u2)
		require.Less(t, u2, u3)

		// ulid strictly monotonic (lexicographically & chronologically)
		l1 := headerValues(r1.Headers, "X-Req-ULID")[0]
		l2 := headerValues(r2.Headers, "X-Req-ULID")[0]
		l3 := headerValues(r3.Headers, "X-Req-ULID")[0]
		require.Less(t, l1, l2)
		require.Less(t, l2, l3)
	}
}

func TestInferDeterministicWithMultipleSessionIDsInSubstring(t *testing.T) {
	in := InferInput{
		Prompt1: "DET-P1",
		Prompt2: "DET-P2",
		Exchanges: []Exchange{
			{
				EndpointID: EndpointOpenAIChat,
				Method:     "POST",
				Path:       "/v1/chat/completions",
				Headers: []HeaderField{
					{Name: "Content-Type", Value: "application/json"},
					{Name: "X-Session-Id", Value: "550e8400-e29b-41d4-a716-446655440001"},
					{Name: "X-Thread-Id", Value: "660e8400-e29b-41d4-a716-446655440002"},
					{Name: "X-Conversation-Id", Value: "conv_0123456789abcdef0123456789abcdef"},
				},
				Body:     []byte(`{"model":"gpt-4.1","composite_ref":"550e8400-e29b-41d4-a716-446655440001|660e8400-e29b-41d4-a716-446655440002|conv_0123456789abcdef0123456789abcdef","messages":[{"role":"user","content":"DET-P1"}]}`),
				Response: Response{StatusCode: 200, Body: []byte(`{"choices":[{"index":0,"message":{"role":"assistant","content":"R1"}}]}`)},
			},
			{
				EndpointID: EndpointOpenAIChat,
				Method:     "POST",
				Path:       "/v1/chat/completions",
				Headers: []HeaderField{
					{Name: "Content-Type", Value: "application/json"},
					{Name: "X-Session-Id", Value: "550e8400-e29b-41d4-a716-446655440001"},
					{Name: "X-Thread-Id", Value: "660e8400-e29b-41d4-a716-446655440002"},
					{Name: "X-Conversation-Id", Value: "conv_0123456789abcdef0123456789abcdef"},
				},
				Body:     []byte(`{"model":"gpt-4.1","composite_ref":"550e8400-e29b-41d4-a716-446655440001|660e8400-e29b-41d4-a716-446655440002|conv_0123456789abcdef0123456789abcdef","messages":[{"role":"user","content":"DET-P1"},{"role":"assistant","content":"R1"},{"role":"user","content":"DET-P2"}]}`),
				Response: Response{StatusCode: 200, Body: []byte(`{"choices":[{"index":0,"message":{"role":"assistant","content":"R2"}}]}`)},
			},
		},
	}

	firstTpl, _, err := Infer(in)
	require.NoError(t, err)
	wantBytes, err := json.Marshal(firstTpl)
	require.NoError(t, err)

	for i := 0; i < 30; i++ {
		tpl, _, err := Infer(in)
		require.NoError(t, err)
		gotBytes, err := json.Marshal(tpl)
		require.NoError(t, err)
		require.Equal(t, string(wantBytes), string(gotBytes), "Infer output diverged on iteration %d", i)
	}
}

func TestRenderInvalidInputsReturnErrorsWithoutPanicking(t *testing.T) {
	chatIn := loadFixture(t, "chat_completions.json")
	chatTpl, _, err := Infer(chatIn)
	require.NoError(t, err)

	// 1. Malformed JSON in History returns error (does NOT panic in jsondoc.Splice).
	_, err = Render(chatTpl, RenderInput{
		Prompts: []string{"p1", "p2"},
		History: [][]json.RawMessage{{json.RawMessage(`{not valid json`)}},
	})
	require.Error(t, err)

	// 2. Non-numeric OverrideValues for a JSON number slot returns error (does NOT panic).
	var numSlotID string
	for _, slot := range chatTpl.Identities {
		if slot.Location == "body" && slot.IsJSONNumber {
			numSlotID = slot.ID
			break
		}
	}
	require.NotEmpty(t, numSlotID)
	_, err = Render(chatTpl, RenderInput{
		Prompts:        []string{"p1"},
		OverrideValues: map[string]string{numSlotID: "not-a-number"},
	})
	require.Error(t, err)

	// 3. Non-numeric OverrideValues for an embedded JSON number slot returns error (does NOT panic).
	codexIn := loadFixture(t, "responses_codex.json")
	codexTpl, _, err := Infer(codexIn)
	require.NoError(t, err)
	var embedNumSlotID string
	for _, slot := range codexTpl.Identities {
		if len(slot.EmbeddedPath) > 0 && slot.IsJSONNumber {
			embedNumSlotID = slot.ID
			break
		}
	}
	require.NotEmpty(t, embedNumSlotID)
	_, err = Render(codexTpl, RenderInput{
		Prompts:        []string{"p1"},
		OverrideValues: map[string]string{embedNumSlotID: `"bogus"`},
	})
	require.Error(t, err)

	// 4. Malformed quoted continuation ID in continuation mode returns error (does NOT panic).
	prevIn := loadFixture(t, "responses_previous_id.json")
	prevTpl, _, err := Infer(prevIn)
	require.NoError(t, err)
	_, err = Render(prevTpl, RenderInput{
		Prompts: []string{"p1", "p2"},
		History: [][]json.RawMessage{{json.RawMessage(`"unterminated`)}},
	})
	require.Error(t, err)

	// 5. Explicit TurnIndex mismatch in ModeHistory + DeliveryTurns returns error.
	_, err = Render(chatTpl, RenderInput{
		Prompts:   []string{"p1", "p2"},
		History:   [][]json.RawMessage{{json.RawMessage(`{"role":"assistant","content":"ok"}`)}},
		TurnIndex: 5,
	})
	require.Error(t, err)
}

func TestOutputShapeMergeBlockShapesAndWrappedBlockConstants(t *testing.T) {
	t.Run("merge_block_shapes_across_same_item_type", func(t *testing.T) {
		in := InferInput{
			Prompt1: "MERGE-P1",
			Prompt2: "MERGE-P2",
			Exchanges: []Exchange{
				{
					EndpointID: EndpointOpenAIResponses,
					Method:     "POST",
					Path:       "/v1/responses",
					Body:       []byte(`{"model":"gpt-5","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"MERGE-P1"}]}]}`),
					Response: Response{
						StatusCode: 200,
						Body:       []byte(`{"id":"resp_m1","output":[{"id":"m1","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"part 1"}]},{"id":"m2","type":"message","role":"assistant","status":"completed","content":[{"type":"refusal","refusal":"nope"}]}]}`),
					},
				},
				{
					EndpointID: EndpointOpenAIResponses,
					Method:     "POST",
					Path:       "/v1/responses",
					Body:       []byte(`{"model":"gpt-5","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"MERGE-P1"}]},{"id":"m1","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"part 1"}]},{"id":"m2","type":"message","role":"assistant","status":"completed","content":[{"type":"refusal","refusal":"nope"}]},{"type":"message","role":"user","content":[{"type":"input_text","text":"MERGE-P2"}]}]}`),
					Response:   Response{StatusCode: 200, Body: []byte(`{"id":"resp_m2","output":[]}`)},
				},
			},
		}
		tpl, rep, err := Infer(in)
		require.NoError(t, err)
		require.True(t, rep.Replay.Passed)

		items, err := HistoryItems(tpl, Response{
			StatusCode: 200,
			Body:       []byte(`{"id":"resp_live","output":[{"id":"lm1","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"hello"},{"type":"refusal","refusal":"blocked"}]}]}`),
		})
		require.NoError(t, err)
		require.Len(t, items, 1)
		blocks := gjson.GetBytes(items[0], "content").Array()
		require.Len(t, blocks, 2)
		require.Equal(t, "output_text", blocks[0].Get("type").Str)
		require.Equal(t, "refusal", blocks[1].Get("type").Str)
	})

	t.Run("wrapped_string_preserves_constant_fields_and_order", func(t *testing.T) {
		in := InferInput{
			Prompt1: "WRAP-P1",
			Prompt2: "WRAP-P2",
			Exchanges: []Exchange{
				{
					EndpointID: EndpointOpenAIResponses,
					Method:     "POST",
					Path:       "/v1/responses",
					Body:       []byte(`{"model":"gpt-5","input":[{"type":"message","role":"user","content":"WRAP-P1"}]}`),
					Response:   Response{StatusCode: 200, Body: []byte(`{"id":"r1","output":[{"type":"message","role":"assistant","content":"plain answer"}]}`)},
				},
				{
					EndpointID: EndpointOpenAIResponses,
					Method:     "POST",
					Path:       "/v1/responses",
					Body:       []byte(`{"model":"gpt-5","input":[{"type":"message","role":"user","content":"WRAP-P1"},{"type":"message","role":"assistant","content":[{"text":"plain answer","type":"output_text","annotations":[]}]},{"type":"message","role":"user","content":"WRAP-P2"}]}`),
					Response:   Response{StatusCode: 200, Body: []byte(`{"id":"r2","output":[]}`)},
				},
			},
		}
		tpl, rep, err := Infer(in)
		require.NoError(t, err)
		require.True(t, rep.Replay.Passed)

		items, err := HistoryItems(tpl, Response{
			StatusCode: 200,
			Body:       []byte(`{"id":"r_live","output":[{"type":"message","role":"assistant","content":"new reply"}]}`),
		})
		require.NoError(t, err)
		require.Len(t, items, 1)
		require.Equal(t, `[{"text":"new reply","type":"output_text","annotations":[]}]`, gjson.GetBytes(items[0], "content").Raw)
	})
}

func TestLocateContinuationWithPrompt1InMetadataAndModelReplacement(t *testing.T) {
	in := InferInput{
		Prompt1: "CONT-META-P1",
		Prompt2: "CONT-META-P2",
		Exchanges: []Exchange{
			{
				EndpointID: EndpointOpenAIResponses,
				Method:     "POST",
				Path:       "/v1/responses",
				Body:       []byte(`{"model":"gpt-5-mini","metadata":{"initial_prompt":"CONT-META-P1"},"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"CONT-META-P1"}]}]}`),
				Response:   Response{StatusCode: 200, Body: []byte(`{"id":"resp_meta_1","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"R1"}]}]}`)},
			},
			{
				EndpointID: EndpointOpenAIResponses,
				Method:     "POST",
				Path:       "/v1/responses",
				Body:       []byte(`{"model":"gpt-5","previous_response_id":"resp_meta_1","metadata":{"initial_prompt":"CONT-META-P1"},"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"CONT-META-P2"}]}]}`),
				Response:   Response{StatusCode: 200, Body: []byte(`{"id":"resp_meta_2","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"R2"}]}]}`)},
			},
		},
	}

	tpl, rep, err := Infer(in)
	require.NoError(t, err)
	require.Equal(t, ModeContinuation, tpl.Mode)
	require.Equal(t, ModeContinuation, rep.Mode)

	// Explicitly requesting Turn 1's recorded model ("gpt-5-mini") on Turn 2 MUST
	// override Turn 2's recorded "gpt-5" because Render compares against doc's /model!
	h1, err := HistoryItems(tpl, Response{StatusCode: 200, Body: []byte(`{"id":"resp_live_1","output":[]}`)})
	require.NoError(t, err)
	r2, err := Render(tpl, RenderInput{
		Model:   "gpt-5-mini",
		Prompts: []string{"first", "second"},
		History: [][]json.RawMessage{h1},
	})
	require.NoError(t, err)
	require.Equal(t, "gpt-5-mini", gjson.GetBytes(r2.Body, "model").Str)
	require.Equal(t, "first", gjson.GetBytes(r2.Body, "metadata.initial_prompt").Str)
	require.Equal(t, "resp_live_1", gjson.GetBytes(r2.Body, "previous_response_id").Str)
	require.Equal(t, "second", gjson.GetBytes(r2.Body, "input.0.content.0.text").Str)
}

func TestDetectIdentityNoExponentialBlowupOnLargeProse(t *testing.T) {
	// Realistic large system prompt containing hundreds of _, -, : separators
	// (such as Claude Code's 80KB system/tools payload) must return in <1ms,
	// never exploding exponentially in detectStrictStandaloneID or detectPrefixedDiff.
	prose := strings.Repeat("tool_name-with:many_separators-and:colons_and-dashes ", 2000)
	if _, ok := detectStrictStandaloneID(prose); ok {
		t.Fatal("large prose must not be classified as a standalone ID")
	}
	if _, ok := detectPrefixedDiff(prose+"a", prose+"b"); ok {
		t.Fatal("large prose diff must not be classified as a prefixed ID")
	}
	// Multi-separator long non-whitespace string (> maxIdentityValueLen) must also bail out cleanly.
	longSlug := strings.Repeat("a_b-c:d/", 100)
	if _, ok := detectStrictStandaloneID(longSlug); ok {
		t.Fatal("oversized separator slug must not be classified as a standalone ID")
	}
	if _, ok := detectPrefixedDiff(longSlug+"1", longSlug+"2"); ok {
		t.Fatal("oversized separator slug diff must not be classified as a prefixed ID")
	}
}

func TestLocateMainPairSkipsPostTurnSideChannelExchanges(t *testing.T) {
	// Reproduces real omp recordings where prompt-cache-warm side-channel calls
	// (<title-request>, <composer-prediction>) reuse [U1, A1, ...] after Turn 1
	// and [U1, A1, U2, A2, ...] after Turn 2, giving them a longer common prefix
	// with Turn 2 than the true Turn 1 [U1].
	in := InferInput{
		Prompt1: "CCHP-RECORD aaa TURN-1",
		Prompt2: "CCHP-RECORD aaa TURN-2",
		Exchanges: []Exchange{
			{
				EndpointID: EndpointAnthropicMessages,
				Method:     "POST",
				Path:       "/v1/messages",
				Body:       []byte(`{"model":"claude-sonnet-4-6","messages":[{"role":"user","content":[{"type":"text","text":"<system-reminder>today</system-reminder>"},{"type":"text","text":"CCHP-RECORD aaa TURN-1"}]}]}`),
				Response:   Response{StatusCode: 200, Body: []byte(`{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"text","text":"CCHP-REPLY aaa TURN-1"}]}`)},
			},
			{
				// Post-Turn-1 ephemeral title side-channel reusing [U1, A1, ...].
				EndpointID: EndpointAnthropicMessages,
				Method:     "POST",
				Path:       "/v1/messages",
				Body:       []byte(`{"model":"claude-sonnet-4-6","messages":[{"role":"user","content":[{"type":"text","text":"<system-reminder>today</system-reminder>"},{"type":"text","text":"CCHP-RECORD aaa TURN-1"}]},{"role":"assistant","content":[{"type":"text","text":"CCHP-REPLY aaa TURN-1"}]},{"role":"user","content":[{"type":"text","text":"<title-request>Name this session</title-request>"}]}]}`),
				Response:   Response{StatusCode: 200, Body: []byte(`{"id":"msg_title","type":"message","role":"assistant","content":[{"type":"text","text":"Session Title"}]}`)},
			},
			{
				// True Turn 2: [U1, A1, U2].
				EndpointID: EndpointAnthropicMessages,
				Method:     "POST",
				Path:       "/v1/messages",
				Body:       []byte(`{"model":"claude-sonnet-4-6","messages":[{"role":"user","content":[{"type":"text","text":"<system-reminder>today</system-reminder>"},{"type":"text","text":"CCHP-RECORD aaa TURN-1"}]},{"role":"assistant","content":[{"type":"text","text":"CCHP-REPLY aaa TURN-1"}]},{"role":"user","content":[{"type":"text","text":"CCHP-RECORD aaa TURN-2"}]}]}`),
				Response:   Response{StatusCode: 200, Body: []byte(`{"id":"msg_2","type":"message","role":"assistant","content":[{"type":"text","text":"CCHP-REPLY aaa TURN-2"}]}`)},
			},
			{
				// Post-Turn-2 ephemeral prediction side-channel reusing [U1, A1, U2, A2, ...].
				EndpointID: EndpointAnthropicMessages,
				Method:     "POST",
				Path:       "/v1/messages",
				Body:       []byte(`{"model":"claude-sonnet-4-6","messages":[{"role":"user","content":[{"type":"text","text":"<system-reminder>today</system-reminder>"},{"type":"text","text":"CCHP-RECORD aaa TURN-1"}]},{"role":"assistant","content":[{"type":"text","text":"CCHP-REPLY aaa TURN-1"}]},{"role":"user","content":[{"type":"text","text":"CCHP-RECORD aaa TURN-2"}]},{"role":"assistant","content":[{"type":"text","text":"CCHP-REPLY aaa TURN-2"}]},{"role":"user","content":[{"type":"text","text":"<composer-prediction>next</composer-prediction>"}]}]}`),
				Response:   Response{StatusCode: 200, Body: []byte(`{"id":"msg_pred","type":"message","role":"assistant","content":[{"type":"text","text":"next prompt"}]}`)},
			},
		},
	}

	tpl, rep, err := Infer(in)
	require.NoError(t, err)
	require.NotNil(t, tpl)
	require.NotNil(t, rep)
	require.Equal(t, 0, rep.Turn1Index)
	require.Equal(t, 2, rep.Turn2Index)
	require.Equal(t, "post_turn_side_channel", rep.Exchanges[1].Reason)
	require.Equal(t, "post_turn_side_channel", rep.Exchanges[3].Reason)
	require.True(t, rep.Replay.Passed)
	require.True(t, rep.Replay.Turn1ByteExact)
	require.True(t, rep.Replay.Turn2JSONEqual)
}

func TestAlignAfterUserPersistedContextBeforeModelOutput(t *testing.T) {
	// Reproduces real OpenClaw chat_completions where a user-role runtime context
	// entry follows each user prompt and remains in history before the assistant reply:
	// Turn 1: [system, U1, runtime_ctx]
	// Turn 2: [system, U1, runtime_ctx, A1, U2, runtime_ctx]
	in := InferInput{
		Prompt1: "CCHP-RECORD claw TURN-1",
		Prompt2: "CCHP-RECORD claw TURN-2",
		Exchanges: []Exchange{
			{
				EndpointID: EndpointOpenAIChat,
				Method:     "POST",
				Path:       "/v1/chat/completions",
				Body:       []byte(`{"model":"gpt-5.4","messages":[{"role":"system","content":"You are OpenClaw"},{"role":"user","content":"CCHP-RECORD claw TURN-1"},{"role":"user","content":"OpenClaw runtime context: none"}]}`),
				Response:   Response{StatusCode: 200, Body: []byte(`{"id":"chatcmpl_1","choices":[{"index":0,"message":{"role":"assistant","content":"CCHP-REPLY claw TURN-1"}}]}`)},
			},
			{
				EndpointID: EndpointOpenAIChat,
				Method:     "POST",
				Path:       "/v1/chat/completions",
				Body:       []byte(`{"model":"gpt-5.4","messages":[{"role":"system","content":"You are OpenClaw"},{"role":"user","content":"CCHP-RECORD claw TURN-1"},{"role":"user","content":"OpenClaw runtime context: none"},{"role":"assistant","content":"CCHP-REPLY claw TURN-1"},{"role":"user","content":"CCHP-RECORD claw TURN-2"},{"role":"user","content":"OpenClaw runtime context: none"}]}`),
				Response:   Response{StatusCode: 200, Body: []byte(`{"id":"chatcmpl_2","choices":[{"index":0,"message":{"role":"assistant","content":"CCHP-REPLY claw TURN-2"}}]}`)},
			},
		},
	}

	tpl, rep, err := Infer(in)
	require.NoError(t, err)
	require.True(t, rep.Replay.Passed)
	require.True(t, rep.Replay.Turn1ByteExact)
	require.True(t, rep.Replay.Turn2JSONEqual)
	require.Len(t, tpl.Conversation.AfterUserItems, 1)
	require.Len(t, tpl.Conversation.SuffixItems, 1)

	// Verify 3-turn render preserves [system, U1, ctx, A1, U2, ctx, A2, U3, ctx].
	h1, err := HistoryItems(tpl, Response{StatusCode: 200, Body: []byte(`{"choices":[{"index":0,"message":{"role":"assistant","content":"R1"}}]}`)})
	require.NoError(t, err)
	h2, err := HistoryItems(tpl, Response{StatusCode: 200, Body: []byte(`{"choices":[{"index":0,"message":{"role":"assistant","content":"R2"}}]}`)})
	require.NoError(t, err)
	r3, err := Render(tpl, RenderInput{
		Prompts: []string{"P1", "P2", "P3"},
		History: [][]json.RawMessage{h1, h2},
	})
	require.NoError(t, err)
	msgs := gjson.GetBytes(r3.Body, "messages").Array()
	require.Len(t, msgs, 9)
	require.Equal(t, "system", msgs[0].Get("role").Str)
	require.Equal(t, "P1", msgs[1].Get("content").Str)
	require.Equal(t, "OpenClaw runtime context: none", msgs[2].Get("content").Str)
	require.Equal(t, "R1", msgs[3].Get("content").Str)
	require.Equal(t, "P2", msgs[4].Get("content").Str)
	require.Equal(t, "OpenClaw runtime context: none", msgs[5].Get("content").Str)
	require.Equal(t, "R2", msgs[6].Get("content").Str)
	require.Equal(t, "P3", msgs[7].Get("content").Str)
	require.Equal(t, "OpenClaw runtime context: none", msgs[8].Get("content").Str)
}

// TestChatHistoryCopiesReasoningIntoSecondField covers clients that write the
// streamed reasoning_content into the history message twice, under
// reasoning_content and reasoning (Hermes): inference records the copy and the
// rendered history fills both fields from the new response.
func TestChatHistoryCopiesReasoningIntoSecondField(t *testing.T) {
	in := loadFixture(t, "chat_completions.json")
	turn2 := in.Exchanges[1].Body
	copied := bytes.Replace(turn2, []byte(`"reasoning_content":"Thinking..."`), []byte(`"reasoning_content":"Thinking...","reasoning":"Thinking..."`), 1)
	require.NotEqual(t, string(turn2), string(copied), "fixture must carry reasoning_content in the turn 2 history")
	in.Exchanges[1].Body = copied

	tpl, rep, err := Infer(in)
	require.NoError(t, err)
	require.True(t, rep.Replay.Passed)
	require.Len(t, tpl.OutputShape.Items, 1)
	require.Equal(t, map[string]string{"reasoning": "reasoning_content"}, tpl.OutputShape.Items[0].CopiedFields)

	items, err := HistoryItems(tpl, Response{StatusCode: 200, Body: []byte(`{"choices":[{"index":0,"message":{"role":"assistant","content":"a1","reasoning_content":"r1"}}]}`)})
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "r1", gjson.GetBytes(items[0], "reasoning_content").Str)
	require.Equal(t, "r1", gjson.GetBytes(items[0], "reasoning").Str)
}
