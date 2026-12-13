// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package decision

import (
	"fmt"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const billedUsagePath = "input_tokens"

var UnbilledUsagePaths = []string{
	"output_tokens",
	"total_tokens",
	"input_tokens_details.cached_tokens",
	"input_tokens_details.cache_write_tokens",
	"output_tokens_details.reasoning_tokens",
}

const googleBilledUsagePath = "total_input_tokens"

var googleUnbilledUsagePaths = []string{"total_output_tokens", "total_tokens"}

type Facts struct {
	ID          string
	Model       string
	InputTokens int64
	Unbilled    map[string]int64
}

// ReadFacts handles read facts.
func ReadFacts(body []byte) (*Facts, error) {
	return readFacts(body, billedUsagePath, UnbilledUsagePaths)
}

// ReadFormatFacts handles read format facts.
func ReadFormatFacts(format string, body []byte) (*Facts, error) {
	switch format {
	case FormatGoogle:
		return readFacts(body, googleBilledUsagePath, googleUnbilledUsagePaths)
	case FormatCloudflareClef:
		return readCloudflareClefFacts(body)
	}
	return ReadFacts(body)
}

func readFacts(body []byte, billedPath string, unbilledPaths []string) (*Facts, error) {
	if err := structure.CheckUTF8("response body", body); err != nil {
		return nil, fmt.Errorf("evaluation decode response: %w", err)
	}
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("evaluation decode response: body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	if !root.IsObject() {
		return nil, fmt.Errorf("evaluation decode response: body is not a JSON object")
	}
	model, err := optionalString(root, "model")
	if err != nil {
		return nil, err
	}
	id, err := optionalString(root, "id")
	if err != nil {
		return nil, err
	}
	facts := &Facts{ID: id, Model: model}
	usage := root.Get("usage")
	if !usage.Exists() || usage.Type == gjson.Null {
		return facts, nil
	}
	if !usage.IsObject() {
		return nil, fmt.Errorf("evaluation decode response: usage is not an object")
	}
	billed, _, err := tokenCount(usage, billedPath)
	if err != nil {
		return nil, err
	}
	facts.InputTokens = billed
	for _, path := range unbilledPaths {
		n, present, err := tokenCount(usage, path)
		if err != nil {
			return nil, err
		}
		if !present {
			continue
		}
		if facts.Unbilled == nil {
			facts.Unbilled = map[string]int64{}
		}
		facts.Unbilled[path] = n
	}
	return facts, nil
}

func optionalString(root gjson.Result, path string) (string, error) {
	v := root.Get(path)
	if !v.Exists() || v.Type == gjson.Null {
		return "", nil
	}
	if v.Type != gjson.String {
		return "", fmt.Errorf("evaluation decode response: %s is not a string", path)
	}
	return v.Str, nil
}

func tokenCount(usage gjson.Result, path string) (n int64, present bool, err error) {
	v := usage.Get(path)
	if !v.Exists() || v.Type == gjson.Null {
		return 0, false, nil
	}
	if v.Type != gjson.Number || v.Num < 0 || v.Num != float64(int64(v.Num)) {
		return 0, false, fmt.Errorf("evaluation decode response: usage.%s is not a non-negative integer", path)
	}
	return int64(v.Num), true, nil
}
