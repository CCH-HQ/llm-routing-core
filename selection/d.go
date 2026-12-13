package selection

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"time"
)

func sz(n float64) int {
	switch {
	case n < 8192:
		return 0
	case n < 32768:
		return 1
	case n < 131072:
		return 2
	}
	return 3
}

func (c *cc) note(o *Outcome, m *cm) {
	if o.InputTokens <= 0 {
		return
	}
	if o.Delivered.KeyID != "" {
		m.mx.put(o)
	}
	id := dk{o.GroupID, o.Model}
	d := c.d[id]
	if d == nil {
		d = &dv{}
		c.d[id] = d
	}
	n := float64(o.InputTokens)
	z, j := sz(n), 0
	if o.SessionID != "" {
		j = 1
		if l := c.q[o.SessionID]; l != nil {
			j = 2
			if d.i[z] == nil {
				d.i[z] = map[string]float64{}
			}
			if _, ok := d.i[z][l.k]; !ok && len(d.i[z]) >= 64 {
				w, t := "", math.Inf(1)
				for k, v := range d.i[z] {
					if v < t || v == t && k < w {
						w, t = k, v
					}
				}
				delete(d.i[z], w)
			}
			d.i[z][l.k]++
		}
	}
	b := &d.b[j*4+z]
	b.w++
	b.n += n
	b.o += float64(o.OutputTokens)
	b.t += float64(o.TheoreticalTokens)
}

func (c *cc) view(s *Snapshot) Publication {
	b, ok := s.body.(*sn)
	if !ok {
		b = base
	}
	return Publication{Snapshot: s, Shares: c.shares(b), Prices: c.prices(b)}
}

func (c *cc) shares(b *sn) []Share {
	var out []Share
	for i := range c.t.Groups {
		g := &c.t.Groups[i]
		n := len(g.Members)
		if n == 0 {
			continue
		}
		mi := c.t.Models[g.Model]
		cs := make([]Candidate, n)
		at := make(map[string]int, n)
		for j, v := range g.Members {
			f := c.t.Cells[v.Cell]
			cs[j] = Candidate{Cell: v.Cell, ProviderID: f.ProviderID, Multiplier: f.Multiplier, ZeroRate: f.ZeroRate, Price: mi.Price}
			if _, ok := at[v.KeyID]; !ok {
				at[v.KeyID] = j
			}
		}
		w := make([]float64, n)
		sn := &Snapshot{body: b}
		run := func(x db, j int, inc string, v float64) {
			in := HotInput{ReadOnly: true, Snapshot: sn, Candidates: cs, Request: Request{Scope: Scope{"-", "-"}, GroupID: g.ID, Model: g.Model, Family: mi.Family, Sequential: g.Sequential, InputTokens: int64(x.n / x.w), Theoretical: int64(x.t / x.w), TurnIndex: 1, PriceRules: mi.Rules, Now: time.UnixMilli(c.lp)}}
			if j > 0 {
				in.Session.ID = "-"
			}
			if j == 2 {
				in.Request.TurnIndex, in.Request.PreviousOutput = 4, int64(x.o/x.w)
				if k, ok := at[inc]; ok {
					in.Session.BoundKey, in.Session.Warm = inc, []WarmKey{{inc, cs[k].ProviderID, in.Request.Now}}
				}
			}
			if o := hot(in).Order; len(o) > 0 {
				w[at[cs[o[0]].KeyID]] += v
			}
		}
		sum := 0.
		if d := c.d[dk{g.ID, g.Model}]; d != nil {
			for j, x := range d.b {
				if x.w <= 1e-6 {
					continue
				}
				sum += x.w
				if j < 8 {
					run(x, j/4, "", x.w)
					continue
				}
				m, t := d.i[j-8], 0.
				ks := slices.Sorted(maps.Keys(m))
				for _, k := range ks {
					t += m[k]
				}
				if t <= 0 {
					run(x, 2, "", x.w)
					continue
				}
				for _, k := range ks {
					run(x, 2, k, x.w*m[k]/t)
				}
			}
		}
		if sum <= 0 {
			x := db{1, 20000, 450, 0}
			if m := c.m[g.Model]; m != nil && m.mx.ok {
				x = db{1, m.mx.n, m.mx.o, m.mx.t}
			}
			sum = 1
			run(x, 1, "", 1)
		}
		for j, v := range g.Members {
			if at[v.KeyID] == j {
				out = append(out, Share{GroupID: g.ID, Model: g.Model, KeyID: v.KeyID, Probability: w[j] / sum})
			}
		}
	}
	return out
}

func (c *cc) prices(b *sn) []CellPrice {
	ms := map[Cell]string{}
	for i := range c.t.Groups {
		g := &c.t.Groups[i]
		for _, v := range g.Members {
			if o, ok := ms[v.Cell]; !ok || g.Model < o {
				ms[v.Cell] = g.Model
			}
		}
	}
	var out []CellPrice
	for k, f := range c.t.Cells {
		n, x := ms[k], mx{}
		if v := c.k[k]; v != nil {
			x = v.mx
			if _, ok := c.t.Models[v.m]; ok {
				n = v.m
			}
		}
		mi, ok := c.t.Models[n]
		if !ok {
			continue
		}
		p := pq(mi.Price, "")
		p.g = 0
		if m := c.m[n]; !x.ok && m != nil {
			x = m.mx
		}
		if p.z() || !x.ok || x.n+x.o <= 0 || !f.ZeroRate && mv(f.Multiplier) >= 1e9 {
			continue
		}
		v := 0.
		if !f.ZeroRate {
			d := b.mm(n)
			cc, pf, pb, bf, ph, w5, w6 := d.cc, .03, .18, .30, .02, d.w5, d.w6
			if s := b.k[k]; s != nil {
				cc, pf, pb, bf, ph, w5, w6 = s.cc, s.pf, s.pb, s.bf, s.ph, s.w5, s.w6
			}
			v = fp(x.n, x.o, min(x.t, x.n), &p, mi.Family == "anthropic", c.mul(k), tq(mi.Rules, x.n, x.o), cc, true, false, w5, w6, 0, 0)
			v *= (1 + pf*pb*bf + ph*b.l) / uu / (x.n + x.o) * 1e6
		}
		out = append(out, CellPrice{Cell: k, USD: v})
	}
	slices.SortFunc(out, func(a, b CellPrice) int {
		return cmp.Or(cmp.Compare(a.KeyID, b.KeyID), cmp.Compare(a.UpstreamModel, b.UpstreamModel))
	})
	return out
}
