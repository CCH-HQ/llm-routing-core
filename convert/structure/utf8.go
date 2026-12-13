// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package structure

import (
	"fmt"
	"strconv"
	"unicode/utf8"

	"github.com/tidwall/gjson"
)

// CheckJSON handles check JSON.
func CheckJSON(what string, body []byte) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("%s is not valid JSON", what)
	}
	return nil
}

// CheckUTF8 handles check UTF8.
func CheckUTF8(what string, body []byte) error {
	if utf8.Valid(body) {
		return nil
	}
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("%s is not valid UTF-8", what)
	}
	if path, member, ok := invalidUTF8(gjson.ParseBytes(body), "$"); ok {
		if member != "" {
			return fmt.Errorf("%s: member name %s at %s is not valid UTF-8", what, strconv.Quote(member), path)
		}
		return fmt.Errorf("%s: string at %s is not valid UTF-8", what, path)
	}
	return fmt.Errorf("%s is not valid UTF-8", what)
}

func invalidUTF8(v gjson.Result, path string) (string, string, bool) {
	switch {
	case v.Type == gjson.String:
		if !utf8.ValidString(v.Raw) {
			return path, "", true
		}
	case v.IsArray():
		var (
			found     bool
			gotPath   string
			gotMember string
			index     int
		)
		v.ForEach(func(_, item gjson.Result) bool {
			gotPath, gotMember, found = invalidUTF8(item, fmt.Sprintf("%s[%d]", path, index))
			index++
			return !found
		})
		return gotPath, gotMember, found
	case v.IsObject():
		var (
			found     bool
			gotPath   string
			gotMember string
		)
		v.ForEach(func(key, value gjson.Result) bool {
			if !utf8.ValidString(key.Raw) {
				gotPath, gotMember, found = path, key.Str, true
				return false
			}
			gotPath, gotMember, found = invalidUTF8(value, path+"."+key.Str)
			return !found
		})
		return gotPath, gotMember, found
	}
	return "", "", false
}

// CheckFormUTF8 handles check form UTF8.
func CheckFormUTF8(what, field string, texts ...string) error {
	if !utf8.ValidString(field) {
		return fmt.Errorf("%s: multipart field name %s is not valid UTF-8", what, strconv.Quote(field))
	}
	for _, text := range texts {
		if !utf8.ValidString(text) {
			return fmt.Errorf("%s: multipart field %s is not valid UTF-8", what, strconv.Quote(field))
		}
	}
	return nil
}
