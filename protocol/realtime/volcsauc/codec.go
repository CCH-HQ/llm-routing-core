// Package volcsauc 是火山引擎豆包大模型流式语音识别(wss /api/v3/sauc/bigmodel、bigmodel_async、bigmodel_nostream,
// format volcspeech_sauc)的 codec(#1130 AU10)。帧是 pkg/protocol/volcspeech 的二进制协议。
//
// 客户端先发 full client request(JSON 负载:audio 是音频格式,request 是识别参数),服务端回一个 full server
// response 之后客户端发 audio only request(音频分包,带正序号;最后一包带负序号);每一包音频服务端回一个
// full server response:result.text 是到目前为止的识别文本,开启 show_utterances 时 result.utterances 是分句
// (definite 为 true 的是确定的句子),audio_info.duration 是到目前为止的音频毫秒数(累计,按小时计价);
// 最后一包的结果带最后一包标志。错误是消息类型 0b1111 的错误帧
// (https://www.volcengine.com/docs/6561/1354869)。
package volcsauc

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/coder/websocket"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime"
	"github.com/CCH-HQ/llm-routing-core/protocol/volcspeech"
)

// Format 是格式键。
const Format = "volcspeech_sauc"

// 用量规则与内容规则里的事件类型(二进制帧没有事件名,按消息类型命名)。
const (
	EventFullServerResponse = "FullServerResponse"
	EventError              = "Error"
)

// VariantNoStream 是流式输入模式的端点变体:只有它接受 audio.language。
const VariantNoStream = "sauc_nostream"

// ExtraRequest 是 full client request 里 request 对象(识别参数)在 Extras 里的键;ExtraUser 是 user 对象。
const (
	ExtraRequest = "request"
	ExtraUser    = "user"
)

// defaultInput 是识别的输入格式(PCM16,目前只支持 16 kHz)。
var defaultInput = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: 16000, Channels: 1}

// Codec 是流式语音识别 codec。上游一侧保存序号与留到下一包才发出的音频(最后一包要带音频与负序号,收到
// 结束输入之前不知道哪一包是最后一包);两侧都保存识别结果的进度。
type Codec struct {
	rule    *catgen.UsageRule
	variant string
	input   canonical.RealtimeAudioFormat
	// model 是客户端一侧握手请求头里的资源 ID(解码客户端的会话配置时使用)。
	model string

	// 上游一侧(网关发出音频)。
	seq      int32
	held     []byte
	hasHeld  bool
	finished bool

	// 解码服务端结果:已经给出的确定句子、当前句子的部分结果、已经计入用量的音频毫秒数。
	readySeen         bool
	doneKeys          map[string]bool
	prevDefiniteTexts []string
	doneText          string
	partial           string
	reportedMS        int64
	lastFullText      string

	// 客户端一侧(网关以客户端格式写结果)。
	compression volcspeech.Compression
	outSeq      int32
	finals      []string
	curPartial  string
	durationMS  int64
}

// New 返回 codec;rule 是出站端点的用量规则(客户端侧传 nil),variant 是端点变体。
func New(rule *catgen.UsageRule, variant string) *Codec {
	return &Codec{rule: rule, variant: variant, input: defaultInput, doneKeys: map[string]bool{}, compression: volcspeech.CompressionGzip}
}

var (
	_ realtime.Codec          = (*Codec)(nil)
	_ realtime.DialConfigurer = (*Codec)(nil)
	_ realtime.SingleUpstream = (*Codec)(nil)
)

// Format 实现 realtime.Codec。
func (c *Codec) Format() string { return Format }

// SingleUpstream 实现 realtime.SingleUpstream:已经推给上游的音频不能在另一个上游上续接。
func (c *Codec) SingleUpstream() {}

// DefaultAudioFormats 实现 realtime.Codec:只有输入音频。
func (c *Codec) DefaultAudioFormats() (in, out canonical.RealtimeAudioFormat) {
	return c.input, canonical.RealtimeAudioFormat{}
}

// ConfigureDial 实现 realtime.DialConfigurer:资源 ID、连接 ID 与请求 ID 写进握手请求头。
func (c *Codec) ConfigureDial(d *realtime.Dial) error {
	volcspeech.ConfigureDialHeaders(d.Header, d.Model, false)
	return nil
}

// inputFormat 把 audio 对象换成输入音频格式:pcm 与 wav 是 PCM16,ogg 是 Opus,mp3 是 MP3。
func inputFormat(audio gjson.Result) canonical.RealtimeAudioFormat {
	rate := int(audio.Get("rate").Int())
	if rate == 0 {
		rate = defaultInput.SampleRate
	}
	channels := int(audio.Get("channel").Int())
	if channels == 0 {
		channels = 1
	}
	f := canonical.RealtimeAudioFormat{SampleRate: rate, Channels: channels}
	switch strings.ToLower(audio.Get("format").String()) {
	case "ogg":
		f.Encoding = canonical.RealtimeAudioOpus
	case "mp3":
		f.Encoding = canonical.RealtimeAudioMP3
	default:
		f.Encoding = canonical.RealtimeAudioPCM16
	}
	return f
}

// decodeRequest 把 full client request 的负载换成会话配置。
func decodeRequest(model string, payload []byte) (canonical.RealtimeSessionConfig, error) {
	if !gjson.ValidBytes(payload) {
		return canonical.RealtimeSessionConfig{}, fmt.Errorf("%w: full client request payload is not JSON", realtime.ErrMalformedFrame)
	}
	doc := gjson.ParseBytes(payload)
	cfg := canonical.RealtimeSessionConfig{
		Model: model, SessionKind: canonical.RealtimeSessionTranscription, OutputModalities: []string{"text"},
		InputAudioFormat: inputFormat(doc.Get("audio")),
	}
	cfg.InputTranscription = &canonical.RealtimeTranscription{Model: model, Language: doc.Get("audio.language").String()}
	for _, key := range []string{ExtraRequest, ExtraUser} {
		if v := doc.Get(key); v.IsObject() {
			if cfg.Extras == nil {
				cfg.Extras = canonical.Extras{}
			}
			cfg.Extras[key] = json.RawMessage(v.Raw)
		}
	}
	return cfg, nil
}

// ParseHandshake 实现 realtime.Codec:模型是握手请求头里的资源 ID;音频格式与识别参数在首帧 full client request 里。
func (c *Codec) ParseHandshake(r *http.Request, first []byte) (canonical.RealtimeSessionConfig, bool, error) {
	model := r.Header.Get(volcspeech.HeaderResourceID)
	c.model = model
	if first == nil {
		return canonical.RealtimeSessionConfig{Model: model, SessionKind: canonical.RealtimeSessionTranscription, InputAudioFormat: defaultInput, OutputModalities: []string{"text"}}, true, nil
	}
	msg, err := volcspeech.Parse(first)
	if err != nil {
		return canonical.RealtimeSessionConfig{}, false, fmt.Errorf("%w: %v", realtime.ErrMalformedFrame, err)
	}
	if msg.Type != volcspeech.FullClientRequest {
		return canonical.RealtimeSessionConfig{}, false, fmt.Errorf("%w: the first sauc message must be a full client request", realtime.ErrMalformedFrame)
	}
	cfg, err := decodeRequest(model, msg.Payload)
	if err != nil {
		return canonical.RealtimeSessionConfig{}, false, err
	}
	c.compression, c.input = msg.Compression, cfg.InputAudioFormat
	return cfg, false, nil
}

// RewriteModel 实现 realtime.Codec:模型在握手请求头里(拨号时写成上游模型名),首帧不变。
func (c *Codec) RewriteModel(frame []byte, _ string) ([]byte, error) { return frame, nil }

// EncodeSessionInit 实现 realtime.Codec:full client request(JSON,gzip,序号 1)。输入只能是 16 kHz 的 PCM16;
// 识别参数默认开启文本规范化、标点与分句信息,结果全量返回。
func (c *Codec) EncodeSessionInit(cfg canonical.RealtimeSessionConfig) ([]realtime.Frame, error) {
	in := cfg.InputAudioFormat
	if in.IsZero() {
		in = defaultInput
	}
	if in.Encoding != canonical.RealtimeAudioPCM16 || in.SampleRate != defaultInput.SampleRate || in.Channels > 2 {
		return nil, fmt.Errorf("%w: sauc takes pcm16 at 16000 Hz, not %s at %d", realtime.ErrUnrepresentable, in.Encoding, in.SampleRate)
	}
	c.input = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: in.SampleRate, Channels: max(in.Channels, 1)}
	audio := map[string]any{"format": "pcm", "codec": "raw", "rate": c.input.SampleRate, "bits": 16, "channel": c.input.Channels}
	if c.variant == VariantNoStream && cfg.InputTranscription != nil && cfg.InputTranscription.Language != "" {
		audio["language"] = normalizeSAUCLanguage(cfg.InputTranscription.Language)
	}
	request := map[string]any{"model_name": "bigmodel", "enable_itn": true, "enable_punc": true, "show_utterances": true, "result_type": "full"}
	if cfg.TurnDetection != nil && cfg.TurnDetection.SilenceMillis > 0 {
		request["end_window_size"] = min(max(cfg.TurnDetection.SilenceMillis, 300), 5000)
	}
	if raw, ok := cfg.Extras[ExtraRequest]; ok {
		var original map[string]any
		if err := json.Unmarshal(raw, &original); err != nil {
			return nil, fmt.Errorf("volcspeech sauc: request: %w", err)
		}
		for k, v := range original {
			if k != "model_name" {
				request[k] = v
			}
		}
	}
	payload := map[string]any{"audio": audio, "request": request}
	if raw, ok := cfg.Extras[ExtraUser]; ok {
		payload["user"] = raw
	}
	c.seq = 1
	frame, err := (&volcspeech.Message{
		Type: volcspeech.FullClientRequest, Flags: volcspeech.FlagSequence, Serialization: volcspeech.SerializationJSON,
		Compression: volcspeech.CompressionGzip, Sequence: c.seq, Payload: mustJSON(payload),
	}).Marshal()
	if err != nil {
		return nil, err
	}
	return []realtime.Frame{realtime.Binary(frame)}, nil
}

// saucLanguages 把 ISO 639-1 语种码映射为豆包语音识别的 BCP-47 语种码(https://www.volcengine.com/docs/6561/1354869)。
var saucLanguages = map[string]string{
	"zh": "zh-CN", "en": "en-US", "ja": "ja-JP", "id": "id-ID", "es": "es-MX", "pt": "pt-BR", "de": "de-DE", "fr": "fr-FR",
	"ko": "ko-KR", "fil": "fil-PH", "tl": "fil-PH", "ms": "ms-MY", "th": "th-TH", "ar": "ar-SA", "it": "it-IT", "bn": "bn-BD",
	"el": "el-GR", "nl": "nl-NL", "ru": "ru-RU", "tr": "tr-TR", "vi": "vi-VN", "pl": "pl-PL", "ro": "ro-RO", "ne": "ne-NP",
	"uk": "uk-UA", "yue": "yue-CN",
}

func normalizeSAUCLanguage(lang string) string {
	if mapped, ok := saucLanguages[strings.ToLower(strings.TrimSpace(lang))]; ok {
		return mapped
	}
	return lang
}

// DecodeClient 实现 realtime.Codec:full client request 是会话配置;audio only request 是音频,最后一包同时结束输入。
func (c *Codec) DecodeClient(t websocket.MessageType, frame []byte) ([]canonical.RealtimeClientEvent, error) {
	msg, err := volcspeech.Parse(frame)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", realtime.ErrMalformedFrame, err)
	}
	switch msg.Type {
	case volcspeech.FullClientRequest:
		cfg, err := decodeRequest(c.model, msg.Payload)
		if err != nil {
			return nil, err
		}
		return []canonical.RealtimeClientEvent{{Type: canonical.RealtimeClientSessionUpdate, Config: &cfg}}, nil
	case volcspeech.AudioOnlyRequest:
		events := []canonical.RealtimeClientEvent{}
		if len(msg.Payload) > 0 {
			events = append(events, canonical.RealtimeClientEvent{Type: canonical.RealtimeClientInputAudioAppend, Audio: msg.Payload})
		}
		if msg.Flags.IsLast() {
			events = append(events, canonical.RealtimeClientEvent{Type: canonical.RealtimeClientActivityEnd})
		}
		return events, nil
	}
	return nil, fmt.Errorf("%w: message type %#04b is not a client message", realtime.ErrMalformedFrame, msg.Type)
}

// audioFrame 编码一包音频。
func (c *Codec) audioFrame(audio []byte, last bool) ([]realtime.Frame, error) {
	c.seq++
	msg := &volcspeech.Message{
		Type: volcspeech.AudioOnlyRequest, Flags: volcspeech.FlagSequence, Serialization: volcspeech.SerializationRaw,
		Compression: volcspeech.CompressionGzip, Sequence: c.seq, Payload: audio,
	}
	if last {
		msg.Flags, msg.Sequence = volcspeech.FlagLastSequence, -c.seq
	}
	frame, err := msg.Marshal()
	if err != nil {
		return nil, err
	}
	out := realtime.Binary(frame)
	// 帧里的音频是留下的那一包:写明音频说明(请求归档按它保存音频),空的最后一包写空说明。
	out.Audio = []realtime.AudioChunk{}
	if len(audio) > 0 {
		out.Audio = []realtime.AudioChunk{{Data: audio, Format: c.input}}
	}
	return []realtime.Frame{out}, nil
}

// EncodeClient 实现 realtime.Codec:音频按包发出,最新的一包留到下一包到达或输入结束时发出(最后一包带音频与
// 负序号);活动结束与会话结束发出最后一包。提交没有对应消息(服务端自己分句)。
func (c *Codec) EncodeClient(ev canonical.RealtimeClientEvent) ([]realtime.Frame, error) {
	switch ev.Type {
	case canonical.RealtimeClientInputAudioAppend:
		if c.finished {
			return nil, realtime.ErrUnrepresentable
		}
		var out []realtime.Frame
		if c.hasHeld {
			frames, err := c.audioFrame(c.held, false)
			if err != nil {
				return nil, err
			}
			out = frames
		}
		c.held, c.hasHeld = append([]byte(nil), ev.Audio...), true
		return out, nil
	case canonical.RealtimeClientActivityEnd, canonical.RealtimeClientSessionClose:
		if c.finished {
			return nil, realtime.ErrUnrepresentable
		}
		c.finished = true
		frames, err := c.audioFrame(c.held, true)
		c.held, c.hasHeld = nil, false
		return frames, err
	}
	return nil, realtime.ErrUnrepresentable
}

// IsReady 实现 realtime.Codec:服务端对 full client request 的第一个 full server response。
func (c *Codec) IsReady(t websocket.MessageType, frame []byte) bool {
	msg, err := volcspeech.Parse(frame)
	if err != nil {
		return false
	}
	return msg.Type == volcspeech.FullServerResponse
}

// ResponseModel 实现 realtime.Codec:识别结果帧不带模型名。
func (c *Codec) ResponseModel(websocket.MessageType, []byte) string { return "" }

// IsError 实现 realtime.Codec:错误帧结束会话。
func (c *Codec) IsError(t websocket.MessageType, frame []byte) (bool, bool) {
	if t == websocket.MessageText {
		return true, true
	}
	msg, err := volcspeech.Parse(frame)
	if err != nil {
		return false, false
	}
	isErr := msg.Type == volcspeech.ErrorResponse
	return isErr, isErr
}

// CloseStatus 实现 realtime.Codec。
func (c *Codec) CloseStatus(code string) websocket.StatusCode {
	return realtime.DefaultCloseStatus(code)
}

// NewUsageObserver 实现 realtime.Codec:full server response 负载里的 audio_info.duration 按端点用量规则取累计值。
func (c *Codec) NewUsageObserver() realtime.UsageObserver {
	return realtime.NewDecodedRuleObserver(c.rule, func(_ websocket.MessageType, frame []byte) (string, []byte, bool, error) {
		msg, err := volcspeech.Parse(frame)
		if err != nil {
			return "", nil, false, fmt.Errorf("%w: %v", realtime.ErrMalformedFrame, err)
		}
		if msg.Type != volcspeech.FullServerResponse || !gjson.ValidBytes(msg.Payload) {
			return "", nil, false, nil
		}
		return EventFullServerResponse, msg.Payload, true, nil
	})
}

// DecodeServer 实现 realtime.Codec。第一个 full server response 是会话就绪;识别结果按句给出:确定的句子是输入
// 转写完成,当前句子的部分结果是输入转写增量;最后一包结果给出剩余的部分结果并结束会话。
func (c *Codec) DecodeServer(t websocket.MessageType, frame []byte) ([]canonical.RealtimeServerEvent, error) {
	if t == websocket.MessageText {
		message := strings.TrimSpace(string(frame))
		code := ""
		if gjson.ValidBytes(frame) {
			code = gjson.GetBytes(frame, "code").String()
			if m := gjson.GetBytes(frame, "error"); m.Exists() {
				message = m.String()
			} else if m := gjson.GetBytes(frame, "message"); m.Exists() {
				message = m.String()
			}
		}
		return []canonical.RealtimeServerEvent{{Type: canonical.RealtimeServerError, Fatal: true, ErrorCode: code, ErrorMessage: message}}, nil
	}
	msg, err := volcspeech.Parse(frame)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", realtime.ErrMalformedFrame, err)
	}
	switch msg.Type {
	case volcspeech.ErrorResponse:
		message := string(msg.Payload)
		if m := gjson.GetBytes(msg.Payload, "error"); gjson.ValidBytes(msg.Payload) && m.Exists() {
			message = m.String()
		}
		return []canonical.RealtimeServerEvent{{Type: canonical.RealtimeServerError, Fatal: true, ErrorCode: strconv.FormatUint(uint64(msg.ErrorCode), 10), ErrorMessage: message}}, nil
	case volcspeech.FullServerResponse:
	default:
		return []canonical.RealtimeServerEvent{{Type: canonical.RealtimeServerUnknown}}, nil
	}
	if !gjson.ValidBytes(msg.Payload) {
		return nil, fmt.Errorf("%w: full server response payload is not JSON", realtime.ErrMalformedFrame)
	}
	doc := gjson.ParseBytes(msg.Payload)
	var events []canonical.RealtimeServerEvent
	if !c.readySeen {
		c.readySeen = true
		events = append(events, canonical.RealtimeServerEvent{Type: canonical.RealtimeServerSessionReady})
	}
	duration := doc.Get("audio_info.duration").Int()
	result := doc.Get("result")
	if result.IsArray() {
		result = result.Get("0")
	}
	if utterances := result.Get("utterances"); utterances.IsArray() {
		events = append(events, c.decodeUtterances(utterances.Array(), duration)...)
	} else if text := result.Get("text"); text.Exists() {
		events = append(events, c.decodeText(text.String())...)
	}
	if msg.Flags.IsLast() {
		if strings.TrimSpace(c.partial) != "" {
			events = append(events, c.done(c.partial, duration))
			c.partial = ""
		}
		closed := canonical.RealtimeServerEvent{Type: canonical.RealtimeServerSessionClosed}
		if duration > c.reportedMS {
			closed.HasUsage, closed.Usage = true, canonical.Usage{AudioInputMillis: duration - c.reportedMS}
			c.reportedMS = duration
		}
		events = append(events, closed)
	}
	if len(events) == 0 {
		events = append(events, canonical.RealtimeServerEvent{Type: canonical.RealtimeServerUnknown})
	}
	return events, nil
}

// done 返回一句的输入转写完成事件,用量是这一句带来的音频毫秒数(audio_info.duration 的增加量)。
func (c *Codec) done(text string, duration int64) canonical.RealtimeServerEvent {
	ev := canonical.RealtimeServerEvent{Type: canonical.RealtimeServerInputTranscriptDone, Text: text}
	if duration > c.reportedMS {
		ev.HasUsage, ev.Usage = true, canonical.Usage{AudioInputMillis: duration - c.reportedMS}
		c.reportedMS = duration
	}
	c.doneText += text
	return ev
}

// decodeUtterances 按分句给出事件:每个新出现的确定句子(有有效起止时间时按时间区间识别,缺失或 0-0 时按全量前缀位置识别)
// 是输入转写完成,最后一个不确定的句子是部分结果。
func (c *Codec) decodeUtterances(utterances []gjson.Result, duration int64) []canonical.RealtimeServerEvent {
	var events []canonical.RealtimeServerEvent
	var curDefinite []string
	partial := ""
	for _, u := range utterances {
		text := u.Get("text").String()
		if !u.Get("definite").Bool() {
			partial = text
			continue
		}
		defPos := len(curDefinite)
		curDefinite = append(curDefinite, text)
		start, end := u.Get("start_time"), u.Get("end_time")
		if start.Type == gjson.Number && end.Type == gjson.Number && (start.Int() != 0 || end.Int() != 0) {
			key := "span:" + start.Raw + "-" + end.Raw
			if c.doneKeys[key] {
				continue
			}
			c.doneKeys[key] = true
		} else if defPos < len(c.prevDefiniteTexts) && c.prevDefiniteTexts[defPos] == text {
			continue
		}
		events = append(events, c.done(text, duration))
		c.partial = ""
	}
	c.prevDefiniteTexts = curDefinite
	if partial != "" && partial != c.partial {
		delta := partial
		if strings.HasPrefix(partial, c.partial) {
			delta = partial[len(c.partial):]
		}
		c.partial = partial
		events = append(events, canonical.RealtimeServerEvent{Type: canonical.RealtimeServerInputTranscriptDelta, Text: partial, Delta: delta})
	}
	return events
}

// decodeText 在没有分句信息时按全文给出部分结果:全文去掉已经完成的部分是当前的部分结果。
func (c *Codec) decodeText(full string) []canonical.RealtimeServerEvent {
	if full == c.lastFullText {
		return nil
	}
	c.lastFullText = full
	partial := strings.TrimPrefix(full, c.doneText)
	if partial == c.partial {
		return nil
	}
	delta := partial
	if strings.HasPrefix(partial, c.partial) {
		delta = partial[len(c.partial):]
	}
	c.partial = partial
	return []canonical.RealtimeServerEvent{{Type: canonical.RealtimeServerInputTranscriptDelta, Text: partial, Delta: delta}}
}

// response 编码写给客户端的一个 full server response(全量结果:确定的句子加当前的部分结果)。
func (c *Codec) response(last bool) ([]realtime.Frame, error) {
	c.outSeq++
	utterances := make([]map[string]any, 0, len(c.finals)+1)
	for _, text := range c.finals {
		utterances = append(utterances, map[string]any{"text": text, "definite": true})
	}
	if c.curPartial != "" {
		utterances = append(utterances, map[string]any{"text": c.curPartial, "definite": false})
	}
	payload := map[string]any{
		"audio_info": map[string]any{"duration": c.durationMS},
		"result":     map[string]any{"text": strings.Join(c.finals, "") + c.curPartial, "utterances": utterances},
	}
	msg := &volcspeech.Message{
		Type: volcspeech.FullServerResponse, Flags: volcspeech.FlagSequence, Serialization: volcspeech.SerializationJSON,
		Compression: c.compression, Sequence: c.outSeq, Payload: mustJSON(payload),
	}
	if last {
		msg.Flags, msg.Sequence = volcspeech.FlagLastSequence, -c.outSeq
	}
	frame, err := msg.Marshal()
	if err != nil {
		return nil, err
	}
	return []realtime.Frame{realtime.Binary(frame)}, nil
}

// EncodeServer 实现 realtime.Codec:会话就绪写成对 full client request 的回应;转写增量与完成写成全量结果;会话
// 结束写成最后一包结果;错误写成错误帧。
func (c *Codec) EncodeServer(ev canonical.RealtimeServerEvent) ([]realtime.Frame, error) {
	switch ev.Type {
	case canonical.RealtimeServerSessionReady:
		return c.response(false)
	case canonical.RealtimeServerInputTranscriptDelta:
		if ev.Text != "" {
			c.curPartial = ev.Text
		} else {
			c.curPartial += ev.Delta
		}
		return c.response(false)
	case canonical.RealtimeServerInputTranscriptDone:
		c.finals = append(c.finals, ev.Text)
		c.curPartial = ""
		if ev.HasUsage {
			c.durationMS += ev.Usage.AudioInputMillis
		}
		return c.response(false)
	case canonical.RealtimeServerSessionClosed:
		if ev.HasUsage {
			c.durationMS += ev.Usage.AudioInputMillis
		}
		return c.response(true)
	case canonical.RealtimeServerError:
		code, err := strconv.ParseUint(ev.ErrorCode, 10, 32)
		if err != nil || code == 0 {
			code = 55000000
		}
		frame, err := (&volcspeech.Message{
			Type: volcspeech.ErrorResponse, Serialization: volcspeech.SerializationJSON, ErrorCode: uint32(code), // #nosec G115 -- ParseUint 限定 32 位
			Payload: mustJSON(map[string]any{"error": ev.ErrorMessage}),
		}).Marshal()
		if err != nil {
			return nil, err
		}
		return []realtime.Frame{realtime.Binary(frame)}, nil
	}
	return nil, realtime.ErrUnrepresentable
}

func mustJSON(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		// 编码对象只含字符串、数、布尔与来自 JSON 的值,不会失败。
		panic(err)
	}
	return raw
}
