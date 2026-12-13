package selection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"
)

var (
	at    = time.UnixMilli(1_800_000_000_000).UTC()
	scope = Scope{OrganizationID: "org", RequestType: "chat"}
	text  = Price{Input: 3, Output: 15, CacheRead: .3, CacheWrite5m: 3.75, CacheWrite1h: 6}
)

func cell(key string) Cell { return Cell{KeyID: key, UpstreamModel: "m"} }

func request(id string, keys ...Candidate) HotInput {
	return HotInput{Request: Request{Scope: scope, RequestID: id, GroupID: "g", Model: "m", Family: "anthropic", InputTokens: 20000, TurnIndex: 1, Now: at}, Candidates: keys}
}

func candidate(key string, multiplier float64) Candidate {
	p := text
	return Candidate{Cell: cell(key), ProviderID: "p-" + key, Multiplier: multiplier, Price: &p}
}

func zeroRate(c Candidate) Candidate {
	c.ZeroRate, c.Multiplier = true, 0
	return c
}

func outcome(id string, when time.Time, chain ...string) Outcome {
	o := Outcome{Scope: scope, RequestID: id, GroupID: "g", Model: "m", Primary: cell(chain[0]), Delivered: cell(chain[0]), PrimaryTTFT: 2 * time.Second, DeliveredUSD: .05, TotalUSD: .05, InputTokens: 20000, OutputTokens: 500, StartedAt: when}
	for _, k := range chain {
		o.Chain = append(o.Chain, cell(k))
	}
	return o
}

func failed(o Outcome, delivered string) Outcome {
	o.PrimaryFailed, o.PrimaryFailureUSD = true, .05
	o.Delivered = cell(delivered)
	return o
}

func engine(t testing.TB, store HotStore) *Engine {
	t.Helper()
	e, err := NewEngine(DefaultName, store)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func pure(name string, in HotInput) Decision {
	f, ok := Lookup(name)
	if !ok {
		return originalOrder(in)
	}
	return f.decide(name, in)
}

func keys(in HotInput, d Decision) []string {
	var out []string
	for _, i := range d.Order {
		out = append(out, in.Candidates[i].KeyID)
	}
	return out
}

func state(t testing.TB, s HotStore, q HotRequest, key string) CellState {
	t.Helper()
	q.Scope, q.Cells = scope, []Cell{cell(key)}
	st, err := s.Read(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	return st.Cells[0].State
}

func TestOrderPrefersCheaperKeyWithoutSnapshot(t *testing.T) {
	in := request("r", candidate("a", 1.5), candidate("b", .4), candidate("c", .8))
	got := keys(in, engine(t, nil).Decide(t.Context(), in))
	if !slices.Equal(got, []string{"b", "c", "a"}) {
		t.Fatal(got)
	}
}

func TestZeroRate(t *testing.T) {
	base := []Candidate{candidate("a", .1), candidate("b", .5), candidate("c", .9), candidate("d", 1), candidate("e", 2)}
	one := append(slices.Clone(base), zeroRate(candidate("z", 1)))
	in := request("r", one...)
	d := engine(t, nil).Decide(t.Context(), in)
	if got := keys(in, d); got[0] != "z" || len(got) != 5 || got[1] != "a" {
		t.Fatal(got)
	}
	in = request("r", append(slices.Clone(base), zeroRate(candidate("y", 1)), zeroRate(candidate("z", 1)))...)
	got := keys(in, engine(t, nil).Decide(t.Context(), in))
	if len(got) != 6 || !slices.Contains(got[:2], "y") || !slices.Contains(got[:2], "z") || got[2] != "a" {
		t.Fatal(got)
	}
	in = request("r", base...)
	if got := keys(in, engine(t, nil).Decide(t.Context(), in)); len(got) != 4 || got[0] != "a" {
		t.Fatal(got)
	}
	in = request("r", zeroRate(candidate("a", 1)), zeroRate(candidate("b", 1)), zeroRate(candidate("c", 1)), zeroRate(candidate("d", 1)), zeroRate(candidate("e", 1)), zeroRate(candidate("f", 1)))
	if got := keys(in, engine(t, nil).Decide(t.Context(), in)); len(got) != 6 {
		t.Fatal(got)
	}
	in = request("r", zeroRate(candidate("a", 1)), candidate("b", 1))
	if got := keys(in, engine(t, nil).Decide(t.Context(), in)); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatal(got)
	}
}

func TestZeroRateIgnoresHealthOnlyWhenSingle(t *testing.T) {
	e := engine(t, nil)
	for i := range 6 {
		o := failed(outcome(fmt.Sprint("o", i), at.Add(time.Duration(i)*time.Second), "y", "a"), "a")
		if err := e.OnOutcome(t.Context(), o, o.StartedAt); err != nil {
			t.Fatal(err)
		}
	}
	if s := state(t, e.store, HotRequest{Now: at}, "y"); s.Alarm != 3 {
		t.Fatal(s.Alarm)
	}
	in := request("r", candidate("a", .2), candidate("b", .8), zeroRate(candidate("y", 1)))
	in.Request.Now = at.Add(10 * time.Second)
	in.Session = Session{ID: "s", BoundKey: "a", Warm: []WarmKey{{KeyID: "a", ProviderID: "p-a"}}}
	in.Request.TurnIndex, in.Request.Theoretical = 5, 18000
	if got := keys(in, e.Decide(t.Context(), in)); got[0] != "y" || got[1] != "a" {
		t.Fatal(got)
	}
	in = request("r2", candidate("a", .2), candidate("b", .8), zeroRate(candidate("y", 1)), zeroRate(candidate("z", 1)))
	in.Request.Now = at.Add(11 * time.Second)
	if got := keys(in, e.Decide(t.Context(), in)); !slices.Equal(got[:3], []string{"z", "y", "a"}) {
		t.Fatal(got)
	}
}

func TestSessionStaysOnWarmKey(t *testing.T) {
	in := request("r", candidate("a", .5), candidate("b", .45))
	in.Request.InputTokens, in.Request.Theoretical, in.Request.TurnIndex = 90000, 88000, 4
	in.Session = Session{ID: "s", BoundKey: "a", Warm: []WarmKey{{KeyID: "a", ProviderID: "p-a"}}}
	if got := keys(in, engine(t, nil).Decide(t.Context(), in)); got[0] != "a" {
		t.Fatal(got)
	}
	in.Session.Warm, in.ReadOnly = nil, true
	if got := keys(in, engine(t, nil).Decide(t.Context(), in)); got[0] != "b" {
		t.Fatal(got)
	}
}

func TestFailingKeyMovesBackAndRecovers(t *testing.T) {
	e := engine(t, nil)
	now := at
	step := func() time.Time { now = now.Add(2 * time.Second); return now }
	for i := range 8 {
		o := failed(outcome(fmt.Sprint("f", i), step(), "a", "b"), "b")
		if err := e.OnOutcome(t.Context(), o, o.StartedAt); err != nil {
			t.Fatal(err)
		}
	}
	if s := state(t, e.store, HotRequest{Now: now}, "a"); s.Alarm == 0 || s.FailureStreak < 3 {
		t.Fatalf("%+v", s)
	}
	in := request("r", candidate("a", .5), candidate("b", .55), candidate("c", .6))
	in.Request.Now = step()
	if got := keys(in, e.Decide(t.Context(), in)); got[0] == "a" {
		t.Fatal(got)
	}
	recovered, checked := false, 0
	for i := range 200 {
		in := request(fmt.Sprint("n", i), candidate("a", .5), candidate("b", .55), candidate("c", .6))
		in.Request.Now = step()
		got := keys(in, e.Decide(t.Context(), in))
		if got[0] == "a" {
			checked++
		}
		o := outcome(in.Request.RequestID, in.Request.Now, got...)
		if err := e.OnOutcome(t.Context(), o, o.StartedAt); err != nil {
			t.Fatal(err)
		}
		if state(t, e.store, HotRequest{Now: now}, "a").Alarm == 0 {
			recovered = true
			break
		}
	}
	if !recovered || checked < 2 {
		t.Fatal(recovered, checked)
	}
}

func withState(in HotInput, m map[string]CellState) HotInput {
	in.State.Cells = nil
	for _, c := range in.Candidates {
		in.State.Cells = append(in.State.Cells, CellEntry{c.Cell, m[c.KeyID]})
	}
	return in
}

func changed(d Decision, key string) *CellState {
	if d.Mutation != nil {
		for i := range d.Mutation.Cells {
			if d.Mutation.Cells[i].Cell == cell(key) {
				return &d.Mutation.Cells[i].State
			}
		}
	}
	return nil
}

func TestQuietAlarmExpires(t *testing.T) {
	now := at.UnixMilli()
	for _, kind := range []int{1, 2, 3} {
		for _, k := range []struct {
			alarm, check time.Duration
			cleared      bool
		}{{30*time.Minute - time.Millisecond, 0, false}, {30 * time.Minute, 0, true}, {2 * time.Hour, 29 * time.Minute, false}, {2 * time.Hour, 30 * time.Minute, true}, {30 * time.Minute, 5 * time.Hour, true}, {0, 0, true}} {
			s := fresh0()
			s.Version, s.Count, s.Alarm, s.FailureStreak, s.SlowStreak, s.CacheMissStreak, s.CleanStreak, s.FailureRate, s.SlowRate = 5, 9, kind, 4, 5, 6, 1, .9, .8
			if k.alarm > 0 {
				s.AlarmAt = now - k.alarm.Milliseconds()
			}
			if k.check > 0 {
				if kind == 1 {
					s.MissAt = now - k.check.Milliseconds()
				} else {
					s.CheckedAt = now - k.check.Milliseconds()
				}
			}
			if kind == 1 && k.cleared {
				s.CheckedAt = now - 1000
			}
			in := withState(request("r", candidate("a", 5), candidate("b", .55), candidate("c", .6)), map[string]CellState{"a": s})
			v := changed(pure(DefaultName, in), "a")
			if v == nil || (v.Alarm == 0) != k.cleared {
				t.Fatal(kind, k, v)
			}
			if k.cleared && (v.FailureStreak+v.SlowStreak+v.CacheMissStreak+v.CleanStreak != 0 || v.FailureRate != .03 || v.SlowRate != .02 || v.Weights != [5]float64{.95, .01, .015, .015, .01}) {
				t.Fatalf("%+v", v)
			}
		}
	}
}

func TestRejectedKeyIsTriedAgain(t *testing.T) {
	e := engine(t, nil)
	for i := range 3 {
		o := failed(outcome(fmt.Sprint("o", i), at.Add(time.Duration(i)*time.Second), "a", "b"), "b")
		if err := e.OnOutcome(t.Context(), o, o.StartedAt); err != nil {
			t.Fatal(err)
		}
	}
	s := state(t, e.store, HotRequest{Now: at}, "a")
	rejected := at.Add(2 * time.Second)
	if s.TrialResult != -1 || s.TrialAt != rejected.UnixMilli() {
		t.Fatalf("%+v", s)
	}
	for _, k := range []struct {
		after time.Duration
		at    int64
		reset bool
	}{{time.Hour - time.Millisecond, s.TrialAt, false}, {time.Hour, s.TrialAt, true}, {100 * time.Hour, 0, false}} {
		v := s
		v.TrialAt = k.at
		in := withState(request("r", candidate("a", .2), candidate("b", .55)), map[string]CellState{"a": v})
		in.Request.Now = rejected.Add(k.after)
		d := changed(pure(DefaultName, in), "a")
		if k.reset && (d == nil || d.TrialResult != 0 || d.TrialCount != 0 || d.TrialSum != 0 || d.TrialAt != 0) {
			t.Fatal(k, d)
		}
		if !k.reset && d != nil && d.TrialResult != -1 {
			t.Fatal(k, d)
		}
	}
}

func TestUnbilledFailuresKeepBilledEstimate(t *testing.T) {
	for _, k := range []struct {
		ratio float64
		first string
	}{{.01, "a"}, {.05, "a"}, {.9, "b"}} {
		s := fresh0()
		s.Version, s.Count, s.Alarm, s.AlarmAt, s.CheckedAt, s.FailureRate, s.FailureCostRatio = 1, 9, 3, at.UnixMilli()-1000, at.UnixMilli()-1000, .4, k.ratio
		in := withState(request("r", candidate("a", .33), candidate("b", .5)), map[string]CellState{"a": s})
		in.ReadOnly = true
		if got := keys(in, pure(DefaultName, in)); got[0] != k.first {
			t.Fatal(k, got)
		}
	}
}

func TestRecoveryCheckLimit(t *testing.T) {
	known := fresh0()
	known.Version, known.Count = 1, 20
	for _, k := range []struct {
		multiplier float64
		check      bool
	}{{.5, true}, {.64, true}, {.85, false}} {
		s := fresh0()
		s.Version, s.Count, s.Alarm, s.AlarmAt, s.CheckedAt, s.FailureRate = 1, 20, 3, at.UnixMilli()-60000, at.UnixMilli()-60000, .9
		in := withState(request("r", candidate("a", k.multiplier), candidate("b", .5)), map[string]CellState{"a": s, "b": known})
		d := pure(DefaultName, in)
		if got := d.Mutation.Pending != nil && d.Mutation.Pending.Cell == cell("a") && d.Mutation.Urgent && in.Candidates[d.Order[0]].KeyID == "a"; got != k.check {
			t.Fatal(k, got, d.Order)
		}
	}
}

func seasoned(n int) CellState {
	s := fresh0()
	s.Version, s.Count = 1, n
	return s
}

func TestZeroRateTailHasNoChecks(t *testing.T) {
	alarmed := seasoned(20)
	alarmed.Alarm, alarmed.AlarmAt, alarmed.CheckedAt, alarmed.FailureRate = 3, at.UnixMilli()-60000, at.UnixMilli()-60000, .9
	build := func(id string, cs ...Candidate) HotInput {
		in := request(id, cs...)
		in.Request.TurnIndex, in.Request.Theoretical = 4, 18000
		in.Session = Session{ID: "s", BoundKey: "a", Warm: []WarmKey{{KeyID: "a", ProviderID: "p-a"}}}
		return in
	}
	normal := []Candidate{candidate("new", .4), candidate("a", .5), candidate("b", .55), candidate("sick", .5)}
	cells := map[string]CellState{"a": seasoned(20), "b": seasoned(20), "sick": alarmed, "y": seasoned(20), "z": seasoned(20)}
	free := withState(build("r", normal...), cells)
	if d := pure(DefaultName, free); d.Mutation.Pending == nil || d.Mutation.Pending.Cell != cell("new") || d.Order[0] != 0 {
		t.Fatal("the case must register a check without zero-rate keys", d.Order, d.Mutation.Pending)
	}
	for _, zero := range [][]string{{"z"}, {"y", "z"}} {
		in := build("r", normal...)
		for _, k := range zero {
			in.Candidates = append(in.Candidates, zeroRate(candidate(k, 1)))
		}
		in = withState(in, cells)
		d := pure(DefaultName, in)
		got := keys(in, d)
		if d.Mutation == nil || d.Mutation.Pending != nil || d.Mutation.Urgent || len(got) != len(zero)+4 {
			t.Fatal(zero, got, d.Mutation)
		}
		for _, k := range got[:len(zero)] {
			if !slices.Contains(zero, k) {
				t.Fatal(zero, got)
			}
		}
		if changed(d, "sick") != nil && changed(d, "sick").CheckedAt != alarmed.CheckedAt {
			t.Fatal(zero, changed(d, "sick"))
		}
	}
	for _, bad := range []bool{false, true} {
		e := engine(t, nil)
		a, b := seasoned(20), seasoned(20)
		a.Version, b.Version = 0, 0
		if v, err := e.store.Commit(t.Context(), HotMutation{Scope: scope, Now: at, Cells: []CellEntry{{cell("a"), a}, {cell("b"), b}}}); v != CommitApplied || err != nil {
			t.Fatal(v, err)
		}
		e.Decide(t.Context(), build("plain", normal[:3]...))
		if s, _ := e.store.Read(t.Context(), HotRequest{Scope: scope, RequestID: "plain", Now: at}); s.Pending == nil {
			t.Fatal("the case must register a check without zero-rate keys")
		}
		for i := range 6 {
			in := build(fmt.Sprint("r", i), append(slices.Clone(normal[:3]), zeroRate(candidate("z", 1)))...)
			in.Request.Now = at.Add(time.Duration(i) * time.Second)
			got := keys(in, e.Decide(t.Context(), in))
			if got[0] != "z" {
				t.Fatal(got)
			}
			s, _ := e.store.Read(t.Context(), HotRequest{Scope: scope, RequestID: in.Request.RequestID, Now: in.Request.Now})
			if s.Pending != nil {
				t.Fatal(s.Pending)
			}
			o := outcome(in.Request.RequestID, in.Request.Now, got...)
			if bad {
				o = failed(o, "a")
				o.Chain = []Cell{cell("z"), cell("a"), cell("new"), cell("b")}
			}
			if err := e.OnOutcome(t.Context(), o, in.Request.Now); err != nil {
				t.Fatal(err)
			}
		}
		if s := state(t, e.store, HotRequest{Now: at}, "new"); s.Version != 0 || s.TrialCount != 0 || s.TrialResult != 0 {
			t.Fatalf("%+v", s)
		}
		if s := state(t, e.store, HotRequest{Now: at}, "z"); s.Count != 6 || s.TrialResult == 0 {
			t.Fatalf("%+v", s)
		}
	}
}

func TestZeroRatePoolHasNoChecks(t *testing.T) {
	alarmed := seasoned(20)
	alarmed.Alarm, alarmed.AlarmAt, alarmed.CheckedAt, alarmed.FailureRate = 3, at.UnixMilli()-60000, at.UnixMilli()-60000, .9
	in := withState(request("r", candidate("a", .5), zeroRate(candidate("y", 1)), zeroRate(candidate("z", 1)), candidate("b", .4)), map[string]CellState{"y": alarmed, "z": seasoned(20), "a": seasoned(20), "b": seasoned(20)})
	d := pure(DefaultName, in)
	if got := keys(in, d); !slices.Equal(got, []string{"z", "y", "b", "a"}) || d.Mutation.Pending != nil {
		t.Fatal(got, d.Mutation.Pending)
	}
	e := engine(t, nil)
	for i := range 5 {
		in := request(fmt.Sprint("r", i), candidate("a", .5), zeroRate(candidate("y", 1)), zeroRate(candidate("z", 1)), candidate("b", .4))
		in.Request.Now = at.Add(time.Duration(i) * time.Second)
		got := keys(in, e.Decide(t.Context(), in))
		if len(got) != 4 || !slices.Contains([]string{"y", "z"}, got[0]) || !slices.Contains([]string{"y", "z"}, got[1]) {
			t.Fatal(got)
		}
		o := outcome(in.Request.RequestID, in.Request.Now, got...)
		if err := e.OnOutcome(t.Context(), o, in.Request.Now); err != nil {
			t.Fatal(err)
		}
	}
	y, z := state(t, e.store, HotRequest{Now: at}, "y"), state(t, e.store, HotRequest{Now: at}, "z")
	if y.Count+z.Count != 5 || y.CheckedAt != 0 || z.CheckedAt != 0 {
		t.Fatalf("%+v %+v", y, z)
	}
}

func TestCheckIsNotCreditedToAnotherKey(t *testing.T) {
	for kind := 1; kind <= 5; kind++ {
		store := NewMemoryStore()
		e := engine(t, store)
		sick := seasoned(20)
		sick.Alarm, sick.AlarmAt, sick.CleanStreak = 3, at.UnixMilli()-60000, 1
		if v, err := store.Commit(t.Context(), HotMutation{Scope: scope, Now: at, Cells: []CellEntry{{cell("a"), func() CellState { s := sick; s.Version = 0; return s }()}}, Pending: &Pending{RequestID: "r", Kind: kind, Cell: cell("a"), Excess: 5e6}}); v != CommitApplied || err != nil {
			t.Fatal(v, err)
		}
		before := state(t, store, HotRequest{Now: at}, "a")
		o := outcome("r", at, "a", "b", "c")
		o.Primary, o.Delivered = cell("b"), cell("b")
		o.TheoreticalTokens, o.CacheReadTokens = 10000, 9000
		if err := e.OnOutcome(t.Context(), o, at); err != nil {
			t.Fatal(err)
		}
		if s := state(t, store, HotRequest{Now: at}, "a"); s != before {
			t.Fatalf("%d %+v", kind, s)
		}
		if s := state(t, store, HotRequest{Now: at}, "b"); s.Count != 1 || s.TrialCount != 1 {
			t.Fatalf("%d %+v", kind, s)
		}
		st, _ := store.Read(t.Context(), HotRequest{Scope: scope, RequestID: "r", GroupID: "g", Model: "m", Now: at})
		if st.Pending != nil || !st.Group.Funded || st.Group.Budget < 2*.002*uu {
			t.Fatalf("%d %+v", kind, st)
		}
	}
}

func TestSlowKeyThreshold(t *testing.T) {
	for _, k := range []struct {
		seconds int
		alarm   int
	}{{20, 0}, {45, 2}} {
		e := engine(t, nil)
		for i := range 6 {
			o := outcome(fmt.Sprint("s", i), at.Add(time.Duration(i)*time.Second), "a", "b")
			o.PrimaryTTFT = time.Duration(k.seconds) * time.Second
			if err := e.OnOutcome(t.Context(), o, o.StartedAt); err != nil {
				t.Fatal(err)
			}
		}
		if s := state(t, e.store, HotRequest{Now: at}, "a"); s.Alarm != k.alarm {
			t.Fatalf("%d s: alarm %d", k.seconds, s.Alarm)
		}
	}
}

func TestUnitPricedRequests(t *testing.T) {
	perUnit, empty := Price{PerUnit: .2}, Price{}
	for _, p := range []*Price{&perUnit, &empty, nil} {
		a, b := candidate("a", 1.5), candidate("b", .4)
		a.Price, b.Price = p, p
		in := request("r", a, b)
		in.Request.Family, in.Request.InputTokens, in.Request.BillableUnits, in.Request.Sequential = "other", 0, 4, true
		x := engine(t, nil)
		if got := keys(in, x.Decide(t.Context(), in)); got[0] != "b" {
			t.Fatal(p, got)
		}
		s, _ := x.store.Read(t.Context(), HotRequest{Scope: scope, GroupID: "g", Model: "m", Now: at})
		if !s.Group.Known || s.Group.Reference <= 0 {
			t.Fatal(p, s.Group)
		}
		if p == &perUnit && math.Abs(s.Group.Reference-.2*4*.4*uu) > 1 {
			t.Fatal(s.Group.Reference)
		}
	}
}

func TestReasoningPrice(t *testing.T) {
	p := Price{Input: .7, Output: 2.8, Reasoning: 8.4}
	last := 0.
	for _, effort := range []string{"", "low", "medium", "other", "HIGH ", "xhigh"} {
		v := pq(&p, effort).b / uu
		if effort == "" && math.Abs(v-2.8) > 1e-12 || v > 8.4 {
			t.Fatal(effort, v)
		}
		if effort != "other" {
			if v <= last {
				t.Fatal(effort, v, last)
			}
			last = v
		}
	}
	if persistent, top := pq(&p, "persistent").b, pq(&p, "max").b; persistent != top {
		t.Fatal("persistent", persistent, top)
	}
	if v := pq(&Price{Output: 2, Reasoning: 2}, "high").b / uu; v != 2 {
		t.Fatal(v)
	}
	if v := pq(&Price{Reasoning: 5}, "").b / uu; v != 5 {
		t.Fatal(v)
	}
}

func TestPriceRules(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	rules := []PriceRule{{Order: 2, InputOver: f(200), Input: 2}, {Order: 1, InputOver: f(500), InputUpTo: f(800), OutputOver: f(100), Input: 2.5}, {Order: 0, InputOver: f(900), Input: 9}, {Order: 0, InputOver: f(0), Input: 1}}
	for _, k := range []struct{ in, out, want float64 }{{100, 10, 1}, {200, 10, 1}, {201, 10, 2}, {600, 100, 2}, {600, 101, 2.5}, {800, 500, 2.5}, {801, 500, 2}, {901, 1, 5}} {
		if got := tq(rules, k.in, k.out); got != k.want {
			t.Fatal(k, got)
		}
	}
	in := request("r", candidate("a", 1), candidate("b", .9))
	in.Request.PriceRules = []PriceRule{{Input: 3}}
	x := engine(t, nil)
	x.Decide(t.Context(), in)
	with, _ := x.store.Read(t.Context(), HotRequest{Scope: scope, GroupID: "g", Model: "m", Now: at})
	in.Request.PriceRules = nil
	y := engine(t, nil)
	y.Decide(t.Context(), in)
	without, _ := y.store.Read(t.Context(), HotRequest{Scope: scope, GroupID: "g", Model: "m", Now: at})
	if math.Abs(with.Group.Reference/without.Group.Reference-3) > 1e-9 {
		t.Fatal(with.Group.Reference, without.Group.Reference)
	}
}

func TestOutcomeIsAppliedOnce(t *testing.T) {
	e := engine(t, nil)
	o := outcome("r", at, "a", "b")
	for range 3 {
		if err := e.OnOutcome(t.Context(), o, at); err != nil {
			t.Fatal(err)
		}
	}
	if s := state(t, e.store, HotRequest{Now: at}, "a"); s.Count != 1 {
		t.Fatal(s.Count)
	}
	o.GroupID = "h"
	if err := e.OnOutcome(t.Context(), o, at); err != nil {
		t.Fatal(err)
	}
	if s := state(t, e.store, HotRequest{Now: at}, "a"); s.Count != 2 {
		t.Fatal(s.Count)
	}
	for _, v := range []Outcome{{}, {Scope: scope, RequestID: "x", Model: "m", StartedAt: at}, {Scope: scope, RequestID: "x", Primary: cell("a"), StartedAt: at}} {
		if err := e.OnOutcome(t.Context(), v, at); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReplicasShareState(t *testing.T) {
	store := NewMemoryStore()
	var wg sync.WaitGroup
	const n = 60
	for r := range 2 {
		e := engine(t, store)
		for w := range 4 {
			wg.Go(func() {
				for i := range n {
					o := outcome(fmt.Sprint(r, "-", w, "-", i), at, "a", "b")
					for {
						err := e.OnOutcome(context.Background(), o, at)
						if err == nil {
							break
						}
						if !errors.Is(err, ErrContention) {
							t.Error(err)
							return
						}
					}
					in := request(fmt.Sprint("d", r, w, i), candidate("a", .5), candidate("b", .6), candidate("c", .2))
					if d := e.Decide(context.Background(), in); len(d.Order) != 3 {
						t.Error(d)
					}
				}
			})
		}
	}
	wg.Wait()
	if s := state(t, store, HotRequest{Now: at}, "a"); s.Count != 2*4*n {
		t.Fatal(s.Count)
	}
}

type brokenStore struct {
	HotStore
	read, commit bool
}

func (s brokenStore) Read(ctx context.Context, q HotRequest) (HotState, error) {
	if s.read {
		return HotState{}, errors.New("down")
	}
	return s.HotStore.Read(ctx, q)
}

func (s brokenStore) Commit(ctx context.Context, m HotMutation) (CommitResult, error) {
	if s.commit {
		return CommitConflict, errors.New("down")
	}
	return s.HotStore.Commit(ctx, m)
}

type busyStore struct{ HotStore }

func (busyStore) Commit(context.Context, HotMutation) (CommitResult, error) {
	return CommitConflict, nil
}

func TestStoreFailures(t *testing.T) {
	in := request("r", candidate("a", 1.5), candidate("b", .4), candidate("c", .8))
	for _, s := range []HotStore{brokenStore{NewMemoryStore(), true, false}, brokenStore{NewMemoryStore(), false, true}, brokenStore{NewMemoryStore(), true, true}, busyStore{NewMemoryStore()}} {
		e := engine(t, s)
		if got := keys(in, e.Decide(t.Context(), in)); got[0] != "b" {
			t.Fatal(got)
		}
		o := outcome("r", at, "b", "c")
		if e.OnOutcome(t.Context(), o, at) == nil {
			t.Fatal("expected an error")
		}
		if _, ok := s.(busyStore); ok {
			continue
		}
		if got := state(t, e.local, HotRequest{Now: at}, "b").Count; got != 1 {
			t.Fatal(got)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := keys(in, engine(t, nil).Decide(ctx, in)); got[0] != "b" {
		t.Fatal(got)
	}
}

func TestMirrorServesWhenStoreFails(t *testing.T) {
	store := &brokenStore{HotStore: NewMemoryStore()}
	e := engine(t, store)
	for i := range 6 {
		o := failed(outcome(fmt.Sprint("o", i), at.Add(time.Duration(i)*time.Second), "a", "b"), "b")
		if err := e.OnOutcome(t.Context(), o, at); err != nil {
			t.Fatal(err)
		}
	}
	store.read = true
	in := request("r", candidate("a", .5), candidate("b", .55))
	if got := keys(in, e.Decide(t.Context(), in)); got[0] != "b" {
		t.Fatal(got)
	}
}

func TestFallbackOrder(t *testing.T) {
	in := request("r", candidate("a", 1.5), candidate("b", .4), candidate("c", .8), candidate("d", 1), candidate("e", 2))
	all := []int{0, 1, 2, 3, 4}
	for i, f := range []HotFunc{func(HotInput) Decision { panic("x") }, func(HotInput) Decision { return Decision{Order: []int{0, 0}} }, func(HotInput) Decision { return Decision{Order: []int{9}} }, func(HotInput) Decision { return Decision{} }, func(HotInput) Decision { return Decision{Order: []int{4, 3, 2, 1, 0}} }} {
		name := fmt.Sprint(t.Name(), i)
		if err := Register(name, Functions{Version: 1, Hot: f, Outcome: originalOutcome, New: func() Calculator { return original{} }}); err != nil {
			if _, ok := Lookup(name); !ok {
				t.Fatal(err)
			}
		}
		if d := pure(name, in); !slices.Equal(d.Order, all) {
			t.Fatal(i, d)
		}
		e, err := NewEngine(name, nil)
		if err != nil {
			t.Fatal(err)
		}
		if d := e.Decide(t.Context(), in); !slices.Equal(d.Order, all) {
			t.Fatal(i, d)
		}
	}
	if d := pure(BaselineName, in); !slices.Equal(d.Order, all) {
		t.Fatal(d)
	}
	if d := pure("missing", in); !slices.Equal(d.Order, all) {
		t.Fatal(d)
	}
	bad := in
	bad.Request.OrganizationID = ""
	if d := engine(t, nil).Decide(t.Context(), bad); !slices.Equal(d.Order, all) {
		t.Fatal(d)
	}
	if _, err := NewEngine("missing", nil); err == nil {
		t.Fatal("expected an error")
	}
	var none *Engine
	if d := none.Decide(t.Context(), in); !slices.Equal(d.Order, all) {
		t.Fatal(d)
	}
	if Register(DefaultName, Functions{}) == nil || Register(DefaultName, registry.pairs[DefaultName]) == nil {
		t.Fatal("expected an error")
	}
}

func TestInvalidMultiplierIsNotFirst(t *testing.T) {
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), 1e9, 1e12, math.MaxFloat64} {
		for _, warm := range []bool{false, true} {
			in := request("r", candidate("bad", v), candidate("a", 5), candidate("b", 8))
			in.ReadOnly = true
			if warm {
				in.Request.TurnIndex, in.Request.Theoretical = 5, 19000
				in.Session = Session{ID: "s", BoundKey: "bad", Warm: []WarmKey{{KeyID: "bad", ProviderID: "p-bad"}}}
			}
			got := keys(in, pure(DefaultName, in))
			if got[0] == "bad" || len(got) != 3 {
				t.Fatal(v, warm, got)
			}
			in = request("r", candidate("bad", v), candidate("a", 5), candidate("b", 8))
			if got := keys(in, engine(t, nil).Decide(t.Context(), in)); got[0] == "bad" {
				t.Fatal(v, warm, got)
			}
		}
	}
	in := request("r", candidate("a", 5), candidate("free", -3), candidate("zero", 0))
	in.ReadOnly = true
	if got := keys(in, pure(DefaultName, in)); got[2] != "a" {
		t.Fatal(got)
	}
	c := newC()
	c.t = topology(map[string]float64{"a": math.NaN(), "b": 1e9, "c": .5})
	if c.mul(cell("a")) != 1e9 || c.mul(cell("b")) != 1e9 || c.mul(cell("c")) != .5 || c.mul(cell("z")) != 1 {
		t.Fatal(c.mul(cell("a")), c.mul(cell("b")))
	}
	p := publisher(t)
	out, err := p.Initialize(InitialInput{Version: 1, Now: at, Topology: c.t, Usage: []UsageRow{usage("a"), usage("b"), usage("c")}})
	if err != nil || len(out.Prices) != 1 || out.Prices[0].KeyID != "c" {
		t.Fatal(err, out.Prices)
	}
	before := p.c.(*cc).m["m"].bu
	if _, err := p.Publish(PublishInput{Version: 2, Now: at.Add(time.Minute), Topology: c.t, Outcomes: []Outcome{outcome("r", at, "a", "b")}}); err != nil || p.c.(*cc).m["m"].bu != before {
		t.Fatal(err, p.c.(*cc).m["m"].bu, before)
	}
}

func TestEmptyFamilyUsesTheDefaultName(t *testing.T) {
	s := newC().mk()
	s.f["unknown"], s.f[""] = [3]float64{.4, .5, .6}, [3]float64{.1, .1, .1}
	for _, f := range []string{"", "unknown"} {
		in := request("r", candidate("a", 1), candidate("b", 2))
		in.Request.Family, in.Request.TurnIndex = f, 3
		in.Session = Session{ID: "s", Warm: []WarmKey{{KeyID: "z", ProviderID: "p-a"}}}
		x := &hx{q: &in.Request, s: &in.Session, c: in.Candidates, st: make([]CellState, 2), dt: make([]bool, 2), b: s, ro: true}
		x.pre()
		if x.cc != .4 || x.cs != .5 || x.rv != .6 {
			t.Fatal(f, x.cc, x.cs, x.rv)
		}
	}
	c := newC()
	top := topology(map[string]float64{"a": 1, "b": 1})
	top.Models["m"] = ModelInfo{Price: &text}
	c.Initialize(InitialInput{Version: 1, Now: at, Topology: top})
	var batch []Outcome
	for i, k := range []string{"a", "b"} {
		o := outcome(k, at.Add(time.Duration(i)*time.Second), k)
		o.SessionID, o.TheoreticalTokens, o.CacheReadTokens = "s", 10000, 9000
		batch = append(batch, o)
	}
	c.Publish(PublishInput{Version: 2, Now: at.Add(time.Minute), Topology: top, Outcomes: batch})
	a, _, _ := c.mk().ff(fm(""))
	b, _, _ := newC().mk().ff(fm(""))
	if a == b {
		t.Fatal("the learned values of a model without a family are not used")
	}
}

func TestUnknownAlarmIsCleared(t *testing.T) {
	for _, alarm := range []int{-1, -7, 4, 9, math.MaxInt32} {
		s := seasoned(20)
		s.Alarm, s.AlarmAt, s.CheckedAt, s.FailureRate = alarm, at.UnixMilli()-1000, at.UnixMilli()-1000, .9
		in := withState(request("r", candidate("a", .2), candidate("b", .9)), map[string]CellState{"a": s, "b": seasoned(20)})
		d := pure(DefaultName, in)
		if v := changed(d, "a"); v == nil || v.Alarm != 0 {
			t.Fatal(alarm, v)
		}
		m := out(HotState{Cells: []CellEntry{{cell("a"), s}}}, outcome("r", at, "a", "b"))
		if len(m.Cells) != 1 || m.Cells[0].State.Alarm != 0 {
			t.Fatal(alarm, m.Cells)
		}
		for range 4 {
			m = out(HotState{Cells: []CellEntry{{cell("a"), m.Cells[0].State}}}, failed(outcome("r", at, "a", "b"), "b"))
		}
		if m.Cells[0].State.Alarm != 3 {
			t.Fatal("a cleared alarm must not block a new one", alarm, m.Cells[0].State.Alarm)
		}
	}
	for _, result := range []int{-9, 5} {
		s := seasoned(3)
		s.TrialResult = result
		in := withState(request("r", candidate("a", .2), candidate("b", .9)), map[string]CellState{"a": s})
		if v := changed(pure(DefaultName, in), "a"); v == nil || v.TrialResult != 0 {
			t.Fatal(result, v)
		}
	}
	s := seasoned(20)
	s.Alarm = 2
	in := withState(request("r", candidate("a", .2), candidate("b", .9)), map[string]CellState{"a": s})
	if v := changed(pure(DefaultName, in), "a"); v == nil || v.Alarm != 0 {
		t.Fatal("an alarm without any time must not stay forever", v)
	}
}

func TestReadOnlyDecision(t *testing.T) {
	e := engine(t, nil)
	in := request("r", candidate("a", 1.5), candidate("b", .4))
	in.ReadOnly = true
	if got := keys(in, e.Decide(t.Context(), in)); got[0] != "b" {
		t.Fatal(got)
	}
	s, _ := e.store.Read(t.Context(), HotRequest{Scope: scope, GroupID: "g", Model: "m", Now: at})
	if s.Group.Known {
		t.Fatal(s.Group)
	}
}

func TestDecisionIsDeterministic(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	for n := range 200 {
		in := request("r")
		k := 2 + r.Intn(19)
		for i := range k {
			c := candidate(fmt.Sprintf("k%02d", i), float64(r.Intn(8))/4)
			c.ZeroRate = r.Intn(9) == 0
			c.ProviderID = fmt.Sprint("p", r.Intn(4))
			if r.Intn(10) == 0 {
				c.Price = nil
			}
			in.Candidates = append(in.Candidates, c)
		}
		if n%2 == 0 {
			in.Session = Session{ID: "s", BoundKey: "k00", Warm: []WarmKey{{KeyID: "k00", ProviderID: "p1"}, {KeyID: "k01", ProviderID: "p2"}}}
			in.Request.TurnIndex, in.Request.Theoretical = 1+r.Intn(14), int64(r.Intn(40000))
		}
		first := pure(DefaultName, in)
		if !validOrder(first.Order, in.Candidates) {
			t.Fatal(first.Order)
		}
		for range 5 {
			if d := pure(DefaultName, in); !reflect.DeepEqual(d, first) {
				t.Fatal(d, first)
			}
		}
	}
}

func TestExtremeInputs(t *testing.T) {
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -5, 1e300} {
		a, b := candidate("a", v), candidate("b", 1)
		b.Price = &Price{Input: v, Output: v, CacheRead: v, CacheWrite5m: v, CacheWrite1h: v, Reasoning: v, PerUnit: v}
		in := request("r", a, b, candidate("c", .5))
		in.Request.BillableUnits, in.Request.Theoretical, in.Request.InputTokens = v, -9, -9
		e := engine(t, nil)
		if d := e.Decide(t.Context(), in); len(d.Order) != 3 {
			t.Fatal(d)
		}
		o := outcome("r", at, "a", "b")
		o.DeliveredUSD, o.TotalUSD, o.RaceLostUSD, o.PrimaryFailureUSD, o.PrimaryTTFT, o.InputTokens = v, v, v, v, -1, -1
		if err := e.OnOutcome(t.Context(), o, at); err != nil {
			t.Fatal(err)
		}
		s, _ := e.store.Read(t.Context(), HotRequest{Scope: scope, RequestID: "r", GroupID: "g", Model: "m", Cells: []Cell{cell("a"), cell("b")}, Now: at})
		if _, err := json.Marshal(s); err != nil {
			t.Fatal(err)
		}
	}
}

func BenchmarkDecide20(b *testing.B) {
	p, rows := large(1, 20, 1)
	in := request("r")
	for _, u := range rows[:20] {
		in.Candidates = append(in.Candidates, Candidate{Cell: u.Cell, ProviderID: "p" + u.KeyID, Multiplier: .5, Price: &text})
	}
	in.Request.Model, in.Snapshot = rows[0].Model, p.Snapshot
	in.Request.TurnIndex, in.Request.Theoretical = 4, 18000
	in.Session = Session{ID: "s", BoundKey: rows[3].KeyID, Warm: []WarmKey{{KeyID: rows[3].KeyID, ProviderID: "p"}}}
	e := engine(b, nil)
	b.ReportAllocs()
	took := make([]time.Duration, 0, b.N)
	for b.Loop() {
		t := time.Now()
		e.Decide(b.Context(), in)
		took = append(took, time.Since(t))
	}
	slices.Sort(took)
	b.ReportMetric(float64(took[len(took)*99/100].Nanoseconds()), "p99-ns")
}

func BenchmarkOutcome(b *testing.B) {
	e := engine(b, nil)
	o := outcome("r", at, "a", "b", "c", "d")
	o.SessionID = "s"
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		o.RequestID = fmt.Sprint(i)
		o.PrimaryFailed = i%7 == 0
		i++
		_ = e.OnOutcome(b.Context(), o, at)
	}
}
