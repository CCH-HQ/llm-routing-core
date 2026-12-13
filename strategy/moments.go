// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package strategy

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

type CellKey struct {
	OrganizationID string `json:"organizationId"`
	ProviderKeyID  string `json:"providerKeyId"`
	ModelID        string `json:"modelId"`
	Operation      string `json:"operation"`
	UAClass        string `json:"uaClass"`
}

// Subject handles subject.
func (c CellKey) Subject() Subject { return Subject{ModelID: c.ModelID, Operation: c.Operation} }

type Outcome struct {
	Cell CellKey

	Failed bool

	DurationSeconds float64

	Basis TimingBasis

	TTFBSeconds float64

	TTFTSeconds float64

	OutputTokens int64

	Compaction CompactionResult
}

type CompactionResult string

const (
	CompactionNativeHit  CompactionResult = "native"
	CompactionNativeMiss CompactionResult = "miss"
)

type Moments struct {
	Attempts  float64 `json:"n"`
	Failures  float64 `json:"f"`
	WasteSum  float64 `json:"w"`
	TTFTN     float64 `json:"tn"`
	TTFTSum   float64 `json:"t1"`
	TTFTSq    float64 `json:"t2"`
	TPSN      float64 `json:"rn"`
	TPSSum    float64 `json:"r1"`
	TPSSq     float64 `json:"r2"`
	OutputN   float64 `json:"on"`
	OutputSum float64 `json:"o1"`

	CompactNative float64 `json:"kn"`
	CompactMiss   float64 `json:"km"`
}

type metric struct {
	name string
	get  func(*Moments) *float64
}

var metrics = []metric{
	{"n", func(m *Moments) *float64 { return &m.Attempts }},
	{"f", func(m *Moments) *float64 { return &m.Failures }},
	{"w", func(m *Moments) *float64 { return &m.WasteSum }},
	{"tn", func(m *Moments) *float64 { return &m.TTFTN }},
	{"t1", func(m *Moments) *float64 { return &m.TTFTSum }},
	{"t2", func(m *Moments) *float64 { return &m.TTFTSq }},
	{"rn", func(m *Moments) *float64 { return &m.TPSN }},
	{"r1", func(m *Moments) *float64 { return &m.TPSSum }},
	{"r2", func(m *Moments) *float64 { return &m.TPSSq }},
	{"on", func(m *Moments) *float64 { return &m.OutputN }},
	{"o1", func(m *Moments) *float64 { return &m.OutputSum }},
	{"kn", func(m *Moments) *float64 { return &m.CompactNative }},
	{"km", func(m *Moments) *float64 { return &m.CompactMiss }},
}

var DeltaFieldsPerCell = len(metrics)

// FirstSeconds handles first seconds.
func (o Outcome) FirstSeconds() float64 {
	switch o.Basis {
	case TimingBasisTTFB:
		return o.TTFBSeconds
	case TimingBasisTTFT:
		return o.TTFTSeconds
	default:
		panic("scheduling: outcome with unknown tps timing basis " + string(o.Basis))
	}
}

// MomentsOf handles moments of.
func MomentsOf(o Outcome) Moments {
	if o.Compaction == CompactionNativeMiss {
		return Moments{CompactMiss: 1}
	}
	m := Moments{Attempts: 1}
	if o.Compaction == CompactionNativeHit {
		m.CompactNative = 1
	}
	if o.Failed {
		m.Failures = 1
		if o.DurationSeconds > 0 && !math.IsInf(o.DurationSeconds, 0) {
			m.WasteSum = o.DurationSeconds
		}
		return m
	}
	first := o.FirstSeconds()
	firstFinite := first > 0 && !math.IsInf(first, 0)
	if firstFinite {
		lt := math.Log(first)
		m.TTFTN, m.TTFTSum, m.TTFTSq = 1, lt, lt*lt
	}
	if o.OutputTokens >= 0 {
		m.OutputN, m.OutputSum = 1, float64(o.OutputTokens)
	}
	if firstFinite && !math.IsNaN(o.DurationSeconds) && !math.IsInf(o.DurationSeconds, 0) {
		gen := o.DurationSeconds - first
		if o.OutputTokens >= minTPSOutputTokens && gen >= minTPSGenerationSeconds {
			lr := math.Log(float64(o.OutputTokens) / gen)
			m.TPSN, m.TPSSum, m.TPSSq = 1, lr, lr*lr
		}
	}
	return m
}

// Add handles add.
func (m *Moments) Add(o Moments) {
	for _, mt := range metrics {
		dst := mt.get(m)
		*dst += *mt.get(&o)
	}
}

const (
	fieldSep  = "\x1f"
	metricSep = "\x1e"

	cellParts = 5
)

// Deltas written by an older version may still carry fields with this mark and these metrics; they are skipped.
const ignoredFieldMark = "\x1d"

var ignoredMetrics = map[string]struct{}{"ov": {}, "cs": {}, "cm": {}, "ocm": {}}

// EncodeCell encodes cell into wire format.
func EncodeCell(c CellKey) string {
	return strings.Join([]string{c.OrganizationID, c.ProviderKeyID, c.ModelID, c.Operation, c.UAClass}, fieldSep)
}

type DeltaField struct {
	Field string
	Value float64
}

// OrgDeltas holds one organization's encoded measurements for a batched write.
type OrgDeltas struct {
	OrganizationID string
	Fields         []DeltaField
}

// DeltaFields encodes the nonzero measurements of a cell.
func DeltaFields(c CellKey, m Moments) []DeltaField {
	prefix := EncodeCell(c) + metricSep
	out := make([]DeltaField, 0, len(metrics))
	for _, mt := range metrics {
		if v := *mt.get(&m); v != 0 {
			out = append(out, DeltaField{Field: prefix + mt.name, Value: v})
		}
	}
	return out
}

// ParseDelta parses delta from its wire or text representation.
func ParseDelta(fields map[string]string) (map[CellKey]Moments, error) {
	out := make(map[CellKey]Moments)
	for field, raw := range fields {
		if strings.HasPrefix(field, ignoredFieldMark) {
			continue
		}
		cellPart, name, ok := strings.Cut(field, metricSep)
		if !ok {
			return nil, fmt.Errorf("scheduling: delta field %q has no metric", field)
		}
		parts := strings.Split(cellPart, fieldSep)
		if len(parts) != cellParts {
			return nil, fmt.Errorf("scheduling: delta field %q has %d cell parts", field, len(parts))
		}
		if _, ignored := ignoredMetrics[name]; ignored {
			continue
		}
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return nil, fmt.Errorf("scheduling: delta field %q value %q: %w", field, raw, err)
		}
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("scheduling: delta field %q value %q is non-finite", field, raw)
		}
		key := CellKey{OrganizationID: parts[0], ProviderKeyID: parts[1], ModelID: parts[2], Operation: parts[3], UAClass: parts[4]}
		m := out[key]
		found := false
		for _, mt := range metrics {
			if mt.name == name {
				dst := mt.get(&m)
				*dst += v
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("scheduling: delta field %q has unknown metric %q", field, name)
		}
		out[key] = m
	}
	return out, nil
}

// Rollup handles rollup.
func Rollup(deltas map[CellKey]Moments) map[CellKey]Moments {
	out := make(map[CellKey]Moments, len(deltas)*3)
	add := func(k CellKey, m Moments) {
		cur := out[k]
		cur.Add(m)
		out[k] = cur
	}
	for k, m := range deltas {
		add(k, m)
		add(CellKey{OrganizationID: k.OrganizationID, ProviderKeyID: k.ProviderKeyID, ModelID: k.ModelID, Operation: k.Operation}, m)
		add(CellKey{OrganizationID: k.OrganizationID, ModelID: k.ModelID, Operation: k.Operation, UAClass: k.UAClass}, m)
		add(CellKey{OrganizationID: k.OrganizationID, ModelID: k.ModelID, Operation: k.Operation}, m)
	}
	return out
}
