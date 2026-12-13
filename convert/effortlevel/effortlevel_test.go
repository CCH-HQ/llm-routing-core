// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package effortlevel

import (
	"slices"
	"testing"
)

func TestScaleOrder(t *testing.T) {
	want := []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}
	if got := Scale(); !slices.Equal(got, want) {
		t.Fatalf("Scale() = %v, want %v", got, want)
	}
	for i, effort := range want {
		if rank, ok := Rank(effort); !ok || rank != i {
			t.Fatalf("Rank(%q) = %d, %v; want %d, true", effort, rank, ok, i)
		}
	}
	for _, effort := range []string{"", "auto", "HIGH", "ultra"} {
		if _, ok := Rank(effort); ok {
			t.Fatalf("Rank(%q) ok = true, want false", effort)
		}
	}
	got := Scale()
	got[0] = "changed"
	if Scale()[0] != "none" {
		t.Fatal("Scale() returned the package slice")
	}
}

func TestResolveByModelShape(t *testing.T) {
	efforts := []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}
	shapes := []struct {
		name      string
		supported []string

		want []string
	}{
		{

			name:      "no none",
			supported: []string{"minimal", "low", "medium", "high"},
			want:      []string{"minimal", "minimal", "low", "medium", "high", "high", "high"},
		},
		{

			name:      "no minimal",
			supported: []string{"none", "low", "medium", "high"},
			want:      []string{"none", "none", "low", "medium", "high", "high", "high"},
		},
		{

			name:      "low is the lowest",
			supported: []string{"low", "medium", "high"},
			want:      []string{"low", "low", "low", "medium", "high", "high", "high"},
		},
		{
			name:      "full set",
			supported: []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"},
			want:      []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"},
		},
		{

			name:      "low to max",
			supported: []string{"low", "medium", "high", "xhigh", "max"},
			want:      []string{"low", "low", "low", "medium", "high", "xhigh", "max"},
		},
		{

			name:      "low and high only",
			supported: []string{"low", "high"},
			want:      []string{"low", "low", "low", "high", "high", "high", "high"},
		},
		{

			name:      "none and high only",
			supported: []string{"none", "high"},
			want:      []string{"none", "none", "none", "high", "high", "high", "high"},
		},
		{

			name:      "no xhigh",
			supported: []string{"low", "medium", "high", "max"},
			want:      []string{"low", "low", "low", "medium", "high", "max", "max"},
		},
		{

			name:      "medium to xhigh",
			supported: []string{"medium", "high", "xhigh"},
			want:      []string{"medium", "medium", "medium", "medium", "high", "xhigh", "xhigh"},
		},
		{

			name:      "high only",
			supported: []string{"high"},
			want:      []string{"high", "high", "high", "high", "high", "high", "high"},
		},
		{

			name:      "unordered",
			supported: []string{"high", "none", "medium", "low"},
			want:      []string{"none", "none", "low", "medium", "high", "high", "high"},
		},
	}
	for _, shape := range shapes {
		for i, effort := range efforts {
			got, ok := Resolve(effort, shape.supported)
			if !ok || got != shape.want[i] {
				t.Errorf("%s: Resolve(%q, %v) = %q, %v; want %q, true", shape.name, effort, shape.supported, got, ok, shape.want[i])
			}
		}
	}
}

func TestResolveWithoutData(t *testing.T) {
	cases := []struct {
		requested string
		supported []string
	}{
		{"none", nil},
		{"max", []string{}},
		{"auto", []string{"low", "high"}},
		{"", []string{"low"}},
		{"high", []string{"ultra", "turbo"}},
	}
	for _, tc := range cases {
		got, ok := Resolve(tc.requested, tc.supported)
		if ok || got != tc.requested {
			t.Errorf("Resolve(%q, %v) = %q, %v; want %q, false", tc.requested, tc.supported, got, ok, tc.requested)
		}
	}

	if got, ok := Resolve("medium", []string{"ultra", "low"}); !ok || got != "low" {
		t.Fatalf("Resolve(medium, [ultra low]) = %q, %v; want low, true", got, ok)
	}
}

func TestAvailable(t *testing.T) {
	cases := []struct {
		name     string
		protocol []string
		model    []string
		want     []string
	}{
		{"anthropic with model data", AnthropicOutput(), []string{"none", "low", "medium", "high", "max"}, []string{"low", "medium", "high", "max"}},
		{"anthropic without data", AnthropicOutput(), nil, []string{"low", "medium", "high", "xhigh", "max"}},
		{"gemini model that cannot turn thinking off", GeminiGenerate(), []string{"low", "medium", "high"}, []string{"low", "medium", "high"}},
		{"gemini with no overlap", GeminiGenerate(), []string{"xhigh", "max"}, []string{"none", "minimal", "low", "medium", "high"}},
	}
	for _, tc := range cases {
		if got := Available(tc.protocol, tc.model); !slices.Equal(got, tc.want) {
			t.Errorf("%s: Available(%v, %v) = %v, want %v", tc.name, tc.protocol, tc.model, got, tc.want)
		}
	}
}
