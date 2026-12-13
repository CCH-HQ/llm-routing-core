// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"sort"
	"strings"
	"testing"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

var update = flag.Bool("update", false, "rewrite golden files")

func TestEveryCatalogOperationDeclaresCoverage(t *testing.T) {
	counts := map[Coverage]int{}
	for i := range catgen.Operations {
		op := &catgen.Operations[i]
		coverage, ok := CoverageFor(op.ID)
		if !ok {
			t.Errorf("operation %q (endpoint type %q) has no declared trace coverage; add it to operationCoverage", op.ID, op.EndpointType)
			continue
		}
		counts[coverage]++
	}
	if counts[CoverageFull] != 6 {
		t.Errorf("full coverage operations = %d, want the 5 conversation formats' create and the Interactions get", counts[CoverageFull])
	}
	if len(Operations()) != len(catgen.Operations) {
		t.Errorf("Operations() = %d rows, catalog has %d", len(Operations()), len(catgen.Operations))
	}
	t.Logf("coverage: full=%d structured=%d timeline=%d raw=%d", counts[CoverageFull], counts[CoverageStructured], counts[CoverageTimeline], counts[CoverageRaw])
}

const coverageMatrixGolden = "testdata/coverage_matrix.json"

func deriveCoverageMatrix(t *testing.T) []byte {
	t.Helper()
	type row struct {
		Endpoint     string   `json:"endpoint"`
		Method       string   `json:"method"`
		Path         string   `json:"path"`
		Operation    string   `json:"operation"`
		EndpointType string   `json:"endpointType"`
		Coverage     Coverage `json:"coverage"`
	}
	rows := make([]row, 0, len(catgen.Endpoints))
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		coverage, ok := CoverageFor(ep.Operation)
		if !ok {
			t.Errorf("endpoint %q (operation %q, endpoint type %q) has no trace coverage; declare it in operationCoverage", ep.Key, ep.Operation, ep.EndpointType)
			continue
		}
		rows = append(rows, row{Endpoint: ep.Key, Method: string(ep.Method), Path: ep.Path, Operation: ep.Operation, EndpointType: ep.EndpointType, Coverage: coverage})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Endpoint < rows[j].Endpoint })
	var buf bytes.Buffer
	buf.WriteString("[\n")
	for i, r := range rows {
		line, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		buf.Write(line)
		if i < len(rows)-1 {
			buf.WriteString(",")
		}
		buf.WriteString("\n")
	}
	buf.WriteString("]\n")
	return buf.Bytes()
}

func TestEveryCatalogEndpointHasTraceCoverage(t *testing.T) {
	want := deriveCoverageMatrix(t)
	if t.Failed() {
		return
	}
	if *update {
		if err := os.WriteFile(coverageMatrixGolden, want, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(coverageMatrixGolden)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(got, want) {
		return
	}
	gotLines, wantLines := map[string]bool{}, map[string]bool{}
	for line := range strings.SplitSeq(string(got), "\n") {
		gotLines[strings.TrimSuffix(line, ",")] = true
	}
	for line := range strings.SplitSeq(string(want), "\n") {
		wantLines[strings.TrimSuffix(line, ",")] = true
	}
	for line := range wantLines {
		if !gotLines[line] {
			t.Errorf("endpoint coverage not in %s: %s", coverageMatrixGolden, line)
		}
	}
	for line := range gotLines {
		if !wantLines[line] {
			t.Errorf("%s lists an endpoint coverage the catalog no longer has: %s", coverageMatrixGolden, line)
		}
	}
	t.Fatalf("%s is out of date; confirm the coverage, then run go test ./pkg/protocol/tracebuild/ -run TestEveryCatalogEndpointHasTraceCoverage -update", coverageMatrixGolden)
}

func TestDeclaredCoverageHasNoStaleEntries(t *testing.T) {
	present := map[string]bool{}
	for i := range catgen.Operations {
		present[catgen.Operations[i].ID] = true
	}
	for id := range operationCoverage {
		if !present[id] {
			t.Errorf("declared operation %q is not in the endpoint catalog", id)
		}
	}

	for id, coverage := range operationCoverage {
		_, hasKind := structuredKinds[id]
		if (coverage == CoverageStructured) != hasKind {
			t.Errorf("operation %q: structured coverage and structuredKinds disagree", id)
		}
	}
}

func TestFieldNotesNameRawOperations(t *testing.T) {
	notes, err := loadFieldNotes()
	if err != nil {
		t.Fatal(err)
	}
	for op := range notes {
		if coverage, ok := CoverageFor(op); !ok || coverage != CoverageRaw {
			t.Errorf("field notes list operation %q, which is not a raw-coverage catalog operation", op)
		}
	}
}

func TestCoverageClassesMatchEndpointTypes(t *testing.T) {
	structuredTypes := map[string]bool{"embedding": true, "rerank": true, "image": true, "audio": true, "video": true, "model3d": true, "token_count": true, "moderation": true, "evaluation": true}
	for _, row := range Operations() {
		switch row.Coverage {
		case CoverageFull:
			if row.EndpointType != "conversation" {
				t.Errorf("%s: full coverage on endpoint type %s", row.OperationID, row.EndpointType)
			}
		case CoverageStructured:
			if !structuredTypes[row.EndpointType] {
				t.Errorf("%s: structured coverage on endpoint type %s", row.OperationID, row.EndpointType)
			}
		case CoverageTimeline:
			if row.EndpointType != "realtime" {
				t.Errorf("%s: timeline coverage on endpoint type %s", row.OperationID, row.EndpointType)
			}
		}
	}
	if c, ok := CoverageFor("does.not.exist"); ok || c != "" {
		t.Fatalf("unknown operation resolved to %q", c)
	}
}
