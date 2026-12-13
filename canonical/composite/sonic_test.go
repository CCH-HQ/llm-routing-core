// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package composite

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/bytedance/sonic"
)

func TestSonicMatchesStd(t *testing.T) {
	cases := []struct {
		name string
		in   string
		new  func() any
	}{
		{"language request", languageRequestJSON, func() any { return &LanguageRequest{} }},
		{"language response", languageResponseJSON, func() any { return &LanguageResponse{} }},
		{"stream part", finishPartJSON, func() any { return &StreamEvent{} }},
	}
	for _, c := range cases {
		std, son := c.new(), c.new()
		if err := json.Unmarshal([]byte(c.in), std); err != nil {
			t.Fatalf("%s std decode: %v", c.name, err)
		}
		if err := sonic.Unmarshal([]byte(c.in), son); err != nil {
			t.Fatalf("%s sonic decode: %v", c.name, err)
		}
		if !reflect.DeepEqual(std, son) {
			t.Fatalf("%s: sonic and encoding/json decode differently\nstd:   %+v\nsonic: %+v", c.name, std, son)
		}
		stdOut, err := json.Marshal(std)
		if err != nil {
			t.Fatalf("%s std encode: %v", c.name, err)
		}
		sonOut, err := sonic.Marshal(son)
		if err != nil {
			t.Fatalf("%s sonic encode: %v", c.name, err)
		}
		semanticJSONEqual(t, stdOut, sonOut)
		semanticJSONEqual(t, []byte(c.in), sonOut)
	}
}
