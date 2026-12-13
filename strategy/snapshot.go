// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package strategy

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

type Estimate struct {
	FailA float64 `json:"failA"`
	FailB float64 `json:"failB"`

	WasteSeconds float64 `json:"wasteSeconds"`

	TTFTMu     float64 `json:"ttftMu"`
	TTFTMuVar  float64 `json:"ttftMuVar"`
	TTFTSigma2 float64 `json:"ttftSigma2"`
	TPSMu      float64 `json:"tpsMu"`
	TPSMuVar   float64 `json:"tpsMuVar"`
	TPSSigma2  float64 `json:"tpsSigma2"`

	Attempts          float64 `json:"attempts"`
	Failures          float64 `json:"failures"`
	TTFTSamples       float64 `json:"ttftSamples"`
	TPSSamples        float64 `json:"tpsSamples"`
	RatePerHour       float64 `json:"ratePerHour"`
	TauFailureSeconds float64 `json:"tauFailureSeconds"`
	TauTTFTSeconds    float64 `json:"tauTtftSeconds"`
	TauTPSSeconds     float64 `json:"tauTpsSeconds"`

	CompactNative      float64 `json:"compactNative"`
	CompactMiss        float64 `json:"compactMiss"`
	CompactRatePerHour float64 `json:"compactRatePerHour"`
	TauCompactSeconds  float64 `json:"tauCompactSeconds"`
}

// FailureMean handles failure mean.
func (e Estimate) FailureMean() float64 { return e.FailA / (e.FailA + e.FailB) }

// FailureVar handles failure var.
func (e Estimate) FailureVar() float64 {
	s := e.FailA + e.FailB
	return e.FailA * e.FailB / (s * s * (s + 1))
}

// TTFTSeconds handles TTFT seconds.
func (e Estimate) TTFTSeconds() float64 { return math.Exp(e.TTFTMu + e.TTFTSigma2/2) }

// SecondsPerToken handles seconds per token.
func (e Estimate) SecondsPerToken() float64 { return math.Exp(-e.TPSMu + e.TPSSigma2/2) }

// TPS handles TPS.
func (e Estimate) TPS() float64 { return math.Exp(e.TPSMu) }

// Observe handles observe.
func (e Estimate) Observe(m Moments) Estimate {
	if m.Attempts <= 0 && m.TTFTN <= 0 && m.TPSN <= 0 && m.CompactNative <= 0 && m.CompactMiss <= 0 {
		return e
	}
	out := e
	out.CompactNative += m.CompactNative
	out.CompactMiss += m.CompactMiss
	if m.Attempts <= 0 && m.TTFTN <= 0 && m.TPSN <= 0 {
		return out
	}
	out.FailA += m.Failures
	out.FailB += m.Attempts - m.Failures
	out.Attempts += m.Attempts
	out.Failures += m.Failures
	if m.Failures > 0 {
		prior := e.Failures + unitInformation
		out.WasteSeconds = (e.WasteSeconds*prior + m.WasteSum) / (prior + m.Failures)
	}
	if m.TTFTN > 0 {
		out.TTFTMu, out.TTFTMuVar = normalUpdate(e.TTFTMu, e.TTFTMuVar, e.TTFTSigma2, m.TTFTN, m.TTFTSum/m.TTFTN)
		out.TTFTSamples += m.TTFTN
	}
	if m.TPSN > 0 {
		out.TPSMu, out.TPSMuVar = normalUpdate(e.TPSMu, e.TPSMuVar, e.TPSSigma2, m.TPSN, m.TPSSum/m.TPSN)
		out.TPSSamples += m.TPSN
	}
	return out
}

func normalUpdate(mu, v, sigma2, n, xbar float64) (float64, float64) {
	precision := 1/v + n/sigma2
	post := 1 / precision
	return post * (mu/v + n*xbar/sigma2), post
}

type Subject struct {
	ModelID   string `json:"modelId"`
	Operation string `json:"operation"`
}

const idSep = "|"

// PoolID handles pool ID.
func (s Subject) PoolID() string { return s.ModelID + idSep + s.Operation }

func (s Subject) Valid() bool { return s.ModelID != "" && s.Operation != "" }

type PoolEstimate struct {
	Pool   Estimate `json:"pool"`
	NewKey Estimate `json:"newKey"`

	OutputTokens float64 `json:"outputTokens"`

	CacheMean   float64 `json:"cacheMean"`
	RatePerHour float64 `json:"ratePerHour"`
}

type Hyper struct {
	Tau2LogitKey float64 `json:"tau2LogitKey"`
	Tau2LogitUA  float64 `json:"tau2LogitUa"`

	TTFTTau2Key float64 `json:"ttftTau2Key"`
	TTFTTau2UA  float64 `json:"ttftTau2Ua"`
	TPSTau2Key  float64 `json:"tpsTau2Key"`
	TPSTau2UA   float64 `json:"tpsTau2Ua"`
}

type Scales struct {
	Values  [4]float64 `json:"values"`
	Degrees [4]float64 `json:"degrees"`
}

// ColdScales handles cold scales.
func ColdScales(basis TimingBasis) Scales {
	return Scales{
		Values:  [4]float64{coldScaleReliable, timingFor(basis).scaleTime, coldScaleCache, coldScaleMoney},
		Degrees: [4]float64{scalePriorDegrees, scalePriorDegrees, scalePriorDegrees, scalePriorDegrees},
	}
}

func combineScales(basis TimingBasis, parts []Scales) Scales {
	cold := ColdScales(basis)
	if len(parts) == 1 {
		return parts[0]
	}
	var out Scales
	for c := range out.Values {
		prior := cold.Values[c] * cold.Values[c] * scalePriorDegrees
		ss, df := prior, scalePriorDegrees
		for _, p := range parts {
			ss += p.Values[c]*p.Values[c]*p.Degrees[c] - prior
			df += p.Degrees[c] - scalePriorDegrees
		}
		out.Values[c] = math.Sqrt(ss / df)
		out.Degrees[c] = df
	}
	return out
}

type Snapshot struct {
	OrganizationID string    `json:"organizationId"`
	Version        int64     `json:"version"`
	ComputedAt     time.Time `json:"computedAt"`

	TimingBasis TimingBasis `json:"timingBasis"`

	FoldedAt time.Time `json:"foldedAt"`

	IntervalSeconds float64 `json:"intervalSeconds"`

	Hypers map[string]Hyper  `json:"hypers"`
	Scales map[string]Scales `json:"scales"`

	Pools        map[string]PoolEstimate `json:"pools"`
	Keys         map[string]Estimate     `json:"keys"`
	UACells      map[string]Estimate     `json:"uaCells"`
	OutputTokens map[string]float64      `json:"outputTokens"`

	RealtimeSessions map[string]float64 `json:"realtimeSessions"`
}

// HyperFor handles hyper for.
func (s *Snapshot) HyperFor(basis TimingBasis, operation string) Hyper {
	if s != nil {
		if h, ok := s.Hypers[operation]; ok {
			return h
		}
	}
	return ColdHyper(basis)
}

// ScalesOf handles scales of.
func (s *Snapshot) ScalesOf(basis TimingBasis, operation string) Scales {
	if s != nil {
		if v, ok := s.Scales[operation]; ok {
			return v
		}
	}
	return ColdScales(basis)
}

func (s *Snapshot) setScales(basis TimingBasis, cands []Candidate) Scales {
	if len(cands) == 0 {
		return ColdScales(basis)
	}
	first := cands[0].Operation
	mixed := false
	for _, c := range cands[1:] {
		if c.Operation != first {
			mixed = true
			break
		}
	}
	if !mixed {
		return s.ScalesOf(basis, first)
	}
	operations := make([]string, 0, len(cands))
	parts := make([]Scales, 0, len(cands))
	for _, c := range cands {
		if slices.Contains(operations, c.Operation) {
			continue
		}
		operations = append(operations, c.Operation)
		parts = append(parts, s.ScalesOf(basis, c.Operation))
	}
	return combineScales(basis, parts)
}

// KeyID handles key ID.
func KeyID(providerKeyID string, s Subject) string { return providerKeyID + idSep + s.PoolID() }

// UACellID handles UA cell ID.
func UACellID(providerKeyID string, s Subject, ua string) string {
	return KeyID(providerKeyID, s) + idSep + ua
}

// OutputID handles output ID.
func OutputID(s Subject, ua string) string { return s.PoolID() + idSep + ua }

// ParseKeyID parses key ID from its wire or text representation.
func ParseKeyID(id string) (string, Subject, error) {
	parts := strings.Split(id, idSep)
	if len(parts) != 3 {
		return "", Subject{}, fmt.Errorf("scheduling: key id %q has %d parts", id, len(parts))
	}
	return parts[0], Subject{ModelID: parts[1], Operation: parts[2]}, nil
}

// ParseUACellID parses UA cell ID from its wire or text representation.
func ParseUACellID(id string) (string, Subject, string, error) {
	parts := strings.Split(id, idSep)
	if len(parts) != 4 {
		return "", Subject{}, "", fmt.Errorf("scheduling: ua cell id %q has %d parts", id, len(parts))
	}
	return parts[0], Subject{ModelID: parts[1], Operation: parts[2]}, parts[3], nil
}

type EstimateSource string

const (
	SourceUACell EstimateSource = "ua_cell"
	SourceKeyUA  EstimateSource = "key_ua_prior"
	SourceKey    EstimateSource = "key"
	SourceNewKey EstimateSource = "new_key"
	SourceCold   EstimateSource = "cold"
)

type Reliability struct {
	FailureMean       float64
	NewKeyFailureMean float64
	Source            EstimateSource
}

// SuccessRatio handles success ratio.
func (r Reliability) SuccessRatio() float64 {
	return (1 - r.FailureMean) / (1 - r.NewKeyFailureMean)
}

const failureBasis = TimingBasisTTFB

// ReliabilityOf handles reliability of.
func (s *Snapshot) ReliabilityOf(providerKeyID string, subject Subject, ua string, overlay Moments) Reliability {
	est, pool, source := s.Lookup(failureBasis, providerKeyID, subject, ua)
	est = est.Observe(overlay)
	return Reliability{FailureMean: est.FailureMean(), NewKeyFailureMean: pool.NewKey.FailureMean(), Source: source}
}

// Lookup handles lookup.
func (s *Snapshot) Lookup(basis TimingBasis, providerKeyID string, subject Subject, ua string) (Estimate, PoolEstimate, EstimateSource) {
	if s == nil {
		cold := ColdPool(basis)
		return cold.NewKey, cold, SourceCold
	}
	pool, poolFound := s.Pools[subject.PoolID()]
	if !poolFound {
		pool = ColdPool(basis)
	}
	if ua != "" {
		if e, ok := s.UACells[UACellID(providerKeyID, subject, ua)]; ok {
			return e, pool, SourceUACell
		}
	}
	if e, ok := s.Keys[KeyID(providerKeyID, subject)]; ok {
		if ua == "" {
			return e, pool, SourceKey
		}
		return uaPrior(e, s.HyperFor(basis, subject.Operation)), pool, SourceKeyUA
	}
	if poolFound {
		return pool.NewKey, pool, SourceNewKey
	}
	return pool.NewKey, pool, SourceCold
}

func uaPrior(key Estimate, h Hyper) Estimate {
	out := key
	m := key.FailureMean()
	strength := math.Min(betaStrength(h.Tau2LogitUA, m), key.FailA+key.FailB)
	out.FailA, out.FailB = strength*m, strength*(1-m)
	out.TTFTMuVar = key.TTFTMuVar + h.TTFTTau2UA
	out.TPSMuVar = key.TPSMuVar + h.TPSTau2UA
	out.Attempts, out.Failures, out.TTFTSamples, out.TPSSamples = 0, 0, 0, 0
	return out
}

func betaStrength(tau2Logit, m float64) float64 {
	k := 1/(tau2Logit*m*(1-m)) - 1
	if k < unitInformation || math.IsNaN(k) || math.IsInf(k, 0) {
		return unitInformation
	}
	return k
}

// ExpectedOutputTokens handles expected output tokens.
func (s *Snapshot) ExpectedOutputTokens(subject Subject, ua string, pool PoolEstimate) float64 {
	if s != nil && ua != "" {
		if v, ok := s.OutputTokens[OutputID(subject, ua)]; ok {
			return v
		}
	}
	return pool.OutputTokens
}

// RealtimeSessionsFor handles realtime sessions for.
func (s *Snapshot) RealtimeSessionsFor(providerKeyID string) float64 {
	if s == nil {
		return 0
	}
	return s.RealtimeSessions[providerKeyID]
}

// ColdHyper handles cold hyper.
func ColdHyper(basis TimingBasis) Hyper {
	t := timingFor(basis)
	return Hyper{
		Tau2LogitKey: coldTau2LogitKey, Tau2LogitUA: coldTau2LogitUA,
		TTFTTau2Key: t.tau2FirstKey, TTFTTau2UA: t.tau2FirstUA,
		TPSTau2Key: t.tau2TPSKey, TPSTau2UA: t.tau2TPSUA,
	}
}

// ColdPool handles cold pool.
func ColdPool(basis TimingBasis) PoolEstimate {
	h := ColdHyper(basis)
	t := timingFor(basis)
	strength := betaStrength(h.Tau2LogitKey, coldFailureMean)
	e := Estimate{
		FailA:        coldFailureMean * strength,
		FailB:        (1 - coldFailureMean) * strength,
		WasteSeconds: coldWasteSeconds,
		TTFTMu:       math.Log(t.firstSeconds),
		TTFTMuVar:    h.TTFTTau2Key,
		TTFTSigma2:   t.logFirstSigma2,
		TPSMu:        math.Log(t.tps),
		TPSMuVar:     h.TPSTau2Key,
		TPSSigma2:    t.logTPSSigma2,
	}
	return PoolEstimate{Pool: e, NewKey: e, OutputTokens: coldOutputTokens, CacheMean: coldCacheMean}
}
