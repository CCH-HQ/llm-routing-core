package selection

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"
)

type te struct {
	n  string
	r  float64
	at int64
}

type tk struct {
	c, m float64
	z    uint8
	a    int64
	j    int
}

type rt struct {
	k map[string][]te
	m map[string][]te
	s map[string]float64
	j map[string]float64
	v map[string]*tk
}

func newR() *rt {
	return &rt{k: map[string][]te{}, m: map[string][]te{}, s: map[string]float64{}, j: map[string]float64{}, v: map[string]*tk{}}
}

func fi(l []te, n string) int { return slices.IndexFunc(l, func(e te) bool { return e.n == n }) }

var (
	af = 1 - math.Pow(.5, 1/3.)
	aw = 1 - math.Pow(.5, 1/2.4)
)

func (t *rt) up(l []te, n string, r float64, at int64) ([]te, float64, int64, bool) {
	i := fi(l, n)
	if i < 0 {
		if len(l) >= 16 {
			l = slices.Delete(l, 0, 1)
		}
		return append(l, te{n, r, at}), 0, 0, false
	}
	p, pa := l[i].r, l[i].at
	l[i].r, l[i].at = (1-aw)*p+aw*r, at
	return l, p, pa, true
}

type wv struct{ r, w float64 }

func lq(v []wv, p float64) float64 {
	s := []wv{{1, p}}
	h := p
	for _, x := range v {
		if x.w > 1e-9 && x.r > 0 {
			s = append(s, x)
			h += x.w
		}
	}
	if len(s) == 1 {
		return 1
	}
	slices.SortStableFunc(s, func(a, b wv) int { return cmp.Compare(a.r, b.r) })
	h *= .5
	a := 0.
	for i, x := range s {
		a += x.w
		if a >= h+1e-12 {
			return x.r
		}
		if abs(a-h) <= 1e-12 && i+1 < len(s) {
			return math.Sqrt(x.r * s[i+1].r)
		}
	}
	return s[len(s)-1].r
}

func (t *rt) pr(m string) float64 {
	d := t.j[m]
	if d <= 0 {
		return 1
	}
	u := d / .06
	u *= u
	return 1 / (1 + u*u)
}

func (t *rt) dw(m string, now, at int64, f float64) float64 {
	return t.pr(m) * math.Exp(-float64(max(0, now-at))/(f*7200000))
}

func (t *rt) sc(m string) float64 {
	if v, ok := t.s[m]; ok {
		return v
	}
	return 1
}

func tid(k string, c float64) string { return k + "|" + strconv.FormatFloat(c, 'g', -1, 64) }

func (t *rt) key(k string, c float64) *tk {
	v := t.v[k]
	if v == nil {
		v = &tk{c: c, m: max(1e-6, c)}
		t.v[k] = v
	}
	return v
}

func (t *rt) drop(k string) {
	for _, e := range t.k[k] {
		if l := t.m[e.n]; l != nil {
			if i := fi(l, k); i >= 0 {
				t.m[e.n] = slices.Delete(l, i, i+1)
			}
		}
	}
	delete(t.k, k)
	delete(t.v, k)
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func (t *rt) see(k, m string, now int64, o float64, ok bool, c float64) {
	v := t.key(k, c)
	v.a = now
	if c == 0 {
		switch {
		case o <= 1e-4:
			v.z, v.m = 1, 1e-6
		case o > 2e-3:
			a := cl(o/t.sc(m), 1e-3, 3)
			v.z = 2
			if v.m <= 1e-3 {
				v.m = a
			} else {
				v.m = max(1e-6, .60*v.m+.40*a)
			}
		}
		return
	}
	u, sc := v.m, t.sc(m)
	gl := func(n float64) {
		if abs(n-c) <= .03*c {
			n = c
		}
		v.j, v.m = 0, max(1e-6, n)
	}
	if !ok {
		if abs(o/sc-c) <= max(.008, .06*c) {
			gl((1-af)*u + af*c)
		}
		return
	}
	r := cl(o/c, .02, 50)
	var p float64
	var pa int64
	var had bool
	t.k[k], p, pa, had = t.up(t.k[k], m, r, now)
	if had && now-pa >= 0 && now-pa <= 600000 && now/3600000 == pa/3600000 {
		t.j[m] = (1-af)*t.j[m] + af*min(2, abs(math.Log(r/max(p, 1e-4))))
	}
	t.m[m], _, _, _ = t.up(t.m[m], k, r, 0)
	n := len(t.m[m])
	var ts []wv
	tw := 0.
	for _, e := range t.m[m] {
		var os []wv
		ow := 0.
		for _, f := range t.k[e.n] {
			if f.n == m {
				continue
			}
			if w := t.dw(f.n, now, f.at, 2); w > 1e-3 {
				os, ow = append(os, wv{f.r / t.sc(f.n), w}), ow+w
			}
		}
		ro := 1.
		if len(os) > 0 {
			ro = lq(os, .5)
		}
		vw := 1.
		if n < 2 {
			vw = min(1, ow)
		}
		tw += ow
		if vw > 1e-3 {
			ts = append(ts, wv{e.r / cl(ro, .05, 25), vw})
		}
	}
	rd := n >= 2 || tw >= .5 || abs(math.Log(r)) <= .12 || r > 5 || r < .5
	ms := sc
	if rd {
		ms = 1
		if len(ts) > 0 {
			ms = cl(lq(ts, .5), .5, 5)
		}
		t.s[m] = ms
	}
	wc := t.pr(m)
	rs := []wv{{o / (ms * c), wc}}
	for _, f := range t.k[k] {
		if f.n == m {
			continue
		}
		if w := t.dw(f.n, now, f.at, 1); w > 1e-3 {
			rs = append(rs, wv{f.r / t.sc(f.n), w})
		}
	}
	md := lq(rs, .5)
	a := c * md
	switch {
	case abs(a-c) <= max(.010, .09*c):
		gl((1-aw)*u + aw*c)
	case !rd || wc < .5:
	case abs(a-u) > max(.018, .12*u):
		v.j++
		nd := 3
		if md > 5 || md < .5 {
			nd = 2
		}
		if v.j >= nd {
			v.m = max(1e-6, .15*u+.85*a)
		}
	default:
		v.j, v.m = 0, max(1e-6, (1-af)*u+af*a)
	}
}

var vm = [...]string{"image", "video", "seedream", "wan2", "pixverse", "kling", "flux"}

func obs(o *Outcome, mi ModelInfo, du float64) (float64, bool, bool) {
	p := mi.Price
	if p == nil || o.Delivered.KeyID == "" || o.PrimaryFailed || o.Delivered != o.Primary || o.Raced {
		return 0, false, false
	}
	a, b, c, d, e, r, g := nn(p.Input)*uu, nn(p.Output)*uu, nn(p.CacheRead)*uu, nn(p.CacheWrite5m)*uu, nn(p.CacheWrite1h)*uu, nn(p.Reasoning)*uu, nn(p.PerUnit)*uu
	if a <= 0 && b <= 0 {
		if g > 1e4 {
			return cl(du/g, 0, 5), du <= 1, true
		}
		return 0, false, false
	}
	n, u, cr, cw := float64(o.InputTokens), float64(o.OutputTokens), float64(o.CacheReadTokens), float64(o.CacheWriteTokens)
	hr := r > 0 && abs(r-b) > 1e-6
	if hr {
		b = .45*b + .55*r
	}
	x := (max(0, n-cr-cw)*a+cr*c+cw*d+u*b)*1e-6*tq(mi.Rules, n, u) + g
	if x < 5e4 {
		return 0, false, false
	}
	s := strings.ToLower(o.Model)
	md := slices.ContainsFunc(vm[:], func(v string) bool { return strings.Contains(s, v) })
	return cl(du/x, 0, 5), !md && n <= 195000 && !hr && g <= 0 && (cw <= 0 || d == e || cw <= .30*max(n, 1)), true
}

func (t *rt) out() map[string]tk {
	o := map[string]tk{}
	for k, v := range t.v {
		if v.z != 0 || abs(v.m-max(1e-6, v.c)) > 1e-12 {
			o[k] = *v
		}
	}
	return o
}

func (t *rt) keep(ks map[string]bool) {
	for k := range t.v {
		if !ks[k] {
			t.drop(k)
		}
	}
	for k := range t.k {
		if !ks[k] {
			t.drop(k)
		}
	}
}
