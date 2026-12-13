package selection

import (
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"testing"
	"time"
)

// slightlyWorse is a key without alarm or failure streak whose recent failures and first-token time make the ranking
// prefer another zero-rate key.
func slightlyWorse() CellState {
	s := seasoned(20)
	s.FailureRate, s.TTFTMillis, s.FailureStreak = .2, 9000, 1
	return s
}

// conversation is a later request of a conversation bound to the given key, with both zero-rate keys warm.
func conversation(id, bound string, st map[string]CellState) HotInput {
	in := withState(request(id, zeroRate(candidate("y", 1)), zeroRate(candidate("z", 1)), candidate("a", .5)), st)
	in.Request.TurnIndex, in.Request.Theoretical = 6, 18000
	other := map[string]string{"y": "z", "z": "y"}[bound]
	in.Session = Session{ID: "s", BoundKey: bound, Warm: []WarmKey{{KeyID: bound, ProviderID: "p-" + bound, At: at.Add(-20 * time.Second)}, {KeyID: other, ProviderID: "p-" + other, At: at.Add(-3 * time.Minute)}}, BoundPrefix: 18000}
	return in
}

// unheld returns the decision without the hold.
func unheld(in HotInput) Decision {
	old := hold
	defer func() { hold = old }()
	hold.prefix = 1e300
	return pure(DefaultName, in)
}

func TestZeroRatePingPongStaysOnBoundKey(t *testing.T) {
	bound, switches, held := "y", 0, 0
	for turn := range 12 {
		st := map[string]CellState{"y": seasoned(20), "z": seasoned(20), "a": seasoned(20)}
		worse := "y"
		if turn%2 == 1 {
			worse = "z"
		}
		st[worse] = slightlyWorse()
		in := conversation(fmt.Sprint("r", turn), bound, st)
		d := pure(DefaultName, in)
		got := keys(in, d)
		if !slices.Equal(got, []string{bound, map[string]string{"y": "z", "z": "y"}[bound], "a"}) {
			t.Fatalf("turn %d: %v", turn, got)
		}
		if worse == bound {
			if d.Hold != HoldHeld || keys(in, unheld(in))[0] == bound {
				t.Fatalf("turn %d: %v, the ranking alone keeps %s", turn, d.Hold, bound)
			}
			held++
		} else if d.Hold != HoldKept {
			t.Fatalf("turn %d: %v", turn, d.Hold)
		}
		if got[0] != bound {
			switches++
			bound = got[0]
		}
	}
	if switches != 0 || held != 6 {
		t.Fatal(switches, held)
	}
}

func TestZeroRateBoundKeyLeavesOnAlarmOrStreak(t *testing.T) {
	slow := seasoned(20)
	slow.Alarm, slow.AlarmAt, slow.SlowRate, slow.TTFTMillis = 2, at.UnixMilli()-60000, .8, 40000
	broken := seasoned(20)
	broken.Alarm, broken.AlarmAt, broken.FailureRate, broken.FailureStreak = 3, at.UnixMilli()-60000, .6, 3
	streak := seasoned(20)
	streak.FailureRate, streak.FailureStreak = .36, 1
	streak.OkAt, streak.FailAts = at.UnixMilli()-9000, [4]int64{at.UnixMilli() - 2000, at.UnixMilli() - 5000, at.UnixMilli() - 9000, at.UnixMilli() - 9500}
	trial := seasoned(5)
	trial.TrialResult, trial.TrialAt, trial.FailureRate = -1, at.UnixMilli()-60000, .2
	for _, c := range []struct {
		name string
		s    CellState
		want Hold
	}{
		{"slow alarm", slow, HoldLeftAlarm},
		{"failure alarm", broken, HoldLeftAlarm},
		{"failure streak", streak, HoldLeftFailures},
		{"failed first requests", trial, HoldLeftAlarm},
	} {
		in := conversation("r", "y", map[string]CellState{"y": c.s, "z": seasoned(20), "a": seasoned(20)})
		d := pure(DefaultName, in)
		if got := keys(in, d); d.Hold != c.want || got[0] != "z" || !slices.Contains(got, "y") {
			t.Fatal(c.name, got, d.Hold)
		}
		if u := unheld(in); !slices.Equal(u.Order, d.Order) || !reflect.DeepEqual(u.Mutation, d.Mutation) {
			t.Fatal(c.name, u.Order, d.Order)
		}
	}
	expired := slow
	expired.AlarmAt, expired.CheckedAt = at.UnixMilli()-31*60000, at.UnixMilli()-31*60000
	in := conversation("r", "y", map[string]CellState{"y": expired, "z": seasoned(20), "a": seasoned(20)})
	if d := pure(DefaultName, in); d.Hold == HoldLeftAlarm || keys(in, d)[0] != "y" {
		t.Fatal(keys(in, d), d.Hold)
	}
}

func TestZeroRateHoldNeedsWarmBoundKeyAndPrefix(t *testing.T) {
	st := map[string]CellState{"y": slightlyWorse(), "z": seasoned(20), "a": seasoned(20)}
	for _, c := range []struct {
		name string
		f    func(*HotInput)
	}{
		{"no reusable prefix", func(in *HotInput) { in.Request.Theoretical, in.Session.BoundPrefix = 0, 0 }},
		{"short reusable prefix", func(in *HotInput) { in.Request.Theoretical, in.Session.BoundPrefix = 900, 900 }},
		{"prefix answered by another key", func(in *HotInput) { in.Session.BoundPrefix = 0 }},
		{"first turn", func(in *HotInput) { in.Request.TurnIndex = 1 }},
		{"no session", func(in *HotInput) { in.Session = Session{} }},
		{"bound key not warm", func(in *HotInput) { in.Session.Warm = in.Session.Warm[1:] }},
		{"bound key not a candidate", func(in *HotInput) { in.Session.BoundKey = "x"; in.Session.Warm[0].KeyID = "x" }},
		{"bound to a priced key", func(in *HotInput) { in.Session.BoundKey = "a"; in.Session.Warm[0].KeyID = "a" }},
		{"single zero-rate key", func(in *HotInput) {
			in.Candidates = in.Candidates[:1:1]
			in.Candidates = append(in.Candidates, candidate("a", .5), candidate("b", .6))
			in.State.Cells = in.State.Cells[:1:1]
			in.State.Cells = append(in.State.Cells, CellEntry{cell("a"), seasoned(20)}, CellEntry{cell("b"), seasoned(20)})
		}},
	} {
		in := conversation("r", "y", st)
		c.f(&in)
		d, u := pure(DefaultName, in), unheld(in)
		if d.Hold != HoldNone || !slices.Equal(d.Order, u.Order) || !reflect.DeepEqual(d.Mutation, u.Mutation) {
			t.Fatal(c.name, d.Hold, keys(in, d), keys(in, u))
		}
	}
}

func TestZeroRateHedgeKeepsAnotherZeroRateBackupAndItsWin(t *testing.T) {
	st := map[string]CellState{"y": slightlyWorse(), "z": seasoned(20), "a": seasoned(20), "b": seasoned(20)}
	for _, sequential := range []bool{false, true} {
		in := withState(request("r", zeroRate(candidate("y", 1)), zeroRate(candidate("z", 1)), candidate("a", .5), candidate("b", .6)), st)
		in.Request.TurnIndex, in.Request.Theoretical, in.Request.Sequential = 6, 18000, sequential
		in.Session = conversation("r", "y", nil).Session
		d := pure(DefaultName, in)
		if got := keys(in, d); d.Hold != HoldHeld || !slices.Equal(got[:2], []string{"y", "z"}) || len(got) != 4 {
			t.Fatal(sequential, got, d.Hold)
		}
	}
	// The backup z wins the race: the session is now bound to z and stays there, also when y ranks better again.
	st["z"], st["y"] = slightlyWorse(), seasoned(20)
	in := conversation("r2", "z", st)
	d := pure(DefaultName, in)
	if got := keys(in, d); d.Hold != HoldHeld || got[0] != "z" || got[1] != "y" {
		t.Fatal(got, d.Hold)
	}
}

func TestZeroRateFailoverWithinRequestIsKept(t *testing.T) {
	e := engine(t, nil)
	in := conversation("r", "y", nil)
	in.State = HotState{}
	got := keys(in, e.Decide(t.Context(), in))
	if !slices.Equal(got, []string{"y", "z", "a"}) {
		t.Fatal(got)
	}
	o := failed(outcome("r", at, got...), "z")
	o.SessionID = "s"
	if err := e.OnOutcome(t.Context(), o, at); err != nil {
		t.Fatal(err)
	}
	if s := state(t, e.store, HotRequest{Now: at}, "y"); s.FailureStreak != 1 {
		t.Fatalf("%+v", s)
	}
	// The response came from z, which the session is bound to now.
	in = conversation("r2", "z", nil)
	in.State, in.Request.Now = HotState{}, at.Add(5*time.Second)
	d := e.Decide(t.Context(), in)
	if got := keys(in, d); !slices.Equal(got, []string{"z", "y", "a"}) || d.Hold != HoldKept {
		t.Fatal(got, d.Hold)
	}
}

func TestHoldChangesOnlyTheZeroRateHead(t *testing.T) {
	r := rand.New(rand.NewSource(11))
	held := 0
	for n := range 400 {
		in := request("r")
		k := 2 + r.Intn(9)
		var st []CellEntry
		for i := range k {
			c := candidate(fmt.Sprintf("k%02d", i), float64(1+r.Intn(8))/4)
			c.ZeroRate = i < 3 && r.Intn(3) > 0
			c.ProviderID = fmt.Sprint("p", r.Intn(3))
			in.Candidates = append(in.Candidates, c)
			s := CellState{}
			if r.Intn(4) > 0 {
				s = seasoned(4 + r.Intn(30))
				s.FailureRate, s.SlowRate, s.TTFTMillis = r.Float64()*.5, r.Float64()*.5, 2000+r.Float64()*20000
				s.FailureStreak = r.Intn(4)
				for i := range r.Intn(5) {
					s.FailAts[i] = at.UnixMilli() - int64(i+1)*1000
				}
				s.OkAt = at.UnixMilli() - int64(r.Intn(5))*1000
				if r.Intn(6) == 0 {
					s.Alarm, s.AlarmAt = 1+r.Intn(3), at.UnixMilli()-int64(r.Intn(3600000))
				}
			}
			st = append(st, CellEntry{c.Cell, s})
		}
		in.State.Cells = st
		in.Request.Sequential = r.Intn(2) == 0
		b := fmt.Sprintf("k%02d", r.Intn(k))
		in.Session = Session{ID: "s", BoundKey: b, Warm: []WarmKey{{KeyID: b, ProviderID: "p1", At: at.Add(-time.Minute)}, {KeyID: "k01", ProviderID: "p2"}}}
		in.Request.TurnIndex, in.Request.Theoretical = 1+r.Intn(8), int64(r.Intn(40000))
		in.Session.BoundPrefix = int64(r.Intn(2)) * in.Request.Theoretical
		d, u := pure(DefaultName, in), unheld(in)
		if !validOrder(d.Order, in.Candidates) || !reflect.DeepEqual(d.Mutation, u.Mutation) {
			t.Fatal(n, d, u)
		}
		zero := 0
		for _, c := range in.Candidates {
			if c.ZeroRate {
				zero++
			}
		}
		if d.Hold != HoldHeld {
			if !slices.Equal(d.Order, u.Order) {
				t.Fatal(n, d.Hold, keys(in, d), keys(in, u))
			}
			continue
		}
		held++
		if keys(in, d)[0] != b || keys(in, u)[0] == b || !slices.Equal(d.Order[zero:], u.Order[zero:]) {
			t.Fatal(n, keys(in, d), keys(in, u))
		}
	}
	if held == 0 {
		t.Fatal("no request was held")
	}
}

// outcomeAt is an outcome of the conversation's key y that started ms milliseconds after at.
type outcomeAt struct {
	kind string
	ms   int
}

func (o outcomeAt) outcome(id string) Outcome {
	when := at.Add(time.Duration(o.ms) * time.Millisecond)
	switch o.kind {
	case "fail":
		return failed(outcome(id, when, "y", "z"), "z")
	case "retry":
		return failed(outcome(id, when, "y"), "y")
	case "race":
		v := outcome(id, when, "z", "y")
		v.Raced, v.Delivered = true, cell("y")
		return v
	case "backup":
		return failed(outcome(id, when, "z", "y"), "y")
	}
	return outcome(id, when, "y")
}

func permutations(n int) [][]int {
	if n == 0 {
		return [][]int{nil}
	}
	var out [][]int
	for _, p := range permutations(n - 1) {
		for i := range n {
			q := append(append(append([]int{}, p[:i]...), n-1), p[i:]...)
			out = append(out, q)
		}
	}
	return out
}

func TestHoldFailuresDoNotDependOnArrivalOrder(t *testing.T) {
	alarmed := seasoned(20)
	alarmed.Alarm, alarmed.AlarmAt, alarmed.CheckedAt, alarmed.FailureRate, alarmed.FailureStreak = 3, at.UnixMilli()-60000, at.UnixMilli()-60000, .6, 3
	for _, c := range []struct {
		name    string
		y       CellState
		list    []outcomeAt
		failing int
	}{
		{"failures in a row", seasoned(20), []outcomeAt{{"fail", 1}, {"fail", 2}}, 2},
		{"delivered after its failures", seasoned(20), []outcomeAt{{"fail", 1}, {"fail", 2}, {"ok", 3}}, 0},
		{"race won before two newer failures", seasoned(20), []outcomeAt{{"fail", 3}, {"fail", 4}, {"race", 2}}, 2},
		{"race won after two failures", seasoned(20), []outcomeAt{{"fail", 3}, {"fail", 4}, {"race", 5}}, 0},
		{"backup before two newer failures", seasoned(20), []outcomeAt{{"backup", 1}, {"fail", 3}, {"fail", 4}}, 2},
		{"backup after two failures", seasoned(20), []outcomeAt{{"fail", 1}, {"fail", 2}, {"backup", 3}}, 0},
		{"retry on itself, then a newer failure", seasoned(20), []outcomeAt{{"retry", 1}, {"fail", 2}}, 1},
		{"retry on itself, then two newer failures", seasoned(20), []outcomeAt{{"retry", 1}, {"fail", 2}, {"fail", 3}}, 2},
		{"retry on itself after a failure", seasoned(20), []outcomeAt{{"fail", 1}, {"retry", 2}}, 0},
		{"failures in the same millisecond as a delivery", seasoned(20), []outcomeAt{{"fail", 3}, {"fail", 3}, {"ok", 3}}, 2},
		{"a failure before a delivery in the next millisecond", seasoned(20), []outcomeAt{{"fail", 2}, {"fail", 3}, {"ok", 3}}, 1},
		{"older successes end an alarm", alarmed, []outcomeAt{{"fail", 3}, {"fail", 4}, {"ok", 1}, {"ok", 2}}, 2},
		{"newer successes end an alarm", alarmed, []outcomeAt{{"fail", 1}, {"fail", 2}, {"ok", 3}, {"ok", 4}}, 0},
	} {
		var first CellState
		for n, order := range permutations(len(c.list)) {
			store := NewMemoryStore()
			seed := func(s CellState) CellState { s.Version = 0; return s }
			if v, err := store.Commit(t.Context(), HotMutation{Scope: scope, Now: at, Cells: []CellEntry{{cell("y"), seed(c.y)}, {cell("z"), seed(seasoned(20))}}}); v != CommitApplied || err != nil {
				t.Fatal(v, err)
			}
			e := engine(t, store)
			for _, i := range order {
				o := c.list[i].outcome(fmt.Sprint(c.name, i))
				if err := e.OnOutcome(t.Context(), o, o.StartedAt); err != nil {
					t.Fatal(err)
				}
			}
			y := state(t, store, HotRequest{Now: at}, "y")
			if got := failing(&y); got != c.failing {
				t.Fatalf("%s, order %v: %d failing, want %d", c.name, order, got, c.failing)
			}
			if n == 0 {
				first = y
			} else if y.OkAt != first.OkAt || y.FailAts != first.FailAts {
				t.Fatalf("%s, order %v: %+v %+v", c.name, order, y.FailAts, first.FailAts)
			}
			in := conversation("r", "y", nil)
			in.State, in.Request.Now = HotState{}, at.Add(10*time.Second)
			d := e.Decide(t.Context(), in)
			leaves := d.Hold == HoldLeftFailures || d.Hold == HoldLeftAlarm
			if c.failing >= hold.streak && !leaves {
				t.Fatalf("%s, order %v: %v", c.name, order, d.Hold)
			}
			if c.failing < hold.streak && c.y.Alarm == 0 && d.Hold == HoldLeftFailures {
				t.Fatalf("%s, order %v: %v", c.name, order, d.Hold)
			}
		}
	}
}

func TestRecoveryCheckKeepsNewerFailures(t *testing.T) {
	y := seasoned(20)
	y.Version, y.Alarm, y.AlarmAt, y.CleanStreak, y.FailureRate, y.FailureStreak = 1, 3, at.UnixMilli()-60000, 1, .6, 3
	y.OkAt, y.FailAts = at.UnixMilli()-9000, [4]int64{at.UnixMilli() + 4000, at.UnixMilli() + 3000}
	st := HotState{Cells: []CellEntry{{cell("y"), y}}, Pending: &Pending{RequestID: "r", Kind: 5, Cell: cell("y")}}
	o := outcome("r", at.Add(time.Second), "y")
	got := out(st, o).Cells[0].State
	if got.Alarm != 0 || got.FailureStreak != 0 || failing(&got) != 2 || got.OkAt != at.Add(time.Second).UnixMilli() {
		t.Fatalf("%+v", got)
	}
}
