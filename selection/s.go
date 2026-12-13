package selection

import (
	"cmp"
	"maps"
	"slices"
)

const layout = 3

func (x *wr) r(v string) {
	x.n(len(v))
	x.b = append(x.b, v...)
}

func (x *rd) r() string {
	n := x.n()
	if x.e {
		return ""
	}
	v := string(x.b[:n])
	x.b = x.b[n:]
	return v
}

func (x *wr) a(v ...float64) {
	for _, f := range v {
		x.f(f)
	}
}

func (x *rd) a(v ...*float64) {
	for _, f := range v {
		*f = x.f()
	}
}

func cells[V any](m map[Cell]V) []Cell {
	return slices.SortedFunc(maps.Keys(m), cc2)
}

func cc2(a, b Cell) int {
	return cmp.Or(cmp.Compare(a.KeyID, b.KeyID), cmp.Compare(a.UpstreamModel, b.UpstreamModel))
}

func sb2(a, b sb) int { return cmp.Or(cmp.Compare(a.m, b.m), cmp.Compare(a.t, b.t)) }

func dk2(a, b dk) int { return cmp.Or(cmp.Compare(a.g, b.g), cmp.Compare(a.m, b.m)) }

func vk2(a, b vk) int {
	return cmp.Or(cmp.Compare(a.m, b.m), cmp.Compare(a.k, b.k), cmp.Compare(a.g, b.g))
}

func (s *sk) put(x *wr) {
	x.a(s.cc, s.pf, s.pb, s.bf, s.ph, s.tt, s.fc, s.ff, s.fh, s.ft, s.w5, s.w6, s.n, s.ou, s.on)
	x.a(s.z[:]...)
	x.n(s.g)
	x.o(s.w)
}

func (s *sk) get(x *rd) {
	x.a(&s.cc, &s.pf, &s.pb, &s.bf, &s.ph, &s.tt, &s.fc, &s.ff, &s.fh, &s.ft, &s.w5, &s.w6, &s.n, &s.ou, &s.on)
	for i := range s.z {
		s.z[i] = x.f()
	}
	s.g = int(x.u())
	s.w = x.o()
}

func (s *sn) bytes() []byte {
	x := &wr{}
	x.u(layout)
	x.n(len(s.k))
	for _, k := range cells(s.k) {
		x.c(k)
		s.k[k].put(x)
	}
	x.n(len(s.m))
	for _, k := range slices.Sorted(maps.Keys(s.m)) {
		v := s.m[k]
		x.t(k)
		x.a(v.cc, v.w5, v.w6, v.om, v.cu, v.bu, v.th)
		x.o(v.tk)
	}
	x.n(len(s.f))
	for _, k := range slices.Sorted(maps.Keys(s.f)) {
		v := s.f[k]
		x.t(k)
		x.a(v[:]...)
	}
	x.n(len(s.s))
	for _, k := range slices.SortedFunc(maps.Keys(s.s), sb2) {
		x.t(k.m)
		x.n(k.t)
		x.a(s.s[k].q, s.s[k].h)
	}
	x.n(len(s.v))
	for _, k := range slices.SortedFunc(maps.Keys(s.v), vk2) {
		x.t(k.m)
		x.t(k.k)
		x.n(k.g)
		x.a(s.v[k].v, s.v[k].w)
	}
	x.f(s.l)
	x.a(s.pw, s.bw)
	x.n(len(s.t))
	for _, k := range slices.Sorted(maps.Keys(s.t)) {
		v := s.t[k]
		x.t(k)
		x.a(v.c, v.m)
		x.n(int(v.z))
		x.i(v.a)
	}
	return x.b
}

func readSnapshot(b []byte) (*sn, error) {
	x := &rd{b: b}
	ly := x.u()
	if ly != layout && ly != 2 {
		return nil, ErrState
	}
	s := &sn{k: map[Cell]*sk{}, m: map[string]sm{}, f: map[string][3]float64{}, s: map[sb]sv{}, v: map[vk]vv{}, t: map[string]tk{}, pw: base.pw, bw: base.bw}
	for range x.n() {
		k, v := x.c(), &sk{}
		v.get(x)
		if x.e {
			return nil, ErrState
		}
		s.k[k] = v
	}
	for range x.n() {
		k, v := x.t(), sm{}
		x.a(&v.cc, &v.w5, &v.w6, &v.om, &v.cu, &v.bu, &v.th)
		v.tk = x.o()
		if x.e {
			return nil, ErrState
		}
		s.m[k] = v
	}
	for range x.n() {
		k, v := x.t(), [3]float64{}
		x.a(&v[0], &v[1], &v[2])
		if x.e {
			return nil, ErrState
		}
		s.f[k] = v
	}
	for range x.n() {
		k, v := sb{m: x.t(), t: int(x.u())}, sv{}
		x.a(&v.q, &v.h)
		if x.e {
			return nil, ErrState
		}
		s.s[k] = v
	}
	for range x.n() {
		k, v := vk{m: x.t(), k: x.t(), g: int(x.u())}, vv{}
		x.a(&v.v, &v.w)
		if x.e {
			return nil, ErrState
		}
		s.v[k] = v
	}
	s.l = x.f()
	if ly >= 3 {
		x.a(&s.pw, &s.bw)
		for range x.n() {
			k, v := x.t(), tk{}
			x.a(&v.c, &v.m)
			v.z, v.a = uint8(x.u()), x.i()
			if x.e || v.z > 2 {
				return nil, ErrState
			}
			s.t[k] = v
		}
	}
	if x.e || len(x.b) > 0 {
		return nil, ErrState
	}
	return s, nil
}

func (m *mx) put2(x *wr) {
	x.o(m.ok)
	if m.ok {
		x.a(m.n, m.o, m.t)
	}
}

func (m *mx) get2(x *rd) {
	if m.ok = x.o(); m.ok {
		x.a(&m.n, &m.o, &m.t)
	}
}

func (k *ck) fs() []*float64 {
	v := []*float64{&k.cn, &k.cd, &k.fa, &k.fb, &k.ba, &k.bb, &k.bf, &k.ha, &k.hb, &k.tt, &k.fc, &k.ff, &k.fh, &k.ft, &k.wn, &k.sn, &k.wd, &k.n, &k.ou, &k.on}
	for i := range k.z {
		v = append(v, &k.z[i])
	}
	return v
}

func (m *cm) fs() []*float64 {
	return []*float64{&m.cn, &m.cd, &m.wn, &m.sn, &m.wd, &m.om, &m.cu, &m.bu, &m.tm, &m.pc, &m.p5, &m.p6, &m.th}
}

func (m *cm) bs() []*bool { return []*bool{&m.ho, &m.hu, &m.hb, &m.ht, &m.hh} }

func (x *wr) p(v []*float64) {
	for _, f := range v {
		x.f(*f)
	}
}

func pick[K comparable, V any](m map[K]V, s int, f func(V) float64, o func(a, b K) int) []K {
	ks := slices.Collect(maps.Keys(m))
	if s > 0 {
		slices.SortFunc(ks, func(a, b K) int { return cmp.Or(cmp.Compare(f(m[b]), f(m[a])), o(a, b)) })
		ks = ks[:len(ks)>>s]
	}
	slices.SortFunc(ks, o)
	return ks
}

func (c *cc) head(x *wr, ks []Cell, s int) {
	ms := make(map[string]bool, len(c.m))
	for k := range c.m {
		ms[k] = s == 0
	}
	for _, k := range ks {
		ms[c.k[k].m] = true
	}
	maps.DeleteFunc(ms, func(k string, v bool) bool { return !v || c.m[k] == nil })
	x.u(layout)
	x.a(c.hn, c.hd)
	x.i(c.sw)
	x.i(c.dc)
	x.i(c.lp)
	x.a(c.pn, c.pd, c.bn, c.bd)
	c.r.put(x)
	x.n(len(ks))
	in := make(map[Cell]uint64, len(ks))
	for i, k := range ks {
		in[k] = uint64(i)
		v := c.k[k]
		x.c(k)
		x.p(v.fs())
		x.i(v.at)
		x.i(v.la)
		x.n(v.g)
		x.o(v.w)
		x.t(v.m)
		v.mx.put2(x)
		x.o(v.p != nil)
		if v.p != nil {
			e := *v.p == *v.sk()
			x.o(e)
			if !e {
				v.p.put(x)
			}
		}
	}
	x.n(len(ms))
	for _, k := range slices.Sorted(maps.Keys(ms)) {
		m := c.m[k]
		x.t(k)
		x.p(m.fs())
		for _, b := range m.bs() {
			x.o(*b)
		}
		wi := m.wi[max(0, len(m.wi)-256>>s):]
		x.n(len(wi))
		x.a(wi...)
		var id []uint64
		for _, j := range cells(m.ks) {
			if i, ok := in[j]; ok {
				id = append(id, i)
			}
		}
		x.n(len(id))
		for _, i := range id {
			x.u(i)
		}
		m.mx.put2(x)
	}
	x.n(len(c.f))
	for _, k := range slices.Sorted(maps.Keys(c.f)) {
		f := c.f[k]
		x.t(k)
		x.a(f.v[:]...)
		x.o(f.a)
		x.o(f.b)
		x.o(f.c)
	}
	by := func(m string) bool { return s > 0 && !ms[m] }
	sk := slices.DeleteFunc(slices.SortedFunc(maps.Keys(c.s), sb2), func(k sb) bool { return by(k.m) })
	x.n(len(sk))
	for _, k := range sk {
		x.t(k.m)
		x.n(k.t)
		x.a(c.s[k][0], c.s[k][1], c.ps[k].q, c.ps[k].h)
	}
	v1 := slices.DeleteFunc(slices.Sorted(maps.Keys(c.v1)), by)
	x.n(len(v1))
	for _, k := range v1 {
		x.t(k)
		x.a(c.v1[k].l, c.v1[k].z)
	}
	v2 := slices.DeleteFunc(slices.SortedFunc(maps.Keys(c.v2), sb2), func(k sb) bool { return by(k.m) })
	x.n(len(v2))
	for _, k := range v2 {
		x.t(k.m)
		x.n(k.t)
		x.a(c.v2[k].l, c.v2[k].z)
	}
	v3 := pick(c.v3, s, func(v *lz) float64 { return v.z }, vk2)
	x.n(len(v3))
	for _, k := range v3 {
		x.t(k.m)
		x.t(k.k)
		x.n(k.g)
		x.a(c.v3[k].l, c.v3[k].z)
		p, ok := c.pv[k]
		x.o(ok)
		if ok {
			x.a(p.v, p.w)
		}
	}
	dd := pick(c.d, s, (*dv).sum, dk2)
	x.n(len(dd))
	for _, k := range dd {
		d := c.d[k]
		x.t(k.g)
		x.t(k.m)
		for _, b := range d.b {
			x.o(b.w > 0)
			if b.w > 0 {
				x.a(b.w, b.n, b.o, b.t)
			}
		}
		for _, m := range d.i {
			x.n(len(m))
			for _, j := range slices.Sorted(maps.Keys(m)) {
				x.t(j)
				x.f(m[j])
			}
		}
	}
}

func (c *cc) MarshalState(limit int) ([]byte, error) {
	ks := cells(c.k)
	slices.SortStableFunc(ks, func(a, b Cell) int { return cmp.Compare(c.k[b].at, c.k[a].at) })
	x := &wr{}
	for s := 0; ; s++ {
		x = &wr{}
		c.head(x, ks[:len(ks)>>s], s)
		if len(x.b) < limit {
			break
		}
		if s > 24 {
			return nil, ErrState
		}
	}
	type it struct {
		at int64
		q  string
		e  *ek
	}
	is := make([]it, 0, len(c.q)+len(c.e))
	for k, v := range c.q {
		is = append(is, it{v.at, k, nil})
	}
	for k, v := range c.e {
		is = append(is, it{v.at, "", &k})
	}
	slices.SortFunc(is, func(a, b it) int {
		r := cmp.Or(cmp.Compare(b.at, a.at), cmp.Compare(a.q, b.q))
		if r == 0 && a.e != nil && b.e != nil {
			r = cmp.Or(cmp.Compare(a.e.s, b.e.s), cmp.Compare(a.e.m, b.e.m))
		}
		return r
	})
	for _, i := range is {
		n := len(x.b)
		if i.e == nil {
			v := c.q[i.q]
			x.u(1)
			x.r(i.q)
			x.t(v.k)
			x.t(v.p)
			x.i(v.at)
			x.n(len(v.v))
			for _, k := range v.v {
				x.t(k)
			}
		} else {
			v := c.e[*i.e]
			x.u(2)
			x.r(i.e.s)
			x.t(i.e.m)
			x.i(v.at)
			x.n(len(v.t))
			l := v.at
			for _, t := range v.t {
				x.i(t.at - l)
				l = t.at
				x.i(t.n)
				x.i(t.o)
				x.i(t.t)
				x.n(len(t.c))
				for _, k := range t.c {
					x.c(*k)
				}
			}
		}
		if len(x.b)+1 > limit {
			x.b = x.b[:n]
			break
		}
	}
	x.u(0)
	return x.b, nil
}

func (c *cc) UnmarshalState(b []byte) error {
	x := &rd{b: b}
	ly := x.u()
	if ly != layout && ly != 2 {
		return ErrState
	}
	n := newC()
	x.a(&n.hn, &n.hd)
	n.sw, n.dc, n.lp = x.i(), x.i(), x.i()
	if ly >= 3 {
		x.a(&n.pn, &n.pd, &n.bn, &n.bd)
		if !n.r.get(x) {
			return ErrState
		}
	}
	ks := make([]Cell, 0, 64)
	for range x.n() {
		k, v := x.c(), &ck{}
		x.a(v.fs()...)
		v.at, v.la, v.g, v.w, v.m = x.i(), x.i(), int(x.u()), x.o(), x.t()
		v.mx.get2(x)
		if x.o() {
			if x.o() {
				v.p = v.sk()
			} else {
				v.p = &sk{}
				v.p.get(x)
			}
		}
		if x.e {
			return ErrState
		}
		n.k[k] = v
		ks = append(ks, k)
	}
	for range x.n() {
		k, m := x.t(), &cm{ks: map[Cell]struct{}{}}
		x.a(m.fs()...)
		for _, b := range m.bs() {
			*b = x.o()
		}
		for range x.n() {
			m.wi = append(m.wi, x.f())
		}
		for range x.n() {
			i := x.u()
			if x.e || i >= uint64(len(ks)) {
				return ErrState
			}
			m.ks[ks[i]] = struct{}{}
		}
		m.mx.get2(x)
		if x.e || len(m.wi) > 256 {
			return ErrState
		}
		n.m[k] = m
	}
	for range x.n() {
		k, f := x.t(), &cf{}
		for i := range f.v {
			f.v[i] = x.f()
		}
		f.a, f.b, f.c = x.o(), x.o(), x.o()
		if x.e {
			return ErrState
		}
		n.f[k] = f
	}
	for range x.n() {
		k, v, p := sb{m: x.t(), t: int(x.u())}, &[2]float64{}, sv{}
		x.a(&v[0], &v[1], &p.q, &p.h)
		if x.e {
			return ErrState
		}
		n.s[k], n.ps[k] = v, p
	}
	for range x.n() {
		k, v := x.t(), &lz{}
		x.a(&v.l, &v.z)
		if x.e {
			return ErrState
		}
		n.v1[k] = v
	}
	for range x.n() {
		k, v := sb{m: x.t(), t: int(x.u())}, &lz{}
		x.a(&v.l, &v.z)
		if x.e {
			return ErrState
		}
		n.v2[k] = v
	}
	for range x.n() {
		k, v := vk{m: x.t(), k: x.t(), g: int(x.u())}, &lz{}
		x.a(&v.l, &v.z)
		if x.o() {
			p := vv{}
			x.a(&p.v, &p.w)
			n.pv[k] = p
		}
		if x.e {
			return ErrState
		}
		n.v3[k] = v
	}
	for range x.n() {
		k, d := dk{g: x.t(), m: x.t()}, &dv{}
		for i := range d.b {
			if b := &d.b[i]; x.o() {
				x.a(&b.w, &b.n, &b.o, &b.t)
			}
		}
		for i := range d.i {
			for range x.n() {
				if d.i[i] == nil {
					d.i[i] = map[string]float64{}
				}
				j := x.t()
				d.i[i][j] = x.f()
			}
		}
		if x.e {
			return ErrState
		}
		n.d[k] = d
	}
	for {
		switch x.u() {
		case 0:
			if x.e || len(x.b) > 0 {
				return ErrState
			}
			*c = *n
			return nil
		case 1:
			k, v := x.r(), &lv{}
			v.k, v.p, v.at = x.t(), x.t(), x.i()
			for range x.n() {
				v.v = append(v.v, x.t())
			}
			if x.e || len(v.v) > 8 {
				return ErrState
			}
			n.q[k] = v
		case 2:
			k, v := ek{s: x.r(), m: x.t()}, &ep{at: x.i()}
			l := v.at
			for range x.n() {
				t := et{at: l + x.i(), n: x.i(), o: x.i(), t: x.i()}
				l = t.at
				for range x.n() {
					t.c = append(t.c, n.id(x.c()))
				}
				if x.e || len(t.c) > 6 {
					return ErrState
				}
				v.t = append(v.t, t)
			}
			if x.e || len(v.t) > 28 {
				return ErrState
			}
			n.e[k] = v
		default:
			return ErrState
		}
	}
}

func (t *rt) put(x *wr) {
	ks := slices.Sorted(maps.Keys(t.v))
	if len(ks) > 8192 {
		slices.SortStableFunc(ks, func(a, b string) int { return cmp.Compare(t.v[b].a, t.v[a].a) })
		ks = ks[:8192]
		slices.Sort(ks)
	}
	x.n(len(ks))
	for _, k := range ks {
		v := t.v[k]
		x.t(k)
		x.a(v.c, v.m)
		x.n(int(v.z))
		x.i(v.a)
		x.n(v.j)
		l := t.k[k]
		x.n(len(l))
		for _, e := range l {
			x.t(e.n)
			x.f(e.r)
			x.i(e.at)
		}
	}
	in := make(map[string]bool, len(ks))
	for _, k := range ks {
		in[k] = true
	}
	ms := slices.Sorted(maps.Keys(t.m))
	x.n(len(ms))
	for _, m := range ms {
		x.t(m)
		x.f(t.s[m])
		x.o(t.s[m] != 0)
		x.f(t.j[m])
		var l []te
		for _, e := range t.m[m] {
			if in[e.n] {
				l = append(l, e)
			}
		}
		x.n(len(l))
		for _, e := range l {
			x.t(e.n)
			x.f(e.r)
		}
	}
}

func (t *rt) get(x *rd) bool {
	for range x.n() {
		k, v := x.t(), &tk{}
		x.a(&v.c, &v.m)
		v.z, v.a, v.j = uint8(x.u()), x.i(), x.n()
		var l []te
		for range x.n() {
			l = append(l, te{x.t(), x.f(), x.i()})
		}
		if x.e || v.z > 2 || len(l) > 16 {
			return false
		}
		t.v[k] = v
		if len(l) > 0 {
			t.k[k] = l
		}
	}
	for range x.n() {
		m, sc := x.t(), x.f()
		if x.o() {
			t.s[m] = sc
		}
		if j := x.f(); j != 0 {
			t.j[m] = j
		}
		var l []te
		for range x.n() {
			l = append(l, te{n: x.t(), r: x.f()})
		}
		if x.e || len(l) > 16 {
			return false
		}
		if len(l) > 0 {
			t.m[m] = l
		}
	}
	return !x.e
}
