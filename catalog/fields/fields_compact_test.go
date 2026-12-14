// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package fields

import (
	"encoding/json"
	"os"
	"reflect"
	"runtime"
	"testing"

	fieldsgen "github.com/CCH-HQ/llm-routing-core/catalog/fields/gen"
)

func TestCompactCatalogParityAndHeap(t *testing.T) {
	// 1. Verify lightweight LoadSemanticFields and LoadClosedFields first (do not trigger full Load).
	runtime.GC()
	var mBefore, mSem, mClosed, mFull runtime.MemStats
	runtime.ReadMemStats(&mBefore)

	sem, err := fieldsgen.LoadSemanticFields()
	if err != nil {
		t.Fatalf("LoadSemanticFields: %v", err)
	}
	runtime.GC()
	runtime.ReadMemStats(&mSem)

	if len(sem) == 0 {
		t.Fatal("expected non-empty semantic field entries")
	}

	closedEntries, err := fieldsgen.LoadClosedFields()
	if err != nil {
		t.Fatalf("LoadClosedFields: %v", err)
	}
	runtime.GC()
	runtime.ReadMemStats(&mClosed)

	if len(closedEntries) == 0 {
		t.Fatal("expected non-empty closed field entries")
	}

	// 2. Verify full Load() compact arena decoding.
	cat, err := fieldsgen.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	runtime.GC()
	runtime.ReadMemStats(&mFull)

	gzInfo, err := os.Stat("gen/fields.gen.json.gz")
	if err != nil {
		t.Fatalf("stat gen/fields.gen.json.gz: %v", err)
	}

	t.Logf("embedded gzip size=%d bytes | semanticEntries=%d (heap delta ~%.2f KiB) | closedEntries=%d (heap delta ~%.2f MiB) | fullFields=%d (heap delta ~%.2f MiB)",
		gzInfo.Size(),
		len(sem),
		float64(int64(mSem.HeapAlloc)-int64(mBefore.HeapAlloc))/1024.0,
		len(closedEntries),
		float64(int64(mClosed.HeapAlloc)-int64(mSem.HeapAlloc))/(1024.0*1024.0),
		len(cat.Fields),
		float64(int64(mFull.HeapAlloc)-int64(mClosed.HeapAlloc))/(1024.0*1024.0),
	)

	// 3. Verify semantic and closed entries match full catalog exactly.
	var wantSem []fieldsgen.SemanticFieldEntry
	var wantClosed []fieldsgen.ClosedFieldEntry
	for i := range cat.Fields {
		f := &cat.Fields[i]
		if f.SemanticField != "" {
			wantSem = append(wantSem, fieldsgen.SemanticFieldEntry{
				Key:           f.Key,
				Endpoint:      f.Endpoint,
				Surface:       f.Surface,
				SemanticField: f.SemanticField,
			})
		}
		if len(f.Segments) > 0 {
			wantClosed = append(wantClosed, fieldsgen.ClosedFieldEntry{
				Endpoint: f.Endpoint,
				Surface:  f.Surface,
				Segments: f.Segments,
			})
		}
	}
	if !reflect.DeepEqual(sem, wantSem) {
		t.Fatalf("LoadSemanticFields mismatch: got %d, want %d", len(sem), len(wantSem))
	}
	if !reflect.DeepEqual(closedEntries, wantClosed) {
		t.Fatalf("LoadClosedFields mismatch: got %d, want %d", len(closedEntries), len(wantClosed))
	}

	// 4. Verify 100% field-by-field parity against raw gen/fields.gen.json if present on disk.
	raw, err := os.ReadFile("gen/fields.gen.json")
	if err != nil {
		t.Skipf("gen/fields.gen.json not readable: %v", err)
	}
	var wantFields []fieldsgen.Field
	if err := json.Unmarshal(raw, &wantFields); err != nil {
		t.Fatalf("unmarshal gen/fields.gen.json: %v", err)
	}
	if len(cat.Fields) != len(wantFields) {
		t.Fatalf("field count = %d, want %d", len(cat.Fields), len(wantFields))
	}
	if len(cat.Index) != len(wantFields) {
		t.Fatalf("index count = %d, want %d", len(cat.Index), len(wantFields))
	}
	for i := range wantFields {
		if !reflect.DeepEqual(cat.Fields[i], wantFields[i]) {
			t.Fatalf("field[%d] (%s) mismatch:\ngot:  %+v\nwant: %+v", i, wantFields[i].Key, cat.Fields[i], wantFields[i])
		}
		if idx, ok := cat.Index[wantFields[i].Key]; !ok || int(idx) != i {
			t.Fatalf("index[%q] = (%d,%v), want (%d,true)", wantFields[i].Key, idx, ok, i)
		}
	}
}
