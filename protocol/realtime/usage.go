package realtime

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/coder/websocket"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

type RuleObserver struct {
	rule     *catgen.UsageRule
	acc      *catalog.StreamUsage
	last     canonical.Usage
	reported bool

	eventType func([]byte) string

	decode FrameDecoder
}

type FrameDecoder func(t websocket.MessageType, frame []byte) (eventType string, doc []byte, ok bool, err error)

// NewRuleObserver constructs and initializes a rule observer.
func NewRuleObserver(rule *catgen.UsageRule, eventType func([]byte) string) *RuleObserver {
	return &RuleObserver{
		rule:      rule,
		acc:       catalog.NewStreamUsage(rule, catalog.UsageSources{Streaming: true}),
		eventType: eventType,
	}
}

// NewDecodedRuleObserver constructs and initializes a decoded rule observer.
func NewDecodedRuleObserver(rule *catgen.UsageRule, decode FrameDecoder) *RuleObserver {
	return &RuleObserver{
		rule:   rule,
		acc:    catalog.NewStreamUsage(rule, catalog.UsageSources{Streaming: true}),
		decode: decode,
	}
}

// Observe handles observe.
func (o *RuleObserver) Observe(t websocket.MessageType, frame []byte) (canonical.Usage, bool, error) {
	if o.rule == nil {
		return canonical.Usage{}, false, nil
	}
	eventType := ""
	if o.decode != nil {
		typ, doc, ok, err := o.decode(t, frame)
		if err != nil {
			return canonical.Usage{}, false, fmt.Errorf("realtime usage rule: %w", err)
		}
		if !ok {
			return canonical.Usage{}, false, nil
		}
		eventType, frame = typ, doc
	}
	if !o.mayCarryUsage(frame) {
		return canonical.Usage{}, false, nil
	}
	if o.eventType != nil {
		eventType = o.eventType(frame)
	}
	if err := o.acc.AddFrame(eventType, "", frame); err != nil {
		return canonical.Usage{}, false, fmt.Errorf("realtime usage rule: %w", err)
	}
	result := o.acc.Result()
	if len(result.Values) == 0 {
		return canonical.Usage{}, false, nil
	}
	current := UsageFromCatalog(result)
	delta := canonical.SubUsage(current, o.last)
	o.last = current
	if !o.reported {
		o.reported = true
		return delta, true, nil
	}
	if delta.IsZero() {
		return canonical.Usage{}, false, nil
	}
	return delta, true, nil
}

func (o *RuleObserver) mayCarryUsage(frame []byte) bool {
	for _, root := range o.rule.Roots.Stream {
		head, _, _ := strings.Cut(root.Path.Path, ".")
		head = strings.TrimSuffix(head, "[]")
		if head == "" || bytes.Contains(frame, []byte(`"`+head+`"`)) {
			return true
		}
	}
	return false
}

// Total handles total.
func (o *RuleObserver) Total() canonical.Usage { return o.last }

func (o *RuleObserver) Reported() bool { return o.reported }

type GatewayMeasures struct {
	AudioInputMillis  int64
	AudioOutputMillis int64
	SessionMillis     int64

	SpeechInputChars int64
}

// GatewayUsage handles gateway usage.
func GatewayUsage(rule *catgen.UsageRule, m GatewayMeasures) (canonical.Usage, error) {
	if rule == nil {
		return canonical.Usage{}, nil
	}
	values := map[catgen.OperandGateway]int64{
		catgen.OperandGatewayRealtimeAudioInputMillis:  m.AudioInputMillis,
		catgen.OperandGatewayRealtimeAudioOutputMillis: m.AudioOutputMillis,
		catgen.OperandGatewayRealtimeSessionMillis:     m.SessionMillis,
		catgen.OperandGatewayRealtimeSpeechInputChars:  m.SpeechInputChars,
	}

	gatewayOnly := &catgen.UsageRule{StreamSemantics: rule.StreamSemantics, Roots: catgen.UsageRuleRoots{Gateway: true}}
	for _, f := range rule.Fields {
		if fieldReadsGateway(f.Expr) {
			gatewayOnly.Fields = append(gatewayOnly.Fields, f)
		}
	}
	result, err := catalog.EvaluateBody(gatewayOnly, nil, catalog.UsageSources{Gateway: values, Streaming: true})
	if err != nil {
		return canonical.Usage{}, fmt.Errorf("realtime gateway usage: %w", err)
	}
	return UsageFromCatalog(result), nil
}

// MergeGatewayUsage handles merge gateway usage.
func MergeGatewayUsage(upstream, gateway canonical.Usage) canonical.Usage {
	out := upstream
	fill := func(dst *int64, v int64) {
		if *dst == 0 {
			*dst = v
		}
	}
	fill(&out.AudioInputMillis, gateway.AudioInputMillis)
	fill(&out.AudioOutputMillis, gateway.AudioOutputMillis)
	fill(&out.SessionDurationMillis, gateway.SessionDurationMillis)
	fill(&out.SpeechInputChars, gateway.SpeechInputChars)
	return out
}

func fieldReadsGateway(e catgen.Expr) bool {
	if e.Ref != nil {
		return e.Ref.Side == catgen.OperandSideGateway
	}
	for _, arg := range e.Args {
		if fieldReadsGateway(arg) {
			return true
		}
	}
	return false
}

// UsageFromCatalog handles usage from catalog.
func UsageFromCatalog(u catalog.Usage) canonical.Usage {
	var out canonical.Usage
	get := func(t catgen.UsageTarget) int64 { return u.Values[t] }
	out.InputTokens = get(catgen.UsageTargetInputTokens)
	out.OutputTokens = get(catgen.UsageTargetOutputTokens)
	out.TotalTokens = out.InputTokens + out.OutputTokens
	out.ReasoningTokens = get(catgen.UsageTargetReasoningTokens)
	out.CachedInputTokens = get(catgen.UsageTargetCachedInputTokens)
	out.CacheReadTokens = out.CachedInputTokens
	out.CacheWriteTokens5m = get(catgen.UsageTargetCacheWriteTokens5m)
	out.CacheWriteTokens1h = get(catgen.UsageTargetCacheWriteTokens1h)
	out.CacheWriteTokens = out.CacheWriteTokens5m + out.CacheWriteTokens1h
	out.CacheStorageTokenMillis = get(catgen.UsageTargetCacheStorageTokenMillis)
	out.InputAudioTokens = get(catgen.UsageTargetAudioInputTokens)
	out.OutputAudioTokens = get(catgen.UsageTargetAudioOutputTokens)
	out.AudioCacheReadTokens = get(catgen.UsageTargetAudioCacheReadTokens)
	out.AudioCacheWriteTokens = get(catgen.UsageTargetAudioCacheWriteTokens)
	out.AudioInputMillis = get(catgen.UsageTargetAudioInputMillis)
	out.AudioOutputMillis = get(catgen.UsageTargetAudioOutputMillis)
	out.SessionDurationMillis = get(catgen.UsageTargetSessionDurationMillis)
	out.SpeechInputChars = get(catgen.UsageTargetSpeechInputChars)
	out.ImageInputCount = get(catgen.UsageTargetImageInputCount)
	out.ImageInputTokens = get(catgen.UsageTargetImageInputTokens)
	out.ImageCacheReadTokens = get(catgen.UsageTargetImageCacheReadTokens)
	out.ImageOutputTokens = get(catgen.UsageTargetImageOutputTokens)
	out.VideoInputMillis = get(catgen.UsageTargetVideoInputMillis)
	out.VideoInputTokens = get(catgen.UsageTargetVideoInputTokens)
	out.WebSearchCalls = get(catgen.UsageTargetWebSearchCalls)
	out.WebFetchCalls = get(catgen.UsageTargetWebFetchCalls)
	out.GoogleSearchGroundingCalls = get(catgen.UsageTargetGoogleSearchGroundingCalls)
	out.GoogleMapsGroundingCalls = get(catgen.UsageTargetGoogleMapsGroundingCalls)
	out.FileSearchCalls = get(catgen.UsageTargetFileSearchCalls)
	return out
}
