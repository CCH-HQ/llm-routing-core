// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package base64util

import (
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// readAll reads r through a buffer of size bytes; the stream decoder sizes its
// chunks from the buffer, so small buffers put a chunk border after every quantum.
func readAll(r io.Reader, size int) ([]byte, error) {
	var out []byte
	buf := make([]byte, size)
	for {
		n, err := r.Read(buf)
		out = append(out, buf[:n]...)
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return out, err
		}
	}
}

func requireStreamMatchesDecode(t *testing.T, s string) {
	t.Helper()
	want, wantErr := Decode(s)
	for _, size := range []int{1, 3, 4, 512, 4096} {
		got, gotErr := readAll(NewDecoder(s), size)
		if wantErr != nil {
			require.Error(t, gotErr, "buffer %d: Decode failed with %v, the stream did not", size, wantErr)
			continue
		}
		require.NoError(t, gotErr, "buffer %d", size)
		require.Equal(t, want, got, "buffer %d", size)
	}
}

func TestNewDecoderMatchesDecode(t *testing.T) {
	afterChunk := strings.Repeat("A", 1020) + "aGk=" + "aGk="
	cases := map[string]string{
		"padded":                      "aGk=",
		"unpadded":                    "aGk",
		"url-safe":                    "-_-_",
		"url-safe padded":             "-_8=",
		"whitespace":                  " a G\tk\r\n= ",
		"padding split by newline":    "aG=\n=",
		"empty":                       "",
		"only whitespace":             " \n\t",
		"data after padding":          "aGk=aGk=",
		"data after chunk padding":    afterChunk,
		"too much padding":            "aGk==",
		"short padded quantum":        "aG=",
		"lone trailing char":          "aGkaa",
		"mixed alphabets":             "a+b-",
		"invalid char":                "aG*k",
		"long unpadded":               strings.Repeat("iVBORw0KGgo", 300),
		"long padded with whitespace": strings.Repeat("aGVsbG8g\n", 400) + "aGk=",
	}
	for name, s := range cases {
		t.Run(name, func(t *testing.T) { requireStreamMatchesDecode(t, s) })
	}
}

func TestDecodeHeadReadsOnlyTheHead(t *testing.T) {
	head := strings.Repeat("iVBO", headChars/4)
	got, err := DecodeHead(" " + head + "*not base64*")
	require.NoError(t, err)
	want, err := Decode(head)
	require.NoError(t, err)
	require.Equal(t, want, got)
}

func FuzzNewDecoderMatchesDecode(f *testing.F) {
	for _, s := range []string{"aGk=", "aGk", "-_8=", " a G\tk\r\n= ", "aGk=aGk=", strings.Repeat("A", 1020) + "aGk=aGk="} {
		f.Add(s)
	}
	f.Fuzz(requireStreamMatchesDecode)
}
