// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"context"
	"encoding/json"
	"errors"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func sampleValues(t *catgen.PathTemplate) map[string]string {
	vals := map[string]string{}
	for _, seg := range t.Segments {
		switch seg.Kind {
		case catgen.PathSegmentKindSimple:
			vals[seg.Var] = "v-" + seg.Var
		case catgen.PathSegmentKindResource:
			parts := make([]string, len(seg.Resource))
			for i, p := range seg.Resource {
				if p == "*" {
					parts[i] = "id" + string(rune('a'+i))
				} else {
					parts[i] = p
				}
			}
			vals[seg.Var] = strings.Join(parts, "/")
		}
	}
	return vals
}

func TestEveryEndpointTemplateRendersAndMatchesItself(t *testing.T) {
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		for _, tmpl := range []*catgen.PathTemplate{&ep.Template, ep.Streaming.StreamTemplate} {
			if tmpl == nil {
				continue
			}
			vals := sampleValues(tmpl)
			path, query, err := RenderPath(tmpl, vals)
			require.NoError(t, err, ep.Key)
			q, err := url.ParseQuery(query)
			require.NoError(t, err, ep.Key)
			got, ok := MatchTemplate(tmpl, path, q)
			require.True(t, ok, "%s: rendered %s does not match its own template", ep.Key, path)
			require.Equal(t, vals, got, ep.Key)
		}
	}
}

func TestRenderURLFoldsVersionAndRejectsBadResourceName(t *testing.T) {
	ep := MustEndpoint("openai.conversation.chat_completions.create")
	got, err := RenderURL("https://open.bigmodel.cn/api/paas/v4", ep, nil, false)
	require.NoError(t, err)
	require.Equal(t, "https://open.bigmodel.cn/api/paas/v4/chat/completions", got)

	gem := MustEndpoint("google.conversation.gemini_generate_content.create")
	got, err = RenderURL("https://generativelanguage.googleapis.com", gem, map[string]string{"model": "gemini-2.5-flash"}, true)
	require.NoError(t, err)
	require.Equal(t, "https://generativelanguage.googleapis.com/v1beta/models/gemini-2.5-flash:streamGenerateContent?alt=sse", got)

	got, err = RenderURL("https://api.openai.com/v1", ep, nil, false)
	require.NoError(t, err)
	require.Equal(t, "https://api.openai.com/v1/chat/completions", got)

	got, err = RenderURL("https://generativelanguage.googleapis.com", MustEndpoint("google.batch.list~v1"), nil, false)
	require.NoError(t, err)
	require.Equal(t, "https://generativelanguage.googleapis.com/v1/batches", got)

	for i := range catgen.Endpoints {
		e := &catgen.Endpoints[i]
		for _, seg := range e.Template.Segments {
			if seg.Kind != catgen.PathSegmentKindResource {
				continue
			}
			vals := sampleValues(&e.Template)
			vals[seg.Var] = "wrong/" + vals[seg.Var]
			_, _, err := RenderPath(&e.Template, vals)
			require.Error(t, err, e.Key)
			return
		}
	}
	t.Fatal("no endpoint with a resource-name variable")
}

func TestBadResourceNameErrorKeepsTheValueOutOfTheText(t *testing.T) {
	const hostile = `<script>alert(1)</script>/<img src=x onerror=alert(2)>`
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		for _, seg := range ep.Template.Segments {
			if seg.Kind != catgen.PathSegmentKindResource {
				continue
			}
			vals := sampleValues(&ep.Template)
			vals[seg.Var] = hostile
			check := func(route string, err error) {
				var valueErr *PathValueError
				require.ErrorAs(t, err, &valueErr, route)
				require.Equal(t, hostile, valueErr.Value, route)
				require.Equal(t, seg.Var, valueErr.Var, route)
				require.NotContains(t, err.Error(), "<", route)
				require.NotContains(t, err.Error(), "script", route)
			}

			_, err := RenderURL("https://upstream.example", ep, vals, false)
			check("template", err)

			overrides := PathOverrides{ep.Key: {Path: "/custom/{" + seg.Var + "}"}}
			_, err = RenderEndpointURL("https://upstream.example", ep, overrides, vals, false)
			check("override", err)
			return
		}
	}
	t.Fatal("no endpoint with a resource-name variable")
}

func declaredFormat(format string) http.Header {
	h := http.Header{}
	h.Set(RequestFormatHeader, format)
	return h
}

func TestDetect(t *testing.T) {
	cases := []struct {
		name   string
		in     DetectInput
		key    string
		stream bool
		vars   map[string]string
	}{
		{name: "chat completions prefers the format's native provider", in: DetectInput{Method: "POST", Path: "/v1/chat/completions", Body: BodyJSON}, key: "openai.conversation.chat_completions.create"},
		{name: "messages", in: DetectInput{Method: "POST", Path: "/v1/messages", Body: BodyJSON}, key: "anthropic.conversation.anthropic_messages.create"},
		{name: "gemini generate", in: DetectInput{Method: "POST", Path: "/v1beta/models/gemini-2.5-pro:generateContent", Body: BodyJSON}, key: "google.conversation.gemini_generate_content.create", vars: map[string]string{"model": "gemini-2.5-pro"}},
		{name: "gemini stream path", in: DetectInput{Method: "POST", Path: "/v1beta/models/gemini-2.5-pro:streamGenerateContent", Query: url.Values{"alt": {"sse"}}, Body: BodyJSON}, key: "google.conversation.gemini_generate_content.create", stream: true, vars: map[string]string{"model": "gemini-2.5-pro"}},
		{name: "transcription multipart", in: DetectInput{Method: "POST", Path: "/v1/audio/transcriptions", Body: BodyMultipart}, key: "openai.audio.transcribe"},

		{name: "image edit multipart", in: DetectInput{Method: "POST", Path: "/v1/images/edits", Body: BodyMultipart}, key: "openai.image.edit"},
		{name: "image edit json", in: DetectInput{Method: "POST", Path: "/v1/images/edits", Body: BodyJSON}, key: "openai.image.edit"},
		{name: "models with anthropic-version", in: DetectInput{Method: "GET", Path: "/v1/models", Header: http.Header{"Anthropic-Version": {"2023-06-01"}}, Body: BodyNone}, key: "anthropic.model.list"},
		{name: "models without provider header", in: DetectInput{Method: "GET", Path: "/v1/models", Body: BodyNone}, key: "openai.model.list"},
		{name: "models declared as typesafe", in: DetectInput{Method: "GET", Path: "/v1/models", Header: declaredFormat("typesafe"), Body: BodyNone}, key: "typesafe.model.list"},
		{name: "decisions", in: DetectInput{Method: "POST", Path: "/v1/decisions", Body: BodyJSON}, key: "openai.evaluation.create"},
		{name: "systemone", in: DetectInput{Method: "POST", Path: "/v1/systemone", Body: BodyJSON}, key: "typesafe.evaluation.create"},
		{name: "moderations keep the established endpoint", in: DetectInput{Method: "POST", Path: "/v1/moderations", Body: BodyJSON}, key: "openai.moderation.create"},
		{name: "moderations declared as mistral", in: DetectInput{Method: "POST", Path: "/v1/moderations", Header: declaredFormat("Mistral"), Body: BodyJSON}, key: "mistral.moderation.create"},
		{name: "moderations declared as openai compatible", in: DetectInput{Method: "POST", Path: "/v1/moderations", Header: declaredFormat("openai-compatible"), Body: BodyJSON}, key: "openai.moderation.create"},
		{name: "chat moderations", in: DetectInput{Method: "POST", Path: "/v1/chat/moderations", Body: BodyJSON}, key: "mistral.moderation.create~chat"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, err := Detect(tc.in)
			require.NoError(t, err)
			require.Equal(t, tc.key, d.Endpoint.Key)
			require.Equal(t, tc.stream, d.StreamPath)
			if tc.vars != nil {
				require.Equal(t, tc.vars, d.PathVars)
			}
		})
	}

	_, err := Detect(DetectInput{Method: "GET", Path: "/v1/chat/completions", Body: BodyNone})
	var de *DetectError
	require.ErrorAs(t, err, &de)
	require.ErrorIs(t, err, ErrMethodNotAllowed)
	require.Equal(t, []string{"POST"}, de.AllowedMethods)

	_, err = Detect(DetectInput{Method: "POST", Path: "/v1/chat/completions", Body: BodyMultipart})
	require.ErrorIs(t, err, ErrBodyKindMismatch)

	_, err = Detect(DetectInput{Method: "POST", Path: "/v1/nope", Body: BodyJSON})
	require.ErrorIs(t, err, ErrNoEndpoint)

	_, err = Detect(DetectInput{Method: "POST", Path: "/v1/music_generation", Body: BodyJSON})
	require.ErrorIs(t, err, ErrEndpointClosed)
	require.False(t, errors.Is(err, ErrNoEndpoint))

	_, err = Detect(DetectInput{Method: "POST", Path: "/v1/decisions", Header: declaredFormat("mistral"), Body: BodyJSON})
	require.ErrorAs(t, err, &de)
	require.ErrorIs(t, err, ErrRequestFormatNotServed)
	require.Equal(t, []string{"openai.evaluation.create"}, de.Candidates)
}

func TestClassifyRequestBody(t *testing.T) {
	require.Equal(t, BodyMultipart, ClassifyRequestBody("multipart/form-data; boundary=x", true, false))
	require.Equal(t, BodyJSON, ClassifyRequestBody("application/json; charset=utf-8", true, false))
	require.Equal(t, BodyJSON, ClassifyRequestBody("", true, false))
	require.Equal(t, BodyNone, ClassifyRequestBody("application/json", false, false))
	require.Equal(t, BodyBinary, ClassifyRequestBody("audio/mpeg", true, false))
	require.Equal(t, BodyWebSocket, ClassifyRequestBody("", false, true))
}

func TestContentSignal(t *testing.T) {
	chat := &MustEndpoint("openai.conversation.chat_completions.create").ContentSignal
	require.Equal(t, FrameTerminal, ClassifyFrame(chat, "", []byte("[DONE]")))
	require.Equal(t, FrameMalformed, ClassifyFrame(chat, "", []byte("{oops")))
	require.Equal(t, FrameContent, ClassifyFrame(chat, "", []byte(`{"choices":[{"index":0,"delta":{"content":"Hi"}}]}`)))
	require.NotEqual(t, FrameContent, ClassifyFrame(chat, "", []byte(`{"choices":[{"index":0,"delta":{"role":"assistant","content":""}}]}`)))
	require.Equal(t, BodyContent, ClassifyBody(chat, []byte(`{"choices":[{"message":{"role":"assistant","content":"Hello"}}]}`)))
	require.Equal(t, BodyError, ClassifyBody(chat, []byte(`{"error":{"message":"bad"}}`)))

	msgs := &MustEndpoint("anthropic.conversation.anthropic_messages.create").ContentSignal
	require.Equal(t, FrameContent, ClassifyFrame(msgs, "content_block_delta", []byte(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"x"}}`)))
	require.Equal(t, FrameTerminal, ClassifyFrame(msgs, "message_stop", []byte(`{"type":"message_stop"}`)))
	require.Equal(t, FrameError, ClassifyFrame(msgs, "error", []byte(`{"type":"error","error":{"type":"overloaded_error","message":"x"}}`)))

	for _, key := range []string{"openai.audio.transcribe", "openai.audio.translate"} {
		signal := &MustEndpoint(key).ContentSignal
		for _, contentType := range []string{"text/plain; charset=utf-8", "Text/VTT", "application/x-subrip"} {
			require.True(t, AcceptsTextContentType(signal, contentType), "%s %s", key, contentType)
		}
		for _, contentType := range []string{"", "application/json", "text/html"} {
			require.False(t, AcceptsTextContentType(signal, contentType), "%s %s", key, contentType)
		}
	}
	require.False(t, AcceptsTextContentType(chat, "text/plain"))
}

func TestUsageAnthropicStream(t *testing.T) {
	ep := MustEndpoint("anthropic.conversation.anthropic_messages.create")
	s := NewStreamUsage(ep.Usage, UsageSources{})
	frames := []struct{ ev, data string }{
		{"message_start", `{"type":"message_start","message":{"usage":{"input_tokens":10,"cache_read_input_tokens":5,"cache_creation_input_tokens":3,"output_tokens":1}}}`},
		{"content_block_delta", `{"type":"content_block_delta","delta":{"type":"text_delta","text":"x"}}`},
		{"message_delta", `{"type":"message_delta","usage":{"input_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"output_tokens":42}}`},
	}
	for _, f := range frames {
		require.NoError(t, s.AddFrame(f.ev, "", []byte(f.data)))
	}
	u := s.Result()
	in, ok := u.Get(catgen.UsageTargetInputTokens)
	require.True(t, ok)
	require.Equal(t, int64(18), in)
	out, _ := u.Get(catgen.UsageTargetOutputTokens)
	require.Equal(t, int64(42), out)
	cached, _ := u.Get(catgen.UsageTargetCachedInputTokens)
	require.Equal(t, int64(5), cached)
}

func TestUsageOpenAIBody(t *testing.T) {
	ep := MustEndpoint("openai.conversation.chat_completions.create")
	u, err := EvaluateBody(ep.Usage, []byte(`{"usage":{"prompt_tokens":100,"completion_tokens":20,"prompt_tokens_details":{"cached_tokens":40},"completion_tokens_details":{"reasoning_tokens":7}}}`), UsageSources{})
	require.NoError(t, err)
	in, _ := u.Get(catgen.UsageTargetInputTokens)
	require.Equal(t, int64(100), in)
	out, _ := u.Get(catgen.UsageTargetOutputTokens)
	require.Equal(t, int64(20), out)
	cached, _ := u.Get(catgen.UsageTargetCachedInputTokens)
	require.Equal(t, int64(40), cached)
	reasoning, _ := u.Get(catgen.UsageTargetReasoningTokens)
	require.Equal(t, int64(7), reasoning)

	empty, err := EvaluateBody(ep.Usage, []byte(`{"error":{"message":"x"}}`), UsageSources{})
	require.NoError(t, err)
	require.True(t, empty.Empty())
}

func TestUsageExpressionSemantics(t *testing.T) {
	ref := func(path string) *catgen.Expr {
		return &catgen.Expr{Kind: catgen.ExprKindRef, Ref: &catgen.Operand{Side: catgen.OperandSideWire, From: catgen.OperandFromUsage, Path: catgen.Path{Path: path, GJSON: path}}}
	}
	rule := &catgen.UsageRule{
		Roots: catgen.UsageRuleRoots{Body: &catgen.Path{Path: "$", GJSON: "@this"}, Request: true, Binary: true},
		Fields: []catgen.UsageField{

			{Target: catgen.UsageTargetAudioInputMillis, Expr: catgen.Expr{Kind: catgen.ExprKindOp, Op: catgen.ExprOpMul, Args: []catgen.Expr{*ref("duration"), {Kind: catgen.ExprKindConst, Const: 1000}}}},

			{Target: catgen.UsageTargetAudioOutputMillis, Expr: catgen.Expr{Kind: catgen.ExprKindOp, Op: catgen.ExprOpCoalesce, Args: []catgen.Expr{*ref("duration"), {Kind: catgen.ExprKindRef, Ref: &catgen.Operand{Side: catgen.OperandSideBinary, Binary: catgen.OperandBinaryDurationMillis}}}}},

			{Target: catgen.UsageTargetImageOutputCount, Expr: catgen.Expr{Kind: catgen.ExprKindOp, Op: catgen.ExprOpCount, Args: []catgen.Expr{{Kind: catgen.ExprKindRef, Ref: &catgen.Operand{Side: catgen.OperandSideWire, From: catgen.OperandFromUsage, CountElements: true, Path: catgen.Path{Path: "data[]", GJSON: "data.#"}}}}}},

			{Target: catgen.UsageTargetImageOutputCount2048px, When: &catgen.Condition{Kind: catgen.ConditionKindRef, Op: catgen.ConditionOpTierIn, Tier: catgen.ConditionTierImageSize, Values: []json_raw{json_raw(`"2048px"`)}, Ref: &catgen.Operand{Side: catgen.OperandSideRequest, Request: catgen.RequestFeatureFeatureImageSize}}, Expr: catgen.Expr{Kind: catgen.ExprKindConst, Const: 1}},
			{Target: catgen.UsageTargetImageOutputCount1024px, When: &catgen.Condition{Kind: catgen.ConditionKindRef, Op: catgen.ConditionOpTierIn, Tier: catgen.ConditionTierImageSize, Values: []json_raw{json_raw(`"1024px"`)}, Ref: &catgen.Operand{Side: catgen.OperandSideRequest, Request: catgen.RequestFeatureFeatureImageSize}}, Expr: catgen.Expr{Kind: catgen.ExprKindConst, Const: 1}},

			{Target: catgen.UsageTargetImageOutputCountBySizeQuality, Key: []catgen.Operand{{Side: catgen.OperandSideRequest, Request: catgen.RequestFeatureFeatureImageSize}, {Side: catgen.OperandSideRequest, Request: catgen.RequestFeatureFeatureImageQuality}}, Expr: catgen.Expr{Kind: catgen.ExprKindConst, Const: 2}},

			{Target: catgen.UsageTargetOutputTokens, Expr: catgen.Expr{Kind: catgen.ExprKindOp, Op: catgen.ExprOpDiv, Args: []catgen.Expr{{Kind: catgen.ExprKindConst, Const: 7}, {Kind: catgen.ExprKindConst, Const: 0}}}},
		},
	}
	facts := Facts{
		catgen.RequestFeatureFeatureImageSize:    FactString("1024x1536"),
		catgen.RequestFeatureFeatureImageQuality: FactString("low"),
	}
	probes := 0
	binary := &BinaryMeasure{Duration: func() (int64, bool) { probes++; return 4100, true }}
	u, err := EvaluateBody(rule, []byte(`{"duration":3.25,"data":[{},{},{}]}`), UsageSources{Request: facts, Binary: binary})
	require.NoError(t, err)
	require.Equal(t, map[catgen.UsageTarget]int64{
		catgen.UsageTargetAudioInputMillis:       3250,
		catgen.UsageTargetAudioOutputMillis:      4100,
		catgen.UsageTargetImageOutputCount:       3,
		catgen.UsageTargetImageOutputCount2048px: 1,
	}, u.Values)
	require.Equal(t, map[string]int64{"1024x1536_low": 2}, u.BySizeQuality)
	require.Equal(t, 1, probes)

	u, err = EvaluateBody(rule, []byte(`{"duration":3.25}`), UsageSources{Request: facts, Binary: &BinaryMeasure{Duration: func() (int64, bool) { return 0, false }}})
	require.NoError(t, err)
	_, has := u.Values[catgen.UsageTargetAudioOutputMillis]
	require.False(t, has)

	rule.Fields = append(rule.Fields, catgen.UsageField{Target: catgen.UsageTargetInputTokens, When: &catgen.Condition{Kind: catgen.ConditionKindModelTrait, ModelTrait: "x"}, Expr: catgen.Expr{Kind: catgen.ExprKindConst, Const: 1}})
	_, err = EvaluateBody(rule, []byte(`{}`), UsageSources{})
	require.ErrorIs(t, err, ErrUsageRule)
}

func TestUsageRequestMeasure(t *testing.T) {
	rule := &catgen.UsageRule{
		Roots: catgen.UsageRuleRoots{Body: &catgen.Path{Path: "$", GJSON: "@this"}, Request: true},
		Fields: []catgen.UsageField{{
			Target: catgen.UsageTargetAudioInputMillis,
			Expr: catgen.Expr{Kind: catgen.ExprKindOp, Op: catgen.ExprOpCoalesce, Args: []catgen.Expr{
				{Kind: catgen.ExprKindOp, Op: catgen.ExprOpMul, Args: []catgen.Expr{
					{Kind: catgen.ExprKindRef, Ref: &catgen.Operand{Side: catgen.OperandSideWire, From: catgen.OperandFromUsage, Path: catgen.Path{Path: "duration", GJSON: "duration"}}},
					{Kind: catgen.ExprKindConst, Const: 1000},
				}},
				{Kind: catgen.ExprKindRef, Ref: &catgen.Operand{Side: catgen.OperandSideRequest, Request: catgen.RequestFeatureFeatureAudioInputMillis}},
			}},
		}},
	}
	calls := 0
	measure := map[catgen.RequestFeatureFeature]func() (int64, bool){
		catgen.RequestFeatureFeatureAudioInputMillis: func() (int64, bool) { calls++; return 7000, true },
	}
	evaluate := func(body string, src UsageSources) (int64, bool) {
		t.Helper()
		u, err := EvaluateBody(rule, []byte(body), src)
		require.NoError(t, err)
		return u.Get(catgen.UsageTargetAudioInputMillis)
	}
	v, ok := evaluate(`{"duration":2.5}`, UsageSources{RequestMeasure: measure})
	require.True(t, ok)
	require.Equal(t, int64(2500), v)
	require.Zero(t, calls, "the upstream reported a duration; the measure must not run")

	v, ok = evaluate(`{}`, UsageSources{Request: Facts{catgen.RequestFeatureFeatureAudioInputMillis: FactInt(4100)}, RequestMeasure: measure})
	require.True(t, ok)
	require.Equal(t, int64(4100), v)
	require.Zero(t, calls, "the request fact exists; the measure must not run")

	v, ok = evaluate(`{}`, UsageSources{RequestMeasure: measure})
	require.True(t, ok)
	require.Equal(t, int64(7000), v)
	require.Equal(t, 1, calls)

	_, ok = evaluate(`{}`, UsageSources{RequestMeasure: map[catgen.RequestFeatureFeature]func() (int64, bool){
		catgen.RequestFeatureFeatureAudioInputMillis: func() (int64, bool) { return 0, false },
	}})
	require.False(t, ok)
}

type json_raw = json.RawMessage //nolint:revive // intentional lint allowance

func TestTier(t *testing.T) {
	cases := []struct {
		tier  catgen.ConditionTier
		in    string
		want  string
		valid bool
	}{
		{catgen.ConditionTierImageSize, "512x512", "512px", true},
		{catgen.ConditionTierImageSize, "1024*1024", "1024px", true},
		{catgen.ConditionTierImageSize, "1536x1024", "2048px", true},
		{catgen.ConditionTierImageSize, "4k", "4096px", true},
		{catgen.ConditionTierImageSize, "auto", "", false},
		{catgen.ConditionTierVideoResolution, "1280x720", "720p", true},
		{catgen.ConditionTierVideoResolution, "960x540", "540p", true},
		{catgen.ConditionTierVideoResolution, "1080p", "1080p", true},
		{catgen.ConditionTierVideoResolution, "2k", "2k", true},
		{catgen.ConditionTierVideoResolution, "3840x2160", "4k", true},
	}
	for _, tc := range cases {
		got, ok := Tier(tc.tier, tc.in)
		require.Equal(t, tc.valid, ok, tc.in)
		require.Equal(t, tc.want, got, tc.in)
	}
}

func TestApplyModelRedirect(t *testing.T) {
	chat := MustEndpoint("openai.conversation.chat_completions.create")
	body := []byte(`{"model" : "alias",  "messages":[{"role":"user","content":"hi"}],"n":1.0}`)
	out, changed, err := ApplyModelRedirect(chat, RewriteTarget{Body: body}, "gpt-5")
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, `{"model" : "gpt-5",  "messages":[{"role":"user","content":"hi"}],"n":1.0}`, string(out.Body))

	gem := MustEndpoint("google.conversation.gemini_generate_content.create")
	out, changed, err = ApplyModelRedirect(gem, RewriteTarget{PathVars: map[string]string{"model": "alias"}}, "gemini-2.5-pro")
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, "gemini-2.5-pro", out.PathVars["model"])

	assembly := MustEndpoint("assemblyai.audio.transcribe")
	out, changed, err = ApplyModelRedirect(assembly, RewriteTarget{Body: []byte(`{"audio_url":"u", "speech_models":[null, "alias", "universal-2"]}`)}, "universal-3-pro")
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, `{"audio_url":"u", "speech_models":[null, "universal-3-pro", "universal-2"]}`, string(out.Body))

	out, changed, err = ApplyModelRedirect(assembly, RewriteTarget{Body: []byte(`{"audio_url":"u"}`)}, "universal-3-pro")
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, `{"audio_url":"u","speech_models":["universal-3-pro"]}`, string(out.Body))

	stt := MustEndpoint("openai.audio.transcribe")
	var buf strings.Builder
	w := multipart.NewWriter(&buf)
	require.NoError(t, w.WriteField("model", "alias"))
	fw, err := w.CreateFormFile("file", "a.wav")
	require.NoError(t, err)
	_, err = fw.Write([]byte("RIFF....model=alias"))
	require.NoError(t, err)
	require.NoError(t, w.WriteField("language", "en"))
	require.NoError(t, w.Close())
	orig := buf.String()
	out, changed, err = ApplyModelRedirect(stt, RewriteTarget{Body: []byte(orig), ContentType: w.FormDataContentType()}, "whisper-1")
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, strings.Replace(orig, "\r\n\r\nalias\r\n", "\r\n\r\nwhisper-1\r\n", 1), string(out.Body))
	mr := multipart.NewReader(strings.NewReader(string(out.Body)), w.Boundary())
	form, err := mr.ReadForm(1 << 20)
	require.NoError(t, err)
	require.Equal(t, []string{"whisper-1"}, form.Value["model"])
	require.Equal(t, []string{"en"}, form.Value["language"])

	appended, err := SetFormField([]byte(orig), w.FormDataContentType(), "absent", "x")
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(string(appended), strings.TrimSuffix(orig, "--"+w.Boundary()+"--\r\n")))
	form, err = multipart.NewReader(strings.NewReader(string(appended)), w.Boundary()).ReadForm(1 << 20)
	require.NoError(t, err)
	require.Equal(t, []string{"x"}, form.Value["absent"])
	require.Equal(t, []string{"alias"}, form.Value["model"])
	require.Len(t, form.File["file"], 1)

	_, err = SetFormField([]byte("--"+w.Boundary()+"\r\nContent-Disposition: form-data; name=\"a\"\r\n\r\nv"), w.FormDataContentType(), "model", "x")
	require.ErrorIs(t, err, ErrMalformedMultipart)

	edit := MustEndpoint("openai.image.edit")
	require.False(t, BodyCarriedInForm(edit, "application/json"))
	require.True(t, BodyCarriedInForm(edit, w.FormDataContentType()))
	require.False(t, BodyCarriedInForm(chat, w.FormDataContentType()), "an endpoint that only takes JSON never reads a form")
	jsonEdit := []byte(`{"prompt":"make it blue", "model":"alias","images":[{"file_id":"file-1"}]}`)
	out, changed, err = ApplyModelRedirect(edit, RewriteTarget{Body: jsonEdit, ContentType: "application/json"}, "gpt-image-2")
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, `{"prompt":"make it blue", "model":"gpt-image-2","images":[{"file_id":"file-1"}]}`, string(out.Body))
	out, changed, err = ApplyModelRedirect(edit, RewriteTarget{Body: []byte(orig), ContentType: w.FormDataContentType()}, "gpt-image-2")
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, strings.Replace(orig, "\r\n\r\nalias\r\n", "\r\n\r\ngpt-image-2\r\n", 1), string(out.Body))
}

func TestAsyncTaskAndBindings(t *testing.T) {
	ep := MustEndpoint("xai.video.generate")
	id, ok := SubmittedTaskID(ep, []byte(`{"request_id":"req_1"}`))
	require.True(t, ok)
	require.Equal(t, "req_1", id)

	poll := ReadTaskPoll(ep.AsyncTask, nil, []byte(`{"status":"done","progress":100,"video":{"url":"https://x/v.mp4"}}`))
	require.Equal(t, TaskSucceeded, poll.Phase)
	require.Equal(t, []string{"https://x/v.mp4"}, poll.ResultURLs)
	require.Equal(t, TaskFailed, ReadTaskPoll(ep.AsyncTask, nil, []byte(`{"status":"pending","error":{"message":"boom"}}`)).Phase)
	require.Equal(t, TaskRunning, ReadTaskPoll(ep.AsyncTask, nil, []byte(`{"status":"pending"}`)).Phase)

	get, ok := Endpoint(ep.AsyncTask.PollEndpoint)
	require.True(t, ok)
	require.NotNil(t, get.TaskBinding)
	vars := map[string]string{}
	vars[get.TaskBinding.IDParam] = "cchp_01"
	taskID, role, ok := BoundTaskID(get, RequestParts{PathVars: vars})
	require.True(t, ok)
	require.Equal(t, "cchp_01", taskID)
	require.Equal(t, catgen.TaskBindingRoleGet, role)
}

func TestAsyncTaskInHeaders(t *testing.T) {
	ep := MustEndpoint("volcspeech.audio.transcribe")
	require.Equal(t, "X-Api-Request-Id", ep.AsyncTask.TaskIDHeader)
	_, ok := SubmittedTaskID(ep, []byte(`{}`))
	require.False(t, ok, "the submit answer carries no task id")

	header := http.Header{}
	header.Set("X-Api-Status-Code", "20000001")
	require.Equal(t, TaskRunning, ReadTaskPoll(ep.AsyncTask, header, nil).Phase)
	header.Set("X-Api-Status-Code", "20000000")
	require.Equal(t, TaskSucceeded, ReadTaskPoll(ep.AsyncTask, header, []byte(`{"result":{"text":"你好"}}`)).Phase)
	header.Set("X-Api-Status-Code", "45000151")
	require.Equal(t, TaskFailed, ReadTaskPoll(ep.AsyncTask, header, nil).Phase)

	get := MustEndpoint(ep.AsyncTask.PollEndpoint)
	request := http.Header{}
	request.Set("X-Api-Request-Id", "client-chosen-id")
	taskID, role, ok := BoundTaskID(get, RequestParts{Header: request})
	require.True(t, ok)
	require.Equal(t, "client-chosen-id", taskID)
	require.Equal(t, catgen.TaskBindingRoleGet, role)
}

func TestResourceIDs(t *testing.T) {
	up := MustEndpoint("openai.file.upload")
	id, typ, ok := CreatedResourceID(up, []byte(`{"id":"file-abc","object":"file"}`))
	require.True(t, ok)
	require.Equal(t, "file-abc", id)
	require.Equal(t, catgen.ResourceIDTypeFile, typ)

	get := MustEndpoint("openai.file.get")
	id, _, ok = AddressedResourceID(get, RequestParts{PathVars: map[string]string{"file_id": "file-abc"}})
	require.True(t, ok)
	require.Equal(t, "file-abc", id)
}

func TestLookupsAndLegacy(t *testing.T) {
	ep := MustEndpoint("openai.conversation.chat_completions.create")
	require.Equal(t, "conversation", OperationOf(ep).EndpointType)
	require.True(t, RequiresModelName(ep))
	require.False(t, RequiresModelName(MustEndpoint("openai.model.list")))
	_, ok := EndpointType("rerank")
	require.True(t, ok)
	_, ok = Provider("kling")
	require.True(t, ok)
	require.True(t, SameFormat(ep, MustEndpoint("xai.conversation.chat_completions.create")))
	require.False(t, SameFormat(ep, MustEndpoint("openai.conversation.responses.create")))
	require.True(t, CrossFormatAllowed(MustEndpoint("anthropic.conversation.anthropic_messages.create"), ep))

	key, removed, _, ok := LegacyEndpointID("anthropic.conversation_anthropic_messages_create")
	require.True(t, ok)
	require.False(t, removed)
	require.Equal(t, "anthropic.conversation.anthropic_messages.create", key)

	require.Panics(t, func() { MustEndpoint("nope") })
}

func TestModelRequiredEndpointsDeclareModelFeature(t *testing.T) {
	modelOutsideRequestFacts := map[string]bool{"openai.realtime.call.create": true, "tei.rerank.create": true, "google.audio.speech~cloud_tts": true}
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		if !ep.Eligibility.ClientInbound || !RequiresModelName(ep) || ep.TaskBinding != nil || modelOutsideRequestFacts[ep.Key] {
			continue
		}
		if ep.Format == "stability" && ep.Variant != "sd3" {
			continue
		}
		found := false
		for _, f := range ep.RequestFeatures {
			if f.Feature == catgen.RequestFeatureFeatureModel {
				found = true
			}
		}
		require.True(t, found, "%s requires a model name but declares no model request feature", ep.Key)
	}
}

func TestPathHelpers(t *testing.T) {
	doc := gjson.Parse(`{"messages":[{"content":[{"type":"text"},{"type":"image"}]},{"content":[{"type":"image"}]}]}`)
	p := catgen.Path{Path: "messages[].content[](type=image)", GJSON: `messages.#.content.#(type=="image")#`}
	require.Len(t, Matches(doc, p), 2)
	require.True(t, AnyNonEmpty(doc, p))
	require.Equal(t, "include[]", UnescapeName(`include\[\]`))
	require.Equal(t, 2, multiDepth(`a.#.b.#(x=="y")#.c`))
	require.Equal(t, 0, multiDepth(`data.#`))
	checked := catgen.Path{Path: "x", GJSON: "x", Checks: []catgen.PathCheck{{GJSON: "type", Value: "a"}}}
	require.True(t, Get(gjson.Parse(`{"type":"a","x":1}`), checked).Exists())
	require.False(t, Get(gjson.Parse(`{"type":"b","x":1}`), checked).Exists())
}

func TestEncryptedHistoryOnlyForResponsesConversation(t *testing.T) {
	for _, capability := range RoutingCapabilities() {
		require.Equal(t, capability == CapabilityEncryptedHistory, IsStrippedByConversionCapability(capability), capability)
	}
	require.True(t, IsAdminConfigurableCapability(CapabilityEncryptedHistory))
	require.False(t, IsDegradableCapability(CapabilityEncryptedHistory))
	cases := map[string]bool{
		"openai.conversation.responses.create":               true,
		"openai.conversation.chat_completions.create":        false,
		"anthropic.conversation.anthropic_messages.create":   false,
		"google.conversation.gemini_generate_content.create": false,
		"openai.image.generate":                              false,
	}
	for key, want := range cases {
		r, err := ResolveOutbound(key)
		require.NoError(t, err, key)
		require.Equal(t, want, OutboundCarriesEncryptedHistory(r.RequestFormat(), r.Operation.EndpointType), key)
		caps, err := ProjectCapabilities(r)
		require.NoError(t, err, key)
		require.Equal(t, want, caps.SupportsEncryptedHistory, key)
	}
	require.True(t, OutboundCarriesEncryptedHistory("OpenAI Responses", "conversation"))
	require.False(t, OutboundCarriesEncryptedHistory("openai_responses", "embedding"))
}

func TestAzureEntraScopesAndQianfanAppID(t *testing.T) {
	t.Parallel()
	doc := structuredCredential{Type: CredentialTypeAzureEntra, TenantID: "t", ClientID: "c", ClientSecret: "s"}

	scopeAOAI, err := azureEntraScope(doc, &catgen.Endpoint{Provider: "azure"})
	require.NoError(t, err)
	require.Equal(t, AzureEntraScope, scopeAOAI)

	scopeDated, err := azureEntraScope(doc, &catgen.Endpoint{Provider: "azure", Variant: "dated"})
	require.NoError(t, err)
	require.Equal(t, AzureCognitiveServicesScope, scopeDated)

	scopeCS, err := azureEntraScope(doc, &catgen.Endpoint{Provider: "azure_content_safety"})
	require.NoError(t, err)
	require.Equal(t, AzureCognitiveServicesScope, scopeCS)

	scopeInf, err := azureEntraScope(doc, &catgen.Endpoint{Provider: "azure_inference"})
	require.NoError(t, err)
	require.Equal(t, AzureCognitiveServicesScope, scopeInf)

	docCustom := doc
	docCustom.Scope = AzureManagementScope
	scopeCustom, err := azureEntraScope(docCustom, &catgen.Endpoint{Provider: "azure_content_safety"})
	require.NoError(t, err)
	require.Equal(t, AzureManagementScope, scopeCustom)

	docBad := doc
	docBad.Scope = "http://insecure.example.com/.default"
	_, err = azureEntraScope(docBad, &catgen.Endpoint{Provider: "azure"})
	require.ErrorIs(t, err, ErrCredentialFormat)

	docUnlisted := doc
	docUnlisted.Scope = "https://cognitiveservices.azure.us/.default"
	_, err = azureEntraScope(docUnlisted, &catgen.Endpoint{Provider: "azure_content_safety"})
	require.ErrorIs(t, err, ErrCredentialFormat)

	// Qianfan structured credential injects Bearer + appid and strips client-supplied appid when omitted.
	hdr := http.Header{"Appid": []string{"spoofed-app"}}
	err = ApplyEndpointCredentialContext(context.Background(), hdr, &catgen.Endpoint{Provider: "qianfan"}, `{"type":"qianfan_api_key","api_key":"bce-v3/abc","appid":"app-123"}`, time.Now())
	require.NoError(t, err)
	require.Equal(t, "Bearer bce-v3/abc", hdr.Get("Authorization"))
	require.Equal(t, "app-123", hdr.Get("appid"))

	hdrNoApp := http.Header{"Appid": []string{"spoofed-app"}}
	err = ApplyEndpointCredentialContext(context.Background(), hdrNoApp, &catgen.Endpoint{Provider: "qianfan"}, `{"type":"qianfan_api_key","api_key":"bce-v3/abc"}`, time.Now())
	require.NoError(t, err)
	require.Empty(t, hdrNoApp.Get("appid"))
}

func TestUsageGeminiCountsImageFramesWithoutUsageMetadata(t *testing.T) {
	ep := MustEndpoint("google.conversation.gemini_generate_content.create")
	usage := NewStreamUsage(ep.Usage, UsageSources{Streaming: true})
	for _, frame := range []string{
		`{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"AA=="}}]}}]}`,
		`{"candidates":[{"content":{"parts":[{"text":"done"}]}}],"usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":3}}`,
	} {
		require.NoError(t, usage.AddFrameString("", "", frame))
	}
	imageCount, _ := usage.Result().Get(catgen.UsageTargetImageOutputCount)
	require.Equal(t, int64(1), imageCount)
	in, _ := usage.Result().Get(catgen.UsageTargetInputTokens)
	require.Equal(t, int64(5), in)
}

func TestAnthropicCompactionCountsIterationCacheUsage(t *testing.T) {
	rule := MustEndpoint("anthropic.conversation.anthropic_messages.create").Usage
	const usage = `{"cache_read_input_tokens":2,"cache_creation_input_tokens":1,"iterations":[
		{"type":"compaction","input_tokens":10,"output_tokens":1,"cache_read_input_tokens":8,"cache_creation_input_tokens":3},
		{"type":"message","input_tokens":5,"output_tokens":7,"cache_read_input_tokens":4,"cache_creation_input_tokens":2}
	]}`
	buffered, err := EvaluateBody(rule, []byte(`{"type":"message","usage":`+usage+`}`), UsageSources{})
	require.NoError(t, err)
	stream := NewStreamUsage(rule, UsageSources{Streaming: true})
	require.NoError(t, stream.AddFrameString("message_delta", "", `{"type":"message_delta","usage":`+usage+`}`))
	for _, result := range []Usage{buffered, stream.Result()} {
		require.Equal(t, int64(32), result.Values[catgen.UsageTargetInputTokens])
		require.Equal(t, int64(12), result.Values[catgen.UsageTargetCachedInputTokens])
		require.Equal(t, int64(5), result.Values[catgen.UsageTargetCacheWriteTokens5m])
		require.Equal(t, int64(8), result.Values[catgen.UsageTargetOutputTokens])
	}
}
