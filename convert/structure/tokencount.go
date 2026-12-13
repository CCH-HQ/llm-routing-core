// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package structure

import (
	"github.com/tidwall/gjson"
)

// TokenCountSource handles token count source.
func TokenCountSource(c *Doc) (*Doc, error) {
	prompt := c.Get("ext.TokenCountRequest.prompt")
	if !prompt.Exists() {
		prompt = c.Get("prompt")
	}
	tools := c.Get("ext.TokenCountRequest.tools")
	if !tools.Exists() {
		tools = c.Get("tools")
	}
	doc := &Doc{JSON: []byte("{}")}
	if prompt.Exists() {
		if err := doc.SetRaw("prompt", []byte(prompt.Raw)); err != nil {
			return nil, err
		}
	}
	if tools.Exists() {
		if err := doc.SetRaw("tools", []byte(tools.Raw)); err != nil {
			return nil, err
		}
	}
	return doc, nil
}

// SetTokenCountRequest handles set token count request.
func SetTokenCountRequest(c *Doc, decoded *Doc, model string) error {
	for _, k := range []string{"prompt", "tools"} {
		v := decoded.Get(k)
		if !v.Exists() {
			continue
		}
		if err := c.SetRaw(k, []byte(v.Raw)); err != nil {
			return err
		}
		if err := c.SetRaw("ext.TokenCountRequest."+k, []byte(v.Raw)); err != nil {
			return err
		}
	}
	if !c.Get("prompt").Exists() {
		if err := c.SetRaw("prompt", []byte("[]")); err != nil {
			return err
		}
		if err := c.SetRaw("ext.TokenCountRequest.prompt", []byte("[]")); err != nil {
			return err
		}
	}
	if model != "" {
		return c.Set("ext.TokenCountRequest.model", model)
	}
	return nil
}

// Copy handles copy.
func (w *Wire) Copy(src gjson.Result, paths ...string) error {
	for _, p := range paths {
		v := src.Get(p)
		if !v.Exists() {
			continue
		}
		if err := w.SetRaw(p, []byte(v.Raw)); err != nil {
			return err
		}
	}
	return nil
}
