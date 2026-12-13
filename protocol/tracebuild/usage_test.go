// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"reflect"
	"testing"
)

func TestBuildUsageMatchesBuild(t *testing.T) {
	withUsage := 0
	for _, c := range goldenCases {
		t.Run(c.name, func(t *testing.T) {
			in := c.input(t)
			trace, buildErr := Build(in)
			usage, err := BuildUsage(in)
			if (err != nil) != (buildErr != nil) {
				t.Fatalf("BuildUsage error = %v, Build error = %v", err, buildErr)
			}
			if !reflect.DeepEqual(usage, trace.Usage) {
				t.Fatalf("BuildUsage = %+v, Build usage = %+v", usage, trace.Usage)
			}
			if usage != nil {
				withUsage++
			}
		})
	}
	if withUsage == 0 {
		t.Fatal("no fixture carries usage: the comparison checked nothing")
	}
}
