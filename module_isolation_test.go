// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package routingcore_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const (
	hostRepoPrefix = "github.com/CCH-HQ/claude-code-hub-plus"
	selfModPrefix  = "github.com/CCH-HQ/llm-routing-core"
)

var forbiddenSubsystems = []string{
	"/billing",
	"/tokenizer",
	"/auth",
	"/ratelimit",
	"/quota",
}

// TestStrictModuleIsolation guarantees llm-routing-core has zero imports back
// into the host CCHP repository and zero internal packages coupled to billing,
// tokenizers, authentication, rate limiting, or spend/quota subsystems.
func TestStrictModuleIsolation(t *testing.T) {
	fset := token.NewFileSet()
	checked := 0
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if path != "." && (name == "testdata" || name == "vendor" || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		checked++
		for _, spec := range f.Imports {
			imp, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				t.Fatalf("unquote import in %s: %v", path, err)
			}
			if imp == hostRepoPrefix || strings.HasPrefix(imp, hostRepoPrefix+"/") {
				t.Errorf("%s imports host repository package %q (reverse imports are strictly forbidden)", path, imp)
			}
			for _, bad := range forbiddenSubsystems {
				if strings.HasPrefix(imp, selfModPrefix+bad) {
					t.Errorf("%s imports forbidden subsystem %q", path, imp)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked == 0 {
		t.Fatal("no Go files scanned")
	}
}
