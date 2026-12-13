// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package composite

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
)

type DecisionQuestion struct {
	Name  string
	Facts ext.DecisionQuestionFacts
	v4.DecisionModelQuestion
}

type DecisionOption struct {
	Value       string
	Description json.RawMessage
}

type DecisionLevel struct {
	Label       string
	Description json.RawMessage
}

// DecisionFactsOf handles decision facts of.
func (r *DecisionRequest) DecisionFactsOf() (*ext.DecisionFacts, error) {
	if r == nil || r.Ext == nil || r.Ext.DecisionFacts == nil {
		return nil, fmt.Errorf("decision request: ext.DecisionFacts is missing")
	}
	return r.Ext.DecisionFacts, nil
}

// OrderedQuestions handles ordered questions.
func (r *DecisionRequest) OrderedQuestions() ([]DecisionQuestion, error) {
	facts, err := r.DecisionFactsOf()
	if err != nil {
		return nil, err
	}
	if len(facts.Questions) != len(r.Questions) {
		return nil, fmt.Errorf("decision request: ext.DecisionFacts lists %d questions, questions has %d", len(facts.Questions), len(r.Questions))
	}
	out := make([]DecisionQuestion, 0, len(facts.Questions))
	for _, f := range facts.Questions {
		q, ok := r.Questions[f.Name]
		if !ok {
			return nil, fmt.Errorf("decision request: ext.DecisionFacts names question %q, which questions does not have", f.Name)
		}
		out = append(out, DecisionQuestion{Name: f.Name, Facts: f, DecisionModelQuestion: q})
	}
	return out, nil
}

// SetQuestions handles set questions.
func (r *DecisionRequest) SetQuestions(questions []DecisionQuestion) error {
	r.Questions = make(map[string]v4.DecisionModelQuestion, len(questions))
	facts := make([]ext.DecisionQuestionFacts, 0, len(questions))
	for _, q := range questions {
		if _, dup := r.Questions[q.Name]; dup {
			return fmt.Errorf("decision request: duplicate question name %q", q.Name)
		}
		r.Questions[q.Name] = q.DecisionModelQuestion
		f := q.Facts
		f.Name = q.Name
		facts = append(facts, f)
	}
	if r.Ext == nil {
		r.Ext = &RequestExt{}
	}
	if r.Ext.DecisionFacts == nil {
		r.Ext.DecisionFacts = &ext.DecisionFacts{}
	}
	r.Ext.DecisionFacts.Questions = facts
	return nil
}

// Options handles options.
func (q DecisionQuestion) Options() ([]DecisionOption, error) {
	if q.Type != v4.DecisionModelQuestionTypeChoice {
		return nil, fmt.Errorf("decision question %q: options belong to choice questions, not %q", q.Name, q.Type)
	}
	var out []DecisionOption
	err := orderedMembers(q.Criteria, func(key string, value json.RawMessage) {
		out = append(out, DecisionOption{Value: key, Description: nonNull(value)})
	})
	if err != nil {
		return nil, fmt.Errorf("decision question %q criteria: %w", q.Name, err)
	}
	return out, nil
}

func (q DecisionQuestion) BooleanValue(value string) bool {
	for _, v := range q.Facts.BooleanValues {
		if string(v) == value {
			return true
		}
	}
	return false
}

// Levels handles levels.
func (q DecisionQuestion) Levels() ([]DecisionLevel, error) {
	if q.Type != v4.DecisionModelQuestionTypeScore {
		return nil, fmt.Errorf("decision question %q: levels belong to score questions, not %q", q.Name, q.Type)
	}
	var items []json.RawMessage
	if err := json.Unmarshal(q.Criteria, &items); err != nil {
		return nil, fmt.Errorf("decision question %q criteria: %w", q.Name, err)
	}
	if labels := q.Facts.LevelLabels; labels != nil && len(labels) != len(items) {
		return nil, fmt.Errorf("decision question %q: %d level labels for %d levels", q.Name, len(labels), len(items))
	}
	out := make([]DecisionLevel, 0, len(items))
	for i, item := range items {
		label := strconv.Itoa(i)
		if q.Facts.LevelLabels != nil {
			label = q.Facts.LevelLabels[i]
		}
		out = append(out, DecisionLevel{Label: label, Description: nonNull(item)})
	}
	return out, nil
}

// BooleanCriteria handles boolean criteria.
func (q DecisionQuestion) BooleanCriteria() (whenTrue, whenFalse json.RawMessage, err error) {
	if q.Type != v4.DecisionModelQuestionTypeBoolean {
		return nil, nil, fmt.Errorf("decision question %q: true / false criteria belong to boolean questions, not %q", q.Name, q.Type)
	}
	if len(nonNull(q.Criteria)) == 0 {
		return nil, nil, nil
	}
	var c struct {
		True  json.RawMessage `json:"true"`
		False json.RawMessage `json:"false"`
	}
	if err := json.Unmarshal(q.Criteria, &c); err != nil {
		return nil, nil, fmt.Errorf("decision question %q criteria: %w", q.Name, err)
	}
	return nonNull(c.True), nonNull(c.False), nil
}

// DecisionInputText handles decision input text.
func DecisionInputText(input json.RawMessage) (string, error) {
	input = nonNull(input)
	if len(input) == 0 {
		return "", nil
	}
	if input[0] == '"' {
		var s string
		if err := json.Unmarshal(input, &s); err != nil {
			return "", err
		}
		return s, nil
	}
	return string(input), nil
}

// DecisionText handles decision text.
func DecisionText(s string) json.RawMessage {
	b, err := json.Marshal(s)
	if err != nil {
		panic(fmt.Sprintf("composite: marshal a string: %v", err))
	}
	return b
}

func nonNull(raw json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	return trimmed
}

func orderedMembers(raw json.RawMessage, visit func(key string, value json.RawMessage)) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return fmt.Errorf("not a JSON object")
	}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return err
		}
		key, ok := keyTok.(string)
		if !ok {
			return fmt.Errorf("object key is not a string")
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return err
		}
		visit(key, value)
	}
	_, err = dec.Token()
	return err
}
