// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package composite

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
)

func TestRequest_LanguagePayload(t *testing.T) {
	r, err := DecodeRequest(KindLanguage, "claude-x", []byte(languageRequestJSON))
	if err != nil {
		t.Fatal(err)
	}
	if r.Language.LanguageModelCallOptions.Prompt != nil {
		t.Fatal("embedded V4 prompt must stay nil")
	}
	if got := *r.Language.MaxOutputTokens; got != 256 {
		t.Fatalf("maxOutputTokens = %d", got)
	}
	e, err := r.Ext()
	if err != nil {
		t.Fatal(err)
	}
	if e.ReasoningConfig.Effort == nil || *e.ReasoningConfig.Effort != ext.ReasoningConfigEffortMax {
		t.Fatalf("ReasoningConfig: %+v", e.ReasoningConfig)
	}
	if e.TaskRef.TaskID != "cchp_01J" || e.MediaRef[0].Role != ext.MediaRefRoleFirstFrame {
		t.Fatalf("task ext: %+v %+v", e.TaskRef, e.MediaRef)
	}
	if err := r.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	out, err := r.MarshalPayload()
	if err != nil {
		t.Fatal(err)
	}
	semanticJSONEqual(t, []byte(languageRequestJSON), out)
	if strings.Contains(string(out), "claude-x") {
		t.Fatal("the model name is a shell field and must not enter the payload")
	}
}

func TestRequest_ValidateKind(t *testing.T) {
	emb := &EmbeddingRequest{EmbeddingModelCallOptions: v4.EmbeddingModelCallOptions{Values: []string{"a"}}}
	cases := []struct {
		name string
		r    Request
		want string
	}{
		{"unknown kind", Request{Kind: "rerank"}, "unknown value"},
		{"missing payload", Request{Kind: KindLanguage}, "payload is not set"},
		{"two payloads", Request{Kind: KindEmbedding, Embedding: emb, Video: &VideoRequest{}}, "payload for kind video is also set"},
		{"embedded prompt", Request{Kind: KindLanguage, Language: &LanguageRequest{
			LanguageModelCallOptions: v4.LanguageModelCallOptions{Prompt: v4.LanguageModelPrompt{}}, Prompt: []Message{},
		}}, "must stay nil"},
	}
	for _, c := range cases {
		err := c.r.Validate()
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: got %v, want %q", c.name, err, c.want)
		}
	}
	ok := Request{Kind: KindEmbedding, Embedding: emb}
	if err := ok.Validate(); err != nil {
		t.Fatalf("embedding request: %v", err)
	}
	if _, err := (&Request{Kind: KindVideo}).Ext(); err == nil {
		t.Fatal("Ext without a payload must fail")
	}
}

func TestRequest_DecisionPayload(t *testing.T) {
	in := `{"state":[{"type":"text","text":"ticket body"},{"type":"json","value":{"k":1}}],
	  "questions":{
	    "urgent":{"type":"boolean","instructions":"is it urgent","criteria":{"true":"yes","false":null}},
	    "q1":{"type":"choice","instructions":"which","criteria":{"true":"t","maybe":null}},
	    "level":{"type":"score","instructions":{"ask":"how bad"},"criteria":[null,"h"]}},
	  "ext":{"GatewayFacts":{"endpointKey":"openai.evaluation.create"},
	    "DecisionFacts":{"questions":[{"name":"urgent","named":true},{"name":"q1","named":false,"booleanValues":["true"]},
	      {"name":"level","named":true,"levelLabels":["low","high"]}]}}}`
	r, err := DecodeRequest(KindDecision, "gpt-6-luna", []byte(in))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	questions, err := r.Decision.OrderedQuestions()
	if err != nil {
		t.Fatal(err)
	}
	if len(questions) != 3 || questions[0].Name != "urgent" || questions[1].Name != "q1" || questions[1].Facts.Named || !questions[1].BooleanValue("true") || questions[1].BooleanValue("maybe") {
		t.Fatalf("questions: %+v", questions)
	}
	whenTrue, whenFalse, err := questions[0].BooleanCriteria()
	if err != nil || string(whenTrue) != `"yes"` || whenFalse != nil {
		t.Fatalf("boolean criteria: %s %s %v", whenTrue, whenFalse, err)
	}
	options, err := questions[1].Options()
	if err != nil || len(options) != 2 || options[0].Value != "true" || options[1].Value != "maybe" || options[1].Description != nil {
		t.Fatalf("options: %+v %v", options, err)
	}
	levels, err := questions[2].Levels()
	if err != nil || len(levels) != 2 || levels[0].Label != "low" || levels[0].Description != nil || string(levels[1].Description) != `"h"` {
		t.Fatalf("levels: %+v %v", levels, err)
	}
	if text, err := DecisionInputText(questions[2].Instructions); err != nil || text != `{"ask":"how bad"}` {
		t.Fatalf("instructions text: %q %v", text, err)
	}
	if _, err := questions[0].Options(); err == nil {
		t.Fatal("options of a boolean question must fail")
	}
	out, err := r.MarshalPayload()
	if err != nil {
		t.Fatal(err)
	}
	semanticJSONEqual(t, []byte(in), out)

	r.Decision.Ext.DecisionFacts.Questions = r.Decision.Ext.DecisionFacts.Questions[:2]
	if _, err := r.Decision.OrderedQuestions(); err == nil {
		t.Fatal("facts that miss a question must fail")
	}
}

func TestRequest_Clone(t *testing.T) {
	r, err := DecodeRequest(KindLanguage, "m", []byte(languageRequestJSON))
	if err != nil {
		t.Fatal(err)
	}
	c := r.Clone()
	*c.Language.Prompt[1].User[0].Text = "changed"
	c.Language.Prompt[2].Assistant[4].Input[1] = 'X'
	c.Language.ProviderOptions["anthropic"] = json.RawMessage(`{}`)
	*c.Language.Ext.ReasoningConfig.BudgetTokens = 1
	c.Language.Ext.MediaRef[0].Role = ext.MediaRefRoleMask
	if *r.Language.Prompt[1].User[0].Text == "changed" ||
		r.Language.Prompt[2].Assistant[4].Input[1] == 'X' ||
		string(r.Language.ProviderOptions["anthropic"]) == `{}` ||
		*r.Language.Ext.ReasoningConfig.BudgetTokens == 1 ||
		r.Language.Ext.MediaRef[0].Role == ext.MediaRefRoleMask {
		t.Fatal("Clone shares state with the original")
	}
	if c.Model != "m" {
		t.Fatal("Clone lost the shell model")
	}
}
