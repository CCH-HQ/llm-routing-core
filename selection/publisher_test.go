package selection

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"reflect"
	"testing"
	"time"
)

func topology(multipliers map[string]float64) Topology {
	p := text
	t := Topology{Models: map[string]ModelInfo{"m": {Family: "anthropic", Price: &p}}, Cells: map[Cell]CellInfo{}, Groups: []Group{{ID: "g", Model: "m"}}}
	for k, v := range multipliers {
		t.Cells[cell(k)] = CellInfo{ProviderID: "p-" + k, Multiplier: v, ZeroRate: v <= 0}
		t.Groups[0].Members = append(t.Groups[0].Members, Member{Cell: cell(k), Weight: 1})
	}
	return t
}

func usage(key string) UsageRow {
	return UsageRow{Cell: cell(key), Model: "m", Start: at.Add(-time.Hour), Requests: 80, Attempts: 82, Failures: 2, TTFTMillis: 80 * 2500, TTFTCount: 80, SupplierUSD: 4, CacheInput: 1600000, CacheRead: 1200000, CacheWrite: 200000, CacheTheoretical: 1400000, CacheEligibleRead: 1150000}
}

func publisher(t testing.TB) *Publisher {
	t.Helper()
	p, err := NewPublisher(DefaultName, scope)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func traffic(r *rand.Rand, n int, from time.Time, names ...string) []Outcome {
	var out []Outcome
	for i := range n {
		from = from.Add(time.Duration(1+r.Intn(8)) * time.Second)
		k := r.Intn(len(names))
		o := outcome(fmt.Sprintf("%d-%d", from.UnixMilli(), i), from, names[k], names[(k+1)%len(names)])
		o.SessionID = fmt.Sprint("s", r.Intn(12))
		o.TheoreticalTokens, o.CacheReadTokens, o.CacheWriteTokens = 15000, int64(r.Intn(15000)), int64(r.Intn(4000))
		o.InputTokens, o.DeliveredWarm = 18000+int64(r.Intn(9000)), true
		if r.Intn(9) == 0 {
			o = failed(o, names[(k+1)%len(names)])
		}
		if r.Intn(11) == 0 {
			o.Raced, o.RaceLostUSD, o.PrimaryTTFT = true, .02, 40*time.Second
		}
		out = append(out, o)
	}
	return out
}

func TestPublisherLifecycle(t *testing.T) {
	p := publisher(t)
	if _, err := p.Publish(PublishInput{Version: 1, Now: at}); !errors.Is(err, ErrNotReady) {
		t.Fatal(err)
	}
	if _, err := p.MarshalState(0); !errors.Is(err, ErrNotReady) {
		t.Fatal(err)
	}
	top := topology(map[string]float64{"a": .5, "b": 1})
	if _, err := p.Initialize(InitialInput{Now: at, Topology: top}); err == nil {
		t.Fatal("expected an error")
	}
	first, err := p.Initialize(InitialInput{Version: 3, Now: at, Cursor: "c1", Topology: top, Usage: []UsageRow{usage("a"), usage("b")}})
	if err != nil || p.c == nil || p.Cursor() != "c1" {
		t.Fatal(err)
	}
	h := first.Snapshot.Header
	if h.Scope != scope || h.Function != DefaultName || h.Format != 1 || h.Version != 3 || !h.ComputedAt.Equal(at) {
		t.Fatalf("%+v", h)
	}
	same, err := p.Publish(PublishInput{Version: 4, Now: at.Add(time.Minute), Topology: top, Previous: first.Snapshot})
	if err != nil || same.Snapshot != first.Snapshot || len(same.Shares) != 2 {
		t.Fatal(err, same)
	}
	rebuilt, err := p.Publish(PublishInput{Version: 5, Now: at.Add(time.Minute), Topology: top, Previous: &Snapshot{Header: Header{Scope: Scope{"x", "y"}, Function: DefaultName, Format: 1, Version: 9}}})
	if err != nil || rebuilt.Snapshot.Version != 5 || !reflect.DeepEqual(rebuilt.Snapshot.body, first.Snapshot.body) {
		t.Fatal(err, rebuilt.Snapshot.Header)
	}
	foreign := outcome("r", at, "a")
	foreign.OrganizationID = "other"
	next, err := p.Publish(PublishInput{Version: 6, Now: at.Add(2 * time.Minute), Cursor: "c2", Topology: top, Outcomes: []Outcome{foreign, {}}, Previous: first.Snapshot})
	if err != nil || next.Snapshot != first.Snapshot || p.Cursor() != "c2" {
		t.Fatal(err)
	}
	next, err = p.Publish(PublishInput{Version: 7, Now: at.Add(3 * time.Minute), Topology: top, Outcomes: []Outcome{outcome("r", at, "a", "b")}, Previous: first.Snapshot})
	if err != nil || next.Snapshot.Version != 7 || reflect.DeepEqual(next.Snapshot.body, first.Snapshot.body) {
		t.Fatal(err)
	}
	if _, err := NewPublisher("missing", scope); err == nil {
		t.Fatal("expected an error")
	}
	if _, err := NewPublisher(DefaultName, Scope{}); err == nil {
		t.Fatal("expected an error")
	}
}

func TestStateBlob(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	top := topology(map[string]float64{"a": .5, "b": 1, "c": .2})
	p := publisher(t)
	last, err := p.Initialize(InitialInput{Version: 1, Now: at, Topology: top, Usage: []UsageRow{usage("a"), usage("b")}})
	if err != nil {
		t.Fatal(err)
	}
	now := at
	for i := range 12 {
		batch := traffic(r, 120, now, "a", "b", "c")
		now = batch[len(batch)-1].StartedAt.Add(time.Second)
		if i == 6 {
			now = now.Add(2 * time.Hour)
		}
		in := PublishInput{Version: int64(i + 2), Now: now, Cursor: fmt.Sprint(i), Topology: top, Outcomes: batch, Previous: last.Snapshot}
		blob, err := p.MarshalState(0)
		if err != nil {
			t.Fatal(err)
		}
		q := publisher(t)
		if err := q.UnmarshalState(blob); err != nil || q.Cursor() != p.Cursor() {
			t.Fatal(err)
		}
		if again, err := q.MarshalState(0); err != nil || !bytes.Equal(blob, again) {
			t.Fatal("unstable", err)
		}
		want, err := p.Publish(in)
		if err != nil {
			t.Fatal(err)
		}
		got, err := q.Publish(in)
		if err != nil || !reflect.DeepEqual(got.Snapshot.body.(*sn).k, want.Snapshot.body.(*sn).k) || !reflect.DeepEqual(got.Snapshot.body.(*sn).v, want.Snapshot.body.(*sn).v) {
			t.Fatal(i, err)
		}
		if !reflect.DeepEqual(got.Shares, want.Shares) || !reflect.DeepEqual(got.Prices, want.Prices) {
			t.Fatal(i, got.Shares, want.Shares)
		}
		last, p = want, q
	}
	if len(last.Snapshot.body.(*sn).s) == 0 || len(last.Snapshot.body.(*sn).v) == 0 {
		t.Fatal("closed sessions were not processed")
	}
	blob, err := p.MarshalState(0)
	if err != nil {
		t.Fatal(err)
	}
	for i := range blob {
		bad := bytes.Clone(blob)
		bad[i] ^= 0x41
		if err := publisher(t).UnmarshalState(bad); !errors.Is(err, ErrState) {
			t.Fatal(i, err)
		}
	}
	for _, bad := range [][]byte{nil, {}, []byte("x"), blob[:len(blob)/2], append(bytes.Clone(blob), 0)} {
		q := publisher(t)
		if err := q.UnmarshalState(bad); !errors.Is(err, ErrState) || q.c != nil {
			t.Fatal(err)
		}
	}
	other, _ := NewPublisher(DefaultName, Scope{"org2", "chat"})
	if err := other.UnmarshalState(blob); !errors.Is(err, ErrState) {
		t.Fatal(err)
	}
	if err := publisher(t).UnmarshalState(blob); err != nil {
		t.Fatal(err)
	}
	for _, limit := range []int{4000, 8000, 20000} {
		b, err := p.MarshalState(limit)
		if err != nil || len(b) > limit {
			t.Fatal(limit, len(b), err)
		}
		q := publisher(t)
		if err := q.UnmarshalState(b); err != nil {
			t.Fatal(err)
		}
		if _, err := q.Publish(PublishInput{Version: 99, Now: now, Topology: top, Outcomes: traffic(r, 5, now, "a", "b")}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.MarshalState(100); !errors.Is(err, ErrState) {
		t.Fatal(err)
	}
}

func TestStateDecoderRejectsDamage(t *testing.T) {
	r := rand.New(rand.NewSource(5))
	top := topology(map[string]float64{"a": .5, "b": 1})
	p := publisher(t)
	if _, err := p.Initialize(InitialInput{Version: 1, Now: at, Topology: top, Usage: []UsageRow{usage("a")}}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Publish(PublishInput{Version: 2, Now: at.Add(time.Hour), Topology: top, Outcomes: traffic(r, 300, at, "a", "b")}); err != nil {
		t.Fatal(err)
	}
	raw, err := p.c.MarshalState(DefaultStateLimit)
	if err != nil {
		t.Fatal(err)
	}
	snap := p.c.(*cc).mk().bytes()
	for range 4000 {
		b := bytes.Clone(raw)
		b[r.Intn(len(b))] ^= byte(1 + r.Intn(255))
		b = b[:1+r.Intn(len(b))]
		_ = newC().UnmarshalState(b)
		c := bytes.Clone(snap)
		c[r.Intn(len(c))] ^= byte(1 + r.Intn(255))
		_, _ = readSnapshot(c[:1+r.Intn(len(c))])
	}
}

func TestSnapshotEncoding(t *testing.T) {
	r := rand.New(rand.NewSource(9))
	top := topology(map[string]float64{"a": .5, "b": 1, "c": .2})
	p := publisher(t)
	if _, err := p.Initialize(InitialInput{Version: 1, Now: at, Topology: top, Usage: []UsageRow{usage("a"), usage("b")}}); err != nil {
		t.Fatal(err)
	}
	out, err := p.Publish(PublishInput{Version: 2, Now: at.Add(2 * time.Hour), Topology: top, Outcomes: traffic(r, 400, at, "a", "b", "c")})
	if err != nil {
		t.Fatal(err)
	}
	b, err := out.Snapshot.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	var s Snapshot
	if err := s.UnmarshalBinary(b); err != nil || !reflect.DeepEqual(s, *out.Snapshot) {
		t.Fatal(err)
	}
	for i := range b {
		c := bytes.Clone(b)
		c[i] ^= 0x10
		var x Snapshot
		if x.UnmarshalBinary(c) == nil {
			t.Fatal(i)
		}
	}
	in := request("r", candidate("a", .5), candidate("b", 1), candidate("c", .2))
	in.Snapshot = &s
	first := pure(DefaultName, in)
	in.Snapshot = out.Snapshot
	if d := pure(DefaultName, in); !reflect.DeepEqual(d, first) {
		t.Fatal(d, first)
	}
	foreign := *out.Snapshot
	foreign.OrganizationID = "other"
	in.Snapshot = &foreign
	got := pure(DefaultName, in)
	in.Snapshot = nil
	if d := pure(DefaultName, in); !reflect.DeepEqual(got, d) {
		t.Fatal(got, d)
	}
}

func TestRecoveryFromAggregates(t *testing.T) {
	r := rand.New(rand.NewSource(11))
	top := topology(map[string]float64{"a": .5, "b": .6})
	p := publisher(t)
	if err := p.UnmarshalState([]byte("damaged")); !errors.Is(err, ErrState) {
		t.Fatal(err)
	}
	if _, err := p.Initialize(InitialInput{Version: 1, Now: at, Topology: top, Usage: []UsageRow{usage("a"), usage("b")}}); err != nil {
		t.Fatal(err)
	}
	batch := traffic(r, 4000, at, "a", "b")
	for i := range batch {
		if batch[i].Primary == cell("a") {
			batch[i] = failed(batch[i], "b")
		}
	}
	out, err := p.Publish(PublishInput{Version: 2, Now: batch[len(batch)-1].StartedAt, Topology: top, Outcomes: batch})
	if err != nil {
		t.Fatal(err)
	}
	k := out.Snapshot.body.(*sn).k
	if k[cell("a")].ff < .9 || k[cell("b")].ff > .3 {
		t.Fatalf("%+v %+v", k[cell("a")], k[cell("b")])
	}
	for _, s := range out.Shares {
		if want := map[string]float64{"a": 0, "b": 1}[s.KeyID]; math.Abs(s.Probability-want) > 1e-9 {
			t.Fatal(out.Shares)
		}
	}
}

func TestPeriodicJobsFollowClock(t *testing.T) {
	top := topology(map[string]float64{"a": .5, "b": .6})
	p := publisher(t)
	if _, err := p.Initialize(InitialInput{Version: 1, Now: at, Topology: top}); err != nil {
		t.Fatal(err)
	}
	turns := func(n int, from time.Time, id string) (out []Outcome) {
		for i := range n {
			o := outcome(fmt.Sprint(id, i), from.Add(time.Duration(i)*time.Minute), "a", "b")
			o.SessionID = id
			out = append(out, o)
		}
		return out
	}
	size := func(d time.Duration, o []Outcome) int {
		out, err := p.Publish(PublishInput{Version: 2, Now: at.Add(d), Topology: top, Outcomes: o})
		if err != nil {
			t.Fatal(err)
		}
		return len(out.Snapshot.body.(*sn).s)
	}
	if n := size(5*time.Minute, turns(4, at, "s")); n != 0 {
		t.Fatal(n)
	}
	if n := size(60*time.Minute, turns(1, at.Add(59*time.Minute), "t")); n != 0 {
		t.Fatal(n)
	}
	if n := size(64*time.Minute, turns(1, at.Add(63*time.Minute), "u")); n != 0 {
		t.Fatal(n)
	}
	if n := size(66*time.Minute, turns(1, at.Add(65*time.Minute), "v")); n == 0 {
		t.Fatal(n)
	}
	before := p.c.(*cc).v1["m"].z
	size(69*time.Minute, turns(1, at.Add(69*time.Minute), "w"))
	if v := p.c.(*cc).v1["m"].z; v != before {
		t.Fatal(v, before)
	}
	size(74*time.Minute, turns(1, at.Add(74*time.Minute), "w"))
	if v := p.c.(*cc).v1["m"].z; v != before {
		t.Fatal(v, before)
	}
	size(75*time.Minute, turns(1, at.Add(75*time.Minute), "w"))
	if v := p.c.(*cc).v1["m"].z; math.Abs(v/before-.9988) > 1e-12 {
		t.Fatal(v, before)
	}
}

func TestFadingFollowsElapsedTime(t *testing.T) {
	table := func() *cc {
		c := newC()
		c.v1["m"], c.v2[sb{"m", 1}], c.v3[vk{"m", "k", 1}] = &lz{2, 4}, &lz{3, 5}, &lz{6, 7}
		return c
	}
	for _, cadence := range []time.Duration{10 * time.Second, time.Minute, 3 * time.Minute, 7 * time.Minute, 9 * time.Minute, 10 * time.Minute, 15 * time.Minute, 19 * time.Minute, time.Hour, 5 * time.Hour} {
		c := table()
		for d := time.Duration(0); d <= 45*time.Hour; d += cadence {
			c.fade(at.Add(d).UnixMilli())
		}
		last := (45 * time.Hour / cadence) * cadence
		want := math.Pow(.9988, 1+float64(last/(10*time.Minute)))
		for _, v := range [][2]float64{{c.v1["m"].l, 2}, {c.v1["m"].z, 4}, {c.v2[sb{"m", 1}].l, 3}, {c.v2[sb{"m", 1}].z, 5}, {c.v3[vk{"m", "k", 1}].l, 6}, {c.v3[vk{"m", "k", 1}].z, 7}} {
			if math.Abs(v[0]/v[1]/want-1) > 1e-9 {
				t.Fatal(cadence, v, want)
			}
		}
	}
	c, old, last := table(), 4., int64(-1)
	for i := range 3000 {
		now := at.Add(time.Duration(i) * time.Minute).UnixMilli()
		c.fade(now)
		if last < 0 || now-last >= 600000 {
			old, last = old*.9988, now
		}
		if c.v1["m"].z != old {
			t.Fatal("a one minute cadence must give the plain steps", i, c.v1["m"].z, old)
		}
	}
	c = table()
	c.fade(at.UnixMilli())
	z := c.v1["m"].z
	c.fade(at.Add(-time.Hour).UnixMilli())
	if c.v1["m"].z != z || c.dc != at.UnixMilli() {
		t.Fatal("clock moved back", c.v1["m"].z, c.dc)
	}
}

func TestMonthlyKeyReplacement(t *testing.T) {
	const keysPerMonth = 60
	p := publisher(t)
	price := text
	top := func(month int) Topology {
		x := Topology{Models: map[string]ModelInfo{"m": {Family: "anthropic", Price: &price}}, Cells: map[Cell]CellInfo{}, Groups: []Group{{ID: "g", Model: "m"}}}
		for i := range keysPerMonth {
			c := cell(fmt.Sprintf("k%02d-%02d", month, i))
			x.Cells[c] = CellInfo{ProviderID: "p", Multiplier: .5}
			x.Groups[0].Members = append(x.Groups[0].Members, Member{Cell: c})
		}
		return x
	}
	var rows []UsageRow
	for c := range top(0).Cells {
		u := usage("a")
		u.Cell = c
		rows = append(rows, u)
	}
	if _, err := p.Initialize(InitialInput{Version: 1, Now: at, Topology: top(0), Usage: rows}); err != nil {
		t.Fatal(err)
	}
	blob, version := 0, int64(1)
	for month := range 12 {
		start := at.Add(time.Duration(month) * 30 * 24 * time.Hour)
		x := top(month)
		for day := range 8 {
			for part := range 4 {
				now := start.Add(time.Duration(day)*24*time.Hour + time.Duration(part)*6*time.Hour)
				var batch []Outcome
				for i := range keysPerMonth {
					a, b := x.Groups[0].Members[i].Cell, x.Groups[0].Members[(i+1)%keysPerMonth].Cell
					for turn := range 2 {
						o := outcome(fmt.Sprint(month, day, part, i, turn), now.Add(time.Duration(turn)*time.Minute-2*time.Hour), "a")
						o.Chain, o.Primary, o.Delivered, o.SessionID = []Cell{a, b}, a, a, fmt.Sprint("s", month, day, part, i)
						batch = append(batch, o)
					}
				}
				version++
				out, err := p.Publish(PublishInput{Version: version, Now: now, Topology: x, Outcomes: batch})
				if err != nil {
					t.Fatal(err)
				}
				c, s := p.c.(*cc), out.Snapshot.body.(*sn)
				if len(c.k) != keysPerMonth || len(s.k) != keysPerMonth || len(c.m["m"].ks) != keysPerMonth {
					t.Fatal(month, day, len(c.k), len(s.k), len(c.m["m"].ks))
				}
				for k := range c.v3 {
					if _, ok := x.Cells[cell(k.k)]; !ok {
						t.Fatal("table row of a removed key", month, day, k)
					}
				}
				for k := range s.v {
					if _, ok := x.Cells[cell(k.k)]; !ok {
						t.Fatal("published row of a removed key", month, day, k)
					}
				}
			}
		}
		var w wr
		c := p.c.(*cc)
		c.head(&w, cells(c.k), 0)
		if month == 0 {
			blob = len(w.b)
		}
		if len(w.b) > blob*11/10 || len(c.q) > 8000+keysPerMonth*32 {
			t.Fatal("state grows", month, blob, len(w.b), len(c.q))
		}
	}
	c := p.c.(*cc)
	x := top(11)
	old := c.k[x.Groups[0].Members[0].Cell]
	x.Cells = map[Cell]CellInfo{}
	c.t = x
	c.prune(at.Add(1000 * 24 * time.Hour).UnixMilli())
	if c.k[x.Groups[0].Members[0].Cell] != old || len(c.k) != keysPerMonth {
		t.Fatal("an empty catalog must not remove state")
	}
}

func TestRemovedKeyIsKeptForAWhile(t *testing.T) {
	full := topology(map[string]float64{"a": .5, "b": .6, "idle": .7})
	small := topology(map[string]float64{"b": .6, "c": .7, "idle": .7})
	p := publisher(t)
	if _, err := p.Initialize(InitialInput{Version: 1, Now: at, Topology: full, Usage: []UsageRow{usage("a"), usage("idle")}}); err != nil {
		t.Fatal(err)
	}
	version := int64(1)
	step := func(d time.Duration, top Topology, key string) *sn {
		version++
		out, err := p.Publish(PublishInput{Version: version, Now: at.Add(d), Topology: top, Outcomes: []Outcome{outcome(fmt.Sprint(version), at.Add(d), key, "b")}})
		if err != nil {
			t.Fatal(err)
		}
		return out.Snapshot.body.(*sn)
	}
	step(time.Hour, full, "a")
	for _, k := range []struct {
		after time.Duration
		kept  bool
	}{{24 * time.Hour, true}, {72 * time.Hour, true}, {73*time.Hour - time.Minute, true}, {73*time.Hour + 5*time.Minute, false}} {
		s := step(k.after, small, "b")
		if (s.k[cell("a")] != nil) != k.kept || (p.c.(*cc).k[cell("a")] != nil) != k.kept {
			t.Fatal(k)
		}
		if s.k[cell("idle")] == nil || s.k[cell("b")] == nil {
			t.Fatal("a key that is still configured was removed", k)
		}
	}
	raw, err := p.MarshalState(0)
	if err != nil {
		t.Fatal(err)
	}
	q := publisher(t)
	if err := q.UnmarshalState(raw); err != nil {
		t.Fatal(err)
	}
	for c, v := range p.c.(*cc).k {
		if q.c.(*cc).k[c] == nil || q.c.(*cc).k[c].la != v.la || v.la == 0 {
			t.Fatal(c, v.la)
		}
	}
}

func TestRemovedModelLeavesNothing(t *testing.T) {
	top := topology(map[string]float64{"a": .5, "b": .6})
	p := publisher(t)
	if _, err := p.Initialize(InitialInput{Version: 1, Now: at, Topology: top}); err != nil {
		t.Fatal(err)
	}
	var batch []Outcome
	for i := range 4 {
		o := outcome(fmt.Sprint("x", i), at.Add(time.Duration(i)*time.Minute), "a", "b")
		o.Model, o.SessionID = "gone", "s"
		o.Chain, o.Primary, o.Delivered = []Cell{{"a", "gone"}, {"b", "gone"}}, Cell{"a", "gone"}, Cell{"a", "gone"}
		batch = append(batch, o)
	}
	top.Models["gone"] = top.Models["m"]
	top.Cells[Cell{"a", "gone"}], top.Cells[Cell{"b", "gone"}] = CellInfo{Multiplier: 1}, CellInfo{Multiplier: 1}
	if _, err := p.Publish(PublishInput{Version: 2, Now: at.Add(2 * time.Hour), Topology: top, Outcomes: batch}); err != nil {
		t.Fatal(err)
	}
	c := p.c.(*cc)
	if c.m["gone"] == nil || c.v1["gone"] == nil || len(c.s) == 0 {
		t.Fatal("the case must build tables")
	}
	delete(top.Models, "gone")
	delete(top.Cells, Cell{"a", "gone"})
	delete(top.Cells, Cell{"b", "gone"})
	if _, err := p.Publish(PublishInput{Version: 3, Now: at.Add(80 * time.Hour), Topology: top, Outcomes: []Outcome{outcome("y", at.Add(80*time.Hour), "a", "b")}}); err != nil {
		t.Fatal(err)
	}
	if c.m["gone"] != nil || c.v1["gone"] != nil || len(c.s) != 0 || len(c.ps) != 0 || len(c.v2) != 0 || c.k[Cell{"a", "gone"}] != nil || c.m["m"] == nil {
		t.Fatal(len(c.m), len(c.s), len(c.v2))
	}
}

func sessions(r *rand.Rand, from time.Time, names []string, each int) (out []Outcome) {
	for turn := range each {
		for i, k := range names {
			o := outcome(fmt.Sprint(from.UnixMilli(), "-", turn, "-", i), from.Add(time.Duration(turn*len(names)+i)*time.Second), k, names[(i+1)%len(names)])
			o.SessionID, o.TheoreticalTokens, o.CacheReadTokens, o.DeliveredWarm = "s"+k, 18000, 16000+int64(r.Intn(1000)), true
			out = append(out, o)
		}
	}
	return out
}

func TestSharesCoverLargePools(t *testing.T) {
	r := rand.New(rand.NewSource(23))
	mul, names := map[string]float64{}, []string{}
	for i := range 40 {
		names = append(names, fmt.Sprintf("k%02d", i))
		mul[names[i]] = .5
	}
	top := topology(mul)
	p := publisher(t)
	if _, err := p.Initialize(InitialInput{Version: 1, Now: at, Topology: top}); err != nil {
		t.Fatal(err)
	}
	var out Publication
	var err error
	for i := range 6 {
		from := at.Add(time.Duration(i) * 10 * time.Minute)
		if out, err = p.Publish(PublishInput{Version: int64(i + 2), Now: from.Add(9 * time.Minute), Topology: top, Outcomes: sessions(r, from, names, 4)}); err != nil {
			t.Fatal(err)
		}
	}
	sum := 0.
	for _, s := range out.Shares {
		if s.Probability <= 0 {
			t.Fatal("a key with bound sessions has no share", s)
		}
		sum += s.Probability
	}
	if len(out.Shares) != 40 || math.Abs(sum-1) > 1e-9 {
		t.Fatal(len(out.Shares), sum)
	}
}

func TestShareTableFollowsKeyChanges(t *testing.T) {
	r := rand.New(rand.NewSource(29))
	p := publisher(t)
	if _, err := p.Initialize(InitialInput{Version: 1, Now: at, Topology: topology(map[string]float64{"a": 1})}); err != nil {
		t.Fatal(err)
	}
	for round := range 10 {
		mul, names := map[string]float64{}, []string{}
		for i := range 30 {
			names = append(names, fmt.Sprintf("d%d-%02d", round, i))
			mul[names[i]] = .5
		}
		top := topology(mul)
		var out Publication
		var err error
		for part := range 3 {
			from := at.Add(time.Duration(round)*30*time.Minute + time.Duration(part)*10*time.Minute)
			if out, err = p.Publish(PublishInput{Version: int64(round*10 + part + 2), Now: from.Add(9 * time.Minute), Topology: top, Outcomes: sessions(r, from, names, 4)}); err != nil {
				t.Fatal(err)
			}
		}
		n := 0
		for _, s := range out.Shares {
			if s.Probability > 0 {
				n++
			}
		}
		if n != 30 {
			t.Fatal("round", round, "keys with a share", n)
		}
		for _, m := range p.c.(*cc).d[dk{"g", "m"}].i {
			for k := range m {
				if _, ok := mul[k]; !ok {
					t.Fatal("removed key in the table", round, k)
				}
			}
		}
	}
}

func TestShareTableEvictsTheLightest(t *testing.T) {
	c := newC()
	c.t = topology(map[string]float64{"a": 1})
	c.q["s"] = &lv{}
	add := func(k string, n int) {
		c.q["s"].k = k
		for range n {
			o := outcome("r", at, k)
			o.SessionID = "s"
			c.note(&o, c.mod("m"))
		}
	}
	for i := range 64 {
		add(fmt.Sprintf("k%02d", i), 2+i)
	}
	add("new", 1)
	m := c.d[dk{"g", "m"}].i[sz(20000)]
	if _, ok := m["k00"]; ok || len(m) != 64 || m["new"] != 1 || m["k01"] != 3 {
		t.Fatal(len(m), m["new"], m["k01"])
	}
	add("k01", 1)
	add("next", 1)
	if _, ok := m["new"]; ok || m["next"] != 1 || m["k01"] != 4 {
		t.Fatal(m)
	}
	c.t = Topology{}
	c.age(at.UnixMilli())
	c.age(at.Add(8 * time.Hour).UnixMilli())
	for k, v := range m {
		if v < .01 {
			t.Fatal(k, v)
		}
	}
	if _, ok := m["next"]; ok {
		t.Fatal("light entry kept", len(m))
	}
}

func TestDominantModelOfSharedCell(t *testing.T) {
	top := topology(map[string]float64{"a": 1})
	c := newC()
	rows := []UsageRow{}
	for i, n := range []int64{50, 40, 60, 55} {
		u := usage("a")
		u.Model, u.Requests, u.Attempts = fmt.Sprint("m", i), n, n
		rows = append(rows, u)
		top.Models[u.Model] = top.Models["m"]
	}
	c.Initialize(InitialInput{Version: 1, Now: at, Topology: top, Usage: rows})
	if c.k[cell("a")].m != "m2" {
		t.Fatal(c.k[cell("a")].m)
	}
}

func TestLongRunningModelsRaiseSlowThreshold(t *testing.T) {
	top := topology(map[string]float64{"a": .5, "b": .6, "c": .7})
	top.Models["i"] = ModelInfo{Family: "other"}
	for _, k := range []string{"a", "b"} {
		top.Cells[Cell{k, "i"}] = CellInfo{ProviderID: k, Multiplier: .5}
	}
	p := publisher(t)
	if _, err := p.Initialize(InitialInput{Version: 1, Now: at, Topology: top}); err != nil {
		t.Fatal(err)
	}
	var batch []Outcome
	for i := range 20 {
		o := outcome(fmt.Sprint("i", i), at.Add(time.Duration(i)*time.Second), "b", "a")
		o.Model, o.Primary, o.Delivered, o.Chain = "i", Cell{"b", "i"}, Cell{"b", "i"}, []Cell{{"b", "i"}, {"a", "i"}}
		o.Raced, o.PrimaryTTFT, o.InputTokens, o.OutputTokens = true, 35*time.Second, 0, 0
		batch = append(batch, o)
	}
	for i := range 12 {
		for _, k := range []string{"a", "b", "c"} {
			batch = append(batch, outcome(fmt.Sprint("t", i, k), at.Add(time.Duration(i)*time.Second), k, "a"))
		}
	}
	for i := range 25 {
		o := outcome(fmt.Sprint("x", i), at.Add(time.Duration(20+i)*time.Second), "b", "c")
		o.Raced, o.RaceLostUSD, o.PrimaryTTFT, o.Delivered = true, .01, 45*time.Second, cell("c")
		batch = append(batch, o)
	}
	out, err := p.Publish(PublishInput{Version: 2, Now: at.Add(time.Minute), Topology: top, Outcomes: batch})
	if err != nil {
		t.Fatal(err)
	}
	m := out.Snapshot.body.(*sn).m
	if m["i"].th < 65000 || m["m"].th != 30000 {
		t.Fatal(m["i"].th, m["m"].th)
	}
	e := engine(t, nil)
	in := request("r", Candidate{Cell: Cell{"b", "i"}, Multiplier: .5}, Candidate{Cell: Cell{"a", "i"}, Multiplier: .6})
	in.Request.Model, in.Request.Family, in.Snapshot, in.Request.Now = "i", "other", out.Snapshot, at.Add(time.Minute)
	e.Decide(t.Context(), in)
	q := HotRequest{Scope: scope, Cells: []Cell{{"b", "i"}}, Now: at.Add(time.Minute)}
	for i, k := range []struct {
		seconds, count, alarm int
	}{{36, 6, 0}, {120, 6, 2}, {35, 2, 0}} {
		for j := range k.count {
			o := batch[0]
			o.RequestID, o.StartedAt, o.PrimaryTTFT = fmt.Sprint("y", i, j), at.Add(time.Duration(60+i*20+j)*time.Second), time.Duration(k.seconds)*time.Second
			if err := e.OnOutcome(t.Context(), o, o.StartedAt); err != nil {
				t.Fatal(err)
			}
		}
		s, _ := e.store.Read(t.Context(), q)
		if s.Cells[0].State.Alarm != k.alarm {
			t.Fatal(k, s.Cells[0].State)
		}
	}
}

func TestUpstreamNamesMayDiffer(t *testing.T) {
	p := publisher(t)
	top := topology(nil)
	x, y := Cell{"a", "x"}, Cell{"b", "y"}
	top.Cells[x], top.Cells[y] = CellInfo{Multiplier: .5}, CellInfo{Multiplier: .5}
	top.Groups[0].Members = []Member{{Cell: x}, {Cell: y}}
	if _, err := p.Initialize(InitialInput{Version: 1, Now: at, Topology: top}); err != nil {
		t.Fatal(err)
	}
	var batch []Outcome
	for i := range 40 {
		o := outcome(fmt.Sprint(i), at.Add(time.Duration(i)*time.Second), "a")
		o.Chain, o.Primary, o.Delivered = []Cell{x, y}, x, y
		o.PrimaryFailed, o.PrimaryFailureUSD = true, .05
		batch = append(batch, o)
	}
	out, err := p.Publish(PublishInput{Version: 2, Now: at.Add(time.Minute), Topology: top, Outcomes: batch})
	if err != nil {
		t.Fatal(err)
	}
	k := out.Snapshot.body.(*sn).k
	if k[x].ff < .9 || k[y].ff > .1 || len(k) != 2 {
		t.Fatal(k)
	}
	in := request("r", Candidate{Cell: x, Multiplier: .5, Price: &text}, Candidate{Cell: y, Multiplier: .5, Price: &text})
	in.Snapshot, in.ReadOnly = out.Snapshot, true
	if got := keys(in, pure(DefaultName, in)); got[0] != "b" {
		t.Fatal(got)
	}
}

func TestShares(t *testing.T) {
	r := rand.New(rand.NewSource(17))
	sum := func(p Publication) map[string]float64 {
		m, s := map[string]float64{}, 0.
		for _, v := range p.Shares {
			if v.GroupID != "g" || v.Model != "m" {
				t.Fatal(v)
			}
			m[v.KeyID] += v.Probability
			s += v.Probability
		}
		if math.Abs(s-1) > 1e-9 {
			t.Fatal(p.Shares)
		}
		return m
	}
	run := func(mul map[string]float64, names ...string) map[string]float64 {
		p := publisher(t)
		top := topology(mul)
		first, err := p.Initialize(InitialInput{Version: 1, Now: at, Topology: top, Usage: []UsageRow{usage("a"), usage("b"), usage("c")}})
		if err != nil {
			t.Fatal(err)
		}
		sum(first)
		out, err := p.Publish(PublishInput{Version: 2, Now: at.Add(time.Hour), Topology: top, Outcomes: traffic(r, 400, at, names...)})
		if err != nil {
			t.Fatal(err)
		}
		again, err := p.Publish(PublishInput{Version: 3, Now: at.Add(time.Hour), Topology: top, Previous: out.Snapshot})
		if err != nil || !reflect.DeepEqual(again.Shares, out.Shares) {
			t.Fatal(err, again.Shares, out.Shares)
		}
		return sum(out)
	}
	if s := run(map[string]float64{"a": .2, "b": 3, "c": 4}, "a", "b", "c"); s["a"] < .5 {
		t.Fatal(s)
	}
	if s := run(map[string]float64{"a": .2, "b": 0, "c": 1}, "a", "c"); s["b"] != 1 {
		t.Fatal(s)
	}
	if s := run(map[string]float64{"a": .2, "b": 0, "c": 0}, "a", "b"); math.Abs(s["b"]+s["c"]-1) > 1e-9 || s["a"] != 0 {
		t.Fatal(s)
	}
	if s := run(map[string]float64{"a": 1}, "a", "b"); s["a"] != 1 {
		t.Fatal(s)
	}
}

func TestPrices(t *testing.T) {
	top := topology(map[string]float64{"a": .5, "b": 1, "c": 2, "z": 0})
	top.Models["free"] = ModelInfo{}
	top.Groups = append(top.Groups, Group{ID: "h", Model: "free", Members: []Member{{Cell: Cell{"a", "free"}}}})
	top.Cells[Cell{"a", "free"}] = CellInfo{Multiplier: 1}
	p := publisher(t)
	out, err := p.Initialize(InitialInput{Version: 1, Now: at, Topology: top})
	if err != nil || len(out.Prices) != 0 {
		t.Fatal(err, out.Prices)
	}
	out, err = p.Initialize(InitialInput{Version: 1, Now: at, Topology: top, Usage: []UsageRow{usage("a"), usage("b"), usage("c")}})
	if err != nil || len(out.Prices) != 4 {
		t.Fatal(err, out.Prices)
	}
	m := map[string]float64{}
	for _, v := range out.Prices {
		m[v.KeyID] = v.USD
	}
	if m["z"] != 0 || m["a"] <= 0 || math.Abs(m["b"]/m["a"]-2) > 1e-9 || math.Abs(m["c"]/m["a"]-4) > 1e-9 || m["b"] > text.Output || m["b"] < text.CacheRead {
		t.Fatal(m)
	}
}

func TestBaseline(t *testing.T) {
	p, err := NewPublisher(BaselineName, scope)
	if err != nil {
		t.Fatal(err)
	}
	top := Topology{Groups: []Group{{ID: "g", Model: "m", Members: []Member{{cell("a"), 2, 5}, {cell("b"), 1, 30}, {cell("c"), 1, 10}}}, {ID: "e"}}}
	out, err := p.Initialize(InitialInput{Version: 1, Now: at, Topology: top})
	if err != nil || len(out.Shares) != 3 || out.Shares[0].Probability != 0 || out.Shares[1].Probability != .75 || out.Snapshot.Function != BaselineName {
		t.Fatal(err, out)
	}
	if out, err = p.Publish(PublishInput{Version: 2, Now: at, Topology: top}); err != nil || len(out.Shares) != 3 {
		t.Fatal(err)
	}
	b, err := p.MarshalState(0)
	if err != nil {
		t.Fatal(err)
	}
	q, _ := NewPublisher(BaselineName, scope)
	if err := q.UnmarshalState(b); err != nil || q.c == nil {
		t.Fatal(err)
	}
	if err := publisher(t).UnmarshalState(b); !errors.Is(err, ErrState) {
		t.Fatal(err)
	}
	raw, err := out.Snapshot.MarshalBinary()
	var s Snapshot
	if err != nil || s.UnmarshalBinary(raw) != nil || s.Header != out.Snapshot.Header {
		t.Fatal(err, s)
	}
}

type brokenCalculator struct{ original }

func (brokenCalculator) Publish(PublishInput) Publication { panic("x") }

func TestPublisherRecoversFromPanic(t *testing.T) {
	name := t.Name()
	_ = Register(name, Functions{Version: 1, Hot: originalOrder, Outcome: originalOutcome, New: func() Calculator { return brokenCalculator{} }})
	p, err := NewPublisher(name, scope)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Initialize(InitialInput{Version: 1, Now: at}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Publish(PublishInput{Version: 2, Now: at}); !errors.Is(err, ErrUnavailable) || p.c != nil {
		t.Fatal(err)
	}
}

func TestPublisherMemoryIsBounded(t *testing.T) {
	top := topology(map[string]float64{"a": .5, "b": 1})
	c := newC()
	c.Initialize(InitialInput{Version: 1, Now: at, Topology: top})
	var batch []Outcome
	const n = 110000
	for i := range n {
		o := outcome(fmt.Sprint(i), at.Add(time.Duration(i)*20*time.Millisecond), "a", "b")
		o.SessionID = fmt.Sprint("s", i)
		if i%2 == 0 {
			o.Primary = Cell{fmt.Sprint("k", i), "m"}
			o.Delivered = o.Primary
		}
		batch = append(batch, o)
	}
	c.Publish(PublishInput{Version: 2, Now: at.Add(time.Hour), Topology: top, Outcomes: batch})
	if len(c.e) != 20000 || len(c.q) != 50000 || len(c.k) != 50000 || len(c.m["m"].ks) > len(c.k) || len(c.v3) > 100000 {
		t.Fatal(len(c.e), len(c.q), len(c.k), len(c.m["m"].ks), len(c.v3))
	}
	if _, ok := c.q[fmt.Sprint("s", n-1)]; !ok {
		t.Fatal("newest session was removed")
	}
	b, err := c.MarshalState(1 << 20)
	if err != nil || len(b) > 1<<20 {
		t.Fatal(len(b), err)
	}
	d := newC()
	if err := d.UnmarshalState(b); err != nil || len(d.k) == 0 {
		t.Fatal(err, len(d.k))
	}
}

func large(models, keys, groups int) (Publication, []UsageRow) {
	p, _ := NewPublisher(DefaultName, scope)
	in := bulk(models, keys, groups)
	out, _ := p.Initialize(in)
	return out, in.Usage
}

func bulk(models, keys, groups int) InitialInput {
	in := InitialInput{Version: 1, Now: at, Topology: Topology{Models: map[string]ModelInfo{}, Cells: map[Cell]CellInfo{}}}
	for m := range models {
		name := fmt.Sprintf("m%03d", m)
		in.Topology.Models[name] = ModelInfo{Family: "anthropic", Price: &text}
		for g := range groups {
			gr := Group{ID: fmt.Sprint("g", g), Model: name}
			for k := range keys {
				gr.Members = append(gr.Members, Member{Cell: Cell{fmt.Sprintf("k%03d-%d", k, g), name}})
			}
			in.Topology.Groups = append(in.Topology.Groups, gr)
			for k, v := range gr.Members {
				in.Topology.Cells[v.Cell] = CellInfo{ProviderID: fmt.Sprint("p", k%7), Multiplier: .2 + float64(k)/50}
				u := usage("a")
				u.Cell, u.Model = v.Cell, name
				in.Usage = append(in.Usage, u)
			}
		}
	}
	return in
}

func BenchmarkPublish(b *testing.B) {
	in := bulk(40, 20, 10)
	p, _ := NewPublisher(DefaultName, scope)
	last, err := p.Initialize(in)
	if err != nil {
		b.Fatal(err)
	}
	r := rand.New(rand.NewSource(1))
	var batch []Outcome
	for i := range 20000 {
		g := in.Topology.Groups[r.Intn(len(in.Topology.Groups))]
		k := r.Intn(len(g.Members))
		o := outcome(fmt.Sprint(i), at.Add(time.Duration(i)*time.Millisecond), "a")
		o.GroupID, o.Model, o.SessionID = g.ID, g.Model, fmt.Sprint("s", r.Intn(4000))
		o.Primary, o.Delivered = g.Members[k].Cell, g.Members[k].Cell
		o.Chain = []Cell{o.Primary, g.Members[(k+1)%len(g.Members)].Cell, g.Members[(k+2)%len(g.Members)].Cell}
		o.TheoreticalTokens, o.CacheReadTokens = 15000, int64(r.Intn(15000))
		batch = append(batch, o)
	}
	b.ReportAllocs()
	n := 0
	for b.Loop() {
		n++
		in := PublishInput{Version: int64(n + 1), Now: at.Add(time.Duration(n) * time.Minute), Topology: in.Topology, Outcomes: batch, Previous: last.Snapshot}
		last, err = p.Publish(in)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkState(b *testing.B) {
	p, _ := NewPublisher(DefaultName, scope)
	if _, err := p.Initialize(bulk(40, 20, 10)); err != nil {
		b.Fatal(err)
	}
	size := 0
	for b.Loop() {
		raw, err := p.MarshalState(16 << 20)
		if err != nil {
			b.Fatal(err)
		}
		size = len(raw)
		if err := p.UnmarshalState(raw); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(size), "bytes")
}
