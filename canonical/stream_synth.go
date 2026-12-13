package canonical

const SourceProtocolSynthesized = "synthesized"

// StreamEventsOfResponse handles stream events of response.
func StreamEventsOfResponse(resp *Response) []*StreamEvent {
	model := resp.FinalModel
	if model == "" {
		model = resp.Model
	}
	meta := func(t StreamEventType) *StreamEvent {
		return &StreamEvent{Type: t, ResponseID: resp.ID, ProviderResponseID: resp.ProviderResponseID, Model: model, SourceProtocol: SourceProtocolSynthesized}
	}
	events := []*StreamEvent{meta(StreamEventStart)}
	if len(resp.Choices) > 0 {
		for _, block := range resp.Choices[0].Message.Content {
			switch {
			case block.Type == ContentTypeText && block.Text != "":
				evt := meta(StreamEventDelta)
				evt.Delta = &StreamDelta{Text: block.Text}
				events = append(events, evt)
			case block.Type == ContentTypeImage && block.Image != nil:
				evt := meta(StreamEventDelta)
				evt.MediaDelta = []ContentBlock{block}
				events = append(events, evt)
			}
		}
	}
	stop := resp.StopReason
	if stop == "" {
		stop = StopReasonEnd
	}
	done := meta(StreamEventDone)
	done.Delta = &StreamDelta{StopReason: stop}
	done.FinishReason = string(stop)
	usage := resp.Usage
	done.Usage = &usage
	done.UsageSemantics = StreamUsageCumulativeSnapshot
	return append(events, done)
}
