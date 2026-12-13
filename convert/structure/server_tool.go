// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package structure

import (
	"unicode/utf8"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

// GatewayCall handles gateway call.
func GatewayCall(x *composite.PartExt) *ext.ServerToolCall {
	if x == nil || x.ServerToolCall == nil || x.ServerToolCall.ExecutedBy != ext.ServerToolCallExecutedByGateway {
		return nil
	}
	return x.ServerToolCall
}

// GatewayResult handles gateway result.
func GatewayResult(x *composite.PartExt) *ext.ServerToolResult {
	if x == nil || x.ServerToolResult == nil || x.ServerToolResult.ExecutedBy != ext.ServerToolResultExecutedByGateway {
		return nil
	}
	return x.ServerToolResult
}

// StreamGatewayCall handles stream gateway call.
func StreamGatewayCall(x *composite.StreamExt) *ext.ServerToolCall {
	if x == nil || x.ServerToolCall == nil || x.ServerToolCall.ExecutedBy != ext.ServerToolCallExecutedByGateway {
		return nil
	}
	return x.ServerToolCall
}

// StreamGatewayResult handles stream gateway result.
func StreamGatewayResult(x *composite.StreamExt) *ext.ServerToolResult {
	if x == nil || x.ServerToolResult == nil || x.ServerToolResult.ExecutedBy != ext.ServerToolResultExecutedByGateway {
		return nil
	}
	return x.ServerToolResult
}

// CallInput handles call input.
func CallInput(call *ext.ServerToolCall, key string) string {
	return gjson.GetBytes(call.Input, key).String()
}

// GatewayCitations handles gateway citations.
func GatewayCitations(cits []ext.Citation) []ext.Citation {
	var out []ext.Citation
	for _, c := range cits {
		if IsGatewayCitation(c) {
			out = append(out, c)
		}
	}
	return out
}

// AnchorSpan handles anchor span.
func AnchorSpan(c ext.Citation, text string) (int, int) {
	length := utf8.RuneCountInString(text)
	if c.Anchor == nil {
		return 0, length
	}
	start, end := int(c.Anchor.Start), int(c.Anchor.End)
	start = min(max(start, 0), length)
	end = min(max(end, start), length)
	return start, end
}

// AnchorLength handles anchor length.
func AnchorLength(c ext.Citation) int {
	if c.Anchor == nil {
		return 0
	}
	return max(int(c.Anchor.End-c.Anchor.Start), 0)
}
