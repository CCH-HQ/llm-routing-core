// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package structure

import "testing"

func TestCheckUTF8(t *testing.T) {
	cases := []struct {
		body, want string
	}{
		{`{"a":"ok","b":[1,"x"]}`, ""},
		{"{\"a\":{\"b\":[\"ok\",\"\x88\"]}}", "request body: string at $.a.b[1] is not valid UTF-8"},
		{"{\"a\":{\"k\xff\":1}}", `request body: member name "k\xff" at $.a is not valid UTF-8`},
		{"[\"\xc3\"]", "request body: string at $[0] is not valid UTF-8"},
		{"{\"a\":\"\x88\",\"b\":\"\x89\"}", "request body: string at $.a is not valid UTF-8"},
		{"{\"a\":\"\x88\"", "request body is not valid UTF-8"},
		{`{"a":"\ud800"}`, ""},
	}
	for _, c := range cases {
		err := CheckUTF8("request body", []byte(c.body))
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%q: unexpected error %v", c.body, err)
		case c.want != "" && (err == nil || err.Error() != c.want):
			t.Errorf("%q: error %v, want %q", c.body, err, c.want)
		}
	}
}

func TestCheckJSON(t *testing.T) {
	for _, body := range []string{`{"a":"ok"}`, `[1,"A"]`} {
		if err := CheckJSON("request body", []byte(body)); err != nil {
			t.Errorf("%q: unexpected error %v", body, err)
		}
	}

	for _, body := range []string{`{"":"\0"}`, "{\"a\":\"x\ty\"}", `{"a":1`} {
		if err := CheckJSON("request body", []byte(body)); err == nil || err.Error() != "request body is not valid JSON" {
			t.Errorf("%q: error %v", body, err)
		}
	}
}

func TestCheckFormUTF8(t *testing.T) {
	if err := CheckFormUTF8("request body", "image", "a.png", "image/png", ""); err != nil {
		t.Fatalf("valid field: %v", err)
	}
	if err := CheckFormUTF8("request body", "pro\xffmpt", "x"); err == nil || err.Error() != `request body: multipart field name "pro\xffmpt" is not valid UTF-8` {
		t.Fatalf("invalid field name: %v", err)
	}
	if err := CheckFormUTF8("request body", "prompt", "ok", "\xa6"); err == nil || err.Error() != `request body: multipart field "prompt" is not valid UTF-8` {
		t.Fatalf("invalid text: %v", err)
	}
}
