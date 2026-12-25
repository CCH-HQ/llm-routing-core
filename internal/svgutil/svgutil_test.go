// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package svgutil

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIsSVG(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		raw  []byte
		want bool
	}{
		{name: "minimal", raw: []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`), want: true},
		{name: "self-closing", raw: []byte(`<svg/>`), want: true},
		{name: "bom-and-prolog-and-comment", raw: append([]byte{0xEF, 0xBB, 0xBF}, []byte(" \n<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<!-- generated -->\n<!DOCTYPE svg PUBLIC \"-//W3C//DTD SVG 1.1//EN\" \"http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd\">\n<svg width=\"512\" height=\"512\">")...), want: true},
		{name: "doctype-internal-subset", raw: []byte("<!DOCTYPE svg [ <!ENTITY foo \"bar\"> ]><svg viewBox=\"0 0 10 10\"/>"), want: true},
		{name: "doctype-comment-containing-bracket", raw: []byte("<!DOCTYPE svg [ <!-- ] --> ]><svg width=\"120\" height=\"80\"/>"), want: true},
		{name: "doctype-unclosed-comment", raw: []byte("<!DOCTYPE svg [ <!-- ] ]><svg/>"), want: false},
		{name: "namespaced-svg", raw: []byte(`<svg:svg xmlns:svg="http://www.w3.org/2000/svg"/>`), want: true},
		{name: "html-containing-svg", raw: []byte(`<html><body><svg/></body></html>`), want: false},
		{name: "non-svg-tag-prefix", raw: []byte(`<svgs/>`), want: false},
		{name: "png-bytes", raw: []byte("\x89PNG\r\n\x1a\n"), want: false},
		{name: "plain-text", raw: []byte("hello world"), want: false},
		{name: "unclosed-comment", raw: []byte("<!-- <svg/>"), want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, IsSVG(tc.raw))
		})
	}
}

func TestParseDimensions(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		raw   string
		wantW int64
		wantH int64
		ok    bool
	}{
		{name: "explicit-px", raw: `<svg width="1024px" height="768px" xmlns="http://www.w3.org/2000/svg"></svg>`, wantW: 1024, wantH: 768, ok: true},
		{name: "unitless-with-prolog", raw: "<?xml version=\"1.0\"?>\n<!-- c --><svg width=\"800\" height=\"600\"></svg>", wantW: 800, wantH: 600, ok: true},
		{name: "viewbox-only", raw: `<svg viewBox="0 0 1920 1080"></svg>`, wantW: 1920, wantH: 1080, ok: true},
		{name: "viewbox-commas-percent-wh", raw: `<svg width="100%" height="100%" viewBox="0,0,512.4,255.6"></svg>`, wantW: 512, wantH: 256, ok: true},
		{name: "width-plus-viewbox", raw: `<svg width="400" viewBox="0 0 100 50"></svg>`, wantW: 400, wantH: 200, ok: true},
		{name: "height-plus-viewbox", raw: `<svg height="300" viewBox="0 0 200 100"></svg>`, wantW: 600, wantH: 300, ok: true},
		{name: "physical-units-in", raw: `<svg width="2in" height="1.5in"></svg>`, wantW: 192, wantH: 144, ok: true},
		{name: "no-dims", raw: `<svg xmlns="http://www.w3.org/2000/svg"></svg>`, ok: false},
		{name: "negative-viewbox", raw: `<svg viewBox="0 0 -10 10"></svg>`, ok: false},
		{name: "not-svg", raw: `<html><svg width="10" height="10"/></html>`, ok: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, h, ok := ParseDimensions([]byte(tc.raw))
			require.Equal(t, tc.ok, ok)
			require.Equal(t, tc.wantW, w)
			require.Equal(t, tc.wantH, h)
		})
	}
}

func TestBoundedScanAndDoctypeComments(t *testing.T) {
	t.Parallel()

	// Regression: DOCTYPE comment containing ']' must not terminate internal subset prematurely.
	doctypeSVG := []byte(`<!DOCTYPE svg [ <!-- ] --> ]><svg width="320" height="240"/>`)
	require.True(t, IsSVG(doctypeSVG))
	w, h, ok := ParseDimensions(doctypeSVG)
	require.True(t, ok)
	require.Equal(t, int64(320), w)
	require.Equal(t, int64(240), h)

	// Regression: multi-MB unclosed prolog/comment/DOCTYPE must stay strictly bounded by MaxScanBytes.
	bigPad := bytes.Repeat([]byte("a"), MaxScanBytes*4)
	for _, tc := range []struct {
		name string
		raw  []byte
	}{
		{"unclosed-comment", append([]byte("<!--"), bigPad...)},
		{"unclosed-pi", append([]byte("<?xml "), bigPad...)},
		{"unclosed-doctype", append([]byte("<!DOCTYPE svg "), bigPad...)},
		{"svg-past-scan-window", append(append([]byte("<!--"), bigPad...), []byte("--><svg width=\"100\" height=\"100\"/>")...)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.False(t, IsSVG(tc.raw))
			_, _, ok := ParseDimensions(tc.raw)
			require.False(t, ok)
		})
	}

	// Valid SVG with root tag inside MaxScanBytes and a huge body past MaxScanBytes still parses cleanly.
	hugeBodySVG := append([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="640" height="480"><path d="`), bigPad...)
	hugeBodySVG = append(hugeBodySVG, []byte(`"/></svg>`)...)
	require.True(t, IsSVG(hugeBodySVG))
	w, h, ok = ParseDimensions(hugeBodySVG)
	require.True(t, ok)
	require.Equal(t, int64(640), w)
	require.Equal(t, int64(480), h)
}
