// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

type jinaTaskFamily struct {
	prefix string
	key    string
	values map[canonical.EmbeddingInputType]string
}

var jinaTaskFamilies = []jinaTaskFamily{
	{prefix: "jina-embeddings-v3", key: "task", values: map[canonical.EmbeddingInputType]string{
		canonical.EmbeddingInputQuery:          "retrieval.query",
		canonical.EmbeddingInputDocument:       "retrieval.passage",
		canonical.EmbeddingInputSimilarity:     "text-matching",
		canonical.EmbeddingInputClassification: "classification",
		canonical.EmbeddingInputClustering:     "separation",
	}},
	{prefix: "jina-embeddings-v4", key: "task", values: map[canonical.EmbeddingInputType]string{
		canonical.EmbeddingInputQuery:        "retrieval.query",
		canonical.EmbeddingInputDocument:     "retrieval.passage",
		canonical.EmbeddingInputSimilarity:   "text-matching",
		canonical.EmbeddingInputCodeQuery:    "code.query",
		canonical.EmbeddingInputCodeDocument: "code.passage",
	}},
	{prefix: "jina-embeddings-v5", key: "task", values: map[canonical.EmbeddingInputType]string{
		canonical.EmbeddingInputQuery:          "retrieval.query",
		canonical.EmbeddingInputDocument:       "retrieval.passage",
		canonical.EmbeddingInputSimilarity:     "text-matching",
		canonical.EmbeddingInputClassification: "classification",
		canonical.EmbeddingInputClustering:     "clustering",
	}},
	{prefix: "jina-code-embeddings", key: "task", values: map[canonical.EmbeddingInputType]string{
		canonical.EmbeddingInputCodeQuery:    "nl2code.query",
		canonical.EmbeddingInputCodeDocument: "nl2code.passage",
	}},
	{prefix: "jina-clip-v2", key: "task", values: map[canonical.EmbeddingInputType]string{
		canonical.EmbeddingInputQuery: "retrieval.query",
	}},
	{prefix: "jina-colbert", key: "input_type", values: map[canonical.EmbeddingInputType]string{
		canonical.EmbeddingInputQuery:    "query",
		canonical.EmbeddingInputDocument: "document",
	}},
	{prefix: "jina-embeddings-v2"},
	{prefix: "jina-clip-v1"},
}

var jinaTaskInputTypes = map[string]canonical.EmbeddingInputType{
	"retrieval.query":   canonical.EmbeddingInputQuery,
	"retrieval.passage": canonical.EmbeddingInputDocument,
	"text-matching":     canonical.EmbeddingInputSimilarity,
	"classification":    canonical.EmbeddingInputClassification,
	"separation":        canonical.EmbeddingInputClustering,
	"clustering":        canonical.EmbeddingInputClustering,
	"code.query":        canonical.EmbeddingInputCodeQuery,
	"code.passage":      canonical.EmbeddingInputCodeDocument,
	"nl2code.query":     canonical.EmbeddingInputCodeQuery,
	"nl2code.passage":   canonical.EmbeddingInputCodeDocument,
}

var jinaCodeTasks = keySet("qa.query", "qa.passage", "code2code.query", "code2code.passage",
	"code2nl.query", "code2nl.passage", "code2completion.query", "code2completion.passage")

func decodeJinaInputType(root gjson.Result) (inputType canonical.EmbeddingInputType, raw []byte, err error) {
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
			return canonical.EmbeddingInputQuery, nil, nil
		case "document":
			return canonical.EmbeddingInputDocument, nil, nil
		}
		return "", nil, fmt.Errorf("input_type %q is not a supported value", role.Str)
	}
	return "", nil, nil
}

func encodeJinaInputType(req *canonical.Request, out map[string]any) {
	t := req.Embedding.InputType
	key, values := "task", jinaDialect.inputTypeValues
	for _, family := range jinaTaskFamilies {
		if strings.HasPrefix(req.Model, family.prefix) {
			key, values = family.key, family.values
			break
		}
	}
	if key == "" {
		auditLossyField(req, "$.task", "jina model "+req.Model+" has no task field")
		return
	}
	if value, ok := values[t]; ok {
		out[key] = value
		return
	}
	auditLossyField(req, "$."+key, "jina model "+req.Model+" has no input type for "+string(t))
}

func jinaGroupedInputs(model string) bool {
	return strings.HasPrefix(model, "jina-embeddings-v5")
}

func jinaInput(item gjson.Result) (canonical.EmbeddingInput, error) {
	group := item.Get("content")
	if !group.IsArray() {
		part, err := jinaInputPart(item)
		if err != nil {
			return canonical.EmbeddingInput{}, err
		}
		return canonical.EmbeddingInput{Parts: []canonical.ContentBlock{part}}, nil
	}
	members := group.Array()
	if len(members) == 0 {
		return canonical.EmbeddingInput{}, fmt.Errorf("content must not be empty")
	}
	input := canonical.EmbeddingInput{Parts: make([]canonical.ContentBlock, 0, len(members))}
	for j, member := range members {
		part, err := jinaInputPart(member)
		if err != nil {
			return canonical.EmbeddingInput{}, fmt.Errorf("content[%d]: %w", j, err)
		}
		input.Parts = append(input.Parts, part)
	}
	return input, nil
}

func jinaEncodedInput(model string, index int, in canonical.EmbeddingInput, alone bool) (any, error) {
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

func jinaSparseVector(tokens gjson.Result) (*canonical.SparseEmbedding, error) {
	sparse := &canonical.SparseEmbedding{}
	var err error
	tokens.ForEach(func(key, value gjson.Result) bool {
		weight := float32(value.Float())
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

func jinaTokenWeights(v canonical.EmbeddingVector) (map[string]float32, bool) {
	if v.Sparse == nil || len(v.Sparse.Indices) != 0 || len(v.Sparse.Tokens) != len(v.Sparse.Values) || v.Float != nil {
		return nil, false
	}
	out := make(map[string]float32, len(v.Sparse.Tokens))
	for i, token := range v.Sparse.Tokens {
		out[token] = v.Sparse.Values[i]
	}
	return out, true
}
