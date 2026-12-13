// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bodyref

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestBodyRefHoldsNoBytes(t *testing.T) {
	assertNoByteFields(t, reflect.TypeFor[BodyRef](), "BodyRef")
}

func assertNoByteFields(t *testing.T, typ reflect.Type, path string) {
	t.Helper()
	switch typ.Kind() {
	case reflect.Slice, reflect.Array:
		if typ.Elem().Kind() == reflect.Uint8 {
			t.Fatalf("%s 是字节切片或字节数组,BodyRef 不得持有原始字节", path)
		}
		assertNoByteFields(t, typ.Elem(), path+"[]")
	case reflect.Pointer:
		assertNoByteFields(t, typ.Elem(), path)
	case reflect.Map:
		assertNoByteFields(t, typ.Key(), path+"{key}")
		assertNoByteFields(t, typ.Elem(), path+"{}")
	case reflect.Struct:
		for i := range typ.NumField() {
			f := typ.Field(i)
			assertNoByteFields(t, f.Type, path+"."+f.Name)
		}
	case reflect.Interface:
		t.Fatalf("%s 是接口类型,无法证明不持有字节", path)
	}
}

func TestBodyRefFieldsAreStable(t *testing.T) {
	want := map[string]reflect.Type{
		"SpoolPath": reflect.TypeFor[string](),
		"SizeBytes": reflect.TypeFor[int64](),
		"SHA256":    reflect.TypeFor[string](),
	}
	typ := reflect.TypeFor[BodyRef]()
	if typ.NumField() != len(want) {
		t.Fatalf("BodyRef 有 %d 个字段,要求 %d 个", typ.NumField(), len(want))
	}
	for i := range typ.NumField() {
		f := typ.Field(i)
		w, ok := want[f.Name]
		if !ok {
			t.Fatalf("BodyRef 出现未登记的字段 %s", f.Name)
		}
		if f.Type != w {
			t.Fatalf("BodyRef.%s 的类型是 %s,要求 %s", f.Name, f.Type, w)
		}
	}
}

func TestPackageIsStdlibLeaf(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	checked := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, name, src, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		checked++
		for _, imp := range f.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			first, _, _ := strings.Cut(p, "/")
			if strings.Contains(first, ".") {
				t.Fatalf("%s 导入了非标准库包 %q", name, p)
			}
		}
	}
	if checked == 0 {
		t.Fatal("没有找到非测试源文件")
	}
}
