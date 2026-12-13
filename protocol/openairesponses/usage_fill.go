package openairesponses

import (
	"fmt"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

var usageRequiredPaths = []string{
	"input_tokens",
	"input_tokens_details.cached_tokens",
	"output_tokens",
	"output_tokens_details.reasoning_tokens",
	"total_tokens",
}

// UsageRequiredPaths handles usage required paths.
func UsageRequiredPaths() []string {
	return append([]string(nil), usageRequiredPaths...)
}

func fillUsageAt(data []byte, usagePath string) ([]byte, []string, error) {
	usage := gjson.GetBytes(data, usagePath)
	if !usage.IsObject() {
		return data, nil, nil
	}
	present := func(p string) bool { return usage.Get(p).Type == gjson.Number }
	var missing []string
	for _, p := range usageRequiredPaths {
		if !present(p) {
			missing = append(missing, p)
		}
	}
	if len(missing) == 0 {
		return data, nil, nil
	}

	in, out, total := usage.Get("input_tokens").Int(), usage.Get("output_tokens").Int(), usage.Get("total_tokens").Int()
	if !present("input_tokens") {
		in = 0
		if present("total_tokens") && present("output_tokens") {
			in = max(total-out, 0)
		}
	}
	if !present("output_tokens") {
		out = 0
		if present("total_tokens") {
			out = max(total-in, 0)
		}
	}
	values := map[string]int64{
		"input_tokens":                           in,
		"input_tokens_details.cached_tokens":     0,
		"output_tokens":                          out,
		"output_tokens_details.reasoning_tokens": 0,
		"total_tokens":                           in + out,
	}
	result := data
	var err error
	for _, p := range missing {
		if result, err = sjson.SetBytes(result, usagePath+"."+p, values[p]); err != nil {
			return nil, nil, fmt.Errorf("fill %s.%s: %w", usagePath, p, err)
		}
	}
	return result, missing, nil
}

// FillStreamFrameUsage handles fill stream frame usage.
func FillStreamFrameUsage(eventType string, data []byte) ([]byte, []string, error) {
	typ := eventType
	if typ == "" {
		typ = gjson.GetBytes(data, "type").String()
	}
	switch typ {
	case "response.completed", "response.incomplete", "response.failed":
		return fillUsageAt(data, "response.usage")
	}
	return data, nil, nil
}

// FillResponseBodyUsage handles fill response body usage.
func FillResponseBodyUsage(body []byte) ([]byte, []string, error) {
	if !gjson.ValidBytes(body) {
		return body, nil, nil
	}
	return fillUsageAt(body, "usage")
}
