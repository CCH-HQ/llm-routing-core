package protocol_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/protocol/anthropic"
	"github.com/CCH-HQ/llm-routing-core/protocol/gemini"
	"github.com/CCH-HQ/llm-routing-core/protocol/openaicompat"
	"github.com/CCH-HQ/llm-routing-core/protocol/openairesponses"
)

func TestCitationsCrossProtocolNonStream(t *testing.T) {
	anthropicBody := `{"id":"msg_1","type":"message","role":"assistant","model":"m","content":[` +
		`{"type":"text","text":"Intro. "},` +
		`{"type":"text","text":"Paris is sunny.","citations":[` +
		`{"type":"web_search_result_location","cited_text":"sunny","url":"https://w.example/p","title":"Weather","encrypted_index":"E"},` +
		`{"type":"char_location","cited_text":"x","document_index":0,"document_title":"Doc","start_char_index":0,"end_char_index":1}]}],` +
		`"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`
	resp, err := anthropic.NewAdapter().DecodeResponse([]byte(anthropicBody), nil)
	if err != nil {
		t.Fatalf("decode anthropic: %v", err)
	}
	if got := len(resp.Choices[0].Message.Content[1].Citations); got != 2 {
		t.Fatalf("anthropic citations = %d, want 2", got)
	}

	chat, err := openaicompat.NewAdapter().EncodeResponse(resp)
	if err != nil {
		t.Fatal(err)
	}
	var chatResp struct {
		Choices []struct {
			Message struct {
				Annotations []struct {
					Type        string `json:"type"`
					URLCitation struct {
						URL        string `json:"url"`
						StartIndex int    `json:"start_index"`
						EndIndex   int    `json:"end_index"`
					} `json:"url_citation"`
				} `json:"annotations"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(chat, &chatResp); err != nil {
		t.Fatal(err)
	}
	annotations := chatResp.Choices[0].Message.Annotations
	if len(annotations) != 1 || annotations[0].Type != "url_citation" || annotations[0].URLCitation.URL != "https://w.example/p" ||
		annotations[0].URLCitation.StartIndex != 7 || annotations[0].URLCitation.EndIndex != 22 {
		t.Fatalf("chat annotations = %+v\nbody=%s", annotations, chat)
	}

	responses, err := openairesponses.NewAdapter().EncodeResponse(resp)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(responses), `"annotations":[{"type":"url_citation","url":"https://w.example/p","title":"Weather","start_index":0,"end_index":15}]`) {
		t.Fatalf("responses body = %s", responses)
	}

	geminiBody, err := gemini.NewAdapter().EncodeResponse(resp)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(geminiBody), `"citationMetadata":{"citations":[{"startIndex":7,"endIndex":22,"uri":"https://w.example/p","title":"Weather"}]}`) {
		t.Fatalf("gemini body = %s", geminiBody)
	}

	geminiResp := `{"candidates":[{"content":{"role":"model","parts":[{"text":"天气晴。"},{"text":"Paris"}]},"finishReason":"STOP",` +
		`"citationMetadata":{"citations":[{"startIndex":12,"endIndex":17,"uri":"https://w.example/p"}]}}]}`
	decoded, err := gemini.NewAdapter().DecodeResponse([]byte(geminiResp), nil)
	if err != nil {
		t.Fatal(err)
	}
	citation := decoded.Choices[0].Message.Content[1].Citations
	if len(citation) != 1 || citation[0].StartIndex != 0 || citation[0].EndIndex != 5 || !citation[0].HasRange {
		t.Fatalf("gemini citation = %+v", citation)
	}
	chat, err = openaicompat.NewAdapter().EncodeResponse(decoded)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(chat), `"start_index":4,"end_index":9`) {
		t.Fatalf("chat from gemini = %s", chat)
	}
}
