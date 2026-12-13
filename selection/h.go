package selection

import (
	"cmp"
	"math"
	"slices"
)

type rw struct {
	i                                                                    int
	k, p                                                                 string
	pr                                                                   *pz
	pe, bs, m, c, pf, pb, bf, ph, tt, ce, cb, w5, w6, sv, ne, pn, rv, ca float64
	ta                                                                   int64
	wm, fw                                                               bool
	al                                                                   int
}

type hx struct {
	q              *Request
	s              *Session
	c              []Candidate
	st             []CellState
	dt             []bool
	b              *sn
	ro, an, hg, mt bool
	mm             sm
	now            int64
	ni, no, nt     float64
	ts, un, fb     float64
	cc, cs, rv, hl float64
	wk             map[string]bool
	wt             map[string]int64
	wp             map[string]bool
	zr             []bool
	rm, ca         []float64
	ta             []int64
	ik             string
	g              GroupState
	gd             bool
	pd             *Pending
	hd             Hold
}

// hold keeps a conversation first on the warm zero-rate key it is bound to, ahead of the other zero-rate keys. The key
// loses that place while it is in alarm, after it failed its first requests, or once streak of its requests failed after
// the latest one it delivered (CellState.FailAts keeps 4). Requests of which the bound key holds fewer than prefix tokens are ranked as
// before.
var hold = struct {
	streak int
	prefix float64
}{2, 1024}

func hot(in HotInput) Decision {
	n := len(in.Candidates)
	if n < 2 {
		return originalOrder(in)
	}
	b := base
	if in.Snapshot != nil {
		if v, ok := in.Snapshot.body.(*sn); ok {
			b = v
		}
	}
	q := &in.Request
	x := &hx{q: q, s: &in.Session, c: in.Candidates, st: make([]CellState, n), dt: make([]bool, n), b: b, ro: in.ReadOnly || q.RequestID == "", g: in.State.Group, now: q.Now.UnixMilli()}
	for i := range in.Candidates {
		if i < len(in.State.Cells) && in.State.Cells[i].Cell == in.Candidates[i].Cell {
			x.st[i] = in.State.Cells[i].State
		}
	}
	x.pre()
	x.rates()
	var z, p []int
	for i := range in.Candidates {
		if x.zr[i] {
			z = append(z, i)
		} else {
			p = append(p, i)
		}
	}
	var o []int
	switch len(z) {
	case 0:
	case 1:
		o = z
	default:
		o = x.pl(z, true, false)
		var rm []int
		for _, i := range z {
			if !slices.Contains(o, i) {
				rm = append(rm, i)
			}
		}
		if len(rm) >= 2 {
			slices.SortStableFunc(rm, func(a, b int) int { return cmp.Compare(x.ff(a), x.ff(b)) })
		}
		o = append(o, rm...)
	}
	d := Decision{Order: append(o, x.pl(p, false, len(z) == 0)...), Hold: x.hd}
	if in.ReadOnly {
		return d
	}
	m := &HotMutation{Pending: x.pd, Urgent: x.pd != nil}
	for i, v := range x.dt {
		if v {
			m.Cells = append(m.Cells, CellEntry{x.c[i].Cell, x.st[i]})
		}
	}
	if x.gd {
		m.Group = &x.g
	}
	if x.mm.tk && in.State.Model.SlowMillis != x.mm.th {
		m.ModelState = &ModelState{Version: in.State.Model.Version, SlowMillis: x.mm.th}
	}
	d.Mutation = m
	return d
}

func (x *hx) pre() {
	q, b := x.q, x.b
	q.TurnIndex = max(1, q.TurnIndex)
	x.mm = b.mm(q.Model)
	q.Theoretical = max(0, q.Theoretical)
	x.ni = max(float64(q.InputTokens), float64(q.Theoretical), 500)
	x.nt = min(float64(q.Theoretical), x.ni)
	x.no = x.mm.om
	if q.PreviousOutput > 0 {
		x.no = .45*float64(q.PreviousOutput) + .55*x.mm.om
	}
	if e := q.ReasoningEffort; e != "" && e != "none" && e != "low" && x.no < 900 {
		x.no = 900
	}
	x.ts = tq(q.PriceRules, x.ni, x.no)
	x.un = q.BillableUnits
	if nn(x.un) == 0 {
		x.un = 1
	}
	x.fb = x.mm.bu
	x.an = q.Family == "anthropic"
	x.hg = !q.Sequential
	x.cc, x.cs, x.rv = b.ff(fm(q.Family))
	x.hl = b.l
	x.wk = make(map[string]bool, len(x.s.Warm))
	x.wt = make(map[string]int64, len(x.s.Warm))
	for _, w := range x.s.Warm {
		x.wk[w.KeyID] = true
		if _, ok := x.wt[w.KeyID]; !ok && !w.At.IsZero() {
			x.wt[w.KeyID] = w.At.UnixMilli()
		}
	}
	x.mt = x.s.ID != "" && q.TurnIndex > 1
	if x.s.ID != "" && x.wk[x.s.BoundKey] {
		x.ik = x.s.BoundKey
	}
	x.wp = map[string]bool{}
	if x.mt {
		for _, w := range x.s.Warm {
			if w.ProviderID != "" {
				x.wp[w.ProviderID] = true
			}
		}
	}
}

func (x *hx) rates() {
	n := len(x.c)
	x.zr, x.rm, x.ca, x.ta = make([]bool, n), make([]float64, n), make([]float64, n), make([]int64, n)
	for i := range x.c {
		c := &x.c[i]
		a := c.Multiplier
		if c.ZeroRate {
			a = 0
		}
		x.zr[i], x.rm[i], x.ca[i] = c.ZeroRate, mv(c.Multiplier), a
		v, ok := x.b.t[tid(c.KeyID, a)]
		if !ok {
			continue
		}
		x.ta[i] = v.a
		switch {
		case c.ZeroRate && v.z == 2:
			x.zr[i], x.rm[i] = false, mv(v.m)
		case !c.ZeroRate && v.c > 0:
			x.rm[i] = mv(v.m)
		}
	}
}

func (x *hx) ff(i int) float64 {
	if x.st[i].Version > 0 {
		return x.st[i].FailureRate
	}
	return 0
}

func (x *hx) zk(k string) bool {
	for i := range x.c {
		if x.c[i].KeyID == k {
			return x.zr[i]
		}
	}
	v, ok := x.b.t[tid(k, 0)]
	return ok && v.z == 1
}

func (x *hx) inc(e []int, un bool) string {
	b := x.s.BoundKey
	if un || x.s.ID == "" || len(x.s.Warm) == 0 || b == "" || !x.zk(b) || slices.ContainsFunc(e, func(i int) bool { return x.c[i].KeyID == b }) {
		return x.ik
	}
	lm := 1.
	for j, i := range e {
		if j == 0 || x.rm[i] < lm {
			lm = x.rm[i]
		}
	}
	if z := pq(x.c[e[0]].Price, x.q.ReasoningEffort); x.nt > 0 && z.a > z.c {
		f := func(r float64) float64 { return (x.ni-x.nt*r)*z.a + x.nt*r*z.c + x.no*z.b }
		lm *= f(x.cc) / max(f(x.mm.cc), 1e-6)
	}
	k, t := "", int64(-1)
	for _, w := range x.s.Warm {
		v, ok := x.wt[w.KeyID]
		if !ok || v <= t {
			continue
		}
		if slices.ContainsFunc(e, func(i int) bool { return x.c[i].KeyID == w.KeyID && x.rm[i] <= lm }) {
			k, t = w.KeyID, v
		}
	}
	return k
}

func (x *hx) pl(e []int, un, ck bool) []int {
	n := len(e)
	if n < 2 {
		return slices.Clone(e)
	}
	q, b := x.q, x.b
	defer func(v string) { x.ik = v }(x.ik)
	x.ik = x.inc(e, un)
	rs := make([]rw, 0, n)
	var pc []int
	lo, lm, is, nm := 1e30, 1e9, 0., false
	mp := max(x.mm.cu*.25, 1e5)
	xn := max(0, x.ni-x.nt)
	var lp *Price
	var lz *pz
	for _, i := range e {
		c := &x.c[i]
		if lz == nil || c.Price != lp {
			v := pq(c.Price, q.ReasoningEffort)
			lp, lz = c.Price, &v
		}
		r := rw{i: i, k: c.KeyID, p: c.ProviderID, pr: lz, m: x.rm[i], ca: x.ca[i], ta: x.ta[i]}
		if un {
			r.m = 1
		}
		k := b.k[c.Cell]
		s := &x.st[i]
		sc, sf, sb, sr, sh, st, zz, gc := x.mm.cc, .03, .18, .30, .02, 4500., [5]float64{.96, .01, .01, .01, .01}, 0
		r.w5, r.w6 = x.mm.w5, x.mm.w6
		if k != nil {
			sc, sf, sb, sr, sh, st, zz, gc = k.cc, k.pf, k.pb, k.bf, k.ph, k.tt, k.z, k.g
			r.w5, r.w6, r.ne, r.fw = k.w5, k.w6, k.n, k.w
		}
		on := s.Version > 0
		if on {
			o := *s
			fx(s)
			if r.fw {
				s.Warmup = true
			}
			s.BaseCache, s.BaseFailure, s.BaseSlow = sc, sf, sh
			s.CacheGood = max(s.CacheGood, gc)
			la := s.CheckedAt
			if s.Alarm == 1 {
				la = s.MissAt
			}
			if s.Alarm > 0 && x.now-max(la, s.AlarmAt) >= 1800000 {
				s.Alarm, s.FailureStreak, s.SlowStreak, s.CacheMissStreak, s.CleanStreak = 0, 0, 0, 0, 0
				s.FailureRate, s.SlowRate, s.Weights = sf, sh, [5]float64{.95, .01, .015, .015, .01}
			}
			if s.TrialResult == -1 && s.TrialAt > 0 && x.now-s.TrialAt >= 3600000 {
				s.TrialResult, s.TrialCount, s.TrialSum, s.TrialAt = 0, 0, 0, 0
			}
			x.dt[i] = x.dt[i] || *s != o
			r.ne += float64(s.Count)
			if k == nil && s.Alarm == 0 {
				if s.CacheKnown && s.Count >= 2 {
					sc = s.CacheRate
				}
				if s.TrialResult == 1 {
					sf, sh = min(sf, .015), min(sh, .015)
					v := .88
					if s.CacheKnown {
						v = s.CacheRate
					}
					sc = max(sc, v)
					r.ne += 48
				}
			}
			r.al = s.Alarm
		}
		r.cb, r.pf, r.pb, r.bf, r.ph, r.tt = sc, sf, sb, sr, sh, st
		switch {
		case on && s.TrustedUntil > x.now && r.al == 0 && s.FailureStreak < 2 && s.FailureRate < .28:
			r.pn = .96
		case r.al > 0:
			r.pn = s.Weights[0]
			switch r.al {
			case 1:
				r.cb = .08
				if s.CacheKnown {
					r.cb = s.CacheRate
				}
				r.cb = min(r.cb, .10)
			case 2:
				r.ph = max(s.SlowRate, .78)
				r.tt = max(s.TTFTMillis, 1.333*x.mm.th)
			case 3:
				r.pf = max(s.FailureRate, .46)
				if s.FailureCostRatio > .05 {
					r.pb = max(sb, min(.95, s.FailureCostRatio/max(sr, .25)))
					r.bf = max(sr, .58)
				}
			default:
				r.pf, r.ph, r.tt = max(sf, s.FailureRate), max(sh, s.SlowRate), max(st, s.TTFTMillis)
			}
		default:
			r.pn = zz[0]
			f, h, v, t := sf, sh, sc, st
			if on && s.Count >= 4 {
				f, h, t = s.FailureRate, s.SlowRate, s.TTFTMillis
				if s.CacheKnown {
					v = s.CacheRate
				}
			} else if k != nil {
				f, h, v, t = k.ff, k.fh, k.fc, k.ft
			}
			w := 0.
			if zz[1] > .25 {
				w = zz[1]
			}
			r.cb = (1-w)*sc + w*min(v, .15)
			if f > sf+.07 {
				r.pf = .70*sf + .30*f
			}
			if zz[3] > .35 {
				r.pf = max(r.pf, (1-zz[3])*sf+zz[3]*max(f, .35))
			}
			if on && s.FailureCostRatio > sb*sr+.10 {
				r.pb = min(.92, max(sb, s.FailureCostRatio/max(sr, .30)))
			}
			if h > sh+.10 {
				r.ph = .72*sh + .28*h
			}
			if zz[2] > .35 {
				r.ph = max(r.ph, (1-zz[2])*sh+zz[2]*max(h, .55))
			}
			if t > st*1.3 {
				r.tt = .75*st + .25*t
			}
		}
		r.wm, r.sv = !x.mt || x.wk[r.k], 1
		r.ce = r.cb
		if x.mt {
			if x.wk[r.k] {
				if r.k != x.ik {
					r.sv *= x.rv
				}
				r.ce = max(r.cb*r.sv, x.cc)
				if r.sv < .25 {
					r.wm = false
				}
			} else {
				v := x.cc
				if r.p != "" && x.wp[r.p] {
					v = x.cs
				}
				r.ce, r.sv = min(r.cb, v), 0
			}
		}
		if x.ik != "" && r.k == x.ik {
			is = r.sv
		}
		z := r.pr
		if z.z() && z.g <= 0 {
			u := max(x.un, 1e-6)
			r.c = max(x.fb, 1e6) * u * r.m
			if !un && k != nil && k.on >= 2 && k.ou > 0 {
				w := k.on / (k.on + 5)
				r.c = w*(k.ou*u) + (1-w)*r.c
			}
		} else {
			if !z.z() {
				cr := min(x.nt*r.ce, x.ni)
				var c5, c1 float64
				if x.an {
					c5, c1 = ws(x.ni, x.nt, cr, xn, r.w5, r.w6, r.wm, q.PreviousWrite1h)
				}
				u := max(0, x.ni-cr-c5-c1)
				r.c = (u*z.a*x.ts + cr*z.c*x.ts + c5*z.d*x.ts + c1*z.e*x.ts + x.no*z.b*x.ts) * (1e-6 * r.m)
			}
			r.c += z.g * x.un * r.m
		}
		if r.al == 0 && r.pn >= .50 {
			nm = true
			lo = min(lo, r.c)
			if (r.fw || r.ne >= 6) && r.pf < .28 && r.m < lm {
				lm = r.m
			}
		}
		if un {
			f, k := 0., 0
			if on {
				f, k = s.FailureRate, s.FailureStreak
			}
			if r.al == 3 || k >= 4 && max(r.pf, f) > .65 {
				r.rv = max(.5, r.pf, f)
			}
		}
		bv := r.rv
		if r.al == 3 || r.pf > .72 || on && s.TrialResult == -1 {
			bv = max(bv, .5, r.pf)
		}
		ph := 0.
		if x.hg {
			ph = r.ph * x.hl
		}
		wh := 0.
		if x.s.ID != "" && !r.wm && x.nt > 0 && z.a > z.c && r.cb > r.ce {
			wh = .55 * x.nt * (r.cb - r.ce) * (z.a - z.c) * (x.ts * 1e-6 * r.m)
		}
		r.pe = r.c*(1+r.pf*(r.pb*r.bf+.35)+ph) - wh
		bp := 0.
		if r.pf > .36 || r.al == 3 {
			bp = 2.8 * mp
		}
		if x.hg && (r.ph > .50 || r.al == 2) {
			bp += mp
		}
		r.bs = bv*1e15 + r.c*(1+r.pf*(r.pb*r.bf+.90)) + bp
		if ck && !x.ro && (r.al > 0 || !r.fw && r.ne < 3 || x.du(&r, s)) {
			pc = append(pc, len(rs))
		}
		rs = append(rs, r)
	}
	if !nm || lo >= 1e29 {
		lo = 1e30
		for i := range rs {
			lo = min(lo, rs[i].c)
		}
	}
	if lm >= 1e8 {
		lm = 1e30
		for i := range rs {
			lm = min(lm, rs[i].m)
		}
	}
	hi := -1
	if un {
		hi = x.held(rs)
	}
	rf := max(lo, mp, 1e5)
	od := make([]int, n)
	var fo []int
	for i := range od {
		od[i] = i
		if rs[i].rv <= 0 {
			fo = append(fo, i)
		}
	}
	vm := len(fo) == 0
	if vm {
		fo = od
	}
	sd := slices.Clone(fo)
	lt := func(i, j int) int {
		a, c := &rs[i], &rs[j]
		return cmp.Or(cmp.Compare(a.rv, c.rv), cmp.Compare(a.pe, c.pe), cmp.Compare(a.bs, c.bs), cmp.Compare(a.k, c.k), cmp.Compare(i, j))
	}
	slices.SortFunc(sd, lt)
	sl := slices.Clone(sd[:min(6, len(sd))])
	fs := sd
	if len(fo) > 12 {
		fs = fo
	}
	if x.ik != "" {
		for _, i := range fs {
			if rs[i].k == x.ik {
				if !slices.Contains(sl, i) {
					sl = append(sl, i)
				}
				break
			}
		}
	}
	ci, cm := -1, 1e9
	for _, i := range fs {
		if r := &rs[i]; r.al == 0 && r.pf < .25 && r.m < cm {
			ci, cm = i, r.m
		}
	}
	if ci >= 0 && !slices.Contains(sl, ci) {
		sl = append(sl, ci)
	}
	fc := x.fu(rs, sl)
	bk := slices.Clone(od)
	slices.SortStableFunc(bk, func(i, j int) int { return cmp.Compare(rs[i].bs, rs[j].bs) })
	bk = bk[:min(6, n)]
	best, bl, ba, o := 0., 0., 0., []int(nil)
	nb, nl, np := 0., 0., -1
	for j, i := range sl {
		a := &rs[i]
		lx := a.rv
		if vm {
			lx = max(a.rv, a.pf)
		}
		var bo []int
		for _, v := range bk {
			if v != i {
				bo = append(bo, v)
				break
			}
		}
		if x.hg {
			for _, v := range bk {
				if r := &rs[v]; v != i && !slices.Contains(bo, v) && r.al == 0 && r.rv <= 0 && (a.p == "" || r.p != a.p) {
					bo = append(bo, v)
					break
				}
			}
		}
		if len(bo) == 0 {
			bo = []int{-1}
		}
		for _, v := range bo {
			t := [3]int{i, v, -1}
			h := 1
			if v >= 0 {
				h = 2
				for _, u := range bk {
					if u != i && u != v {
						t[2], h = u, 3
						break
					}
				}
			}
			mu := x.ev(rs, t, rf)
			s := mu - fc[j]
			if np < 0 || lx < nl-1e-9 || abs(lx-nl) <= 1e-9 && s < nb {
				nb, nl, np = s, lx, i
			}
			if hi >= 0 && i != hi {
				continue
			}
			if o == nil || lx < bl-1e-9 || abs(lx-bl) <= 1e-9 && s < best {
				best, bl, ba, o = s, lx, mu, slices.Clone(t[:h])
			}
		}
	}
	if hi >= 0 {
		x.hd = HoldKept
		if np != hi {
			x.hd = HoldHeld
		}
	}
	if len(pc) > 0 {
		if v, k, w := x.ck(rs, pc, lm, o[0], ba, is, rf); k > 0 {
			t := []int{v}
			for _, i := range o {
				if i != v {
					t = append(t, i)
				}
			}
			o = t
			x.pd = &Pending{RequestID: q.RequestID, Kind: k, Cell: x.c[rs[v].i].Cell, Excess: w}
		}
	}
	if n >= 3 {
		k := 3
		if n == 3 {
			k = 2
		}
		o = x.sf(rs, od, o[:min(k, len(o))], lt)
	} else {
		for _, i := range bk {
			if len(o) < 4 && !slices.Contains(o, i) {
				o = append(o, i)
			}
		}
	}
	if !x.g.Known {
		x.g.Reference = rf
	}
	x.g.Reference = .90*x.g.Reference + .10*rf
	x.g.Known, x.gd = true, true
	for j, i := range o {
		o[j] = rs[i].i
	}
	return o
}

func (x *hx) held(rs []rw) int {
	if !x.mt || x.ik == "" || x.ik != x.s.BoundKey || float64(x.s.BoundPrefix) < hold.prefix {
		return -1
	}
	for i := range rs {
		r := &rs[i]
		if r.k != x.ik {
			continue
		}
		s := &x.st[r.i]
		switch on := s.Version > 0; {
		case r.al > 0 || on && s.TrialResult == -1:
			x.hd = HoldLeftAlarm
		case on && failing(s) >= hold.streak || r.rv > 0:
			x.hd = HoldLeftFailures
		default:
			return i
		}
		return -1
	}
	return -1
}

func (x *hx) sf(rs []rw, od, o []int, lt func(int, int) int) []int {
	type ra struct {
		a, t int
		c    float64
		i    int
	}
	v := make([]ra, len(od))
	for j, i := range od {
		r := &rs[i]
		a, t := 0, 2
		if r.al == 3 {
			a = 1
		}
		if r.pf <= .08 {
			t = 0
		} else if r.pf <= .28 {
			t = 1
		}
		v[j] = ra{a, t, r.c * (1 + r.pf*2), i}
	}
	slices.SortFunc(v, func(a, b ra) int {
		return cmp.Or(cmp.Compare(a.a, b.a), cmp.Compare(a.t, b.t), cmp.Compare(a.c, b.c), cmp.Compare(rs[a.i].pf, rs[b.i].pf), lt(a.i, b.i))
	})
	v = v[:min(6, len(v))]
	for _, a := range v {
		if !slices.Contains(o, a.i) && (rs[a.i].p == "" || !slices.ContainsFunc(o, func(j int) bool { return rs[j].p == rs[a.i].p })) {
			return append(o, a.i)
		}
	}
	for _, a := range v {
		if !slices.Contains(o, a.i) {
			return append(o, a.i)
		}
	}
	return o
}

func (x *hx) ev(rs []rw, t [3]int, rf float64) float64 {
	a, l1 := &rs[t[0]], rs[t[0]].c
	l2, p2, b2, a2, w := l1*1.25, 1., 0., 0., 0.
	h := 0.
	if t[1] >= 0 {
		b := &rs[t[1]]
		l2, p2, b2, a2 = b.c, b.pf, b.pb, b.bf
		u, v := max(1, a.tt), max(1, b.tt)
		w = (1 - b.pf) * u / (u + v)
		if x.hg {
			h = a.ph
		}
	}
	l3, p3, b3, a3 := l2*1.15, 1., 0., 0.
	if t[2] >= 0 {
		c := &rs[t[2]]
		l3, p3, b3, a3 = c.c, c.pf, c.pb, c.bf
	}
	nd := 2.4 * max(rf, l1, 1e6)
	om := 1 - a.pf
	var s1, s2, s5, v2, v5 float64
	if h > 0 {
		s1, s2, s5 = om*(1-h), om*h*(1-w), om*h*w
		v2, v5 = l1+1.45*x.b.pw*l2, l2+1.45*x.b.bw*l1
	} else {
		k := 0.
		if a.tt > 25000 {
			k = min(.22, (a.tt-25000)/90000)
		}
		s1, s2, s5 = om*(1-k), 0, om*k
		v2, v5 = l1, l1*1.15
	}
	m2 := 1 - p2
	f := a.pf * p2
	return s1*l1 + s2*v2 + a.pf*(1-a.pb)*m2*l2 + a.pf*a.pb*m2*(1.45*a.bf*l1+l2) + s5*v5 +
		f*(1-p3)*(1.45*(a.pb*a.bf*l1+b2*a2*l2)+l3) + f*p3*(1.45*(a.pb*a.bf*l1+b2*a2*l2+b3*a3*l3)+nd)
}

func (x *hx) fu(rs []rw, sl []int) []float64 {
	m := len(sl)
	o := make([]float64, m)
	if x.s.ID == "" {
		return o
	}
	q := x.q
	t, h := .86, 3.5
	switch q.TurnIndex {
	case 1:
		t, h = .62, 1.8
	case 2:
		t = .82
	}
	if v, ok := x.b.s[sb{q.Model, tb(q.TurnIndex)}]; ok {
		t, h = v.q, min(5, v.h)
	}
	n := max(1, min(5, int(math.Ceil(h))))
	d := t * .96
	fi := max(x.ni*1.05, float64(q.Theoretical)+x.no)
	ft := min(fi, max(float64(q.Theoretical), .90*x.ni))
	cd, cw, dp := make([]float64, m), make([]float64, m), make([]float64, m)
	for j, i := range sl {
		r := &rs[i]
		k, z := 1+r.pf*r.pb*r.bf, 0.
		if x.hg {
			k += r.ph * x.hl
			z = r.ph * .55
		}
		cd[j] = fp(fi, x.no, ft, r.pr, x.an, r.m, x.ts, min(r.cb, x.cc), false, q.PreviousWrite1h, r.w5, r.w6, x.un, x.fb) * k
		cw[j] = fp(fi, x.no, ft, r.pr, x.an, r.m, x.ts, max(x.cc, r.cb), true, q.PreviousWrite1h, r.w5, r.w6, x.un, x.fb) * k
		dp[j] = max(0, (1-r.pf)*(1-z))
	}
	u, w, e := make([]float64, m), make([]float64, m), 0.
	for range n {
		e = 1e30
		for j := range u {
			e = min(e, cd[j]+d*u[j])
		}
		for j := range u {
			w[j] = min(cw[j]+d*u[j], e)
		}
		u, w = w, u
	}
	g := 0
	if q.TurnIndex > 1 {
		g = 1
	}
	for j, i := range sl {
		r := &rs[i]
		c := max(0, t*dp[j]*(cd[j]-cw[j]))
		v := min(max(0, e-u[j])*t*dp[j], c)
		if s, ok := x.b.v[vk{q.Model, r.k, g}]; ok && r.pn >= .70 {
			k := s.v * max(.0001, fi*r.pr.a/(1e6*uu)) * uu * dp[j]
			k = max(min(k, c), -.25*c)
			y := min(.45, s.w/(s.w+3))
			v = (1-y)*v + y*k
		}
		o[j] = v
	}
	return o
}

func (x *hx) du(r *rw, s *CellState) bool {
	a := int64(0)
	if s.Version > 0 {
		a = s.AuditAt
	}
	return r.al == 0 && r.m > r.ca+.015 && x.now-max(r.ta, a) >= 900000
}

func seeds(s *CellState) []Seed {
	var l []Seed
	for _, v := range s.Seeds {
		if v.Session != "" {
			l = append(l, v)
		}
	}
	return l
}

func keep(s *CellState, f func(Seed) bool) bool {
	l := seeds(s)
	var k []Seed
	for _, v := range l {
		if f(v) {
			k = append(k, v)
		}
	}
	if len(k) == len(l) {
		return false
	}
	s.Seeds = [6]Seed{}
	copy(s.Seeds[:], k)
	return true
}

func (x *hx) ck(rs []rw, pc []int, lm float64, k1 int, bc, is, rf float64) (int, int, float64) {
	q, now := x.q, x.now
	wl := 2 * max(rf, 1e6)
	if x.g.Funded {
		wl = x.g.Budget
	}
	sid := x.s.ID
	if sid != "" && q.TurnIndex > 1 {
		for _, j := range pc {
			r := &rs[j]
			s := &x.st[r.i]
			if j == k1 || r.al != 1 || s.Version == 0 || !x.wk[r.k] {
				continue
			}
			hit := slices.ContainsFunc(seeds(s), func(v Seed) bool { return v.Session == sid && now-v.At <= 180000 })
			if keep(s, func(v Seed) bool { return now-v.At <= 180000 && v.Session != sid }) {
				x.dt[r.i] = true
			}
			w, ok := x.wt[r.k]
			if hit || ok && now-w <= 180000 && r.m <= lm*1.18 && (s.CheckedAt <= 0 || now-s.CheckedAt >= 18000) {
				s.SeedSession = ""
				s.CheckedAt = now
				x.dt[r.i] = true
				return j, 3, max(0, r.c-bc)
			}
		}
	}
	lw := sid == "" || q.TurnIndex == 1 || x.ik == "" || is < .25
	cp := max(.025*uu, 2.8*rf)
	if lw && q.InputTokens <= 12000 {
		for _, j := range pc {
			r := &rs[j]
			s := &x.st[r.i]
			if j == k1 || !x.du(r, s) || r.c > cp || s.Version > 0 && s.FailureStreak != 0 {
				continue
			}
			if s.Version == 0 {
				*s = fresh0()
			}
			s.AuditAt = now
			x.dt[r.i] = true
			return j, 6, min(.15*rf, max(0, r.c-bc))
		}
	}
	bj, kd, ex, bs := -1, 0, 0., 0.
	for _, j := range pc {
		r := &rs[j]
		s := &x.st[r.i]
		if j == k1 || r.fw || r.ne >= 3 || s.Version > 0 && s.TrialResult == -1 || r.m > lm*1.18 {
			continue
		}
		c := max(0, r.c-bc)
		if r.m < lm*.98 {
			if v := (lm-r.m)/max(lm, 1e-6)*32*rf - c; v > bs && (lw || r.c <= cp) {
				bj, kd, ex, bs = j, 1, c, v
			}
		} else if lw && c <= wl && r.c <= cp {
			if v := 2*rf - c; v > bs {
				bj, kd, ex, bs = j, 2, c, v
			}
		}
	}
	if bj >= 0 {
		return bj, kd, ex
	}
	for _, j := range pc {
		r := &rs[j]
		s := &x.st[r.i]
		if j == k1 || r.al == 0 || r.m > lm*1.65 || s.Version == 0 {
			continue
		}
		fr := s.Alarm == 2
		fb := s.Alarm == 3 && s.CleanStreak >= 1 && r.m <= lm*1.08
		d := s.CheckDelay
		switch {
		case fr:
			d = 20000
			if s.CleanStreak >= 1 {
				d = 2000
			}
		case fb:
			d = 8000
		case s.Alarm == 1:
			d = 14000
			if len(seeds(s)) > 0 {
				d = 20000
			}
		case s.CleanStreak >= 1:
			d = 8000
		}
		if s.CheckedAt > 0 && now-s.CheckedAt < d {
			continue
		}
		c := max(0, r.c-bc)
		v := 1.35 - r.m/max(lm, 1e-6)
		if s.Alarm == 1 {
			if keep(s, func(v Seed) bool { return now-v.At <= 160000 }) {
				x.dt[r.i] = true
			}
			if len(seeds(s)) >= 4 {
				continue
			}
			if sid != "" && (q.TurnIndex == 1 && c <= max(wl, .35*rf) || lw && c <= max(wl, .45*rf)) && r.c <= cp {
				if v = v * 12 * rf; v > bs {
					bj, kd, ex, bs = j, 4, c, v
				}
			}
			continue
		}
		t := max(40000, d)
		switch {
		case fr:
			t = 24000
		case fb && c <= 0:
			t = max(12000, d)
		}
		if (lw || s.CheckedAt > 0 && now-s.CheckedAt >= t) && c <= max(wl, .40*rf) && r.c <= cp {
			if v = v * 10 * rf; v > bs {
				bj, kd, ex, bs = j, 5, c, v
			}
		}
	}
	if bj < 0 {
		return 0, 0, 0
	}
	return x.mark(rs, bj, kd, ex)
}

func (x *hx) mark(rs []rw, j, k int, e float64) (int, int, float64) {
	i := rs[j].i
	s := &x.st[i]
	if s.Version == 0 {
		*s = fresh0()
	}
	s.CheckedAt = x.now
	x.dt[i] = true
	if k == 4 {
		sid := x.s.ID
		s.SeedSession, s.SeedAt = sid, x.now
		keep(s, func(v Seed) bool { return v.Session != sid })
		l := seeds(s)
		if n := len(l); n > 5 {
			l = l[n-5:]
		}
		s.Seeds = [6]Seed{}
		copy(s.Seeds[:], append(l, Seed{sid, x.now}))
	}
	return j, k, e
}
