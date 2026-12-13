// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package retrieval

import (
	"fmt"
	"strings"

	"github.com/tidwall/gjson"
)

type jinaTaskFamily struct {
	prefix string
	key    string
	values map[InputType]string
}

var jinaTaskFamilies = []jinaTaskFamily{
	{prefix: "jina-embeddings-v3", key: "task", values: map[InputType]string{
		InputQuery:          "retrieval.query",
		InputDocument:       "retrieval.passage",
		InputSimilarity:     "text-matching",
		InputClassification: "classification",
		InputClustering:     "separation",
	}},
	{prefix: "jina-embeddings-v4", key: "task", values: map[InputType]string{
		InputQuery:        "retrieval.query",
		InputDocument:     "retrieval.passage",
		InputSimilarity:   "text-matching",
		InputCodeQuery:    "code.query",
		InputCodeDocument: "code.passage",
	}},
	{prefix: "jina-embeddings-v5", key: "task", values: map[InputType]string{
		InputQuery:          "retrieval.query",
		InputDocument:       "retrieval.passage",
		InputSimilarity:     "text-matching",
		InputClassification: "classification",
		InputClustering:     "clustering",
	}},
	{prefix: "jina-code-embeddings", key: "task", values: map[InputType]string{
		InputCodeQuery:    "nl2code.query",
		InputCodeDocument: "nl2code.passage",
	}},
	{prefix: "jina-clip-v2", key: "task", values: map[InputType]string{
		InputQuery: "retrieval.query",
	}},
	{prefix: "jina-colbert", key: "input_type", values: map[InputType]string{
		InputQuery:    "query",
		InputDocument: "document",
	}},
	{prefix: "jina-embeddings-v2"},
	{prefix: "jina-clip-v1"},
}

var jinaTaskInputTypes = map[string]InputType{
	"retrieval.query":   InputQuery,
	"retrieval.passage": InputDocument,
	"text-matching":     InputSimilarity,
	"classification":    InputClassification,
	"separation":        InputClustering,
	"clustering":        InputClustering,
	"code.query":        InputCodeQuery,
	"code.passage":      InputCodeDocument,
	"nl2code.query":     InputCodeQuery,
	"nl2code.passage":   InputCodeDocument,
}

var jinaCodeTasks = keySet("qa.query", "qa.passage", "code2code.query", "code2code.passage",
	"code2nl.query", "code2nl.passage", "code2completion.query", "code2completion.passage")

func decodeJinaInputType(root gjson.Result) (inputType InputType, raw []byte, err error) {
	if task := root.Get("task"); task.Type == gjson.String {
		if t, ok := jinaTaskInputTypes[task.Str]; ok {
			return t, nil, nil
		}
		if jinaCodeTasks[task.Str] {
			return "", []byte(task.Raw), nil
		}
		return "", nil, fmt.Errorf("task %q is not a supported value", task.Str)
	}
	if role := root.Get("input_type"); role.Type == gjson.String {
		switch role.Str {
		case "query":
			return InputQuery, nil, nil
		case "document":
			return InputDocument, nil, nil
		}
		return "", nil, fmt.Errorf("input_type %q is not a supported value", role.Str)
	}
	return "", nil, nil
}

func encodeJinaInputType(emb *EmbeddingRequest, out map[string]any, audit Auditor) {
	t := emb.InputType
	key, values := "task", jinaDialect.inputTypeValues
	for _, family := range jinaTaskFamilies {
		if strings.HasPrefix(emb.Model, family.prefix) {
			key, values = family.key, family.values
			break
		}
	}
	if key == "" {
		audit.AuditLossy("$.task", "jina model "+emb.Model+" has no task field")
		return
	}
	if value, ok := values[t]; ok {
		out[key] = value
		return
	}
	audit.AuditLossy("$."+key, "jina model "+emb.Model+" has no input type for "+string(t))
}

func jinaGroupedInputs(model string) bool {
	return strings.HasPrefix(model, "jina-embeddings-v5")
}

func jinaInput(item gjson.Result) (EmbeddingInput, error) {
	group := item.Get("content")
	if !group.IsArray() {
		part, err := jinaInputPart(item)
		if err != nil {
			return EmbeddingInput{}, err
		}
		return EmbeddingInput{Parts: []Part{part}}, nil
	}
	members := group.Array()
	if len(members) == 0 {
		return EmbeddingInput{}, fmt.Errorf("content must not be empty")
	}
	input := EmbeddingInput{Parts: make([]Part, 0, len(members))}
	for j, member := range members {
		part, err := jinaInputPart(member)
		if err != nil {
			return EmbeddingInput{}, fmt.Errorf("content[%d]: %w", j, err)
		}
		input.Parts = append(input.Parts, part)
	}
	return input, nil
}

func jinaEncodedInput(model string, index int, in EmbeddingInput, alone bool) (any, error) {
	if len(in.Parts) == 1 {
		item, err := jinaObjectInput(in.Parts[0])
		if err != nil {
			return nil, err
		}
		if _, pdf := item["pdf"]; pdf && !alone {
			return nil, unprocessable(fmt.Sprintf("jina takes a PDF only as the single input of a request; input %d is a PDF in a list", index))
		}
		return item, nil
	}
	if !jinaGroupedInputs(model) {
		return nil, unprocessable(fmt.Sprintf("jina model %s embeds one part per input; input %d has %d parts", model, index, len(in.Parts)))
	}
	content := make([]map[string]string, 0, len(in.Parts))
	for _, part := range in.Parts {
		item, err := jinaObjectInput(part)
		if err != nil {
			return nil, err
		}
		if _, pdf := item["pdf"]; pdf {
			return nil, unprocessable(fmt.Sprintf("jina does not take a PDF inside a content group; input %d has one", index))
		}
		content = append(content, item)
	}
	return map[string]any{"content": content}, nil
}

func jinaSparseVector(tokens gjson.Result) (*SparseEmbedding, error) {
	sparse := &SparseEmbedding{}
	var err error
	tokens.ForEach(func(key, value gjson.Result) bool {
		weight := value.Float()
		if value.Type != gjson.Number || !finiteFloat32(weight) {
			err = fmt.Errorf("sparse weight of token %q (%s) is not a finite number", key.Str, value.Raw)
			return false
		}
		sparse.Tokens = append(sparse.Tokens, key.Str)
		sparse.Values = append(sparse.Values, weight)
		return true
	})
	return sparse, err
}

func jinaTokenWeights(v EmbeddingVector) (map[string]float64, bool) {
	if v.Sparse == nil || len(v.Sparse.Indices) != 0 || len(v.Sparse.Tokens) != len(v.Sparse.Values) || v.Float != nil {
		return nil, false
	}
	out := make(map[string]float64, len(v.Sparse.Tokens))
	for i, token := range v.Sparse.Tokens {
		out[token] = v.Sparse.Values[i]
	}
	return out, true
}
