package selection

import (
	"encoding/json"
	"fmt"
	"reflect"
	"runtime"
	"runtime/debug"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestCommitChecksVersions(t *testing.T) {
	s := NewMemoryStore()
	m := HotMutation{Scope: scope, GroupID: "g", Model: "m", SessionID: "s", Now: at, Cells: []CellEntry{{cell("a"), CellState{Count: 1}}}, Group: &GroupState{Reference: 2, Known: true}, ModelState: &ModelState{SlowMillis: 3}, Session: &SessionState{KeyID: "a", At: 4}, Pending: &Pending{RequestID: "r", Kind: 1, Cell: cell("a")}}
	if v, err := s.Commit(t.Context(), m); v != CommitApplied || err != nil {
		t.Fatal(v, err)
	}
	if v, _ := s.Commit(t.Context(), m); v != CommitConflict {
		t.Fatal(v)
	}
	q := HotRequest{Scope: scope, RequestID: "r", GroupID: "g", Model: "m", SessionID: "s", Cells: []Cell{cell("a"), cell("b")}, Now: at}
	st, err := s.Read(t.Context(), q)
	if err != nil || st.Cells[0].State.Version != 1 || st.Cells[1].State.Version != 0 || st.Group.Version != 1 || st.Model.Version != 1 || st.Session.Version != 1 || st.Pending == nil || st.Pending.Kind != 1 {
		t.Fatalf("%+v %v", st, err)
	}
	for i, n := range []HotMutation{
		{Cells: []CellEntry{{cell("b"), CellState{}}, {cell("a"), CellState{}}}},
		{Group: &GroupState{Version: 2}}, {ModelState: &ModelState{}}, {Session: &SessionState{}},
	} {
		n.Scope, n.GroupID, n.Model, n.SessionID, n.Now = scope, "g", "m", "s", at
		if v, _ := s.Commit(t.Context(), n); v != CommitConflict {
			t.Fatal(i, v)
		}
	}
	if state(t, s, HotRequest{Now: at}, "b").Version != 0 {
		t.Fatal("partial write")
	}
	m.Cells[0].State.Version, m.Group, m.ModelState, m.Session, m.Pending, m.Settled = 1, nil, nil, nil, nil, "r"
	if v, _ := s.Commit(t.Context(), m); v != CommitApplied {
		t.Fatal(v)
	}
	if st, _ = s.Read(t.Context(), q); st.Pending != nil || st.Cells[0].State.Version != 2 {
		t.Fatalf("%+v", st)
	}
	q.OrganizationID = "other"
	if st, _ = s.Read(t.Context(), q); st.Cells[0].State.Version != 0 || st.Group.Version != 0 {
		t.Fatalf("%+v", st)
	}
}

func TestCommitTokens(t *testing.T) {
	s := NewMemoryStore()
	m := HotMutation{Scope: scope, Token: "x", Now: at, Cells: []CellEntry{{cell("a"), CellState{}}}}
	for i, want := range []CommitResult{CommitApplied, CommitDuplicate, CommitDuplicate} {
		if v, _ := s.Commit(t.Context(), m); v != want {
			t.Fatal(i, v)
		}
	}
	m.Now, m.Cells[0].State.Version = at.Add(TokenTTL), 1
	if v, _ := s.Commit(t.Context(), m); v != CommitApplied {
		t.Fatal(v)
	}
	m.RequestType, m.Cells[0].State.Version = "other", 0
	if v, _ := s.Commit(t.Context(), m); v != CommitApplied {
		t.Fatal(v)
	}
}

func TestStateExpires(t *testing.T) {
	s := NewMemoryStore()
	m := HotMutation{Scope: scope, Model: "m", SessionID: "s", Now: at, Cells: []CellEntry{{cell("a"), CellState{}}}, Session: &SessionState{}, Pending: &Pending{RequestID: "r"}}
	if v, _ := s.Commit(t.Context(), m); v != CommitApplied {
		t.Fatal(v)
	}
	q := HotRequest{Scope: scope, RequestID: "r", Model: "m", SessionID: "s", Cells: []Cell{cell("a")}}
	for _, k := range []struct {
		d                      time.Duration
		cell, session, pending bool
	}{{SessionTTL - 1, true, true, true}, {SessionTTL, true, false, true}, {TokenTTL, true, false, false}, {StateTTL, false, false, false}} {
		q.Now = at.Add(k.d)
		st, _ := s.Read(t.Context(), q)
		if (st.Cells[0].State.Version > 0) != k.cell || (st.Session.Version > 0) != k.session || (st.Pending != nil) != k.pending {
			t.Fatalf("%v %+v", k, st)
		}
	}
}

func TestStateIsBounded(t *testing.T) {
	m := newAged[int, int](time.Hour, 100)
	for i := range 5000 {
		m.put(i, i, int64(i))
		if m.size() > 100 {
			t.Fatal(m.size())
		}
		for j := max(0, i-49); j <= i; j++ {
			if v, ok := m.get(j, int64(i)); !ok || v != j {
				t.Fatal(i, j, v, ok)
			}
		}
	}
	m.put(4999, 7, 5000)
	if v, ok := m.get(4999, 5000); !ok || v != 7 {
		t.Fatal(v, ok)
	}
	m.remove(4999)
	if _, ok := m.get(4999, 5000); ok {
		t.Fatal("removed entry found")
	}
	s := NewMemoryStore()
	for i := range maxTokens + 1000 {
		s.apply(HotMutation{Scope: scope, Token: fmt.Sprint(i), SessionID: fmt.Sprint(i), Session: &SessionState{}}, at.UnixMilli()+int64(i/100))
	}
	if n, k := s.tokens.size(), s.sessions.size(); n > maxTokens || n < maxTokens/2 || k > maxSessions || k < maxSessions/2 {
		t.Fatal(n, k)
	}
	for _, m := range []int{s.tokens.half, s.sessions.half, s.cells.half, s.groups.half, s.models.half, s.pending.half} {
		if m > 128 {
			t.Fatal("a part may hold too many entries", m)
		}
	}
	now := at.UnixMilli() + int64(maxTokens/100)
	for i := maxTokens + 1000 - maxTokens/4; i < maxTokens+1000; i++ {
		if _, ok := s.tokens.get(nameID{scope, fmt.Sprint(i)}, now); !ok {
			t.Fatal(i)
		}
	}
}

func TestEntriesLiveForTheirWholeTime(t *testing.T) {
	m := newAged[int, int](time.Hour, 1000)
	hour := time.Hour.Milliseconds()
	for i := range 400 {
		now := int64(i) * hour / 40
		m.put(i, i, now)
		for j := max(0, i-60); j <= i; j++ {
			_, ok := m.get(j, now)
			if want := now-int64(j)*hour/40 < hour; ok != want {
				t.Fatal(i, j, ok, want)
			}
		}
	}
	if n := m.size(); n > 90 {
		t.Fatal("expired entries stay", n)
	}
}

func TestCellStateEncoding(t *testing.T) {
	a := fresh0()
	a.Version, a.Count, a.FailureBits, a.Alarm, a.AlarmAt, a.SeedSession, a.SeedAt, a.TrialSum, a.TrialResult, a.Warmup, a.CacheKnown, a.TrustedUntil, a.TrialAt = 3, 4, 37, 2, 5, "s", 6, -1.008*3, -1, true, true, 7, 8
	raw, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	var b CellState
	if err := json.Unmarshal(raw, &b); err != nil || a != b {
		t.Fatal(a, b, err)
	}
}

func TestStateTagsAreUniqueWithoutCase(t *testing.T) {
	for _, v := range []any{CellState{}, GroupState{}, ModelState{}, SessionState{}, Pending{}} {
		seen := map[string]string{}
		for f := range reflect.TypeOf(v).Fields() {
			tag, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if tag == "" || tag != strings.ToLower(tag) {
				t.Fatalf("%T.%s has tag %q", v, f.Name, tag)
			}
			if o, ok := seen[tag]; ok {
				t.Fatalf("%T: %s and %s share %q", v, o, f.Name, tag)
			}
			seen[tag] = f.Name
		}
	}
}

func TestEveryCellFieldSurvivesOnItsOwn(t *testing.T) {
	for i := range reflect.TypeOf(CellState{}).NumField() {
		var a, b CellState
		f := reflect.ValueOf(&a).Elem().Field(i)
		switch f.Kind() {
		case reflect.Int, reflect.Int64:
			f.SetInt(7)
		case reflect.Uint8:
			f.SetUint(7)
		case reflect.Float64:
			f.SetFloat(7.25)
		case reflect.Bool:
			f.SetBool(true)
		case reflect.String:
			f.SetString("x")
		case reflect.Array:
			if f.Type().Elem().Kind() == reflect.Struct {
				f.Index(2).Set(reflect.ValueOf(Seed{Session: "x", At: 7}))
				break
			}
			if f.Type().Elem().Kind() == reflect.Int64 {
				f.Index(3).SetInt(7)
				break
			}
			f.Index(3).SetFloat(.5)
		default:
			t.Fatal(f.Kind())
		}
		raw, err := json.Marshal(a)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range []string{string(raw), strings.ToUpper(string(raw))} {
			b = CellState{}
			if f.Kind() == reflect.String || f.Kind() == reflect.Bool || f.Type() == reflect.TypeFor[[6]Seed]() {
				r = string(raw)
			}
			if err := json.Unmarshal([]byte(r), &b); err != nil || a != b {
				t.Fatalf("%s: %s %+v %v", reflect.TypeOf(a).Field(i).Name, r, b, err)
			}
		}
	}
}

func BenchmarkStoreAtCapacity(b *testing.B) {
	s := NewMemoryStore()
	fill := func(i int) HotMutation {
		n := strconv.Itoa(i)
		return HotMutation{Scope: scope, Token: n, GroupID: n, Model: n, SessionID: n, Now: at, Cells: []CellEntry{{cell(n), CellState{}}}, Group: &GroupState{}, ModelState: &ModelState{}, Session: &SessionState{}, Pending: &Pending{RequestID: n}}
	}
	for i := range maxTokens {
		s.overwrite(fill(i))
	}
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	var took []time.Duration
	i := maxTokens
	for b.Loop() {
		if i%50000 == 0 {
			b.StopTimer()
			runtime.GC()
			b.StartTimer()
		}
		m := fill(i)
		i++
		t := time.Now()
		s.overwrite(m)
		took = append(took, time.Since(t))
	}
	slices.Sort(took)
	over := len(took) - sort.Search(len(took), func(j int) bool { return took[j] > time.Millisecond })
	b.ReportMetric(float64(took[len(took)-1].Nanoseconds()), "max-ns")
	b.ReportMetric(float64(took[len(took)*9999/10000].Nanoseconds()), "p99.99-ns")
	b.ReportMetric(float64(over), "over-1ms")
}
