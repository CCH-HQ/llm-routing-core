// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package structure

import (
	"bytes"
	"testing"
)

func TestFormRoundTrip(t *testing.T) {
	in := &Form{}
	in.Add("prompt", "a lighthouse")
	in.Add("seconds", "8")
	in.AddFile("input_reference", FormFile{Filename: "frame \"1\".png", MediaType: "image/png", Data: []byte("\x89PNG frame")})
	in.AddFile("extra", FormFile{Filename: "clip.mp4", Data: []byte("mp4")})
	body, contentType, err := in.Encode()
	if err != nil {
		t.Fatal(err)
	}
	out, err := ReadForm(body, contentType)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Fields) != 4 {
		t.Fatalf("fields = %+v", out.Fields)
	}
	if v, _ := out.Value("prompt"); v != "a lighthouse" {
		t.Errorf("prompt = %q", v)
	}
	files := out.Files("input_reference")
	if len(files) != 1 || files[0].Filename != "frame \"1\".png" || files[0].MediaType != "image/png" || !bytes.Equal(files[0].Data, []byte("\x89PNG frame")) {
		t.Errorf("input_reference = %+v", files)
	}
	if extra := out.Files("extra"); len(extra) != 1 || extra[0].MediaType != "application/octet-stream" {
		t.Errorf("extra = %+v", extra)
	}
	if _, err := ReadForm(body, "application/json"); err == nil {
		t.Error("a JSON content type is not a form")
	}
}
