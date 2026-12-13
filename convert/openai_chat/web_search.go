// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaichat

import (
	"encoding/json"
	"fmt"

	"github.com/tidwall/gjson"

	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const webSearchToolID = namespace + ".web_search"

var webSearchToolIDs = map[string]bool{webSearchToolID: true, namespace + ".web_search_preview": true}

func decodeWebSearchOptions(opts gjson.Result) (v4.LanguageModelCallOptionsTools, error) {
	if !opts.IsObject() {
		return v4.LanguageModelCallOptionsTools{}, fmt.Errorf("web_search_options: must be an object")
	}
	args := map[string]json.RawMessage{}
	var err error
	opts.ForEach(func(k, v gjson.Result) bool {
		if k.String() != "user_location" || !v.Get("approximate").IsObject() {
			args[k.String()] = json.RawMessage(v.Raw)
			return true
		}
		loc := map[string]json.RawMessage{"type": json.RawMessage(`"approximate"`)}
		v.Get("approximate").ForEach(func(lk, lv gjson.Result) bool {
			loc[lk.String()] = json.RawMessage(lv.Raw)
			return true
		})
		var raw []byte
		if raw, err = structure.MarshalRaw(loc); err != nil {
			return false
		}
		args["user_location"] = raw
		return true
	})
	if err != nil {
		return v4.LanguageModelCallOptionsTools{}, err
	}
	raw, err := structure.MarshalRaw(args)
	if err != nil {
		return v4.LanguageModelCallOptionsTools{}, err
	}
	return v4.LanguageModelCallOptionsTools{Type: v4.LanguageModelCallOptionsToolsTypeProvider, ID: structure.Ptr(webSearchToolID), Name: "web_search", Args: raw}, nil
}

func encodeWebSearchOptions(x *structure.Exchange, t v4.LanguageModelCallOptionsTools) (map[string]any, error) {
	opts := map[string]any{}
	args := gjson.ParseBytes(t.Args)
	if len(t.Args) > 0 && !args.IsObject() {
		return nil, fmt.Errorf("provider tool %s args: must be an object", structure.Deref(t.ID))
	}
	args.ForEach(func(k, v gjson.Result) bool {
		switch k.String() {
		case "search_context_size":
			opts["search_context_size"] = json.RawMessage(v.Raw)
		case "user_location":
			approximate := map[string]json.RawMessage{}
			v.ForEach(func(lk, lv gjson.Result) bool {
				if lk.String() != "type" {
					approximate[lk.String()] = json.RawMessage(lv.Raw)
				}
				return true
			})
			opts["user_location"] = map[string]any{"type": "approximate", "approximate": approximate}
		default:
			x.Warn(structure.Warning{Type: "unsupported", Feature: "tool:" + t.Name + "." + k.String()})
		}
		return true
	})
	return opts, nil
}
