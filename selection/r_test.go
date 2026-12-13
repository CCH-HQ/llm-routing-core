package selection

import (
	"bytes"
	"math"
	"reflect"
	"testing"
	"time"
)

func TestTrackedRateNeedsRepeatedBills(t *testing.T) {
	r := newR()
	now := at.UnixMilli()
	for i, k := range []string{"x", "y"} {
		r.see(tid(k, 1), "m", now+int64(i), 1, true, 1)
	}
	id := tid("k", 1)
	for i := range 3 {
		r.see(id, "m", now+int64(10+i)*1000, 2, true, 1)
		if v := r.v[id].m; (i < 2) != (v == 1) {
			t.Fatal(i, v)
		}
	}
	if v := r.v[id].m; math.Abs(v-1.85) > 1e-9 {
		t.Fatal(v)
	}
	r.v[id].m = 1.85
	r.see(id, "m", now+20000, 1, true, 1)
	if v := r.v[id]; v.j != 0 || v.m >= 1.85 || v.m <= 1 || r.j["m"] <= .06 {
		t.Fatalf("%+v %v", v, r.j["m"])
	}
	for i := range 40 {
		r.see(id, "m", now+int64(i+1)*60000, 1, true, 1)
	}
	if v := r.v[id]; v.j != 0 || v.m != 1 {
		t.Fatalf("%+v", v)
	}
}

func TestNoisyModelKeepsRate(t *testing.T) {
	r := newR()
	now := at.UnixMilli()
	for i, k := range []string{"x", "y"} {
		r.see(tid(k, 1), "m", now+int64(i), 1, true, 1)
	}
	id := tid("k", 1)
	for i, v := range []float64{2, 1, 2, 2} {
		r.see(id, "m", now+int64(10+i)*1000, v, true, 1)
	}
	if r.j["m"] <= .06 || r.v[id].m != 1 || r.v[id].j != 0 {
		t.Fatal(r.j["m"], r.v[id])
	}
}

func TestFreeKeyIsCheckedAgainstBills(t *testing.T) {
	r := newR()
	id := tid("z", 0)
	r.see(id, "m", at.UnixMilli(), .5, false, 0)
	if v := r.v[id]; v.z != 2 || v.m != .5 {
		t.Fatalf("%+v", v)
	}
	r.see(id, "m", at.UnixMilli()+1, 5e-5, false, 0)
	if v := r.v[id]; v.z != 1 || v.m != 1e-6 {
		t.Fatalf("%+v", v)
	}
	r.see(id, "m", at.UnixMilli()+2, 1e-3, false, 0)
	if v := r.v[id]; v.z != 1 {
		t.Fatalf("%+v", v)
	}
}

func TestBillRatio(t *testing.T) {
	mi := ModelInfo{Family: "anthropic", Price: &text}
	o := outcome("r", at, "a")
	o.DeliveredUSD = .135
	if v, ok, y := obs(&o, mi, o.DeliveredUSD*uu); !y || !ok || math.Abs(v-2) > 1e-9 {
		t.Fatal(v, ok, y)
	}
	for _, f := range []func(*Outcome){
		func(o *Outcome) { o.Raced = true },
		func(o *Outcome) { o.PrimaryFailed = true },
		func(o *Outcome) { o.Delivered = cell("b") },
		func(o *Outcome) { o.InputTokens, o.OutputTokens = 1, 0 },
	} {
		c := o
		f(&c)
		if _, _, y := obs(&c, mi, c.DeliveredUSD*uu); y {
			t.Fatalf("%+v", c)
		}
	}
	c := o
	c.Model = "image-1"
	if _, ok, y := obs(&c, mi, c.DeliveredUSD*uu); !y || ok {
		t.Fatal(ok, y)
	}
	c = o
	c.InputTokens, c.CacheWriteTokens = 20000, 9000
	if _, ok, y := obs(&c, mi, c.DeliveredUSD*uu); !y || ok {
		t.Fatal(ok, y)
	}
}

func TestBilledFreeKeyMovesBehind(t *testing.T) {
	p := publisher(t)
	top := topology(map[string]float64{"z": 0, "a": .5, "b": .6})
	if _, err := p.Initialize(InitialInput{Version: 1, Now: at, Topology: top, Usage: []UsageRow{usage("a"), usage("b"), usage("z")}}); err != nil {
		t.Fatal(err)
	}
	o := outcome("r", at, "z", "a")
	o.DeliveredUSD, o.TotalUSD = .0675*3, .0675*3
	pub, err := p.Publish(PublishInput{Version: 2, Now: at.Add(time.Minute), Topology: top, Outcomes: []Outcome{o}})
	if err != nil {
		t.Fatal(err)
	}
	if v := pub.Snapshot.body.(*sn).t[tid("z", 0)]; v.z != 2 || v.m != 3 {
		t.Fatalf("%+v", v)
	}
	in := request("q", zeroRate(candidate("z", 1)), candidate("a", .5), candidate("b", .6))
	if got := keys(in, pure(DefaultName, in)); got[0] != "z" {
		t.Fatal(got)
	}
	in.Snapshot = pub.Snapshot
	if got := keys(in, pure(DefaultName, in)); got[0] == "z" || len(got) != 3 {
		t.Fatal(got)
	}
}

func TestRaceLossIsSplitByWinner(t *testing.T) {
	p := publisher(t)
	top := topology(map[string]float64{"a": 1, "b": 1})
	if _, err := p.Initialize(InitialInput{Version: 1, Now: at, Topology: top}); err != nil {
		t.Fatal(err)
	}
	o := outcome("r1", at, "a", "b")
	o.Raced, o.RaceLostUSD, o.Delivered = true, .02, cell("b")
	pub, err := p.Publish(PublishInput{Version: 2, Now: at.Add(time.Minute), Topology: top, Outcomes: []Outcome{o}})
	if err != nil {
		t.Fatal(err)
	}
	s := pub.Snapshot.body.(*sn)
	if math.Abs(s.pw-.32) > 1e-12 || s.bw >= .42 || s.bw < .41 {
		t.Fatal(s.pw, s.bw)
	}
	o.RequestID, o.Delivered, o.StartedAt = "r2", cell("a"), at.Add(time.Second)
	pub, err = p.Publish(PublishInput{Version: 3, Now: at.Add(2 * time.Minute), Topology: top, Outcomes: []Outcome{o}})
	if err != nil {
		t.Fatal(err)
	}
	if v := pub.Snapshot.body.(*sn); v.pw <= .32 || v.bw != s.bw {
		t.Fatal(v.pw, v.bw)
	}
}

func TestCheapKeyFreeRetryWeighsLess(t *testing.T) {
	s := fresh0()
	o := outcome("r", at, "a", "b", "c")
	o.Rates = []float64{.03, .5, 1}
	bad, good := math.Log(.64/.038), math.Log(.36/.962)
	for _, c := range []struct {
		f    func(*Outcome)
		want float64
	}{
		{func(o *Outcome) {}, good},
		{func(o *Outcome) { o.PrimaryTTFT = 40 * time.Second }, .515 * bad},
		{func(o *Outcome) { o.PrimaryFailed, o.PrimaryTTFT, o.PrimaryElapsed = true, 0, 3*time.Second }, .04 * bad},
		{func(o *Outcome) { o.PrimaryFailed, o.PrimaryTTFT, o.PrimaryElapsed = true, 0, 30*time.Second }, bad},
		{func(o *Outcome) { o.PrimaryFailed, o.PrimaryFailureUSD = true, .01 }, bad},
		{func(o *Outcome) { o.Rates = []float64{1, .5}; o.PrimaryFailed = true }, bad},
		{func(o *Outcome) { o.Rates = nil; o.PrimaryFailed = true }, bad},
		{func(o *Outcome) { o.Rates, o.PrimaryFailed, o.PrimaryTTFT = []float64{0, .5}, true, 0 }, 2e-6 * bad},
	} {
		v := o
		c.f(&v)
		if got := vl(&s, &v, 30000, float64(v.PrimaryTTFT)/1e6); math.Abs(got-c.want) > 1e-9 {
			t.Fatalf("%+v: %v want %v", v, got, c.want)
		}
	}
	s.FailureStreak = 4
	v := o
	v.PrimaryFailed = true
	if got := vl(&s, &v, 30000, 0); got != bad {
		t.Fatal(got)
	}
}

func warmTurn(id string, check time.Duration, cs ...Candidate) HotInput {
	a := seasoned(20)
	a.Alarm, a.AlarmAt, a.CheckedAt = 1, at.UnixMilli()-300000, at.UnixMilli()-check.Milliseconds()
	in := withState(request(id, cs...), map[string]CellState{"a": a, "b": seasoned(20), "c": seasoned(20)})
	in.Request.TurnIndex, in.Request.Theoretical = 3, 18000
	in.Session = Session{ID: "s", BoundKey: "b", Warm: []WarmKey{{KeyID: "b", ProviderID: "p-b", At: at.Add(-10 * time.Second)}, {KeyID: "a", ProviderID: "p-a", At: at.Add(-time.Minute)}}}
	return in
}

func TestWarmAlarmedKeyIsVerified(t *testing.T) {
	in := warmTurn("r", 30*time.Second, candidate("a", .5), candidate("b", .5), candidate("c", .6))
	d := pure(DefaultName, in)
	if got := keys(in, d); got[0] != "a" || d.Mutation.Pending == nil || d.Mutation.Pending.Kind != 3 {
		t.Fatal(got, d.Mutation.Pending)
	}
	in = warmTurn("r", 10*time.Second, candidate("a", .5), candidate("b", .5), candidate("c", .6))
	if d := pure(DefaultName, in); d.Mutation.Pending != nil && d.Mutation.Pending.Kind == 3 {
		t.Fatal(d.Mutation.Pending)
	}
	in = warmTurn("r", 30*time.Second, candidate("a", .7), candidate("b", .5), candidate("c", .6))
	if d := pure(DefaultName, in); d.Mutation.Pending != nil && d.Mutation.Pending.Kind == 3 {
		t.Fatal(d.Mutation.Pending)
	}
}

func TestSeedsAreKeptPerSession(t *testing.T) {
	a := seasoned(20)
	a.Alarm, a.AlarmAt, a.CheckedAt = 1, at.UnixMilli()-300000, at.UnixMilli()-30000
	build := func(s CellState) HotInput {
		in := withState(request("r", candidate("a", .5), candidate("b", .5), candidate("c", .6)), map[string]CellState{"a": s, "b": seasoned(20), "c": seasoned(20)})
		in.Session = Session{ID: "s1"}
		return in
	}
	d := pure(DefaultName, build(a))
	v := changed(d, "a")
	if d.Mutation.Pending == nil || d.Mutation.Pending.Kind != 4 || v == nil || v.Seeds != [6]Seed{{"s1", at.UnixMilli()}} {
		t.Fatal(d.Mutation.Pending, v)
	}
	for i := range 4 {
		a.Seeds[i] = Seed{string(rune('p' + i)), at.UnixMilli() - 5000}
	}
	if d := pure(DefaultName, build(a)); d.Mutation.Pending != nil && d.Mutation.Pending.Kind == 4 {
		t.Fatal(d.Mutation.Pending)
	}
	a.Seeds[0].At = at.UnixMilli() - 170000
	d = pure(DefaultName, build(a))
	if v := changed(d, "a"); d.Mutation.Pending == nil || d.Mutation.Pending.Kind != 4 || len(seeds(v)) != 4 || v.Seeds[3].Session != "s1" {
		t.Fatal(d.Mutation.Pending, v)
	}
}

func TestSeedHitEndsAlarm(t *testing.T) {
	s := seasoned(20)
	s.Alarm, s.AlarmAt, s.Seeds = 1, at.UnixMilli()-60000, [6]Seed{{"s1", at.UnixMilli() - 1000}}
	o := outcome("r", at, "a", "b")
	o.SessionID, o.DeliveredWarm, o.TheoreticalTokens, o.CacheReadTokens = "s1", true, 10000, 8000
	st := HotState{Cells: []CellEntry{{cell("a"), s}}, Pending: &Pending{RequestID: "r", Kind: 4, Cell: cell("a")}}
	m := out(st, o)
	if v := m.Cells[0].State; v.Alarm != 0 || v.Seeds != [6]Seed{} || v.CacheRate != .8 {
		t.Fatalf("%+v", v)
	}
	o.CacheReadTokens = 1000
	if v := out(st, o).Cells[0].State; v.Alarm != 1 {
		t.Fatalf("%+v", v)
	}
	st.Pending.Kind = 3
	if v := out(st, o).Cells[0].State; v.Alarm != 1 || v.MissAt != at.UnixMilli() {
		t.Fatalf("%+v", v)
	}
}

func TestRaisedRateIsAudited(t *testing.T) {
	audit := func(ago time.Duration) Decision {
		s := newC().mk()
		s.t[tid("b", .5)] = tk{c: .5, m: .8, a: at.Add(-ago).UnixMilli()}
		in := withState(request("r", candidate("a", .5), candidate("b", .5), candidate("c", .6)), map[string]CellState{"a": seasoned(20), "b": seasoned(20), "c": seasoned(20)})
		in.Request.InputTokens = 5000
		in.Snapshot = &Snapshot{Header: Header{Scope: scope, Function: DefaultName, Format: 1}, body: s}
		return pure(DefaultName, in)
	}
	d := audit(20 * time.Minute)
	if p := d.Mutation.Pending; p == nil || p.Kind != 6 || p.Cell != cell("b") || changed(d, "b").AuditAt != at.UnixMilli() {
		t.Fatal(p)
	}
	if p := audit(5 * time.Minute).Mutation.Pending; p != nil && p.Kind == 6 {
		t.Fatal(p)
	}
}

func TestPaidWarmKeyFollowsFreeKey(t *testing.T) {
	in := request("r", zeroRate(candidate("z", 1)), candidate("a", .5), candidate("b", .55), candidate("c", .9))
	in.Request.TurnIndex, in.Request.Theoretical = 3, 18000
	in.Session = Session{ID: "s", BoundKey: "z", Warm: []WarmKey{{KeyID: "z", At: at.Add(-5 * time.Second)}, {KeyID: "c", At: at.Add(-10 * time.Second)}, {KeyID: "b", At: at.Add(-20 * time.Second)}}}
	x := &hx{q: &in.Request, s: &in.Session, c: in.Candidates, st: make([]CellState, 4), dt: make([]bool, 4), b: base, now: at.UnixMilli()}
	x.pre()
	x.rates()
	if got := x.inc([]int{1, 2, 3}, false); got != "c" {
		t.Fatal(got)
	}
	x.nt = 0
	if got := x.inc([]int{1, 2, 3}, false); got != "" {
		t.Fatal(got)
	}
	x.c[3].Multiplier = .5
	x.rates()
	if got := x.inc([]int{1, 2, 3}, false); got != "c" {
		t.Fatal(got)
	}
	if got := x.inc([]int{0, 1}, true); got != "z" {
		t.Fatal(got)
	}
	x.c[0].ZeroRate = false
	x.rates()
	if got := x.inc([]int{1, 2, 3}, false); got != "z" {
		t.Fatal(got)
	}
}

func TestOlderLayoutsAreRead(t *testing.T) {
	s := newC().mk()
	b := s.bytes()
	old := append([]byte{2}, b[1:len(b)-17]...)
	v, err := readSnapshot(old)
	if err != nil || v.pw != base.pw || v.bw != base.bw || len(v.t) != 0 {
		t.Fatal(err, v)
	}
	s.t[tid("k", .5)] = tk{c: .5, m: .7, z: 2, a: 5}
	if v, err := readSnapshot(s.bytes()); err != nil || !reflect.DeepEqual(v.t, s.t) {
		t.Fatal(err, v)
	}
	c := newC()
	raw, err := c.MarshalState(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	old = append(append([]byte{2}, raw[1:20]...), raw[54:]...)
	if err := newC().UnmarshalState(old); err != nil {
		t.Fatal(err)
	}
	now := at.UnixMilli()
	for i, k := range []string{"x", "y", "k"} {
		c.r.see(tid(k, 1), "m", now+int64(i), 1+float64(i)*.4, true, 1)
		c.r.see(tid(k, 1), "n", now+int64(i), 1, true, 1)
	}
	c.pn = 7
	raw, err = c.MarshalState(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	n := newC()
	if err := n.UnmarshalState(raw); err != nil || !reflect.DeepEqual(n.r, c.r) || n.pn != 7 {
		t.Fatal(err, n.r)
	}
	if again, err := n.MarshalState(1 << 20); err != nil || !bytes.Equal(again, raw) {
		t.Fatal(err)
	}
}
