// Package elevenlabs 是 ElevenLabs 文本流式语音合成 WebSocket 接口(wss /v1/text-to-speech/{voice_id}/stream-input,
// format elevenlabs_stream_input)的 codec(#1130 AU10)。
//
// 音色在握手路径,模型(model_id)与输出格式(output_format)在查询参数。客户端第一条消息是文本为一个空格的初始化
// 消息(可带 voice_settings、generation_config、pronunciation_dictionary_locators 与 xi-api-key),之后逐段发送文本
// (flush 要求立即合成缓冲的文本,单个空格是保活),文本为空字符串的消息结束输入;服务端回
// {audio(base64), alignment, normalizedAlignment},全部生成之后回 {isFinal: true} 并关闭连接。协议没有会话就绪事件,
// 也不回用量(https://elevenlabs.io/docs/api-reference/text-to-speech/v-1-text-to-speech-voice-id-stream-input 、
// https://elevenlabs.io/docs/developers/websockets)。
package elevenlabs

import (
	"encoding/base64"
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
)

// Format 是格式键。
const Format = "elevenlabs_stream_input"

// DefaultModel 是握手没有 model_id 时上游使用的模型。
const DefaultModel = "eleven_multilingual_v2"

// defaultOutputFormat 是握手没有 output_format 时上游使用的输出格式。
const defaultOutputFormat = "mp3_44100_128"

// 初始化消息里会话级的配置项(Extras 的键,与线上字段同名)。
const (
	ExtraVoiceSettings       = "voice_settings"
	ExtraGenerationConfig    = "generation_config"
	ExtraPronunciationLocate = "pronunciation_dictionary_locators"
)

// 客户端可以在初始化消息里携带的凭据字段:同格式转发时去掉(上游凭据在握手请求头里)。
var credentialFields = []string{"xi-api-key", "xi_api_key", "authorization"}

// Codec 是 stream-input 协议 codec。实例保存握手得到的音色、模型与输出格式,以及客户端是否已经发过初始化消息。
type Codec struct {
	rule *catgen.UsageRule
	// driven 表示网关驱动会话(EncodeSessionInit 发出了初始化消息)。
	driven bool
	cfg    canonical.RealtimeSessionConfig
	// output 是输出音频格式;configured 表示它来自握手地址或网关的会话配置(同格式透传的上游一侧不经手客户端的
	// 握手参数,解码出的音频不带格式,由会话按客户端配置补上)。
	output     canonical.RealtimeAudioFormat
	configured bool
	// initSeen 表示客户端一侧已经收到初始化消息。
	initSeen bool
}

// New 返回 codec;rule 是出站端点的用量规则(客户端侧传 nil)。
func New(rule *catgen.UsageRule) *Codec {
	return &Codec{rule: rule, output: gatewayOutput}
}

var (
	_ realtime.Codec                = (*Codec)(nil)
	_ realtime.DialConfigurer       = (*Codec)(nil)
	_ realtime.ReadyOnOpen          = (*Codec)(nil)
	_ realtime.SingleUpstream       = (*Codec)(nil)
	_ realtime.FirstFrameCredential = (*Codec)(nil)
	_ realtime.FirstFrameEvents     = (*Codec)(nil)
)

// Format 实现 realtime.Codec。
func (c *Codec) Format() string { return Format }

// ReadyOnOpen 实现 realtime.ReadyOnOpen:协议没有就绪事件,连接建立、发出初始化消息即可推送文本。
func (c *Codec) ReadyOnOpen() {}

// SingleUpstream 实现 realtime.SingleUpstream:已经推给上游的文本不能在另一个上游上续接。
func (c *Codec) SingleUpstream() {}

// DefaultAudioFormats 实现 realtime.Codec:只有输出音频。
func (c *Codec) DefaultAudioFormats() (in, out canonical.RealtimeAudioFormat) {
	return canonical.RealtimeAudioFormat{}, c.output
}

// ParseOutputFormat 把 output_format 换成音频格式:pcm_<采样率> 是 PCM16,ulaw_8000 / alaw_8000 是 G.711,
// mp3_<采样率>_<码率> 是 MP3,opus_48000_<码率> 是 Opus。
func ParseOutputFormat(name string) (canonical.RealtimeAudioFormat, error) {
	parts := strings.Split(name, "_")
	if len(parts) < 2 {
		return canonical.RealtimeAudioFormat{}, fmt.Errorf("elevenlabs: unknown output_format %q", name)
	}
	rate, err := strconv.Atoi(parts[1])
	if err != nil || rate <= 0 {
		return canonical.RealtimeAudioFormat{}, fmt.Errorf("elevenlabs: unknown output_format %q", name)
	}
	f := canonical.RealtimeAudioFormat{SampleRate: rate, Channels: 1}
	switch parts[0] {
	case "pcm":
		f.Encoding = canonical.RealtimeAudioPCM16
	case "ulaw":
		f.Encoding = canonical.RealtimeAudioG711ULaw
	case "alaw":
		f.Encoding = canonical.RealtimeAudioG711ALaw
	case "mp3":
		f.Encoding = canonical.RealtimeAudioMP3
	case "opus":
		f.Encoding = canonical.RealtimeAudioOpus
	default:
		return canonical.RealtimeAudioFormat{}, fmt.Errorf("elevenlabs: unknown output_format %q", name)
	}
	return f, nil
}

// pcmRates 是 output_format 的 PCM 采样率;mp3Rates 是 MP3 的采样率(网关取 128 kbps)。
var (
	pcmRates = map[int]bool{8000: true, 16000: true, 22050: true, 24000: true, 44100: true, 48000: true}
	mp3Rates = map[int]bool{22050: true, 44100: true}
)

// outputFormatName 返回音频格式对应的 output_format;没有对应取值时返回 ErrUnrepresentable。
func outputFormatName(f canonical.RealtimeAudioFormat) (string, error) {
	switch {
	case f.Encoding == canonical.RealtimeAudioPCM16 && pcmRates[f.SampleRate] && f.Channels <= 1:
		return "pcm_" + strconv.Itoa(f.SampleRate), nil
	case f.Encoding == canonical.RealtimeAudioG711ULaw && f.SampleRate == 8000:
		return "ulaw_8000", nil
	case f.Encoding == canonical.RealtimeAudioG711ALaw && f.SampleRate == 8000:
		return "alaw_8000", nil
	case f.Encoding == canonical.RealtimeAudioMP3 && mp3Rates[f.SampleRate]:
		return "mp3_" + strconv.Itoa(f.SampleRate) + "_128", nil
	}
	return "", fmt.Errorf("%w: elevenlabs stream-input has no output_format for %s at %d Hz", realtime.ErrUnrepresentable, f.Encoding, f.SampleRate)
}

// gatewayOutput 是网关驱动会话时默认要的输出格式(PCM16 24 kHz,网关再按客户端要求编码)。
var gatewayOutput = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: 24000, Channels: 1}

// voiceFromPath 从握手路径 /v1/text-to-speech/{voice_id}/stream-input 取音色。
func voiceFromPath(path string) string {
	_, rest, ok := strings.Cut(path, "/text-to-speech/")
	if !ok {
		return ""
	}
	voice, _, _ := strings.Cut(rest, "/")
	return voice
}

// ParseHandshake 实现 realtime.Codec:音色、模型与输出格式在握手地址里;会话级配置在初始化消息里,读首帧。
func (c *Codec) ParseHandshake(r *http.Request, first []byte) (canonical.RealtimeSessionConfig, bool, error) {
	q := r.URL.Query()
	model := q.Get("model_id")
	if model == "" {
		model = DefaultModel
	}
	formatName := q.Get("output_format")
	if formatName == "" {
		formatName = defaultOutputFormat
	}
	output, err := ParseOutputFormat(formatName)
	if err != nil {
		return canonical.RealtimeSessionConfig{}, false, err
	}
	c.output, c.configured = output, true
	cfg := canonical.RealtimeSessionConfig{
		Model: model, Voice: voiceFromPath(r.URL.Path), SessionKind: canonical.RealtimeSessionTTS,
		OutputModalities: []string{"audio"}, OutputAudioFormat: output,
	}
	if first == nil {
		c.cfg = cfg
		return cfg, true, nil
	}
	doc := gjson.ParseBytes(first)
	if !doc.IsObject() || doc.Get("text").Type != gjson.String {
		return canonical.RealtimeSessionConfig{}, false, fmt.Errorf("%w: the first stream-input message must be a JSON object with text", realtime.ErrMalformedFrame)
	}
	cfg.Extras = sessionExtras(doc)
	c.cfg, c.initSeen = cfg, true
	return cfg, false, nil
}

// sessionExtras 取初始化消息里的会话级配置项。
func sessionExtras(doc gjson.Result) canonical.Extras {
	var extras canonical.Extras
	for _, key := range []string{ExtraVoiceSettings, ExtraGenerationConfig, ExtraPronunciationLocate} {
		if v := doc.Get(key); v.Exists() && v.Type != gjson.Null {
			if extras == nil {
				extras = canonical.Extras{}
			}
			extras[key] = json.RawMessage(v.Raw)
		}
	}
	return extras
}

// credentialFieldRank 按大小写不敏感匹配客户端初始化消息里的凭据字段名,返回优先级(0=xi-api-key, 1=xi_api_key, 2=authorization)。
func credentialFieldRank(name string) (int, bool) {
	for i, field := range credentialFields {
		if strings.EqualFold(name, field) {
			return i, true
		}
	}
	return -1, false
}

// RewriteModel 实现 realtime.Codec:模型在查询参数里(由目录的模型重定向改写);初始化消息里客户端给网关的凭据
// 不转给上游,其余字节不变。
func (c *Codec) RewriteModel(frame []byte, _ string) ([]byte, error) {
	doc := gjson.ParseBytes(frame)
	present := false
	if doc.IsObject() {
		doc.ForEach(func(key, _ gjson.Result) bool {
			if _, ok := credentialFieldRank(key.String()); ok {
				present = true
				return false
			}
			return true
		})
	}
	if !present {
		return frame, nil
	}
	var msg map[string]json.RawMessage
	if err := json.Unmarshal(frame, &msg); err != nil {
		return nil, fmt.Errorf("%w: %v", realtime.ErrMalformedFrame, err)
	}
	for k := range msg {
		if _, ok := credentialFieldRank(k); ok {
			delete(msg, k)
		}
	}
	return mustJSON(msg), nil
}

// ClientCredential 实现 realtime.FirstFrameCredential:初始化消息里的 xi-api-key、xi_api_key 或 authorization
// (Bearer 令牌)是调用方凭据(按这个顺序取第一个,键名大小写不敏感);返回去掉这些凭据字段的消息。
func (c *Codec) ClientCredential(t websocket.MessageType, frame []byte) (string, []byte, error) {
	if t != websocket.MessageText {
		return "", frame, nil
	}
	credential := ""
	bestRank := len(credentialFields)
	doc := gjson.ParseBytes(frame)
	if doc.IsObject() {
		doc.ForEach(func(key, val gjson.Result) bool {
			rank, ok := credentialFieldRank(key.String())
			if !ok || rank >= bestRank {
				return true
			}
			if v := strings.TrimSpace(val.String()); v != "" {
				credential = v
				bestRank = rank
			}
			return true
		})
	}
	const bearer = "Bearer "
	if len(credential) > len(bearer) && strings.EqualFold(credential[:len(bearer)], bearer) {
		credential = strings.TrimSpace(credential[len(bearer):])
	}
	cleaned, err := c.RewriteModel(frame, "")
	if err != nil {
		return "", nil, err
	}
	return credential, cleaned, nil
}

// FirstFrameEvents 实现 realtime.FirstFrameEvents:初始化消息里携带的非空白合成文本与 flush 转为初始客户端事件。
func (c *Codec) FirstFrameEvents(t websocket.MessageType, frame []byte) ([]canonical.RealtimeClientEvent, error) {
	if t != websocket.MessageText || !gjson.ValidBytes(frame) {
		return nil, fmt.Errorf("%w: stream-input messages are JSON text", realtime.ErrMalformedFrame)
	}
	doc := gjson.ParseBytes(frame)
	var events []canonical.RealtimeClientEvent
	if body := doc.Get("text").String(); strings.TrimSpace(body) != "" {
		events = append(events, canonical.RealtimeClientEvent{
			Type: canonical.RealtimeClientConversationItemCreate,
			Item: &canonical.RealtimeItem{Role: canonical.RealtimeRoleUser, Text: body},
		})
	}
	return withFlush(events, doc.Get("flush").Bool()), nil
}

// ConfigureDial 实现 realtime.DialConfigurer:网关驱动会话时音色写进路径、输出格式写进查询参数(模型由目录的
// 模型重定向写进 model_id);同格式透传时握手地址取自客户端。
func (c *Codec) ConfigureDial(d *realtime.Dial) error {
	if d.Config == nil {
		return nil
	}
	voice := strings.TrimSpace(d.Config.Voice)
	if voice == "" {
		return fmt.Errorf("elevenlabs stream-input: the session needs a voice (voice_id)")
	}
	output := d.Config.OutputAudioFormat
	if output.IsZero() {
		output = gatewayOutput
	}
	name, err := outputFormatName(output)
	if err != nil {
		return err
	}
	d.PathParams["voice_id"] = voice
	d.Query.Set("output_format", name)
	return nil
}

// EncodeSessionInit 实现 realtime.Codec:初始化消息是文本为一个空格的消息,带会话级配置项。
func (c *Codec) EncodeSessionInit(cfg canonical.RealtimeSessionConfig) ([]realtime.Frame, error) {
	output := cfg.OutputAudioFormat
	if output.IsZero() {
		output = gatewayOutput
	}
	if _, err := outputFormatName(output); err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.Voice) == "" {
		return nil, fmt.Errorf("elevenlabs stream-input: the session needs a voice (voice_id)")
	}
	c.driven, c.cfg, c.configured = true, cfg, true
	c.output = canonical.RealtimeAudioFormat{Encoding: output.Encoding, SampleRate: output.SampleRate, Channels: 1}
	msg := map[string]any{"text": " "}
	for _, key := range []string{ExtraVoiceSettings, ExtraGenerationConfig, ExtraPronunciationLocate} {
		if raw, ok := cfg.Extras[key]; ok {
			msg[key] = raw
		}
	}
	return []realtime.Frame{realtime.Text(mustJSON(msg))}, nil
}

// DecodeClient 实现 realtime.Codec:第一条消息是会话配置;文本为空字符串结束输入;之后的单个空格是保活;其余文本
// 是推送的文字,flush 要求立即合成。
func (c *Codec) DecodeClient(t websocket.MessageType, frame []byte) ([]canonical.RealtimeClientEvent, error) {
	if t != websocket.MessageText || !gjson.ValidBytes(frame) {
		return nil, fmt.Errorf("%w: stream-input messages are JSON text", realtime.ErrMalformedFrame)
	}
	doc := gjson.ParseBytes(frame)
	raw := append(json.RawMessage(nil), frame...)
	text := doc.Get("text")
	flush := doc.Get("flush").Bool()
	if !c.initSeen {
		c.initSeen = true
		cfg := c.cfg
		cfg.Extras = sessionExtras(doc)
		events := []canonical.RealtimeClientEvent{{Type: canonical.RealtimeClientSessionUpdate, Config: &cfg, Raw: raw}}
		if body := text.String(); strings.TrimSpace(body) != "" {
			events = append(events, canonical.RealtimeClientEvent{
				Type: canonical.RealtimeClientConversationItemCreate, Item: &canonical.RealtimeItem{Role: canonical.RealtimeRoleUser, Text: body},
			})
		}
		return withFlush(events, flush), nil
	}
	switch {
	case !text.Exists():
		return withFlush([]canonical.RealtimeClientEvent{{Type: canonical.RealtimeClientUnknown, Raw: raw}}, flush), nil
	case text.String() == "":
		return []canonical.RealtimeClientEvent{{Type: canonical.RealtimeClientActivityEnd, Raw: raw}}, nil
	case strings.TrimSpace(text.String()) == "":
		if flush {
			return []canonical.RealtimeClientEvent{{Type: canonical.RealtimeClientResponseCreate, Raw: raw}}, nil
		}
		return []canonical.RealtimeClientEvent{{Type: canonical.RealtimeClientUnknown, Raw: raw}}, nil
	}
	return withFlush([]canonical.RealtimeClientEvent{{
		Type: canonical.RealtimeClientConversationItemCreate, Raw: raw,
		Item: &canonical.RealtimeItem{Role: canonical.RealtimeRoleUser, Text: text.String()},
	}}, flush), nil
}

func withFlush(events []canonical.RealtimeClientEvent, flush bool) []canonical.RealtimeClientEvent {
	if flush {
		events = append(events, canonical.RealtimeClientEvent{Type: canonical.RealtimeClientResponseCreate})
	}
	return events
}

// EncodeClient 实现 realtime.Codec:文本条目原样写成文本消息(来源格式可能逐字推送,不在片段之间补空格;
// 缓冲里剩下的文字由 flush 或结束输入合成);TurnComplete 表示输入完整,随后发出结束输入的空文本;回应请求与
// 提交写成 flush;活动结束与会话结束写成空文本。
func (c *Codec) EncodeClient(ev canonical.RealtimeClientEvent) ([]realtime.Frame, error) {
	switch ev.Type {
	case canonical.RealtimeClientConversationItemCreate:
		if ev.Item == nil || ev.Item.Text == "" {
			return nil, realtime.ErrUnrepresentable
		}
		frames := []realtime.Frame{realtime.Text(mustJSON(map[string]any{"text": ev.Item.Text}))}
		if ev.TurnComplete {
			frames = append(frames, realtime.Text(mustJSON(map[string]any{"text": ""})))
		}
		return frames, nil
	case canonical.RealtimeClientResponseCreate, canonical.RealtimeClientInputAudioCommit:
		return []realtime.Frame{realtime.Text(mustJSON(map[string]any{"text": " ", "flush": true}))}, nil
	case canonical.RealtimeClientActivityEnd, canonical.RealtimeClientSessionClose:
		return []realtime.Frame{realtime.Text(mustJSON(map[string]any{"text": ""}))}, nil
	}
	return nil, realtime.ErrUnrepresentable
}

// errorFrame 报告消息是错误消息:带 error 或 message、没有音频与结束标记。
func errorFrame(doc gjson.Result) bool {
	if doc.Get("audio").String() != "" || doc.Get("isFinal").Bool() {
		return false
	}
	return doc.Get("error").Exists() || doc.Get("message").Exists()
}

// DecodeServer 实现 realtime.Codec:音频块解码为音频增量,带对齐信息时另给出这一块对应的文字;isFinal 是回应结束
// 与会话结束;带 error 或 message 的消息是致命错误。
func (c *Codec) DecodeServer(t websocket.MessageType, frame []byte) ([]canonical.RealtimeServerEvent, error) {
	if t != websocket.MessageText || !gjson.ValidBytes(frame) {
		return nil, fmt.Errorf("%w: stream-input server messages are JSON text", realtime.ErrMalformedFrame)
	}
	doc := gjson.ParseBytes(frame)
	raw := append(json.RawMessage(nil), frame...)
	if errorFrame(doc) {
		code := doc.Get("error").String()
		if code == "" {
			code = doc.Get("code").String()
		}
		return []canonical.RealtimeServerEvent{{Type: canonical.RealtimeServerError, Fatal: true, ErrorCode: code, ErrorMessage: doc.Get("message").String(), Raw: raw}}, nil
	}
	var events []canonical.RealtimeServerEvent
	if b64 := doc.Get("audio").String(); b64 != "" {
		audio, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return nil, fmt.Errorf("%w: audio is not base64: %v", realtime.ErrMalformedFrame, err)
		}
		ev := canonical.RealtimeServerEvent{Type: canonical.RealtimeServerAudioDelta, Audio: audio, Raw: raw}
		if c.configured {
			ev.AudioFormat = c.output
		}
		events = append(events, ev)
		var chars strings.Builder
		for _, ch := range doc.Get("alignment.chars").Array() {
			chars.WriteString(ch.String())
		}
		if chars.Len() > 0 {
			events = append(events, canonical.RealtimeServerEvent{Type: canonical.RealtimeServerOutputTranscriptDelta, Delta: chars.String()})
		}
	}
	if doc.Get("isFinal").Bool() {
		events = append(events,
			canonical.RealtimeServerEvent{Type: canonical.RealtimeServerResponseDone, Status: canonical.RealtimeResponseCompleted, Raw: raw},
			canonical.RealtimeServerEvent{Type: canonical.RealtimeServerSessionClosed})
	}
	if len(events) == 0 {
		events = append(events, canonical.RealtimeServerEvent{Type: canonical.RealtimeServerUnknown, Raw: raw})
	}
	return events, nil
}

// EncodeServer 实现 realtime.Codec:音频写成音频块,会话结束写成 isFinal(isFinal 之后客户端不再等待,一次回应
// 结束不单独写出),错误写成带 message 的错误消息。
func (c *Codec) EncodeServer(ev canonical.RealtimeServerEvent) ([]realtime.Frame, error) {
	switch ev.Type {
	case canonical.RealtimeServerAudioDelta:
		if len(ev.Audio) == 0 {
			return nil, realtime.ErrUnrepresentable
		}
		return []realtime.Frame{realtime.Text(mustJSON(map[string]any{"audio": base64.StdEncoding.EncodeToString(ev.Audio), "isFinal": nil}))}, nil
	case canonical.RealtimeServerSessionClosed:
		return []realtime.Frame{realtime.Text(mustJSON(map[string]any{"audio": nil, "isFinal": true}))}, nil
	case canonical.RealtimeServerError:
		msg := map[string]any{"message": ev.ErrorMessage}
		if ev.ErrorCode != "" {
			msg["error"] = ev.ErrorCode
		}
		return []realtime.Frame{realtime.Text(mustJSON(msg))}, nil
	}
	return nil, realtime.ErrUnrepresentable
}

// IsReady 实现 realtime.Codec:协议没有就绪事件(见 ReadyOnOpen)。
func (c *Codec) IsReady(websocket.MessageType, []byte) bool { return false }

// ResponseModel 实现 realtime.Codec:协议没有就绪事件,上游不报告模型名。
func (c *Codec) ResponseModel(websocket.MessageType, []byte) string { return "" }

// IsError 实现 realtime.Codec:错误消息之后服务端关闭连接,都是致命错误。
func (c *Codec) IsError(t websocket.MessageType, frame []byte) (bool, bool) {
	if t != websocket.MessageText || !gjson.ValidBytes(frame) {
		return false, false
	}
	isErr := errorFrame(gjson.ParseBytes(frame))
	return isErr, isErr
}

// CloseStatus 实现 realtime.Codec。
func (c *Codec) CloseStatus(code string) websocket.StatusCode {
	return realtime.DefaultCloseStatus(code)
}

// NewUsageObserver 实现 realtime.Codec:上游不回用量,计费字符数与会话时长由端点用量规则读网关的计数。
func (c *Codec) NewUsageObserver() realtime.UsageObserver {
	return realtime.NewRuleObserver(c.rule, nil)
}

func mustJSON(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		// 编码对象只含字符串、数、布尔与来自 JSON 的值,不会失败。
		panic(err)
	}
	return raw
}
