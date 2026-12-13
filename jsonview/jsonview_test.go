// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package jsonview

import "testing"

func TestWithinAndOffsetBounds(t *testing.T) {
	outer := []byte(`{"alpha":"beta","gamma":123}`)
	inner := outer[10:14]
	if !Within(outer, inner) {
		t.Fatal("Within expected true for subslice")
	}
	if got := Offset(outer, inner); got != 10 {
		t.Fatalf("Offset = %d, want 10", got)
	}
	if Within(outer[:12], inner) {
		t.Fatal("Within expected false when inner extends past outer")
	}
	other := []byte("beta")
	if Within(outer, other) || Offset(outer, other) != -1 {
		t.Fatal("Within/Offset expected false/-1 for disjoint slice")
	}
	if Of(nil) != "" || Bytes("") != nil {
		t.Fatal("empty Of/Bytes mismatch")
	}
}
