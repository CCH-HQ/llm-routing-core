// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"encoding/json"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog/fields"
	fieldsgen "github.com/CCH-HQ/llm-routing-core/catalog/fields/gen"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

type pathSegment struct {
	name, shape, selKey, selValue string
}

var segmentPattern = regexp.MustCompile(`^(.*?)((?:\[\]|\{\})*)(?:\(([^=()]+)=([^()]*)\))?$`)

func splitFieldPath(t *testing.T, p string) []pathSegment {
	t.Helper()
	var parts []string
	start, depth := 0, 0
	for i := 0; i < len(p); i++ {
		switch p[i] {
		case '\\':
			i++
		case '(':
			depth++
		case ')':
			depth--
		case '.':
			if depth == 0 {
				parts = append(parts, p[start:i])
				start = i + 1
			}
		}
	}
	parts = append(parts, p[start:])
	out := make([]pathSegment, 0, len(parts))
	for _, part := range parts {
		m := segmentPattern.FindStringSubmatch(part)
		require.NotNil(t, m, "field path %q segment %q", p, part)
		out = append(out, pathSegment{name: m[1], shape: m[2], selKey: m[3], selValue: m[4]})
	}
	return out
}

func joinSegments(segs []pathSegment) string {
	parts := make([]string, len(segs))
	for i, s := range segs {
		parts[i] = s.name + s.shape
		if s.selKey != "" {
			parts[i] += "(" + s.selKey + "=" + s.selValue + ")"
		}
	}
	return strings.Join(parts, ".")
}

type requestFields map[string]*fieldsgen.Field

func (rf requestFields) documents(t *testing.T, want string) (string, bool) {
	t.Helper()
	w := splitFieldPath(t, want)
	var hits []string
	for path, f := range rf {
		if f.Deprecated {
			continue
		}
		got := splitFieldPath(t, path)
		if len(got) < len(w) {
			continue
		}
		ok := true
		for i := range w {
			if got[i].name != w[i].name || got[i].shape != w[i].shape {
				ok = false
				break
			}
			if w[i].selKey == "" || (got[i].selKey == w[i].selKey && got[i].selValue == w[i].selValue) {
				continue
			}
			if got[i].selKey != "" {
				ok = false
				break
			}
			disc, exists := rf[joinSegments(got[:i+1])+"."+w[i].selKey]
			if !exists || !allowsValue(t, disc, w[i].selValue) {
				ok = false
				break
			}
		}
		if ok {
			hits = append(hits, path)
		}
	}
	if len(hits) == 0 {
		return "", false
	}
	sort.Strings(hits)
	return hits[0], true
}

func allowsValue(t *testing.T, f *fieldsgen.Field, v string) bool {
	t.Helper()
	if len(f.Const) > 0 {
		var c any
		require.NoError(t, json.Unmarshal(f.Const, &c))
		return c == v
	}
	if len(f.Enum) > 0 {
		var values []any
		require.NoError(t, json.Unmarshal(f.Enum, &values))
		return slices.Contains(values, any(v))
	}
	return true
}

var featureCapability = map[catgen.RequestFeatureFeature]string{
	catgen.RequestFeatureFeatureTools:          CapabilityTools,
	catgen.RequestFeatureFeatureToolChoice:     CapabilityTools,
	catgen.RequestFeatureFeatureResponseFormat: CapabilityResponseSchema,
	catgen.RequestFeatureFeatureFileInput:      CapabilityFile,
}

type notProjected struct {
	field, reason string
}

var capabilityNotProjected = map[string]map[string]notProjected{
	"xai.conversation.chat_completions.create": {
		CapabilityWebSearch: {"web_search_options", "官方 ChatRequest 写明 live search 已下线,设置这个字段的请求失败"},
	},
}

var hostedToolBranch = regexp.MustCompile(`^(tools\[\]\(type=([^()=]+)\))`)

func TestProjectedCapabilitiesCoverDocumentedRequestFields(t *testing.T) {
	cat, err := fieldsgen.Load()
	require.NoError(t, err)
	byEndpoint := map[string]requestFields{}
	for i := range cat.Fields {
		f := &cat.Fields[i]
		if f.Surface != fieldsgen.FieldSurfaceRequest {
			continue
		}
		if byEndpoint[f.Endpoint] == nil {
			byEndpoint[f.Endpoint] = requestFields{}
		}
		byEndpoint[f.Endpoint][f.Path] = f
	}
	peers := map[[2]string][]*catgen.Endpoint{}
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		peers[[2]string{ep.Format, ep.Operation}] = append(peers[[2]string{ep.Format, ep.Operation}], ep)
	}
	exempted := map[[2]string]bool{}
	checked := 0
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		if !ep.Eligibility.ProviderOutbound || !ep.Runtime.Supported {
			continue
		}
		own := byEndpoint[ep.Key]
		if len(own) == 0 {
			continue
		}
		checked++

		evidence := map[string]map[string]string{}
		note := func(capability, want, hit, why string) {
			if evidence[capability] == nil {
				evidence[capability] = map[string]string{}
			}
			evidence[capability][want] = "官方字段 " + hit + "," + why
		}
		for _, peer := range peers[[2]string{ep.Format, ep.Operation}] {
			if peer.Key == ep.Key {
				continue
			}
			for path, f := range byEndpoint[peer.Key] {
				if f.SemanticField == "" {
					continue
				}
				sf, ok := fields.SemanticField(f.SemanticField)
				require.True(t, ok, f.Key)
				for _, capability := range semanticFieldCapabilities(sf) {

					if capability == CapabilityMedia || capability == CapabilityFile {
						continue
					}
					if hit, ok := own.documents(t, path); ok {
						note(capability, path, hit, "同格式端点 "+peer.Key+" 在这里挂了 "+f.SemanticField)
					}
				}
			}
		}

		hosted := map[string]bool{}
		for path := range own {
			hosted[path] = true
		}
		for _, feature := range ep.RequestFeatures {
			for _, p := range feature.Paths {
				hosted[p.Path] = true
			}
			capability, ok := featureCapability[feature.Feature]
			if !ok {
				continue
			}
			for _, p := range feature.Paths {
				if hit, ok := own.documents(t, p.Path); ok {
					note(capability, p.Path, hit, "请求事实 "+string(feature.Feature)+" 读这里")
				}
			}
		}
		for path := range hosted {
			m := hostedToolBranch.FindStringSubmatch(path)
			if m == nil {
				continue
			}
			kind := string(canonical.HostedToolKind(canonical.Tool{Type: m[2]}))
			if kind == "" {
				continue
			}
			if hit, ok := own.documents(t, m[1]); ok {
				note(kind, m[1], hit, "托管网络工具的分支")
			}
		}
		r, err := ResolveOutbound(ep.Key)
		require.NoError(t, err, ep.Key)
		caps, err := ProjectCapabilities(r)
		require.NoError(t, err, ep.Key)
		for capability, fieldsByPath := range evidence {
			if caps.Supports(capability) {
				continue
			}
			if exemption, ok := capabilityNotProjected[ep.Key][capability]; ok {
				_, documented := fieldsByPath[exemption.field]
				require.True(t, documented, "%s 的 %s 豁免写的字段 %s 不是这个能力的官方字段 %v", ep.Key, capability, exemption.field, fieldsByPath)
				exempted[[2]string{ep.Key, capability}] = true
				continue
			}
			for path, why := range fieldsByPath {
				t.Errorf("%s 的官方请求 schema 写了 %s 的字段 %s(%s),ProjectCapabilities 却不承载它:给字段挂上能力词表 ID(spec/supplements/fields)", ep.Key, capability, path, why)
			}
		}
	}
	require.Greater(t, checked, 50, "有请求字段的出站端点太少,字段目录没有加载")
	for key, byCapability := range capabilityNotProjected {
		for capability, exemption := range byCapability {
			require.True(t, exempted[[2]string{key, capability}],
				"%s 的 %s 豁免(%s:%s)已经不成立:端点承载了这个能力或官方字段不在了,删掉这一条", key, capability, exemption.field, exemption.reason)
		}
	}
}

var familyCapability = map[string]catgen.OperationCapability{
	catgen.EndpointTypeIDImage:    catgen.OperationCapabilityImage,
	catgen.EndpointTypeIDVideo:    catgen.OperationCapabilityVideo,
	catgen.EndpointTypeIDAudio:    catgen.OperationCapabilityAudio,
	catgen.EndpointTypeIDRealtime: catgen.OperationCapabilityRealtime,
	catgen.EndpointTypeIDFile:     catgen.OperationCapabilityFile,
	catgen.EndpointTypeIDCache:    catgen.OperationCapabilityCache,
}

type documentedOperationCapability struct {
	capabilities []catgen.OperationCapability
	basis        string
}

const (
	opImage       = catgen.OperationCapabilityImage
	opAudio       = catgen.OperationCapabilityAudio
	opAudioOutput = catgen.OperationCapabilityAudioOutput
	opVideo       = catgen.OperationCapabilityVideo
	opRealtime    = catgen.OperationCapabilityRealtime
)

var documentedOperationCapabilities = map[string]documentedOperationCapability{
	"cerebras.conversation.chat_completions.create":                      {[]catgen.OperationCapability{opImage}, "inference-docs.cerebras.ai:user content 的 image_url(base64 data URI)"},
	"cohere.conversation.cohere_chat.create":                             {[]catgen.OperationCapability{opImage}, "docs.cohere.com/v2/docs/image-inputs:messages[].content 的 image_url"},
	"deepinfra.conversation.anthropic_messages.create":                   {[]catgen.OperationCapability{opImage}, "docs.deepinfra.com/integrations/anthropic:Messages content 的 image 块"},
	"deepinfra.conversation.chat_completions.create":                     {[]catgen.OperationCapability{opImage, opAudio}, "api.deepinfra.com/openapi.json:image_url 与 input_audio / audio_url"},
	"deepinfra.conversation.responses.create":                            {[]catgen.OperationCapability{opImage}, "docs.deepinfra.com/apis/responses:input_image"},
	"fireworks.conversation.anthropic_messages.create":                   {[]catgen.OperationCapability{opImage}, "docs.fireworks.ai/tools-sdks/anthropic-compatibility:image 块"},
	"fireworks.conversation.chat_completions.create":                     {[]catgen.OperationCapability{opImage}, "docs.fireworks.ai/api-reference/post-chatcompletions:image_url"},
	"fireworks.conversation.responses.create":                            {[]catgen.OperationCapability{opImage}, "docs.fireworks.ai/guides/response-api:input_image"},
	"huggingface.conversation.chat_completions.create":                   {[]catgen.OperationCapability{opImage}, "huggingface.co/docs/inference-providers/tasks/chat-completion:image_url"},
	"huggingface.conversation.responses.create":                          {[]catgen.OperationCapability{opImage}, "huggingface.co/docs/inference-providers/guides/responses-api:input_image"},
	"mistral.conversation.chat_completions.create":                       {[]catgen.OperationCapability{opImage, opAudio}, "docs.mistral.ai/openapi.yaml:image_url 与 input_audio"},
	"mistral.conversation.responses.create":                              {[]catgen.OperationCapability{opImage}, "docs.mistral.ai/openapi.yaml:Responses input_image"},
	"nvidia_nim.conversation.chat_completions.create":                    {[]catgen.OperationCapability{opImage}, "docs.api.nvidia.com/nim/reference/llm-apis:VLM 的 image_url"},
	"ollama.conversation.anthropic_messages.create":                      {[]catgen.OperationCapability{opImage}, "docs.ollama.com/api/anthropic-compatibility:base64 image 块"},
	"ollama.conversation.chat_completions.create":                        {[]catgen.OperationCapability{opImage, opAudio}, "docs.ollama.com/api/openai-compatibility:base64 image_url 与 input_audio"},
	"ollama.conversation.ollama_chat.create":                             {[]catgen.OperationCapability{opImage}, "docs.ollama.com/api/chat:messages[].images"},
	"ollama.conversation.responses.create":                               {[]catgen.OperationCapability{opImage}, "docs.ollama.com/api/openai-compatibility:Responses input_image"},
	"openrouter.conversation.anthropic_messages.create":                  {[]catgen.OperationCapability{opImage}, "openrouter.ai/docs/api-reference/messages:image 块"},
	"openrouter.conversation.chat_completions.create":                    {[]catgen.OperationCapability{opImage, opAudio}, "openrouter.ai/openapi.json:image_url 与 input_audio"},
	"openrouter.conversation.responses.create":                           {[]catgen.OperationCapability{opImage}, "openrouter.ai/docs/api-reference/responses/overview:input_image"},
	"perplexity.conversation.chat_completions.create":                    {[]catgen.OperationCapability{opImage}, "docs.perplexity.ai/docs/legacy/sonar/media:image_url"},
	"perplexity.conversation.chat_completions.create~sonar":              {[]catgen.OperationCapability{opImage}, "docs.perplexity.ai/docs/legacy/sonar/media:image_url"},
	"together.conversation.anthropic_messages.create":                    {[]catgen.OperationCapability{opImage}, "docs.together.ai/docs/inference/messages-api:image 块"},
	"together.conversation.chat_completions.create":                      {[]catgen.OperationCapability{opImage, opAudio}, "docs.together.ai/openapi.yaml:image_url 与 input_audio"},
	"together.conversation.responses.create":                             {[]catgen.OperationCapability{opImage}, "docs.together.ai/docs/inference/responses-api:input_image"},
	"vllm.conversation.anthropic_messages.create":                        {[]catgen.OperationCapability{opImage}, "docs.vllm.ai:Anthropic Messages image 块"},
	"vllm.conversation.chat_completions.create":                          {[]catgen.OperationCapability{opImage, opAudio}, "docs.vllm.ai:image_url 与 input_audio / audio_url"},
	"vllm.conversation.responses.create":                                 {[]catgen.OperationCapability{opImage}, "docs.vllm.ai:Responses input_image"},
	"deepinfra.audio.speech":                                             {[]catgen.OperationCapability{opAudio, opAudioOutput}, "api.deepinfra.com/openapi.json POST /v1/openai/audio/speech"},
	"groq.audio.speech":                                                  {[]catgen.OperationCapability{opAudio, opAudioOutput}, "console.groq.com/docs/api-reference#audio-speech"},
	"ollama.audio.speech":                                                {[]catgen.OperationCapability{opAudio, opAudioOutput}, "docs.ollama.com/api/openai-compatibility POST /v1/audio/speech"},
	"together.audio.speech":                                              {[]catgen.OperationCapability{opAudio, opAudioOutput}, "docs.together.ai/reference/audio-speech"},
	"vllm.audio.speech":                                                  {[]catgen.OperationCapability{opAudio, opAudioOutput}, "github.com/ggml-org/llama.cpp/blob/master/tools/server/README.md POST /v1/audio/speech"},
	"amazon_bedrock.conversation.anthropic_messages.create":              {[]catgen.OperationCapability{opImage}, "docs.aws.amazon.com/bedrock/latest/userguide/inference-messages-api.html:Vision image 块"},
	"amazon_bedrock.conversation.anthropic_messages.create~mantle":       {[]catgen.OperationCapability{opImage}, "docs.aws.amazon.com/bedrock/latest/userguide/inference-messages-api.html:Vision image 块"},
	"amazon_bedrock.conversation.anthropic_messages.create~mantle_sigv4": {[]catgen.OperationCapability{opImage}, "docs.aws.amazon.com/bedrock/latest/userguide/inference-messages-api.html:Vision image 块"},
	"amazon_bedrock.conversation.anthropic_messages.create~sigv4":        {[]catgen.OperationCapability{opImage}, "docs.aws.amazon.com/bedrock/latest/userguide/inference-messages-api.html:Vision image 块"},
	"amazon_bedrock.conversation.chat_completions.create":                {[]catgen.OperationCapability{opImage}, "docs.aws.amazon.com/bedrock/latest/userguide/inference-chat-completions.html:image_url 内容块,无音频"},
	"amazon_bedrock.conversation.chat_completions.create~mantle":         {[]catgen.OperationCapability{opImage}, "docs.aws.amazon.com/bedrock/latest/userguide/inference-chat-completions.html:image_url 内容块,无音频"},
	"amazon_bedrock.conversation.chat_completions.create~mantle_sigv4":   {[]catgen.OperationCapability{opImage}, "docs.aws.amazon.com/bedrock/latest/userguide/inference-chat-completions.html:image_url 内容块,无音频"},
	"amazon_bedrock.conversation.chat_completions.create~sigv4":          {[]catgen.OperationCapability{opImage}, "docs.aws.amazon.com/bedrock/latest/userguide/inference-chat-completions.html:image_url 内容块,无音频"},
	"amazon_bedrock.conversation.converse.create":                        {[]catgen.OperationCapability{opImage, opAudio}, "docs.aws.amazon.com/bedrock/latest/APIReference/API_runtime_ContentBlock.html:image 与 audio 内容块"},
	"amazon_bedrock.conversation.converse.create~sigv4":                  {[]catgen.OperationCapability{opImage, opAudio}, "docs.aws.amazon.com/bedrock/latest/APIReference/API_runtime_ContentBlock.html:image 与 audio 内容块"},
	"amazon_bedrock.conversation.responses.create":                       {[]catgen.OperationCapability{opImage}, "docs.aws.amazon.com/bedrock/latest/userguide/inference-responses-api.html:input_image 与 input_file"},
	"amazon_bedrock.conversation.responses.create~mantle":                {[]catgen.OperationCapability{opImage}, "docs.aws.amazon.com/bedrock/latest/userguide/inference-responses-api.html:input_image 与 input_file"},
	"amazon_bedrock.conversation.responses.create~mantle_sigv4":          {[]catgen.OperationCapability{opImage}, "docs.aws.amazon.com/bedrock/latest/userguide/inference-responses-api.html:input_image 与 input_file"},
	"amazon_bedrock.conversation.responses.create~sigv4":                 {[]catgen.OperationCapability{opImage}, "docs.aws.amazon.com/bedrock/latest/userguide/inference-responses-api.html:input_image 与 input_file"},
	"ark.conversation.anthropic_messages.create":                         {[]catgen.OperationCapability{opImage}, "www.volcengine.com/docs/82379/2655179:Messages content 的 image 与 document 块"},
	"ark.conversation.chat_completions.create":                           {[]catgen.OperationCapability{opImage, opAudio}, "www.volcengine.com/docs/82379/1494384:image_url 与 input_audio,没有音频输出"},
	"ark.conversation.responses.create":                                  {[]catgen.OperationCapability{opImage}, "www.volcengine.com/docs/82379/1569618:input_image 与 input_file"},
	"dashscope.conversation.anthropic_messages.create":                   {[]catgen.OperationCapability{opImage}, "docs.qwencloud.com/api-reference/chat/anthropic:Messages content 的 image 块"},
	"dashscope.conversation.chat_completions.create":                     {[]catgen.OperationCapability{opImage, opAudio, opAudioOutput}, "docs.qwencloud.com/api-reference/chat/openai-chat:image_url、input_audio、modalities 与 audio"},
	"dashscope.conversation.chat_completions.create~native":              {[]catgen.OperationCapability{}, "docs.qwencloud.com/api-reference/chat/dashscope:text-generation/generation 仅纯文本模型"},
	"dashscope.conversation.chat_completions.create~native_multimodal":   {[]catgen.OperationCapability{opImage, opAudio}, "docs.qwencloud.com/api-reference/chat/dashscope:multimodal-generation/generation 支持 image 与 audio 输入"},
	"dashscope.conversation.responses.create":                            {[]catgen.OperationCapability{opImage}, "docs.qwencloud.com/api-reference/chat/openai-responses:input_image 与 input_file"},
	"hunyuan.conversation.anthropic_messages.create":                     {[]catgen.OperationCapability{}, "cloud.tencent.com/document/product/1729/127293:仅支持 text、thinking、tool_use、tool_result,没有图像块"},
	"hunyuan.conversation.chat_completions.create":                       {[]catgen.OperationCapability{opImage}, "cloud.tencent.com/document/product/1729/111007:image_url 图像理解"},
	"hunyuan.conversation.chat_completions.create~tc3":                   {[]catgen.OperationCapability{opImage}, "cloud.tencent.com/document/product/1729/105701:Contents[].ImageUrl"},
	"infiniai.conversation.anthropic_messages.create":                    {[]catgen.OperationCapability{opImage}, "docs.infini-ai.com/openapi/maas-v1.openapi.yaml:Messages image 块"},
	"infiniai.conversation.chat_completions.create":                      {[]catgen.OperationCapability{opImage}, "docs.infini-ai.com/openapi/maas-v1.openapi.yaml:image_url"},
	"modelscope.conversation.anthropic_messages.create":                  {[]catgen.OperationCapability{opImage}, "modelscope.cn/docs/model-service/API-Inference/intro:Messages image 块"},
	"modelscope.conversation.chat_completions.create":                    {[]catgen.OperationCapability{opImage}, "modelscope.cn/docs/model-service/API-Inference/intro:视觉模型 image_url"},
	"ppio.conversation.anthropic_messages.create":                        {[]catgen.OperationCapability{opImage}, "ppio.com/docs/model/llm-anthropic-compatibility:Messages image 块"},
	"ppio.conversation.chat_completions.create":                          {[]catgen.OperationCapability{opImage, opAudio, opAudioOutput}, "ppio.com/docs/models/reference-llm-create-chat-completion:image_url、input_audio 与 modalities[text,audio]"},
	"ppio.conversation.responses.create":                                 {[]catgen.OperationCapability{opImage}, "ppio.com/docs/model/llm-thinking-mode:Responses input_image"},
	"siliconflow.conversation.anthropic_messages.create":                 {[]catgen.OperationCapability{opImage}, "docs.siliconflow.cn/docs/api/messages-post:Messages image 块"},
	"siliconflow.conversation.chat_completions.create":                   {[]catgen.OperationCapability{opImage, opAudio}, "docs.siliconflow.cn/docs/api/chat-completions-post:image_url 与 audio_url"},
	"tokenhub.conversation.anthropic_messages.create":                    {[]catgen.OperationCapability{opImage}, "cloud.tencent.com/document/product/1823/135874:Messages image 与 document 块"},
	"tokenhub.conversation.chat_completions.create":                      {[]catgen.OperationCapability{opImage}, "cloud.tencent.com/document/product/1823/135872:image_url;modalities 与 audio 静默忽略"},
	"tokenhub.conversation.responses.create":                             {[]catgen.OperationCapability{opImage}, "cloud.tencent.com/document/product/1823/135873:input_image 与 input_file"},
	"anthropic.conversation.anthropic_messages.create":                   {[]catgen.OperationCapability{opImage}, "Messages content 的 image 块(docs.anthropic.com/en/api/messages)"},
	"azure.conversation.anthropic_messages.create":                       {[]catgen.OperationCapability{opImage}, "learn.microsoft.com/en-us/azure/foundry/foundry-models/how-to/use-foundry-models-claude:Anthropic Messages image 块"},
	"azure.conversation.chat_completions.create":                         {[]catgen.OperationCapability{opImage, opAudio, opAudioOutput}, "learn.microsoft.com/en-us/azure/ai-services/openai/reference#chat-completions:image_url、input_audio、modalities、audio"},
	"azure_inference.conversation.chat_completions.create":               {[]catgen.OperationCapability{opImage, opAudio}, "ModelInference 2024-05-01-preview.json:ChatMessageContentItem 支持 image_url、input_audio、audio_url,无音频输出"},
	"azure.conversation.responses.create":                                {[]catgen.OperationCapability{opImage}, "learn.microsoft.com/en-us/azure/foundry/openai/how-to/responses:InputContent 支持 input_text、input_image、input_file"},
	"azure.conversation.responses.create~dated":                          {[]catgen.OperationCapability{opImage}, "AOAI-PREV createResponse:InputContent 支持 input_text、input_image、input_file"},
	"azure.conversation.chat_completions.create~dated":                   {[]catgen.OperationCapability{opImage, opAudio, opAudioOutput}, "learn.microsoft.com/en-us/azure/ai-services/openai/reference#chat-completions:image_url、input_audio、modalities、audio"},
	"deepseek.conversation.anthropic_messages.create":                    {[]catgen.OperationCapability{opImage}, "api-docs.deepseek.com/api/create-message:image 内容块,没有音频"},
	"deepseek.conversation.chat_completions.create":                      {[]catgen.OperationCapability{opImage}, "api-docs.deepseek.com/api/create-chat-completion:user content 的 image_url 与 file,没有音频"},
	"deepseek.conversation.chat_completions.create~beta":                 {[]catgen.OperationCapability{opImage}, "api-docs.deepseek.com/guides/chat_prefix_completion:与稳定版同形"},
	"xai.conversation.anthropic_messages.create":                         {[]catgen.OperationCapability{opImage}, "vendor@xai MessageContentPart 的 image 块;没有 document 与音频块"},
	"openai.conversation.chat_completions.create":                        {[]catgen.OperationCapability{opImage, opAudio, opAudioOutput}, "vendor@openai ChatCompletionRequestUserMessageContentPart 的 image_url、input_audio;CreateChatCompletionRequest 的 modalities、audio"},
	"xai.conversation.chat_completions.create":                           {[]catgen.OperationCapability{opImage}, "vendor@xai ContentPart 有 image_url 与 file,没有 input_audio;ChatRequest 没有 modalities / audio"},
	"google.conversation.gemini_generate_content.create": {[]catgen.OperationCapability{opImage, opAudio, opAudioOutput},
		"Discovery Part.inlineData / fileData(任意 MIME);GenerationConfig.responseModalities 的 AUDIO 与 speechConfig"},
	"google.conversation.interactions.create": {[]catgen.OperationCapability{opImage, opAudio, opAudioOutput, opVideo},
		"ai.google.dev/api/interactions-api#Resource:Content 的 image、audio、video 内容;AudioResponseFormat"},
	"google.conversation.gemini_generate_content.create~v1": {[]catgen.OperationCapability{opImage, opAudio, opAudioOutput},
		"v1 Discovery Part.inlineData / fileData(任意 MIME);GenerationConfig.responseModalities 的 AUDIO"},
	"google.conversation.anthropic_messages.create~vertex": {[]catgen.OperationCapability{opImage},
		"platform.claude.com/docs/en/build-with-claude/claude-on-vertex-ai:Claude Messages 支持 base64 image 与 document,不含音频/视频输入输出"},
	"google.conversation.chat_completions.create~openai": {[]catgen.OperationCapability{opImage, opAudio},
		"aistudio.google.com/docs/openai:image_url 与 input_audio"},
	"google.conversation.chat_completions.create~vertex": {[]catgen.OperationCapability{opImage, opAudio, opAudioOutput},
		"cloud.google.com/vertex-ai/generative-ai/docs/multimodal/call-vertex-using-openai-library:image_url、input_audio 与 modalities audio/image/text"},
	"google.conversation.gemini_generate_content.create~vertex": {[]catgen.OperationCapability{opImage, opAudio, opAudioOutput},
		"Vertex AI Discovery Part.inlineData / fileData(任意 MIME);GenerationConfig.responseModalities 的 AUDIO 与 speechConfig"},
	"google.conversation.gemini_generate_content.create~vertex_express": {[]catgen.OperationCapability{opImage, opAudio, opAudioOutput},
		"Vertex AI Express Mode Discovery Part.inlineData / fileData(任意 MIME);GenerationConfig.responseModalities 的 AUDIO 与 speechConfig"},
	"google.conversation.interactions.create~v1": {[]catgen.OperationCapability{opImage, opAudio, opAudioOutput, opVideo},
		"ai.google.dev/api/interactions-api-v1#Resource:Content 的 image、audio、video 内容;AudioResponseFormat"},
	"groq.conversation.chat_completions.create":                      {[]catgen.OperationCapability{opImage}, "console.groq.com/docs/api-reference#ChatCompletionRequestMessageContentPartImage:image_url content part"},
	"minimax.conversation.anthropic_messages.create":                 {[]catgen.OperationCapability{opImage}, "platform.minimaxi.com/docs/api-reference/text-chat-anthropic:支持图片与视频输入,没有音频"},
	"minimax.conversation.chat_completions.create":                   {[]catgen.OperationCapability{opImage}, "platform.minimaxi.com/docs/api-reference/text-chat-openai:支持 image_url 与 video_url,没有音频"},
	"minimax.conversation.chat_completions.create~chatcompletion_v2": {[]catgen.OperationCapability{opImage}, "platform.minimaxi.com/docs/api-reference/text-post:支持 text 与 image_url,没有音频"},
	"moonshot.conversation.anthropic_messages.create":                {[]catgen.OperationCapability{opImage}, "platform.moonshot.cn/docs/api/messages:image 内容块,没有音频"},
	"moonshot.conversation.chat_completions.create":                  {[]catgen.OperationCapability{opImage}, "platform.moonshot.cn/docs/api/chat:content 支持 text、image_url,没有音频"},
	"qianfan.conversation.chat_completions.create":                   {[]catgen.OperationCapability{opImage}, "cloud.baidu.com/doc/qianfan-api/s/ymwbl48ky:支持 image_url 与 video_url,没有 input_audio"},
	"zhipu.conversation.anthropic_messages.create":                   {[]catgen.OperationCapability{opImage}, "docs.bigmodel.cn/cn/guide/develop/claude/introduction:Anthropic Messages 兼容接口支持图片,没有音频"},
	"zhipu.conversation.chat_completions.create":                     {[]catgen.OperationCapability{opImage, opAudio, opAudioOutput}, "docs.bigmodel.cn/llms/api/llm-completion/chat-completions:视觉变体 image_url,音频变体 input_audio 与 choices[].message.audio"},
	"zhipu.conversation.responses.create":                            {[]catgen.OperationCapability{opImage}, "docs.bigmodel.cn/cn/guide/develop/responses/introduction:input_text、input_image、input_file"},
	"openai.conversation.responses.create":                           {[]catgen.OperationCapability{opImage, opAudio, opVideo}, "vendor@openai ResponsesUserInputContent:input_image、input_audio(InputAudioParam)与 input_video_reference(VideoReferenceParam,video_read 工具读取)"},
	"xai.conversation.responses.create":                              {[]catgen.OperationCapability{opImage}, "vendor@xai ModelInputContentItem 只有 input_text、output_text、input_image、input_file"},

	"amazon_polly.audio.speech":       {[]catgen.OperationCapability{opAudio, opAudioOutput}, "docs.aws.amazon.com/polly/latest/dg/API_SynthesizeSpeech.html"},
	"azure.audio.speech":              {[]catgen.OperationCapability{opAudio, opAudioOutput}, "learn.microsoft.com/en-us/azure/foundry/openai/reference-preview-latest:Create speech"},
	"azure.audio.speech~dated":        {[]catgen.OperationCapability{opAudio, opAudioOutput}, "AOAI-PREV createSpeechRequest"},
	"dashscope.audio.speech":          {[]catgen.OperationCapability{opAudio, opAudioOutput}, "help.aliyun.com/zh/model-studio/qwen-tts"},
	"deepgram.audio.speech":           {[]catgen.OperationCapability{opAudio, opAudioOutput}, "developers.deepgram.com/reference/text-to-speech-api/speak"},
	"elevenlabs.audio.speech":         {[]catgen.OperationCapability{opAudio, opAudioOutput}, "vendor@elevenlabs POST /v1/text-to-speech/{voice_id}"},
	"google.audio.speech~cloud_tts":   {[]catgen.OperationCapability{opAudio, opAudioOutput}, "cloud.google.com/text-to-speech/docs/reference/rest/v1/text/synthesize"},
	"minimax.audio.speech":            {[]catgen.OperationCapability{opAudio, opAudioOutput}, "platform.minimax.io/docs/api-reference/speech-t2a-http"},
	"minimax.audio.speech~async":      {[]catgen.OperationCapability{opAudio, opAudioOutput}, "platform.minimax.io/docs/api-reference/speech-t2a-async-create"},
	"mistral.audio.speech":            {[]catgen.OperationCapability{opAudio, opAudioOutput}, "vendor@mistral 语音合成"},
	"siliconflow.audio.speech":        {[]catgen.OperationCapability{opAudio, opAudioOutput}, "docs.siliconflow.cn/docs/api/audio-speech-post"},
	"openai.audio.speech":             {[]catgen.OperationCapability{opAudio, opAudioOutput}, "vendor@openai CreateSpeechRequest"},
	"volcspeech.audio.speech":         {[]catgen.OperationCapability{opAudio, opAudioOutput}, "www.volcengine.com/docs/6561 语音合成 HTTP 接口"},
	"volcspeech.audio.speech~chunked": {[]catgen.OperationCapability{opAudio, opAudioOutput}, "www.volcengine.com/docs/6561/2528925 语音合成逐行 JSON 接口"},
	"xai.audio.speech":                {[]catgen.OperationCapability{opAudio, opAudioOutput}, "docs.x.ai 语音合成"},
	"fal.model3d.generate":            {[]catgen.OperationCapability{opImage}, "fal.ai/models/fal-ai/trellis/api 的 image_url"},
	"fal.model3d.generate~app":        {[]catgen.OperationCapability{opImage}, "fal.ai/models/fal-ai/hunyuan3d/v2/api 的 input_image_url"},
	"fal.model3d.generate~app4":       {[]catgen.OperationCapability{opImage}, "fal.ai hunyuan3d/v2/multi-view 的多视角图片"},
	"hunyuan3d.model3d.generate":      {[]catgen.OperationCapability{opImage}, "cloud.tencent.com/document/api/1804/123447 的 ImageBase64 / ImageUrl / MultiViewImages"},
	"hunyuan3d.model3d.generate~rapid": {[]catgen.OperationCapability{opImage},
		"cloud.tencent.com/document/api/1804/123463 的 ImageBase64 / ImageUrl"},
	"meshy.model3d.generate":       {[]catgen.OperationCapability{opImage}, "vendor@meshy /v2/text-to-3d 的 texture_image_url"},
	"meshy.model3d.generate~image": {[]catgen.OperationCapability{opImage}, "vendor@meshy /v1/image-to-3d 的 image_url"},
	"replicate.model3d.generate":   {[]catgen.OperationCapability{opImage}, "replicate.com/firtoz/trellis 的 images"},
	"rodin.model3d.generate":       {[]catgen.OperationCapability{opImage}, "docs.hyper3d.ai/en/api-specification/rodin-gen2-5 的 images"},
	"stability.model3d.generate":   {[]catgen.OperationCapability{opImage}, "platform.stability.ai stable-fast-3d 的 image"},
	"tripo.model3d.generate":       {[]catgen.OperationCapability{opImage}, "platform.tripo3d.ai/docs/generation 的 image_to_model"},

	"openai.container.file.create": {[]catgen.OperationCapability{catgen.OperationCapabilityFile},
		"vendor@openai CreateContainerFileBody 的 multipart file 或 JSON file_id"},

	"azure.realtime.session.connect": {[]catgen.OperationCapability{opRealtime, opAudio, opAudioOutput}, "learn.microsoft.com/en-us/azure/foundry/openai/how-to/realtime-audio-websockets"},
	"openai.realtime.call.create":    {[]catgen.OperationCapability{opRealtime, opAudio, opAudioOutput}, "platform.openai.com/docs/guides/realtime-sip"},
	"openai.realtime.live.connect":   {[]catgen.OperationCapability{opRealtime, opAudio, opAudioOutput}, "OpenAI Realtime 语音会话"},
	"openai.realtime.live.create":    {[]catgen.OperationCapability{opRealtime, opAudio, opAudioOutput}, "OpenAI Realtime 语音会话"},
	"openai.realtime.session.connect": {[]catgen.OperationCapability{opRealtime, opAudio, opAudioOutput},
		"OpenAI Realtime 的 input_audio_buffer.append 与 response.output_audio.delta"},
	"xai.realtime.session.connect": {[]catgen.OperationCapability{opRealtime, opAudio, opAudioOutput}, "docs.x.ai/developers/model-capabilities/audio/voice-agent"},
	"dashscope.realtime.session.connect": {[]catgen.OperationCapability{opRealtime, opAudio, opAudioOutput},
		"www.alibabacloud.com/help/zh/model-studio/realtime(Qwen-Omni / ASR / TTS Realtime)"},
	"dashscope.realtime.session.connect~inference": {[]catgen.OperationCapability{opRealtime, opAudio, opAudioOutput},
		"百炼 inference 协议的 Fun-ASR、Paraformer 实时识别与 CosyVoice 实时合成"},
	"mistral.realtime.session.connect": {[]catgen.OperationCapability{opRealtime, opAudio},
		"docs.mistral.ai/studio/audio/speech_to_text/realtime_transcription:只回转写文本"},
	"volcspeech.realtime.session.connect~sauc":          {[]catgen.OperationCapability{opRealtime, opAudio}, "www.volcengine.com/docs/6561/1354869:流式识别只回识别文本"},
	"volcspeech.realtime.session.connect~sauc_async":    {[]catgen.OperationCapability{opRealtime, opAudio}, "www.volcengine.com/docs/6561/1354869:流式识别只回识别文本"},
	"volcspeech.realtime.session.connect~sauc_nostream": {[]catgen.OperationCapability{opRealtime, opAudio}, "www.volcengine.com/docs/6561/1354869:流式识别只回识别文本"},
	"volcspeech.realtime.session.connect~tts": {[]catgen.OperationCapability{opRealtime, opAudioOutput},
		"www.volcengine.com/docs/6561/1329505:双向流式合成接收文本、回音频"},
	"elevenlabs.realtime.session.connect~stream_input": {[]catgen.OperationCapability{opRealtime, opAudioOutput},
		"elevenlabs.io/docs/api-reference/text-to-speech/v-1-text-to-speech-voice-id-stream-input:接收文本、回音频"},
	"minimax.realtime.session.connect~ws": {[]catgen.OperationCapability{opRealtime, opAudioOutput},
		"platform.minimax.io/docs/api-reference/speech-t2a-websocket:接收文本、回音频"},
}

func TestOperationCapabilitiesAreDocumented(t *testing.T) {
	listed := map[string]bool{}
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		if !ep.Eligibility.ProviderOutbound || !ep.Runtime.Supported {
			continue
		}
		op, ok := Operation(ep.Operation)
		require.True(t, ok, ep.Key)
		beyondFamily := slices.ContainsFunc(op.Capabilities, func(c catgen.OperationCapability) bool {
			return c != familyCapability[ep.EndpointType]
		})
		if !beyondFamily {
			continue
		}
		doc, ok := documentedOperationCapabilities[ep.Key]
		if !ok {
			t.Errorf("%s 的 operation %s 声明了 %v:在 documentedOperationCapabilities 登记官方文档给出的能力", ep.Key, ep.Operation, op.Capabilities)
			continue
		}
		listed[ep.Key] = true
		require.ElementsMatch(t, doc.capabilities, ep.OperationCapabilities,
			"%s 承载的 operation 能力与官方文档(%s)不一致:用 x-cchp-operationCapabilities 声明", ep.Key, doc.basis)
		r, err := ResolveOutbound(ep.Key)
		require.NoError(t, err, ep.Key)
		caps, err := ProjectCapabilities(r)
		require.NoError(t, err, ep.Key)
		for _, c := range []catgen.OperationCapability{opImage, opAudio, opAudioOutput, opVideo, opRealtime} {
			require.Equal(t, slices.Contains(doc.capabilities, c), caps.Supports(string(c)), "%s 的 %s", ep.Key, c)
		}
	}
	for key := range documentedOperationCapabilities {
		require.True(t, listed[key], "%s 不是声明了族外能力的出站端点,删掉这一条", key)
	}
}

func TestFieldPathDocumentation(t *testing.T) {
	rf := requestFields{
		"messages[](role=user).content[].file":     {Path: "messages[](role=user).content[].file"},
		"messages[](role=user).content[].type":     {Path: "messages[](role=user).content[].type", Type: []string{"string"}},
		"content[](type=image).source":             {Path: "content[](type=image).source"},
		"tools[].name":                             {Path: "tools[].name"},
		"web_search_options":                       {Path: "web_search_options", Deprecated: true},
		"response_format(type=json_schema).schema": {Path: "response_format(type=json_schema).schema"},
	}
	for want, hit := range map[string]string{
		"messages[].content[](type=file).file": "messages[](role=user).content[].file",
		"content[](type=image)":                "content[](type=image).source",
		"response_format":                      "response_format(type=json_schema).schema",
	} {
		got, ok := rf.documents(t, want)
		require.True(t, ok, want)
		require.Equal(t, hit, got, want)
	}
	for _, want := range []string{
		"content[](type=document)",
		"tools[](type=web_search)",
		"web_search_options",
		"messages[].content[].audio",
		"response_format.json_schema",
	} {
		_, ok := rf.documents(t, want)
		require.False(t, ok, want)
	}
	enum := requestFields{
		"parts[].type": {Path: "parts[].type", Enum: json.RawMessage(`["text","image"]`)},
		"parts[].data": {Path: "parts[].data"},
	}
	_, ok := enum.documents(t, "parts[](type=image).data")
	require.True(t, ok)
	_, ok = enum.documents(t, "parts[](type=document).data")
	require.False(t, ok)
}
