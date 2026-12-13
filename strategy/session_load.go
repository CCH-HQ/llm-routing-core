// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package strategy

import (
	"math"

	"gonum.org/v1/gonum/mathext"
)

type SessionLoad struct {
	Active float64
	Limit  float64

	Utilization float64

	Slowdown float64

	Full bool
}

func sessionLoadFor(active float64, limit int) SessionLoad {
	out := SessionLoad{Active: active, Slowdown: 1}
	if limit <= 0 {
		return out
	}
	l := float64(limit)
	n := math.Min(math.Max(active, 0), l)
	out.Limit = l
	out.Utilization = (n + 0.5) / (l + 1)
	out.Slowdown = math.Exp(mathext.Digamma(l+1) - mathext.Digamma(l-n+0.5))
	out.Full = active >= l
	return out
}

func (t expectedTime) slowed(pf, waste, f float64) expectedTime {
	out := t
	out.ttft = t.ttft * f
	out.gen = t.gen * f
	out.succ = out.ttft + out.gen
	out.total = (1-pf)*out.succ + pf*(waste+t.rest)
	return out
}
