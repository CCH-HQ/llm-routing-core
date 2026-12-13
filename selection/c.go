package selection

import (
	"cmp"
	"maps"
	"math"
	"slices"
)

type sk struct {
	cc, pf, pb, bf, ph, tt, fc, ff, fh, ft, w5, w6, n, ou, on float64
	z                                                         [5]float64
	g                                                         int
	w                                                         bool
}

type sm struct {
	cc, w5, w6, om, cu, bu, th float64
	tk                         bool
}

type sb struct {
	m string
	t int
}

type sv struct{ q, h float64 }

type vk struct {
	m, k string
	g    int
}

type vv struct{ v, w float64 }

type sn struct {
	k         map[Cell]*sk
	m         map[string]sm
	f         map[string][3]float64
	s         map[sb]sv
	v         map[vk]vv
	t         map[string]tk
	l, pw, bw float64
}

var base = newC().mk()

func (s *sn) mm(m string) sm {
	if v, ok := s.m[m]; ok {
		return v
	}
	return sm{cc: .78, w5: .14, w6: .02, om: 450, cu: .004 * uu, th: 30000}
}

func (s *sn) ff(f string) (float64, float64, float64) {
	if v, ok := s.f[f]; ok {
		return v[0], v[1], v[2]
	}
	v := cr(f)
	return v, v, .96
}

type ck struct {
	cn, cd, fa, fb, ba, bb, bf, ha, hb, tt, fc, ff, fh, ft, wn, sn, wd, n, ou, on float64
	z                                                                             [5]float64
	at, la                                                                        int64
	g                                                                             int
	w                                                                             bool
	m                                                                             string
	mx                                                                            mx
	p                                                                             *sk
}

type mx struct {
	n, o, t float64
	ok      bool
}

type cm struct {
	cn, cd, wn, sn, wd, om, cu, bu, tm, pc, p5, p6, th float64
	ho, hu, hb, ht, hh                                 bool
	wi                                                 []float64
	ks                                                 map[Cell]struct{}
	mx                                                 mx
}

type cf struct {
	v       [6]float64
	a, b, c bool
}

type lv struct {
	k, p string
	at   int64
	v    []string
}

type ek struct{ s, m string }

type et struct {
	at      int64
	n, o, t int64
	c       []*Cell
}

type ep struct {
	at int64
	t  []et
}

type lz struct{ l, z float64 }

type dk struct{ g, m string }

type db struct{ w, n, o, t float64 }

type dv struct {
	b [12]db
	i [4]map[string]float64
}

type cc struct {
	t      Topology
	k      map[Cell]*ck
	m      map[string]*cm
	f      map[string]*cf
	hn, hd float64
	pn, pd float64
	bn, bd float64
	r      *rt
	q      map[string]*lv
	e      map[ek]*ep
	s      map[sb]*[2]float64
	ps     map[sb]sv
	v1     map[string]*lz
	v2     map[sb]*lz
	v3     map[vk]*lz
	pv     map[vk]vv
	sw, dc int64
	ct     int64
	d      map[dk]*dv
	lp     int64
	in     map[Cell]*Cell
}

func newC() *cc {
	c := &cc{k: map[Cell]*ck{}, m: map[string]*cm{}, f: map[string]*cf{}, hn: 4, hd: 10, pn: 14 * .32, pd: 14, bn: 14 * .42, bd: 14, r: newR(), q: map[string]*lv{}, e: map[ek]*ep{}, s: map[sb]*[2]float64{}, ps: map[sb]sv{},
		v1: map[string]*lz{}, v2: map[sb]*lz{}, v3: map[vk]*lz{}, pv: map[vk]vv{}, sw: -1, dc: -1, d: map[dk]*dv{}, in: map[Cell]*Cell{}}
	for _, f := range []string{"anthropic", "google", "openai", "unknown"} {
		v := c.fam(f)
		r := cr(f)
		v.v[0], v.v[2] = 12*r, 10*min(.25, r*1.4)
		v.a, v.b, v.c = true, true, true
	}
	return c
}

func (c *cc) fam(f string) *cf {
	v := c.f[f]
	if v == nil {
		v = &cf{v: [6]float64{12 * .05, 12, 10 * .07, 10, 10 * .96, 10}}
		c.f[f] = v
	}
	return v
}

func (c *cc) mod(m string) *cm {
	v := c.m[m]
	if v == nil {
		v = &cm{cn: 2e6 * .78, cd: 2e6, wn: 2e6 * .14, sn: 2e6 * .02, wd: 2e6, om: 450, cu: .004 * uu, tm: 4800, pc: .78, p5: .14, p6: .02, th: 30000, ks: map[Cell]struct{}{}}
		c.m[m] = v
	}
	return v
}

func (m *cm) pub() {
	m.pc, m.p5, m.p6 = m.cn/max(m.cd, 1), m.wn/max(m.wd, 1), m.sn/max(m.wd, 1)
}

func (c *cc) mul(k Cell) float64 {
	v, ok := c.t.Cells[k]
	if !ok {
		return 1
	}
	return mv(v.Multiplier)
}

func (c *cc) cat(k Cell) float64 {
	v, ok := c.t.Cells[k]
	switch {
	case !ok:
		return 1
	case v.ZeroRate:
		return 0
	}
	return v.Multiplier
}

func (c *cc) rate(k Cell) float64 {
	if v := c.r.v[tid(k.KeyID, c.cat(k))]; v != nil {
		return mv(v.m)
	}
	return c.mul(k)
}

func nk(cc, pf, pb, bf, ph, tt, w5, w6, n float64) *ck {
	return &ck{cn: 400000 * cc, cd: 400000, fa: max(.2, 12*pf), fb: max(1, 12*(1-pf)), ba: 4 * pb, bb: 4 * (1 - pb), bf: bf, ha: max(.15, 12*ph), hb: max(1, 12*(1-ph)), tt: tt,
		fc: cc, ff: pf, fh: ph, ft: tt, wn: 200000 * w5, sn: 200000 * w6, wd: 200000, n: n, at: -1, z: [5]float64{.96, .01, .01, .01, .01}}
}

func (c *cc) get(k Cell, m string) *ck {
	d := c.mod(m)
	v := c.k[k]
	if v == nil {
		v = nk(d.pc, .03, .18, .30, .02, 4500, d.p5, d.p6, 0)
		c.k[k] = v
	}
	d.ks[k] = struct{}{}
	v.m, v.la = m, max(v.la, c.ct)
	return v
}

func (k *ck) sk() *sk {
	return &sk{
		cc: cl(k.cn/max(k.cd, 1), .01, .99), pf: cl(k.fa/max(k.fa+k.fb, 1e-6), .002, .95), pb: cl(k.ba/max(k.ba+k.bb, 1e-6), .02, .98), bf: k.bf,
		ph: cl(k.ha/max(k.ha+k.hb, 1e-6), .002, .95), tt: k.tt, fc: k.fc, ff: k.ff, fh: k.fh, ft: k.ft,
		w5: cl(k.wn/max(k.wd, 1), 0, .95), w6: cl(k.sn/max(k.wd, 1), 0, .95), n: k.n, w: k.w, z: k.z, g: k.g, ou: k.ou, on: k.on,
	}
}

func (c *cc) Initialize(in InitialInput) Publication {
	c.t = in.Topology
	us := slices.Clone(in.Usage)
	slices.SortStableFunc(us, func(a, b UsageRow) int {
		return cmp.Or(a.Start.Compare(b.Start), cmp.Compare(a.Model, b.Model), cmp.Compare(a.KeyID, b.KeyID), cmp.Compare(a.UpstreamModel, b.UpstreamModel))
	})
	type id struct {
		c Cell
		m string
	}
	ag := map[id]int{}
	var rs []UsageRow
	for _, u := range us {
		if u.KeyID == "" || u.Model == "" {
			continue
		}
		i, ok := ag[id{u.Cell, u.Model}]
		if !ok {
			i = len(rs)
			ag[id{u.Cell, u.Model}] = i
			rs = append(rs, UsageRow{Cell: u.Cell, Model: u.Model})
		}
		add(&rs[i], &u)
	}
	for i := range rs {
		r := &rs[i]
		m := c.mod(r.Model)
		if t := float64(r.CacheTheoretical); t > 0 {
			m.cn += min(float64(r.CacheEligibleRead), t)
			m.cd += t
		}
		if u := max(0, float64(r.CacheInput-r.CacheRead)); u > 0 {
			m.wn += min(float64(r.CacheWrite), u)
			m.wd += u
		}
		if r.Requests > 0 && r.SupplierUSD > 0 {
			p := r.SupplierUSD * uu / float64(r.Requests)
			m.cu, m.hu = .7*m.cu+.3*p, true
			p /= max(c.mul(r.Cell), 1e-4)
			if m.hb {
				p = .7*m.bu + .3*p
			}
			m.bu, m.hb = p, true
		}
		if r.TTFTCount > 0 && r.TTFTMillis > 0 {
			t := cl(r.TTFTMillis/float64(r.TTFTCount), 300, 180000)
			if m.ht {
				t = .7*m.tm + .3*t
			}
			m.tm, m.ht = t, true
		}
	}
	for i := range rs {
		m := c.mod(rs[i].Model)
		m.pub()
		m.th, m.hh = max(30000, 2*m.tm), true
	}
	cs := map[Cell]int{}
	var ks []UsageRow
	var tp []int64
	for i := range rs {
		r := &rs[i]
		c.mod(r.Model).ks[r.Cell] = struct{}{}
		j, ok := cs[r.Cell]
		if !ok {
			cs[r.Cell] = len(ks)
			ks, tp = append(ks, *r), append(tp, r.Requests)
			continue
		}
		if r.Requests > tp[j] {
			ks[j].Model, tp[j] = r.Model, r.Requests
		}
		add(&ks[j], r)
	}
	for i := range ks {
		r := &ks[i]
		m := c.mod(r.Model)
		t, e := float64(r.CacheTheoretical), float64(r.CacheEligibleRead)
		v := m.pc
		if t > 0 {
			v = (min(e, t) + 300000*m.pc) / (t + 300000)
		}
		v = cl(v, .02, .99)
		at := max(float64(r.Attempts), float64(r.Requests), 0)
		pf := cl((max(float64(r.Failures), 0)+.48)/(at+16), .003, .85)
		tt := 4800.
		if r.TTFTCount > 0 {
			tt = (r.TTFTMillis + 4*4800) / (float64(r.TTFTCount) + 4)
		}
		tt = cl(tt, 300, 60000)
		ph := .025
		if tt >= 15000 {
			ph = min(.35, .025+(tt-15000)/80000)
		}
		w5 := m.p5
		if u := max(0, float64(r.CacheInput-r.CacheRead)); u > 0 {
			w5 = cl((min(float64(r.CacheWrite), u)+400000*m.p5)/(u+400000), 0, .95)
		}
		k := nk(v, pf, .22, .35, ph, tt, w5, m.p6, at)
		k.w, k.m, k.la = true, r.Model, in.Now.UnixMilli()
		if t >= 20000 && min(e, t)/t >= .45 {
			k.g = 5
		}
		n := min(at, 100)
		k.fa, k.fb = max(.2, n*pf+.4), max(1, n*(1-pf)+12)
		n = min(t, 2500000)
		k.cn, k.cd = n*v+300000*m.pc, n+300000
		if r.Requests > 0 && r.SupplierUSD > 0 {
			k.ou, k.on = r.SupplierUSD*uu/float64(r.Requests), min(float64(r.Requests), 100)
		}
		if r.Requests > 0 && r.CacheInput > 0 {
			n := float64(r.Requests)
			k.mx = mx{n: float64(r.CacheInput) / n, o: 450, t: t / n, ok: true}
			if !m.mx.ok {
				m.mx = k.mx
			}
		}
		k.p = k.sk()
		c.k[r.Cell] = k
	}
	c.lp = in.Now.UnixMilli()
	c.bound()
	return c.view(&Snapshot{body: c.mk()})
}

func add(a, b *UsageRow) {
	a.Requests += b.Requests
	a.Attempts += b.Attempts
	a.Failures += b.Failures
	a.TTFTMillis += b.TTFTMillis
	a.TTFTCount += b.TTFTCount
	a.SupplierUSD += b.SupplierUSD
	a.CacheInput += b.CacheInput
	a.CacheRead += b.CacheRead
	a.CacheWrite += b.CacheWrite
	a.CacheTheoretical += b.CacheTheoretical
	a.CacheEligibleRead += b.CacheEligibleRead
}

func (c *cc) mk() *sn {
	s := &sn{k: make(map[Cell]*sk, len(c.k)), m: make(map[string]sm, len(c.m)), f: make(map[string][3]float64, len(c.f)), s: make(map[sb]sv, len(c.ps)), v: make(map[vk]vv, len(c.pv)), t: c.r.out(),
		l: cl(c.hn/max(c.hd, 1), .10, .80), pw: cl(c.pn/max(c.pd, 1), .06, .75), bw: cl(c.bn/max(c.bd, 1), .08, .80)}
	for k, v := range c.k {
		if v.p != nil {
			s.k[k] = v.p
		}
	}
	for k, m := range c.m {
		v := sm{cc: m.pc, w5: m.p5, w6: m.p6, om: 450, cu: .004 * uu, th: m.th, tk: m.hh}
		if m.ho {
			v.om = m.om
		}
		if m.hu {
			v.cu = m.cu
		}
		if m.hb {
			v.bu = m.bu
		}
		s.m[k] = v
	}
	for k, f := range c.f {
		v := [3]float64{cr(k), 0, .96}
		if f.a {
			v[0] = f.v[0] / max(f.v[1], 1)
		}
		v[1] = v[0]
		if f.b {
			v[1] = f.v[2] / max(f.v[3], 1)
		}
		if f.c {
			v[2] = f.v[4] / max(f.v[5], 1)
		}
		s.f[k] = v
	}
	for k, v := range c.ps {
		s.s[k] = v
	}
	for k, v := range c.pv {
		s.v[k] = v
	}
	return s
}

func (c *cc) Publish(in PublishInput) Publication {
	c.t = in.Topology
	now := in.Now.UnixMilli()
	if len(in.Outcomes) == 0 {
		s := in.Previous
		if s != nil {
			if _, ok := s.body.(*sn); !ok {
				s = nil
			}
		}
		if s == nil {
			s = &Snapshot{body: c.mk()}
		}
		return c.view(s)
	}
	c.age(now)
	dk, dm := map[Cell]struct{}{}, map[string]struct{}{}
	for i := range in.Outcomes {
		c.one(&in.Outcomes[i], dk, dm)
	}
	for n := range dm {
		m := c.mod(n)
		m.pub()
		var v []float64
		for k := range m.ks {
			if s := c.k[k]; s != nil && s.n >= 2 && s.z[0] >= .60 {
				v = append(v, s.tt)
			}
		}
		t := m.tm
		if len(v) > 0 {
			slices.Sort(v)
			t = v[(len(v)-1)/2]
		}
		p := 2 * t
		if len(m.wi) >= 10 {
			v = append(v[:0], m.wi...)
			slices.Sort(v)
			p = v[int(.90*float64(len(v)-1))]
		}
		m.th, m.hh = max(30000, 2*t, 1.35*min(p, max(25000, 2.5*t))), true
	}
	if c.sw < 0 || now-c.sw >= 300000 {
		c.sw = now
		c.sweep(now)
	}
	c.fade(now)
	for k := range dk {
		if v := c.k[k]; v != nil {
			v.p = v.sk()
		}
	}
	c.bound()
	return c.view(&Snapshot{body: c.mk()})
}

func (c *cc) one(o *Outcome, dk map[Cell]struct{}, dm map[string]struct{}) {
	mi, kn := c.t.Models[o.Model]
	fam := fm(mi.Family)
	nt := kn && (mi.Price == nil || mi.Price.Input <= 0 && mi.Price.Output <= 0)
	m := c.mod(o.Model)
	pk, dl := o.Primary, o.Delivered
	dv := dl.KeyID != ""
	ts := o.StartedAt.UnixMilli()
	c.ct = ts
	tt := float64(o.PrimaryTTFT) / 1e6
	du, fu, lu := o.DeliveredUSD*uu, o.PrimaryFailureUSD*uu, o.RaceLostUSD*uu
	fl, bl := o.PrimaryFailed, o.PrimaryFailed && fu > 0
	dm[o.Model] = struct{}{}
	c.note(o, m)
	if o.OutputTokens > 0 {
		m.om, m.ho = .96*m.om+.04*float64(o.OutputTokens), true
	}
	if du > 0 {
		m.cu, m.hu = .96*m.cu+.04*du, true
		if dv {
			if u := c.rate(dl); u > 1e-5 && u < 1e9 {
				v := du / u
				if m.hb {
					v = .94*m.bu + .06*v
				}
				m.bu, m.hb = v, true
			}
			k := c.get(dl, o.Model)
			if k.on < 1 {
				k.ou = du
			} else {
				k.ou = .90*k.ou + .10*du
			}
			k.on = min(1000, k.on+1)
			k.mx.put(o)
		}
	}
	if !fl && tt > 0 {
		k := c.k[pk]
		if (k == nil || k.z[0] >= .70) && (!o.Raced || nt || m.tm > 15000) {
			if m.ht {
				m.tm = .96*m.tm + .04*tt
			} else {
				m.tm, m.ht = tt, true
			}
			if len(m.wi) >= 256 {
				copy(m.wi, m.wi[1:])
				m.wi = m.wi[:255]
			}
			m.wi = append(m.wi, tt)
		}
	}
	if o.Raced && du > 0 && lu > 0 {
		c.hn, c.hd = .98*c.hn+cl(lu/du, .08, .85), .98*c.hd+1
		a := c.rate(pk)
		b := a
		if len(o.Chain) >= 2 {
			b = c.rate(o.Chain[1])
		}
		if dv && dl != pk {
			f := du
			if a > 1e-5 {
				f = du * (a / max(b, 1e-5))
			}
			c.bn, c.bd = .985*c.bn+cl(lu/max(f, 1e4), .06, .85), .985*c.bd+1
		} else {
			f := du
			if b > 1e-5 {
				f = du * (b / max(a, 1e-5))
			}
			c.pn, c.pd = .985*c.pn+cl(lu/max(f, 1e4), .05, .80), .985*c.pd+1
		}
	}
	if fl {
		f, ok := bf(o)
		for _, v := range f {
			k := c.get(v, o.Model)
			dk[v] = struct{}{}
			k.n++
			k.fa, k.fb = .995*k.fa+1, .995*k.fb
			k.ff = .80*k.ff + .20
		}
		if ok && dl != pk {
			k := c.get(dl, o.Model)
			dk[dl] = struct{}{}
			k.n++
			k.fa, k.fb = .995*k.fa, .995*k.fb+1
			k.ff *= .80
		}
	}
	k := c.get(pk, o.Model)
	dk[pk] = struct{}{}
	dt := int64(60000)
	if k.at >= 0 {
		dt = ts - k.at
	}
	k.at = ts
	k.n++
	wm, oc := false, -1.
	if o.SessionID != "" && dv {
		pv := c.t.Cells[dl].ProviderID
		l := c.q[o.SessionID]
		if o.TheoreticalTokens >= 1000 && l != nil {
			r := min(1, float64(o.CacheReadTokens)/float64(o.TheoreticalTokens))
			gp := max(0, float64(ts-l.at)*1e-3)
			f := c.fam(fam)
			switch {
			case dl.KeyID == l.k:
				if dl == pk && gp < 180 {
					wm, oc = true, r
				}
				d := c.get(dl, o.Model)
				dk[dl] = struct{}{}
				if gp < 120 {
					if r >= .42 {
						d.g++
					}
					d.fc = .72*d.fc + .28*r
					if w := d.z[0]; w >= .45 {
						t := min(float64(o.TheoreticalTokens), 250000) * w
						d.cn, d.cd = .996*d.cn+t*r, .996*d.cd+t
						m.cn += t * r * .25
						m.cd += t * .25
					}
				}
			case slices.Contains(l.v, dl.KeyID):
				f.v[4], f.v[5], f.c = .99*f.v[4]+r, .99*f.v[5]+1, true
			case pv != "" && pv == l.p:
				f.v[2], f.v[3], f.b = .99*f.v[2]+r, .99*f.v[3]+1, true
			default:
				f.v[0], f.v[1], f.a = .99*f.v[0]+r, .99*f.v[1]+1, true
			}
		}
		if l == nil {
			l = &lv{}
			c.q[o.SessionID] = l
		}
		l.k, l.at, l.p = dl.KeyID, ts, pv
		if len(l.v) < 8 && !slices.Contains(l.v, dl.KeyID) {
			l.v = append(l.v, dl.KeyID)
		}
	}
	if dv && o.InputTokens > 0 && fam == "anthropic" {
		if u := max(0, float64(o.InputTokens-o.CacheReadTokens)); u > 0 {
			d := c.get(dl, o.Model)
			w := min(float64(o.CacheWriteTokens), u)
			d.wn, d.wd = .995*d.wn+w, .995*d.wd+u
			m.wn += w * .2
			m.wd += u * .2
		}
	}
	if v, ok, y := obs(o, mi, du); y {
		x := c.cat(dl)
		c.r.see(tid(dl.KeyID, x), o.Model, ts, v, ok, x)
	}
	k.turn(dt, wm, oc, fl, bl, o.Raced, tt, m.th)
	k.ff = .80*k.ff + .20*b2(fl)
	if !fl {
		k.fh = .80*k.fh + .20*b2(o.Raced)
		if tt > 0 {
			k.ft = .80*k.ft + .20*tt
		}
	}
	w := k.z[0]
	if w >= .30 {
		if fl {
			k.fa, k.fb = .995*k.fa+w, .995*k.fb
			k.ba, k.bb = .95*k.ba+b2(bl), .95*k.bb+b2(!bl)
			if bl && du > 0 {
				k.bf = .85*k.bf + .15*cl(fu/du, .05, 1.5)
			}
		} else {
			k.fa, k.fb = .995*k.fa, .995*k.fb+w
			k.ha, k.hb = .995*k.ha+w*b2(o.Raced), .995*k.hb+w*b2(!o.Raced)
			if tt > 0 && (!o.Raced || nt || m.tm > 15000) {
				if k.n <= 2 {
					k.tt = tt
				} else {
					k.tt = .94*k.tt + .06*tt
				}
			}
		}
	} else if bl {
		k.ba = .94*k.ba + 1
		if du > 0 {
			k.bf = .80*k.bf + .20*cl(fu/du, .05, 1.5)
		}
	}
	if o.SessionID == "" {
		return
	}
	id := ek{o.SessionID, o.Model}
	e := c.e[id]
	if e == nil {
		e = &ep{}
		c.e[id] = e
	} else if ts-e.at > 3600000 {
		c.ds(o.Model, e.t)
		e.t = nil
	}
	if len(e.t) < 28 {
		t := et{at: ts, n: o.InputTokens, o: o.OutputTokens, t: o.TheoreticalTokens, c: make([]*Cell, 0, min(6, len(o.Chain)))}
		for _, v := range o.Chain[:min(6, len(o.Chain))] {
			t.c = append(t.c, c.id(v))
		}
		e.t = append(e.t, t)
	}
	e.at = ts
}

func (c *cc) id(v Cell) *Cell {
	p := c.in[v]
	if p == nil {
		p = &v
		c.in[v] = p
	}
	return p
}

func (m *mx) put(o *Outcome) {
	n, u, t := float64(o.InputTokens), float64(o.OutputTokens), float64(o.TheoreticalTokens)
	if n+u <= 0 {
		return
	}
	if !m.ok {
		*m = mx{n, u, t, true}
		return
	}
	m.n, m.o, m.t = .98*m.n+.02*n, .98*m.o+.02*u, .98*m.t+.02*t
}

func (k *ck) turn(dt int64, wm bool, oc float64, fl, bl, rc bool, tt, th float64) {
	z := k.z
	r := min(.35, max(0, float64(dt)*1e-3)/180)
	p := [5]float64{max(.02, z[0]*.97+(1-z[0])*(.04+r))}
	y := max(0, .96-r)
	for i, a := range [...]float64{.008, .008, .008, .006} {
		p[i+1] = max(.005, z[i+1]*y+z[0]*a)
	}
	v := 1 / (p[0] + p[1] + p[2] + p[3] + p[4])
	for i := range p {
		p[i] *= v
	}
	sc := cl(k.cn/max(k.cd, 1), .10, .98)
	sf := cl(k.fa/max(k.fa+k.fb, 1e-6), .01, .85)
	sh := cl(k.ha/max(k.ha+k.hb, 1e-6), .01, .85)
	pb, pq := min(.92, max(.40, sf+.28)), min(.85, max(.24, sf+.20))
	var l [5]float64
	if fl {
		a, b := .75, 1.45
		if bl {
			a, b = 1.7, .55
		}
		l = [5]float64{sf, sf, min(.85, sf+.05), pb * a, pq * b}
	} else {
		a := 1 - sf
		l = [5]float64{a, a, a, 1 - pb, 1 - pq}
		hs, hq := min(.95, max(.65, sh+.45)), min(.85, max(.25, sh+.20))
		var h [5]float64
		if tt > .9333*th || rc && th <= 30500 {
			a = max(.02, sh)
			h = [5]float64{a, a, hs, max(.03, a), hq}
		} else {
			a = 1 - sh
			h = [5]float64{a, a, 1 - hs, a, 1 - hq}
		}
		for i := range l {
			l[i] *= h[i]
		}
	}
	if wm && oc >= 0 && k.g >= 3 && sc >= .40 {
		h := [5]float64{1, 1, 1, 1, 1}
		if oc < min(.20, .38*sc) {
			h = [5]float64{.08, .88, .15, .15, .20}
		} else if oc >= max(.42, .60*sc) {
			h = [5]float64{.90, .05, .70, .70, .70}
		}
		for i := range l {
			l[i] *= h[i]
		}
	}
	for i := range p {
		p[i] *= l[i]
	}
	if s := p[0] + p[1] + p[2] + p[3] + p[4]; s > 1e-18 {
		v = 1 / s
		for i := range p {
			p[i] = max(.002, p[i]*v)
		}
		v = 1 / (p[0] + p[1] + p[2] + p[3] + p[4])
		for i := range p {
			k.z[i] = p[i] * v
		}
	}
}

func (c *cc) ds(n string, t []et) {
	h := len(t)
	mi, kn := c.t.Models[n]
	if h == 0 || !kn || mi.Price == nil || mi.Price.Input <= 0 && mi.Price.Output <= 0 {
		return
	}
	for i := range t {
		b := sb{n, tb(i + 1)}
		v := c.s[b]
		if v == nil {
			v = &[2]float64{6.5, 10}
			c.s[b] = v
		}
		v[1]++
		if i+1 < h {
			v[0]++
		}
		q := cl(v[0]/max(v[1], 1), .05, .96)
		l := lb(q, min(v[1], 200))
		c.ps[b] = sv{q, min(5, l/max(1-l, .08))}
	}
	if h < 2 {
		return
	}
	fam := fm(mi.Family)
	f := c.fam(fam)
	f.a = true
	cr, hl, m := f.v[0]/max(f.v[1], 1), c.hn/max(c.hd, 1), c.mod(n)
	p, an := pq(mi.Price, ""), mi.Family == "anthropic"
	zz := func(x int64) float64 { return max(.0001, float64(x)*p.a/(1e6*uu)) }
	lf := func(m map[vk]*lz, k vk) *lz {
		v := m[k]
		if v == nil {
			v = &lz{}
			m[k] = v
		}
		return v
	}
	u1 := c.v1[n]
	if u1 == nil {
		u1 = &lz{}
		c.v1[n] = u1
	}
	u2 := func(g int) *lz {
		v := c.v2[sb{n, g}]
		if v == nil {
			v = &lz{}
			c.v2[sb{n, g}] = v
		}
		return v
	}
	zl := zz(t[h-1].n)
	u1.z += zl
	u2(1).z += zl
	for _, j := range t[h-1].c {
		lf(c.v3, vk{n, j.KeyID, 1}).z += zl
	}
	nx, wv := map[Cell]float64{}, map[Cell]float64{}
	for i := h - 2; i >= 0; i-- {
		a, b := &t[i], &t[i+1]
		if len(b.c) == 0 {
			clear(nx)
			continue
		}
		g := gb(max(0, float64(b.at-a.at)*1e-3))
		in, on := float64(b.n), float64(b.o)
		tn := float64(b.t)
		if b.t <= 0 {
			tn = min(in, float64(a.n))
		}
		ts := tq(mi.Rules, in, on)
		clear(wv)
		v1, v2 := 1e30, 1e30
		var bb *Cell
		for _, j := range b.c {
			mu := c.mul(*j)
			cc, pf, pb, ph, w5, w6, s := m.pc, .03, .22, .02, m.p5, m.p6, fv(fam, g)
			if k := c.k[*j]; k != nil {
				cc, pf, pb, ph = k.cn/max(k.cd, 1), k.fa/max(k.fa+k.fb, 1e-6), k.ba/max(k.ba+k.bb, 1e-6), k.ha/max(k.ha+k.hb, 1e-6)
				w5, w6 = k.wn/max(k.wd, 1), k.sn/max(k.wd, 1)
				if k.p != nil {
					s = 1
				}
			}
			r := (1 + pf*pb*.35 + ph*hl) / uu
			x := fp(in, on, tn, &p, an, mu, ts, min(cc, cr), false, false, w5, w6, 1, 0) * r
			y := fp(in, on, tn, &p, an, mu, ts, max(cr, cc*s), s >= .25, false, w5, w6, 1, 0) * r
			x -= nx[*j]
			wv[*j] = y - nx[*j]
			if x < v1 {
				v1, v2, bb = x, v1, j
			} else if x < v2 {
				v2 = x
			}
		}
		z, q := zz(a.n), 0
		if i > 0 {
			q = 1
		}
		clear(nx)
		sl, nl := 0., 0
		for _, j := range a.c {
			l := 0.
			if w, ok := wv[*j]; ok {
				o := v1
				if bb != nil && *j == *bb {
					o = v2
				}
				l = v1 - min(w, o)
			}
			l = max(min(l, z*2), -z)
			nx[*j] = l
			d := lf(c.v3, vk{n, j.KeyID, q})
			d.l += l
			d.z += z
			sl += l
			nl++
		}
		if nl > 0 {
			l := sl / float64(nl)
			u1.l += l
			u1.z += z
			d := u2(q)
			d.l += l
			d.z += z
		}
	}
}

func (c *cc) fade(now int64) {
	n := int64(1)
	if c.dc < 0 {
		c.dc = now - 600000
	} else {
		n = (now - c.dc) / 600000
	}
	if n < 1 {
		return
	}
	c.dc += n * 600000
	f := math.Pow(.9988, float64(n))
	for _, v := range c.v1 {
		v.l, v.z = v.l*f, v.z*f
	}
	for _, v := range c.v2 {
		v.l, v.z = v.l*f, v.z*f
	}
	for _, v := range c.v3 {
		v.l, v.z = v.l*f, v.z*f
	}
}

func (c *cc) prune(now int64) {
	if len(c.t.Cells) == 0 {
		return
	}
	up := make(map[string]bool, len(c.k))
	n := len(c.k)
	for k, v := range c.k {
		if _, ok := c.t.Cells[k]; !ok && now-v.la >= 259200000 {
			delete(c.k, k)
			continue
		}
		up[k.KeyID] = true
	}
	if len(c.k) < n {
		for _, m := range c.m {
			maps.DeleteFunc(m.ks, func(k Cell, _ struct{}) bool { return c.k[k] == nil })
		}
	}
	no := map[string]bool{}
	for k := range c.v3 {
		if !up[k.k] {
			no[k.k] = true
		}
	}
	for k := range c.t.Cells {
		if len(no) == 0 {
			break
		}
		delete(no, k.KeyID)
	}
	if len(no) > 0 {
		maps.DeleteFunc(c.v3, func(k vk, _ *lz) bool { return no[k.k] })
		maps.DeleteFunc(c.pv, func(k vk, _ vv) bool { return no[k.k] })
	}
	for k, m := range c.m {
		if _, ok := c.t.Models[k]; ok || len(m.ks) > 0 {
			continue
		}
		delete(c.m, k)
		delete(c.v1, k)
		by := func(b sb) bool { return b.m == k }
		maps.DeleteFunc(c.v2, func(b sb, _ *lz) bool { return by(b) })
		maps.DeleteFunc(c.s, func(b sb, _ *[2]float64) bool { return by(b) })
		maps.DeleteFunc(c.ps, func(b sb, _ sv) bool { return by(b) })
	}
}

func (c *cc) sweep(now int64) {
	var cs []ek
	for k, e := range c.e {
		if e.at <= now-3600000 {
			cs = append(cs, k)
		}
	}
	c.shut(cs, len(cs))
	if len(cs) > 0 {
		c.table()
	}
	if len(c.q) > 8000 {
		for k, l := range c.q {
			if l.at < now-7200000 {
				delete(c.q, k)
			}
		}
	}
	clear(c.in)
	c.prune(now)
	ks := make(map[string]bool, len(c.t.Cells))
	for k := range c.t.Cells {
		ks[tid(k.KeyID, c.cat(k))] = true
	}
	c.r.keep(ks)
}

func (c *cc) shut(cs []ek, n int) {
	slices.SortFunc(cs, func(a, b ek) int {
		return cmp.Or(cmp.Compare(c.e[a].at, c.e[b].at), cmp.Compare(a.s, b.s), cmp.Compare(a.m, b.m))
	})
	for _, k := range cs[:n] {
		c.ds(k.m, c.e[k].t)
		delete(c.e, k)
	}
}

func (c *cc) table() {
	p1, p2 := make(map[string]float64, len(c.v1)), make(map[sb]float64, len(c.v2))
	for k, v := range c.v1 {
		if v.z > 0 {
			p1[k] = v.l / (v.z + 2)
		}
	}
	for k, v := range c.v2 {
		p2[k] = (v.l + 2*p1[k.m]) / (v.z + 2)
	}
	c.pv = make(map[vk]vv, len(c.v3))
	for k, v := range c.v3 {
		d, ok := p2[sb{k.m, k.g}]
		if !ok {
			d = p1[k.m]
		}
		c.pv[k] = vv{(v.l + 2*d) / (v.z + 2), v.z}
	}
}

func (c *cc) bound() {
	if n := len(c.e) - 20000; n > 0 {
		c.shut(slices.Collect(maps.Keys(c.e)), n)
	}
	old(c.q, 50000, func(l *lv) float64 { return float64(l.at) }, cmp.Compare[string])
	for _, k := range old(c.k, 50000, func(k *ck) float64 { return float64(k.at) }, cc2) {
		for _, m := range c.m {
			delete(m.ks, k)
		}
	}
	for _, k := range old(c.v3, 100000, func(v *lz) float64 { return v.z }, vk2) {
		delete(c.pv, k)
	}
	old(c.d, 20000, (*dv).sum, dk2)
}

func (d *dv) sum() float64 {
	s := 0.
	for _, b := range d.b {
		s += b.w
	}
	return s
}

func old[K comparable, V any](m map[K]V, n int, f func(V) float64, o func(a, b K) int) []K {
	if len(m) <= n {
		return nil
	}
	ks := slices.Collect(maps.Keys(m))
	slices.SortFunc(ks, func(a, b K) int { return cmp.Or(cmp.Compare(f(m[a]), f(m[b])), o(a, b)) })
	ks = ks[:len(ks)-n]
	for _, k := range ks {
		delete(m, k)
	}
	return ks
}

func (c *cc) age(now int64) {
	f := math.Exp(-float64(max(0, now-c.lp)) / 3.6e6)
	c.lp = now
	for k, d := range c.d {
		for i := range d.b {
			b := &d.b[i]
			b.w, b.n, b.o, b.t = b.w*f, b.n*f, b.o*f, b.t*f
		}
		for _, m := range d.i {
			for j, v := range m {
				if v *= f; v < .01 {
					delete(m, j)
				} else {
					m[j] = v
				}
			}
		}
		if d.sum() < 1e-3 {
			delete(c.d, k)
		}
	}
	for i := range c.t.Groups {
		g := &c.t.Groups[i]
		d := c.d[dk{g.ID, g.Model}]
		if d == nil || len(d.i[0])+len(d.i[1])+len(d.i[2])+len(d.i[3]) == 0 {
			continue
		}
		in := make(map[string]bool, len(g.Members))
		for _, v := range g.Members {
			in[v.KeyID] = true
		}
		for _, m := range d.i {
			maps.DeleteFunc(m, func(k string, _ float64) bool { return !in[k] })
		}
	}
}
