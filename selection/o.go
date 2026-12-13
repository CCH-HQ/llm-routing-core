package selection

import (
	"math"
	"math/bits"
	"slices"
)

func fresh0() CellState {
	return CellState{FailureRate: .03, FailureCostRatio: .06, SlowRate: .02, TTFTMillis: 4800, CacheRate: .78, BaseCache: .76, BaseFailure: .035, BaseSlow: .025, Weights: [5]float64{.96, .01, .01, .01, .01}, CheckDelay: 25000}
}

type ox struct {
	e []CellEntry
	t []bool
}

func (x *ox) get(c Cell) *CellState {
	i := 0
	for i < len(x.e) && x.e[i].Cell != c {
		i++
	}
	if i == len(x.e) {
		x.e = append(x.e, CellEntry{Cell: c})
		x.t = append(x.t, false)
	}
	if !x.t[i] && x.e[i].State.Version == 0 {
		x.e[i].State = fresh0()
	}
	fx(&x.e[i].State)
	x.t[i] = true
	return &x.e[i].State
}

func fx(s *CellState) {
	if s.Alarm < 0 || s.Alarm > 3 {
		s.Alarm = 0
	}
	if s.TrialResult < -1 || s.TrialResult > 1 {
		s.TrialResult = 0
	}
}

func b2(v bool) float64 {
	if v {
		return 1
	}
	return 0
}

func bt(s *CellState, v bool) {
	s.FailureBits = (s.FailureBits<<1 | uint8(b2(v))) & 0x3f
}

var (
	yb  = math.Log(.64 / .038)
	yg  = math.Log(.36 / .962)
	l19 = math.Log(19)
)

func vl(s *CellState, o *Outcome, th, tt float64) float64 {
	if !o.PrimaryFailed && tt <= th && (!o.Raced || th > 30500) {
		return yg
	}
	if o.PrimaryFailureUSD > 0 || s.FailureStreak >= 4 {
		return yb
	}
	m := 1.
	if i := slices.Index(o.Chain, o.Primary); i >= 0 && i < len(o.Rates) {
		m = mv(o.Rates[i])
	}
	b := m
	for i := 1; i < min(3, len(o.Chain)); i++ {
		if i < len(o.Rates) {
			b = max(b, mv(o.Rates[i]))
		}
	}
	p := m / max(b, 1e-4)
	if o.PrimaryFailed {
		f := max(tt, float64(o.PrimaryElapsed)/1e6) / max(th, 1000)
		return min(1, p+f*f) * yb
	}
	return min(1, .5*(1+p)) * yb
}

func tr(s *CellState, v float64, now int64) {
	s.TrialCount++
	s.TrialSum += v
	if s.TrialCount >= 3 {
		if s.TrialSum >= l19 {
			s.TrialResult, s.TrialAt = -1, now
		} else if s.TrialSum <= -l19 {
			s.TrialResult = 1
		}
	}
}

func rc(s *CellState, now int64) {
	s.Alarm, s.CleanStreak = 0, 0
	s.Weights = [5]float64{.96, .01, .01, .01, .01}
	s.TrustedUntil = now + 2400000
}

func rs0(s *CellState) {
	s.FailureStreak, s.SlowStreak, s.FailureBits = 0, 0, 0
	s.FailureRate, s.SlowRate = min(s.BaseFailure, .03), min(s.BaseSlow, .03)
}

func al(s *CellState, k int, now int64, w [5]float64) {
	s.Alarm, s.AlarmAt, s.CheckedAt, s.CheckDelay, s.CleanStreak, s.Weights = k, now, now, 25000, 0, w
}

func bf(o *Outcome) ([]Cell, bool) {
	dv := o.Delivered.KeyID != ""
	if len(o.Attempted) == 0 {
		ch := o.Chain[min(1, len(o.Chain)):min(4, len(o.Chain))]
		for i, v := range ch {
			if dv && v == o.Delivered {
				return ch[:i], true
			}
		}
		return ch, false
	}
	at := o.Attempted
	if i := slices.Index(at, o.Primary); i >= 0 {
		at = at[i+1:]
	}
	var f []Cell
	for _, v := range at[:min(3, len(at))] {
		if v.KeyID == "" || v == o.Primary || slices.Contains(f, v) {
			continue
		}
		if dv && v == o.Delivered {
			return f, true
		}
		f = append(f, v)
	}
	return f, false
}

func up(v int64) int64 { return min(90000, int64(float64(v)*1.45)) }

// seen keeps what the hold reads of a key: the start of the latest request it delivered, and the starts of its latest
// failures. A request that the key failed and then delivered on a retry counts as delivered.
func seen(s *CellState, at int64, ok bool) {
	if ok {
		s.OkAt = max(s.OkAt, at)
		return
	}
	f := &s.FailAts
	for i := range f {
		if at > f[i] {
			copy(f[i+1:], f[i:len(f)-1])
			f[i] = at
			return
		}
	}
}

// failing returns the failures of a key that started no earlier than the latest request it delivered. It does not
// depend on the order in which the outcomes arrive; a failure and a delivery that started in the same millisecond count
// as a failure.
func failing(s *CellState) int {
	n := 0
	for _, at := range s.FailAts {
		if at > 0 && at >= s.OkAt {
			n++
		}
	}
	return n
}

func out(st HotState, o Outcome) HotMutation {
	x := &ox{e: append(make([]CellEntry, 0, len(st.Cells)+1), st.Cells...), t: make([]bool, len(st.Cells), len(st.Cells)+1)}
	now := o.StartedAt.UnixMilli()
	pk, dk := o.Primary, o.Delivered
	dv := dk.KeyID != ""
	tt := float64(o.PrimaryTTFT) / 1e6
	fu, du, tu := o.PrimaryFailureUSD*uu, o.DeliveredUSD*uu, o.TotalUSD*uu
	if o.PrimaryFailed {
		f, _ := bf(&o)
		for _, v := range f {
			s := x.get(v)
			s.Count++
			s.FailureRate = .80*s.FailureRate + .20
			s.FailureStreak++
			bt(s, true)
			seen(s, now, false)
		}
	}
	s := x.get(pk)
	s.Count++
	switch {
	case dv && dk == pk:
		seen(s, now, true)
	case o.PrimaryFailed:
		seen(s, now, false)
	}
	if dv && dk != pk {
		if i := slices.IndexFunc(x.e, func(e CellEntry) bool { return e.Cell == dk }); i >= 0 && x.e[i].State.Version > 0 && x.e[i].State.OkAt < now {
			seen(x.get(dk), now, true)
		}
	}
	m := HotMutation{}
	p := st.Pending
	if p != nil {
		m.Settled = o.RequestID
		if p.Cell != pk {
			p = nil
		}
	}
	sw, oc := false, -1.
	if o.SessionID != "" && dk == pk && o.TheoreticalTokens >= 2000 && o.DeliveredWarm {
		if p := st.Session; p.Version > 0 && p.KeyID == pk.KeyID && now-p.At < 120000 {
			sw, oc = true, min(1, float64(o.CacheReadTokens)/float64(o.TheoreticalTokens))
		}
	}
	if o.SessionID != "" && dv {
		m.Session = &SessionState{Version: st.Session.Version, KeyID: dk.KeyID, At: now}
	}
	th := st.Model.SlowMillis
	if st.Model.Version == 0 || th <= 0 {
		th = 30000
	}
	ss := tt > th || o.Raced && th <= 30500
	bt(s, o.PrimaryFailed)
	s.FailureRate = .80*s.FailureRate + .20*b2(o.PrimaryFailed)
	if o.PrimaryFailed {
		s.FailureStreak++
		v := 0.
		if fu > 0 {
			v = min(1.5, fu/max(du, 1e5))
		}
		s.FailureCostRatio = .70*s.FailureCostRatio + .30*v
	} else {
		s.FailureStreak = 0
		s.SlowRate = .80*s.SlowRate + .20*b2(ss)
		if ss {
			s.SlowStreak++
		} else {
			s.SlowStreak = 0
		}
		if tt > 0 {
			s.TTFTMillis = .80*s.TTFTMillis + .20*tt
		}
	}
	if sw {
		if s.CacheKnown {
			s.CacheRate = .65*s.CacheRate + .35*oc
		} else {
			s.CacheRate, s.CacheKnown = oc, true
		}
		switch {
		case oc >= .42:
			s.CacheGood++
			s.CacheMissStreak = 0
		case s.CacheGood >= 3 && s.BaseCache >= .40 && oc < min(.20, .38*s.BaseCache):
			s.CacheMissStreak++
		default:
			s.CacheMissStreak = 0
		}
	}
	g := st.Group
	rf := .002 * uu
	if g.Known {
		rf = g.Reference
	}
	wc := 2 * max(rf, 1e6)
	if g.Funded {
		wc = g.Budget
	}
	cn := !o.PrimaryFailed && (!o.Raced || th > 30500) && tt < .75*th
	if p != nil {
		g.Budget, g.Funded = max(0, wc-p.Excess), true
		m.Group = &g
		switch p.Kind {
		case 1, 2:
			tr(s, vl(s, &o, th, tt), now)
		case 3:
			if !o.PrimaryFailed && o.TheoreticalTokens >= 1000 {
				v := min(1, float64(o.CacheReadTokens)/float64(o.TheoreticalTokens))
				if v >= max(.35, .55*s.BaseCache) {
					rc(s, now)
					s.CacheMissStreak, s.CheckDelay, s.Seeds = 0, 25000, [6]Seed{}
					s.CacheRate, s.CacheKnown = v, true
				} else {
					s.CleanStreak, s.CheckDelay, s.MissAt = 0, up(s.CheckDelay), now
				}
			}
		case 4:
			if !o.PrimaryFailed && o.TheoreticalTokens >= 1000 && o.DeliveredWarm {
				if v := min(1, float64(o.CacheReadTokens)/float64(o.TheoreticalTokens)); v >= max(.35, .55*s.BaseCache) {
					rc(s, now)
					s.CacheMissStreak, s.CheckDelay, s.Seeds = 0, 25000, [6]Seed{}
					s.CacheRate, s.CacheKnown = v, true
				}
			}
		case 5:
			fr := s.Alarm == 2
			if cn {
				s.CleanStreak++
				s.CheckDelay = 10000
				if fr {
					s.CheckDelay = 2000
				} else if s.Alarm == 3 {
					s.CheckDelay = 8000
				}
				if s.CleanStreak >= 2 {
					rc(s, now)
					rs0(s)
					s.CheckDelay = 25000
					if fr {
						s.CheckDelay = 20000
					}
					s.TTFTMillis = tt
				}
			} else {
				s.CleanStreak = 0
				if fr {
					s.CheckDelay = 20000
				} else {
					s.CheckDelay = up(s.CheckDelay)
				}
			}
		}
	} else {
		if !s.Warmup && s.TrialResult == 0 && s.Count <= 12 {
			tr(s, vl(s, &o, th, tt), now)
		}
		if dv && tu > 0 {
			g.Budget, g.Funded = min(8*max(rf, 1e6), wc+.04*max(0, rf*1.35-tu)), true
			m.Group = &g
		}
	}
	switch {
	case s.Alarm == 0:
		switch {
		case o.PrimaryFailed && s.Count >= 4 && (s.FailureStreak >= 3 || bits.OnesCount8(s.FailureBits) >= 4) && s.FailureRate >= max(.38, s.BaseFailure+.20):
			al(s, 3, now, [5]float64{.05, .02, .03, .87, .03})
		case ss && s.SlowStreak >= 3 && s.SlowRate >= max(.52, s.BaseSlow+.28):
			al(s, 2, now, [5]float64{.05, .02, .88, .02, .03})
		case sw && s.CacheMissStreak >= 3 && s.CacheGood >= 3 && s.BaseCache >= .40:
			al(s, 1, now, [5]float64{.05, .88, .02, .02, .03})
			s.SeedSession, s.MissAt, s.Seeds = "", now, [6]Seed{}
		default:
			s.Weights = [5]float64{.95, .01, .015, .015, .01}
		}
	case p != nil:
	case s.Alarm == 1 && sw && oc >= max(.40, .55*s.BaseCache):
		rc(s, now)
		s.CacheMissStreak, s.CheckDelay = 0, 25000
	case s.Alarm == 2 || s.Alarm == 3:
		if cn {
			s.CleanStreak++
			if s.CleanStreak >= 2 {
				rc(s, now)
				rs0(s)
				s.CheckDelay = 25000
			}
		} else {
			s.CleanStreak = 0
		}
	}
	for i, v := range x.t {
		if v {
			m.Cells = append(m.Cells, x.e[i])
		}
	}
	return m
}
