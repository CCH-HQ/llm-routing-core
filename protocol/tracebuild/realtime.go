// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/coder/websocket"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime/codecs"
)

type realtimeFrameLine struct {
	At            string              `json:"at"`
	Direction     string              `json:"dir"`
	Type          string              `json:"type"`
	Text          string              `json:"text"`
	Binary        []byte              `json:"binary"`
	Audio         []realtimeAudioSpan `json:"audio"`
	Marker        string              `json:"marker"`
	Attrs         json.RawMessage     `json:"attrs"`
	SkippedFrames int64               `json:"skippedFrames"`
	SkippedBytes  int64               `json:"skippedBytes"`
}

type realtimeAudioSpan struct {
	Offset     int64  `json:"offset"`
	Length     int64  `json:"length"`
	Encoding   string `json:"encoding,omitempty"`
	SampleRate int    `json:"sampleRate,omitempty"`
	Channels   int    `json:"channels,omitempty"`
	Omitted    bool   `json:"omitted,omitempty"`
}

const (
	realtimeLineText   = "text"
	realtimeLineBinary = "binary"
	realtimeLineAudio  = "audio"
	realtimeLineMarker = "marker"
	realtimeLineGap    = "gap"

	realtimeDirClient  = "client"
	realtimeDirServer  = "server"
	realtimeDirSession = "session"
)

var realtimeAudioRef = regexp.MustCompile(`"cchp-audio:[0-9]+\+[0-9]+"`)

const realtimeAudioRefPrefix = "cchp-audio:"

const realtimeWireMax = 4096

var protocolRealtimeEndpoint = map[string]string{
	formatGeminiLive: "google.realtime.connect",
}

func realtimeCodec(in Input) (realtime.Codec, error) {
	key := strings.TrimSpace(in.CatalogEndpointID)
	if key == "" {
		key = protocolRealtimeEndpoint[in.Protocol]
	}
	ep, ok := catalog.EndpointByID(key)
	if !ok {
		return nil, fmt.Errorf("tracebuild: realtime frames need a catalog endpoint to choose the frame codec (endpoint %q, protocol %q)", in.CatalogEndpointID, in.Protocol)
	}
	codec, err := codecs.ForUpstream(ep)
	if err != nil {
		return nil, fmt.Errorf("tracebuild: %w", err)
	}
	return codec, nil
}

func buildRealtime(t *Trace, in Input) error {
	codec, err := realtimeCodec(in)
	if err != nil {
		return err
	}
	t.Format = codec.Format()
	b := &realtimeBuilder{trace: t, codec: codec, usage: codec.NewUsageObserver(), open: map[realtimeStream]*openText{}}
	lineIndex := 0
	for _, line := range bytes.Split(in.Frames, []byte{'\n'}) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		b.line(line, lineIndex)
		lineIndex++
	}
	b.flushAll()

	if u := b.usage.Total(); b.usage.Reported() && (u.InputTokens > 0 || u.OutputTokens > 0) {
		t.Usage = &Usage{
			InputTokens:      u.InputTokens,
			OutputTokens:     u.OutputTokens,
			TotalTokens:      u.InputTokens + u.OutputTokens,
			ReasoningTokens:  u.ReasoningTokens,
			CacheReadTokens:  u.CacheReadTokens,
			CacheWriteTokens: u.CacheWriteTokens,
		}
	}
	return nil
}

type realtimeStream int

const (
	streamAssistantText realtimeStream = iota
	streamOutputTranscript
	streamInputTranscript
)

type openText struct {
	request bool
	index   int
	text    strings.Builder
}

type realtimeBuilder struct {
	trace *Trace
	codec realtime.Codec
	usage realtime.UsageObserver
	open  map[realtimeStream]*openText
}

func (b *realtimeBuilder) warn(format string, args ...any) {
	b.trace.Warnings = append(b.trace.Warnings, fmt.Sprintf(format, args...))
}

func (b *realtimeBuilder) event(e Event) {
	e.Index = len(b.trace.Events)
	b.trace.Events = append(b.trace.Events, e)
}

func (b *realtimeBuilder) line(raw []byte, index int) {
	path := at("frames", index)
	var frame realtimeFrameLine
	if err := json.Unmarshal(raw, &frame); err != nil {
		b.warn("realtime frame %d is not a capture NDJSON line", index)
		return
	}
	base := Event{At: frame.At, Direction: frame.Direction, Path: path}
	switch frame.Type {
	case realtimeLineMarker:
		base.Direction, base.Type, base.Text = realtimeDirSession, realtimeLineMarker, frame.Marker
		if len(frame.Attrs) > 0 && gjson.ValidBytes(frame.Attrs) {
			base.Data = frame.Attrs
		}
		b.event(base)
	case realtimeLineGap:
		base.Direction, base.Type = realtimeDirSession, realtimeLineGap
		base.Text = fmt.Sprintf("%d frames (%d bytes) omitted", frame.SkippedFrames, frame.SkippedBytes)
		base.Data = mustJSON(map[string]int64{"skippedFrames": frame.SkippedFrames, "skippedBytes": frame.SkippedBytes})
		b.event(base)
		b.warn("the archive omitted %d realtime frames (%d bytes) between its head and its tail", frame.SkippedFrames, frame.SkippedBytes)
	case realtimeLineAudio:
		b.audioFrame(base, frame.Audio)
	case realtimeLineText:
		b.frame(base, websocket.MessageText, []byte(frame.Text), frame.Audio)
	case realtimeLineBinary:
		b.frame(base, websocket.MessageBinary, frame.Binary, frame.Audio)
	default:
		b.warn("realtime frame %d has unknown line type %q", index, frame.Type)
	}
}

func (b *realtimeBuilder) audioFrame(base Event, spans []realtimeAudioSpan) {
	base.Binary = true
	for _, s := range spans {
		base.Size += int(s.Length)
	}
	if base.Direction == realtimeDirClient {
		base.Type = string(canonical.RealtimeClientInputAudioAppend)
	} else {
		base.Type = string(canonical.RealtimeServerAudioDelta)
	}
	base.Text = audioText(spans)
	base.Data = mustJSON(map[string]any{"audio": spans})
	b.event(base)
}

func audioText(spans []realtimeAudioSpan) string {
	parts := make([]string, 0, len(spans))
	for _, s := range spans {
		text := fmt.Sprintf("%d bytes", s.Length)
		if s.Encoding != "" {
			text += " " + s.Encoding
		}
		if s.SampleRate > 0 {
			text += fmt.Sprintf(" %d Hz", s.SampleRate)
		}
		if s.Omitted {
			text += " (not archived)"
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, ", ")
}

func (b *realtimeBuilder) frame(base Event, typ websocket.MessageType, data []byte, spans []realtimeAudioSpan) {
	if base.Direction == realtimeDirServer && typ == websocket.MessageText {
		unwrapped, unwrappedType, ok := unwrapResume(data)
		if ok {
			if unwrappedType == websocket.MessageBinary && bytes.HasPrefix(unwrapped, []byte(realtimeAudioRefPrefix)) {

				b.audioFrame(base, spans)
				return
			}
			data, typ = unwrapped, unwrappedType
		}
	}
	base.Binary = typ == websocket.MessageBinary
	base.Size = len(data)
	wire := data
	if len(spans) > 0 {

		data = realtimeAudioRef.ReplaceAll(data, []byte(`""`))
	}
	var events []realtimeDecoded
	var err error
	var usageDelta any
	switch base.Direction {
	case realtimeDirClient:
		var decoded []canonical.RealtimeClientEvent
		decoded, err = b.codec.DecodeClient(typ, data)
		for i := range decoded {
			events = append(events, realtimeDecoded{client: &decoded[i]})
		}
	case realtimeDirServer:
		delta, ok, observeErr := b.usage.Observe(typ, data)
		if observeErr != nil {
			b.warn("%s: usage: %v", base.Path, observeErr)
		}
		if ok {
			usageDelta = pruneZero(delta)
		}
		var decoded []canonical.RealtimeServerEvent
		decoded, err = b.codec.DecodeServer(typ, data)
		for i := range decoded {
			events = append(events, realtimeDecoded{server: &decoded[i]})
		}
	default:
		b.warn("%s: unknown frame direction %q", base.Path, base.Direction)
		return
	}
	if err != nil {
		b.warn("%s: decode %s frame: %v", base.Path, base.Direction, err)
		base.Type = "malformed"
		if !base.Binary {
			base.Text = preview(string(data), 512)
		}
		b.event(base)
		return
	}
	wireType := realtimeWireType(typ, data)
	usageAt := 0
	for i, ev := range events {
		if ev.server != nil && ev.server.HasUsage {
			usageAt = i
			break
		}
	}
	for i, ev := range events {
		e := base
		summary := map[string]any{"wireType": wireType}
		if i == 0 && len(wire) <= realtimeWireMax && gjson.ValidBytes(wire) {
			summary["wire"] = json.RawMessage(wire)
		}
		if len(spans) > 0 {
			summary["audio"] = spans
		}
		if i == usageAt && usageDelta != nil {

			summary["usage"] = usageDelta
		}
		if ev.client != nil {
			e.Type, e.Text = string(ev.client.Type), b.client(*ev.client, base.Path)
			summary["event"] = clientSummary(*ev.client)
		} else {
			e.Type, e.Text = string(ev.server.Type), b.server(*ev.server, base.Path)
			summary["event"] = serverSummary(*ev.server)
		}
		switch {
		case e.Type == string(canonical.RealtimeClientInputAudioAppend) || e.Type == string(canonical.RealtimeServerAudioDelta):
			e.Text = audioText(spans)
		case e.Type == string(canonical.RealtimeClientUnknown) && e.Text == "":
			e.Text = wireType
		}
		e.Text = preview(e.Text, 512)
		e.Data = mustJSON(summary)
		b.event(e)
	}
}

type realtimeDecoded struct {
	client *canonical.RealtimeClientEvent
	server *canonical.RealtimeServerEvent
}

func unwrapResume(data []byte) ([]byte, websocket.MessageType, bool) {
	if !gjson.ValidBytes(data) {
		return nil, 0, false
	}
	doc := gjson.ParseBytes(data)
	eventType, inner := doc.Get("event_type"), doc.Get("data")
	if eventType.Type != gjson.String || !inner.Exists() || !doc.Get("sequence").Exists() {
		return nil, 0, false
	}
	if eventType.Str == "binary" {
		if inner.Type != gjson.String {
			return nil, 0, false
		}
		if strings.HasPrefix(inner.Str, realtimeAudioRefPrefix) {
			return []byte(inner.Str), websocket.MessageBinary, true
		}
		decoded, err := base64.StdEncoding.DecodeString(inner.Str)
		if err != nil {
			return nil, 0, false
		}
		return decoded, websocket.MessageBinary, true
	}
	if inner.Type == gjson.String {

		decoded, err := base64.StdEncoding.DecodeString(inner.Str)
		if err != nil {
			return nil, 0, false
		}
		return decoded, websocket.MessageText, true
	}
	return []byte(inner.Raw), websocket.MessageText, true
}

func realtimeWireType(typ websocket.MessageType, data []byte) string {
	if !gjson.ValidBytes(data) {
		if typ == websocket.MessageBinary {
			return realtimeLineBinary
		}
		return realtimeLineText
	}
	doc := gjson.ParseBytes(data)
	for _, key := range []string{"type", "header.event", "header.action"} {
		if v := doc.Get(key); v.Type == gjson.String {
			return v.Str
		}
	}
	name := ""
	doc.ForEach(func(key, _ gjson.Result) bool {
		name = key.String()
		return false
	})
	return name
}

func (b *realtimeBuilder) client(ev canonical.RealtimeClientEvent, path string) string {
	switch ev.Type {
	case canonical.RealtimeClientSessionUpdate:
		if ev.Config == nil {
			return ""
		}
		cfg := ev.Config
		if cfg.Model != "" {
			b.trace.Model = cfg.Model
		}
		if cfg.Instructions != "" {
			b.add(true, Block{Type: BlockSystem, Role: "system", Text: cfg.Instructions, Path: path})
		}
		for _, tool := range cfg.Tools {
			b.add(true, Block{Type: BlockToolDefinition, Name: tool.Name, Text: tool.Description, Input: mustJSONOrNil(tool.Parameters), Path: path})
		}
		return cfg.Model
	case canonical.RealtimeClientConversationItemCreate:
		if ev.Item == nil {
			return ""
		}
		return b.item(*ev.Item, path)
	case canonical.RealtimeClientToolResult:
		var outputs []string
		for _, r := range ev.ToolResults {
			b.add(true, Block{Type: BlockToolResult, Role: "tool", ID: r.CallID, Name: r.Name, Output: outputJSON(r.Output), Path: path})
			outputs = append(outputs, r.Output)
		}
		return strings.Join(outputs, " ")
	case canonical.RealtimeClientInputImageAppend:
		b.add(true, Block{Type: BlockImage, Role: "user", MediaType: ev.ImageMIME, Meta: map[string]any{"bytes": len(ev.Image)}, Path: path})
		return ev.ImageMIME
	case canonical.RealtimeClientResponseCreate:
		if ev.Response != nil {
			return ev.Response.Instructions
		}
	}
	return ""
}

func (b *realtimeBuilder) item(item canonical.RealtimeItem, path string) string {
	switch {
	case item.ToolCall != nil:
		b.add(true, Block{Type: BlockToolCall, Role: "assistant", ID: item.ToolCall.ID, Name: item.ToolCall.Name, Input: argumentsJSON(gjson.Parse(mustJSONString(item.ToolCall.Arguments))), Path: path})
		return item.ToolCall.Name
	case item.ToolCallID != "":
		b.add(true, Block{Type: BlockToolResult, Role: "tool", ID: item.ToolCallID, Output: outputJSON(item.ToolOutput), Path: path})
		return item.ToolOutput
	}
	role := string(item.Role)
	if role == "" {
		role = string(canonical.RealtimeRoleUser)
	}
	if item.Text != "" {
		b.add(true, Block{Type: roleText(role), Role: role, Text: item.Text, Path: path})
	}
	if len(item.Audio) > 0 {
		b.add(true, Block{Type: BlockAudio, Role: role, Meta: map[string]any{"bytes": len(item.Audio)}, Path: path})
	}
	if len(item.Image) > 0 {
		b.add(true, Block{Type: BlockImage, Role: role, MediaType: item.ImageMIME, Meta: map[string]any{"bytes": len(item.Image)}, Path: path})
	}
	return item.Text
}

func (b *realtimeBuilder) server(ev canonical.RealtimeServerEvent, path string) string {
	switch ev.Type {
	case canonical.RealtimeServerSessionReady, canonical.RealtimeServerSessionUpdated:
		if ev.Config != nil && ev.Config.Model != "" {
			if b.trace.Model == "" {
				b.trace.Model = ev.Config.Model
			}
			return ev.Config.Model
		}
	case canonical.RealtimeServerTextDelta:
		b.delta(streamAssistantText, ev.Delta, path)
		return ev.Delta
	case canonical.RealtimeServerTextDone:
		b.done(streamAssistantText, ev.Text, path)
		return ev.Text
	case canonical.RealtimeServerOutputTranscriptDelta:
		b.delta(streamOutputTranscript, ev.Delta, path)
		return ev.Delta
	case canonical.RealtimeServerOutputTranscriptDone:
		b.done(streamOutputTranscript, ev.Text, path)
		return ev.Text
	case canonical.RealtimeServerInputTranscriptDelta:
		b.delta(streamInputTranscript, ev.Delta, path)
		return ev.Delta
	case canonical.RealtimeServerInputTranscriptDone:
		b.done(streamInputTranscript, ev.Text, path)
		return ev.Text
	case canonical.RealtimeServerToolCall:
		var names []string
		for _, call := range ev.ToolCalls {
			b.add(false, Block{Type: BlockToolCall, Role: "assistant", ID: call.ID, Name: call.Name, Input: argumentsJSON(gjson.Parse(mustJSONString(call.Arguments))), Path: path})
			names = append(names, call.Name)
		}
		return strings.Join(names, " ")
	case canonical.RealtimeServerToolCallCancel:
		return strings.Join(ev.CancelledCallIDs, " ")
	case canonical.RealtimeServerError:
		meta := map[string]any{"fatal": ev.Fatal}
		if ev.ErrorCode != "" {
			meta["code"] = ev.ErrorCode
		}
		b.add(false, Block{Type: BlockError, Name: ev.ErrorCode, Text: ev.ErrorMessage, Meta: meta, Path: path})
		return ev.ErrorMessage
	case canonical.RealtimeServerResponseDone:
		if ev.Status != "" {
			b.trace.StopReason = string(ev.Status)
		}
		return strings.TrimSpace(string(ev.Status) + " " + ev.StatusReason)
	case canonical.RealtimeServerGoAway:
		return fmt.Sprintf("%d ms left", ev.TimeLeftMillis)
	case canonical.RealtimeServerResumptionHandle:
		return ev.Handle
	}
	return ""
}

func streamBlock(s realtimeStream) (BlockType, string, bool, map[string]any) {
	switch s {
	case streamOutputTranscript:
		return BlockAssistantText, "assistant", false, map[string]any{"source": "output_transcript"}
	case streamInputTranscript:
		return BlockUserInput, "user", true, map[string]any{"source": "input_transcript"}
	}
	return BlockAssistantText, "assistant", false, nil
}

func (b *realtimeBuilder) delta(s realtimeStream, delta, path string) {
	if delta == "" {
		return
	}
	if open := b.open[s]; open != nil && b.isLast(open) {
		open.text.WriteString(delta)
		return
	}
	b.flush(s)
	typ, role, request, meta := streamBlock(s)
	open := &openText{request: request}
	open.index = b.add(request, Block{Type: typ, Role: role, Meta: meta, Path: path})
	open.text.WriteString(delta)
	b.open[s] = open
}

func (b *realtimeBuilder) done(s realtimeStream, text, path string) {
	open := b.open[s]
	if open != nil && b.isLast(open) {
		if text != "" {
			open.text.Reset()
			open.text.WriteString(text)
		}
		b.flush(s)
		return
	}
	b.flush(s)
	if text == "" {
		return
	}
	typ, role, request, meta := streamBlock(s)
	b.add(request, Block{Type: typ, Role: role, Text: text, Meta: meta, Path: path})
}

func (b *realtimeBuilder) blocks(request bool) *[]Block {
	if request {
		return &b.trace.Request
	}
	return &b.trace.Response
}

func (b *realtimeBuilder) isLast(open *openText) bool {
	return open.index == len(*b.blocks(open.request))-1
}

func (b *realtimeBuilder) add(request bool, block Block) int {
	for s, open := range b.open {
		if open.request == request {
			b.flush(s)
		}
	}
	list := b.blocks(request)
	*list = append(*list, block)
	return len(*list) - 1
}

func (b *realtimeBuilder) flush(s realtimeStream) {
	open := b.open[s]
	if open == nil {
		return
	}
	(*b.blocks(open.request))[open.index].Text = open.text.String()
	delete(b.open, s)
}

func (b *realtimeBuilder) flushAll() {
	for s := range b.open {
		b.flush(s)
	}
}

func clientSummary(ev canonical.RealtimeClientEvent) any {
	audio, image := len(ev.Audio), len(ev.Image)
	ev.Raw, ev.Audio, ev.Image = nil, nil, nil
	if ev.Item != nil {
		item := *ev.Item
		item.Audio, item.Image = nil, nil
		ev.Item = &item
	}
	out := pruneZero(ev)
	if m, ok := out.(map[string]any); ok {
		if audio > 0 {
			m["AudioBytes"] = audio
		}
		if image > 0 {
			m["ImageBytes"] = image
		}
	}
	return out
}

func serverSummary(ev canonical.RealtimeServerEvent) any {
	audio := len(ev.Audio)
	ev.Raw, ev.Audio = nil, nil
	out := pruneZero(ev)
	if m, ok := out.(map[string]any); ok && audio > 0 {
		m["AudioBytes"] = audio
	}
	return out
}

func pruneZero(v any) any {
	raw := mustJSON(v)
	var decoded any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&decoded); err != nil {
		panic(err)
	}
	return prune(decoded)
}

func prune(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if p := prune(val); p == nil {
				delete(x, k)
			} else {
				x[k] = p
			}
		}
		if len(x) == 0 {
			return nil
		}
	case []any:
		if len(x) == 0 {
			return nil
		}
		for i, val := range x {
			if p := prune(val); p == nil {
				x[i] = map[string]any{}
			} else {
				x[i] = p
			}
		}
	case string:
		if x == "" {
			return nil
		}
	case bool:
		if !x {
			return nil
		}
	case json.Number:
		if x.String() == "0" {
			return nil
		}
	case nil:
		return nil
	}
	return v
}

func outputJSON(output string) json.RawMessage {
	if trimmed := strings.TrimSpace(output); trimmed != "" && gjson.Valid(trimmed) {
		return json.RawMessage(trimmed)
	}
	return mustJSON(output)
}

func mustJSONString(s string) string { return string(mustJSON(s)) }

func mustJSONOrNil(v map[string]any) json.RawMessage {
	if len(v) == 0 {
		return nil
	}
	return mustJSON(v)
}

func mustJSON(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {

		panic(err)
	}
	return raw
}
