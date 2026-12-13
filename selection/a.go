package selection

import (
	"cmp"
	"math"
	"strings"
)

const uu = 1e10

type pz struct{ a, b, c, d, e, g float64 }

func pq(p *Price, s string) pz {
	if p == nil {
		return pz{}
	}
	o, r := nn(p.Output)*uu, nn(p.Reasoning)*uu
	switch {
	case r <= 0 || r == o:
	case o <= 0:
		o = r
	default:
		h := .50
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "", "none", "off", "0":
			h = 0
		case "low":
			h = .35
		case "medium":
			h = .60
		case "high":
			h = .78
		case "xhigh", "max", "very_high", "persistent":
			// persistent is OpenAI persistent reasoning: it reasons until its deadline, so it weighs like max.
			h = .85
		}
		if h > 0 {
			o = (1-h)*o + h*r
		}
	}
	return pz{nn(p.Input) * uu, o, nn(p.CacheRead) * uu, nn(p.CacheWrite5m) * uu, nn(p.CacheWrite1h) * uu, nn(p.PerUnit) * uu}
}

func nn(v float64) float64 {
	if v > 0 && v < 1e9 {
		return v
	}
	return 0
}

func mv(v float64) float64 {
	if v < 1e9 && !math.IsInf(v, -1) {
		return max(1e-6, v)
	}
	return 1e9
}

func fm(s string) string { return cmp.Or(s, "unknown") }

func (p *pz) z() bool { return p.a <= 0 && p.b <= 0 }

func fp(n, o, t float64, p *pz, an bool, m, ts, ec float64, wm, h1 bool, w5, w6, un, fb float64) float64 {
	q := p.g * un * m
	if p.z() {
		if q > 0 {
			return q
		}
		if fb > 0 {
			return fb * max(un, 1e-6) * m
		}
		return 0
	}
	r := 0.
	if t > 0 {
		r = min(n, t*ec)
	}
	var c5, c1 float64
	if an {
		c5, c1 = ws(n, t, r, max(0, n-t), w5, w6, wm, h1)
	}
	u := max(0, n-r-c5-c1)
	return (u*p.a+r*p.c+c5*p.d+c1*p.e+o*p.b)*((ts*m)*1e-6) + q
}

func ws(n, t, r, x, w5, w6 float64, wm, h1 bool) (float64, float64) {
	ms, rm := max(0, t-r), max(0, n-r)
	a, b := w5, w6
	if h1 {
		a, b = w6, w5
	}
	if wm && a < .04 {
		a = .04
	}
	u := min(ms+x*a, rm)
	v := min(x*b, rm-u)
	if h1 {
		return v, u
	}
	return u, v
}

func cl(v, a, b float64) float64 { return max(a, min(v, b)) }

func tq(rs []PriceRule, n, o float64) float64 {
	f, k, ok := 1., 0, false
	for i := range rs {
		r := &rs[i]
		if ok && r.Order >= k || r.InputOver != nil && n <= *r.InputOver || r.InputUpTo != nil && n > *r.InputUpTo ||
			r.OutputOver != nil && o <= *r.OutputOver || r.OutputUpTo != nil && o > *r.OutputUpTo {
			continue
		}
		a := r.Input
		if a == 0 {
			a = 1
		}
		d := func(v, w float64) float64 {
			if v == 0 {
				return w
			}
			return v
		}
		w5 := d(r.CacheWrite5m, a)
		v := cl(a, .5, 5)
		if v == 1 && cl(d(r.Output, a), .5, 5) == 1 && cl(d(r.CacheRead, a), .5, 5) == 1 && cl(w5, .5, 5) == 1 && cl(d(r.CacheWrite1h, w5), .5, 5) == 1 {
			continue
		}
		f, k, ok = v, r.Order, true
	}
	return f
}

func gb(s float64) int {
	for i, v := range [...]float64{30, 60, 120, 180, 240, 300, 360, 480, 600, 900, 1800, 3600} {
		if s < v {
			return i
		}
	}
	return 12
}

func tb(t int) int {
	switch {
	case t <= 1:
		return 1
	case t <= 2:
		return 2
	case t <= 5:
		return 3
	case t <= 12:
		return 4
	}
	return 5
}

func lb(p, n float64) float64 {
	if n <= 1e-9 {
		return max(0, p*.7)
	}
	r := math.Sqrt(max(0, (p*(1-p)+1/(4*n))/n))
	return cl((p+1/(2*n)-r)/(1+1/n), 0, 1)
}

func fv(s string, i int) float64 {
	switch s {
	case "anthropic":
		return [...]float64{1, .99, .97, .94, .89, .78, .45, .20, .12, .08, .04, .02, .01}[i]
	case "openai":
		return [...]float64{1, .98, .95, .92, .88, .84, .80, .75, .70, .62, .48, .30, .15}[i]
	case "google":
		return [...]float64{1, .97, .93, .88, .82, .72, .55, .38, .25, .15, .07, .03, .01}[i]
	}
	if i == 0 {
		return 1
	}
	return 1 / (1 + math.Pow([...]float64{10, 45, 90, 150, 210, 270, 330, 420, 540, 750, 1350, 2700, 4800}[i]/1200, 1.35))
}

func cr(s string) float64 {
	switch s {
	case "anthropic", "google":
		return .005
	case "openai":
		return .16
	}
	return .05
}
