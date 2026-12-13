// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package strategy

import (
	"time"
)

const ExplainWatchWindow = 3 * MaxRefreshInterval

type ExplainWatches struct {
	Groups []string
	Keys   []ExplainKeyWatch
}

func (w ExplainWatches) Empty() bool { return len(w.Groups) == 0 && len(w.Keys) == 0 }

type ExplainKeyWatch struct {
	GroupID       string
	ProviderKeyID string
}

type ExplainHeader struct {
	OrganizationID  string    `json:"organizationId"`
	GroupID         string    `json:"groupId"`
	Version         int64     `json:"version"`
	ComputedAt      time.Time `json:"computedAt"`
	IntervalSeconds float64   `json:"intervalSeconds"`

	TimingBasis TimingBasis `json:"timingBasis"`

	RoutingStrategy string   `json:"routingStrategy"`
	Strategy        Strategy `json:"strategy"`
}

type GroupOverview struct {
	ExplainHeader
	Keys   []KeyExplain    `json:"keys"`
	Models []ModelOverview `json:"models"`
}

type ModelOverview struct {
	ModelID   string       `json:"modelId"`
	ModelName string       `json:"modelName"`
	Operation string       `json:"operation"`
	Scales    Scales       `json:"scales"`
	Pool      PoolSummary  `json:"pool"`
	UAClasses []UAOverview `json:"uaClasses"`
}

type UAOverview struct {
	UAClass        string     `json:"uaClass"`
	Floor          float64    `json:"floor"`
	SetRatePerHour float64    `json:"setRatePerHour"`
	Shares         []KeyShare `json:"shares"`
}

type KeyShare struct {
	Key         int     `json:"k"`
	Probability float64 `json:"p"`
	Attempts    float64 `json:"n"`
	Failures    float64 `json:"f"`
}

type KeyEvidence struct {
	ExplainHeader
	Key    KeyExplain         `json:"key"`
	Models []KeyModelEvidence `json:"models"`
}

type KeyModelEvidence struct {
	ModelID   string          `json:"modelId"`
	ModelName string          `json:"modelName"`
	Operation string          `json:"operation"`
	Scales    Scales          `json:"scales"`
	UAClasses []KeyUAEvidence `json:"uaClasses"`
}

type KeyUAEvidence struct {
	UAClass        string   `json:"uaClass"`
	SetSize        int      `json:"setSize"`
	SetRatePerHour float64  `json:"setRatePerHour"`
	Decision       Decision `json:"decision"`
}

type PoolSummary struct {
	FailureMean     float64 `json:"failureMean"`
	TTFTSeconds     float64 `json:"ttftSeconds"`
	TPS             float64 `json:"tps"`
	WasteSeconds    float64 `json:"wasteSeconds"`
	OutputTokens    float64 `json:"outputTokens"`
	CacheMean       float64 `json:"cacheMean"`
	RatePerHour     float64 `json:"ratePerHour"`
	Attempts        float64 `json:"attempts"`
	TauFailureHours float64 `json:"tauFailureHours"`
}

type KeyExplain struct {
	ProviderKeyID   string `json:"providerKeyId"`
	ProviderKeyName string `json:"providerKeyName"`
	ProviderID      string `json:"providerId"`
	ProviderName    string `json:"providerName"`
}

// SummarizePool handles summarize pool.
func SummarizePool(p PoolEstimate) PoolSummary {
	return PoolSummary{
		FailureMean:     p.Pool.FailureMean(),
		TTFTSeconds:     p.Pool.TTFTSeconds(),
		TPS:             p.Pool.TPS(),
		WasteSeconds:    p.Pool.WasteSeconds,
		OutputTokens:    p.OutputTokens,
		CacheMean:       p.CacheMean,
		RatePerHour:     p.RatePerHour,
		Attempts:        p.Pool.Attempts,
		TauFailureHours: p.Pool.TauFailureSeconds / 3600,
	}
}
