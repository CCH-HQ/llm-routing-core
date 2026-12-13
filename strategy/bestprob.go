// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package strategy

import (
	"fmt"
	"math"

	"gonum.org/v1/gonum/integrate/quad"
)

const (
	bestProbReach = 8.5

	bestProbStepsPerSigma = 2

	bestProbLegendreNodes = 10

	bestProbMaxNodes = 4096
)

const (
	phiTableStep = 64
	phiTableLo   = -bestProbReach
	phiTableHi   = bestProbReach
)

var phiTable = func() []float64 {
	n := int((phiTableHi-phiTableLo)*phiTableStep) + 1
	t := make([]float64, 2*n)
	for k := range n {
		z := phiTableLo + float64(k)/phiTableStep
		t[2*k] = phi(z)
		t[2*k+1] = math.Exp(-z*z/2) / math.Sqrt(2*math.Pi)
	}
	return t
}()

var legendreRule = func() [2][]float64 {
	x, w := make([]float64, bestProbLegendreNodes), make([]float64, bestProbLegendreNodes)
	quad.Legendre{}.FixedLocations(x, w, -1, 1)
	return [2][]float64{x, w}
}()

func phi(z float64) float64 { return 0.5 * math.Erfc(-z/math.Sqrt2) }

func phiFast(z float64) float64 {
	if z <= phiTableLo {
		return 0
	}
	if z >= phiTableHi {
		return 1
	}
	t := (z - phiTableLo) * phiTableStep
	k := int(t + 0.5)
	z0 := phiTableLo + float64(k)/phiTableStep
	d := z - z0
	p0, f0 := phiTable[2*k], phiTable[2*k+1]
	return p0 + f0*d*(1+d*(-z0/2+d*(z0*z0-1)/6))
}

type bestProbGrid struct {
	mean, inv, acc, cdf, prefix []float64
}

func (g *bestProbGrid) add(u, w float64) {
	k := len(g.mean)
	g.prefix[0] = 1
	for a := range k {
		g.cdf[a] = phiFast((u - g.mean[a]) * g.inv[a])
		g.prefix[a+1] = g.prefix[a] * g.cdf[a]
	}
	suffix := 1.0
	for a := k - 1; a >= 0; a-- {
		if others := g.prefix[a] * suffix; others != 0 {
			z := (u - g.mean[a]) * g.inv[a]
			g.acc[a] += w * others * math.Exp(-z*z/2) * g.inv[a]
		}
		suffix *= g.cdf[a]
	}
}

func bestProbabilities(means, vars []float64) []float64 {
	n := len(means)
	out := make([]float64, n)

	work := make([]float64, 6*n+1)
	sd := work[:n:n]
	bestProbSigmas(means, vars, sd)
	if n == 1 {
		out[0] = 1
		return out
	}
	plan := planBestProb(means, sd)
	lo, hi, cut, start, sMin, points, active := plan.lo, plan.hi, plan.cut, plan.start, plan.sMin, plan.points, plan.active
	k := len(active)
	buf := work[n:]
	g := bestProbGrid{mean: buf[:k:k], inv: buf[k : 2*k : 2*k], acc: buf[2*k : 3*k : 3*k], cdf: buf[3*k : 4*k : 4*k], prefix: buf[4*k:]}
	for a, i := range active {
		g.mean[a], g.inv[a] = means[i], 1/sd[i]
	}
	switch {
	case k == 0:
	case points == 0 && k == 1:
		g.acc[0] = 1
	case cut <= lo:

		steps := int(math.Ceil((hi-lo)/(sMin/bestProbStepsPerSigma))) + 1
		h := (hi - lo) / float64(steps-1)
		for p := range steps {
			w := h
			if p == 0 || p == steps-1 {
				w = h / 2
			}
			g.add(lo+float64(p)*h, w)
		}
	default:

		panels := int(math.Ceil((hi - start) / sMin))
		width := (hi - start) / float64(panels)
		x, w := legendreRule[0], legendreRule[1]
		for p := range panels {
			mid := start + (float64(p)+0.5)*width
			for q := range x {
				g.add(mid+x[q]*width/2, w[q]*width/2)
			}
		}
	}

	total := 0.0
	for a, i := range active {
		out[i] = g.acc[a]
		total += g.acc[a]
	}
	if points > 0 {

		below := math.Sqrt(2 * math.Pi)
		for i := range n {
			if sd[i] > 0 {
				below *= phiFast((cut - means[i]) / sd[i])
			}
		}
		tied := 0
		for i := range n {
			if sd[i] == 0 && means[i] == cut {
				tied++
			}
		}
		for i := range n {
			if sd[i] == 0 && means[i] == cut {
				out[i] = below / float64(tied)
				total += out[i]
			}
		}
	}
	for i := range out {
		out[i] /= total
	}
	return out
}

func bestProbSigmas(means, vars, sd []float64) {
	for i, v := range vars {
		m := means[i]
		if math.IsNaN(m) || math.IsInf(m, 0) || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			panic(fmt.Sprintf("scheduling: candidate %d has utility mean %v and variance %v", i, m, v))
		}
		sd[i] = 0
		if s := math.Sqrt(v); s > math.Nextafter(math.Abs(m), math.Inf(1))-math.Abs(m) {
			sd[i] = s
		}
	}
}

type bestProbPlan struct {
	lo, hi, cut, start float64

	sMin   float64
	points int
	active []int

	nodes float64
}

func planBestProb(means, sd []float64) bestProbPlan {
	n := len(means)
	p := bestProbPlan{active: make([]int, 0, n)}
	for {
		p.lo, p.hi, p.cut, p.points = math.Inf(-1), math.Inf(-1), math.Inf(-1), 0
		for i := range n {
			if sd[i] == 0 {
				p.points++
				p.cut = math.Max(p.cut, means[i])
				continue
			}
			p.lo = math.Max(p.lo, means[i]-bestProbReach*sd[i])
			p.hi = math.Max(p.hi, means[i]+bestProbReach*sd[i])
		}
		p.start = math.Max(p.lo, p.cut)

		p.active = p.active[:0]
		p.sMin = math.Inf(1)
		narrowest := -1
		for i := range n {
			if sd[i] > 0 && means[i]+bestProbReach*sd[i] > p.start {
				p.active = append(p.active, i)
				if sd[i] < p.sMin {
					p.sMin, narrowest = sd[i], i
				}
			}
		}
		k := len(p.active)
		switch {
		case k == 0, p.points == 0 && k == 1:
			p.nodes = 0
		case p.cut <= p.lo:
			p.nodes = math.Ceil((p.hi-p.lo)/(p.sMin/bestProbStepsPerSigma)) + 1
		default:
			p.nodes = math.Ceil((p.hi-p.start)/p.sMin) * bestProbLegendreNodes
		}
		if p.nodes <= bestProbMaxNodes {
			return p
		}
		sd[narrowest] = 0
	}
}
