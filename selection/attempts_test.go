package selection

import (
	"maps"
	"testing"
	"time"
)

type attemptCase struct {
	name      string
	chain     string
	attempted string
	primary   string
	delivered string
	failed    string
	succeeded string
}

var attemptCases = []attemptCase{
	{"unknown", "abcd", "", "a", "c", "ab", "c"},
	{"unknown, nothing delivered", "abcde", "", "a", "", "abcd", ""},
	{"unknown, delivered is not listed", "abc", "", "a", "z", "abc", ""},
	{"all of the prefix", "abcd", "abc", "a", "c", "ab", "c"},
	{"passed over in the middle", "abcd", "ac", "a", "c", "a", "c"},
	{"passed over, later one failed", "abcd", "acd", "a", "d", "ac", "d"},
	{"first of the order passed over", "abcd", "bcd", "b", "d", "bc", "d"},
	{"first of the order passed over, next delivered", "abc", "bc", "b", "c", "b", "c"},
	{"nothing delivered, fewer tries than listed", "abcd", "ab", "a", "", "ab", ""},
	{"nothing delivered, only one try", "abcd", "a", "a", "", "a", ""},
	{"same key again", "abcd", "a", "a", "a", "a", ""},
	{"same key again after another failure", "abcd", "ab", "a", "a", "ab", ""},
	{"outside the order", "ab", "axy", "a", "y", "ax", "y"},
	{"tried after the delivery", "abcd", "abcd", "a", "b", "a", "b"},
	{"repeated entries", "abcd", "abbac", "a", "", "ab", ""},
	{"primary missing from the list", "abcd", "bc", "a", "c", "ab", "c"},
	{"more tries than counted", "abcdef", "abcdef", "a", "f", "abcd", ""},
}

func (k attemptCase) outcome(id string) Outcome {
	o := Outcome{Scope: scope, RequestID: id, GroupID: "g", Model: "m", Primary: cell(k.primary), PrimaryFailed: true, DeliveredUSD: .05, TotalUSD: .05, InputTokens: 20000, OutputTokens: 500, StartedAt: at}
	if k.delivered != "" {
		o.Delivered = cell(k.delivered)
	}
	for _, r := range k.chain {
		o.Chain = append(o.Chain, cell(string(r)))
	}
	for _, r := range k.attempted {
		o.Attempted = append(o.Attempted, cell(string(r)))
	}
	return o
}

func letters(s string) map[string]int {
	m := map[string]int{}
	for _, r := range s {
		m[string(r)]++
	}
	return m
}

func TestOnlyAttemptedKeysFailOnTheHotSide(t *testing.T) {
	for _, k := range attemptCases {
		e := engine(t, nil)
		if err := e.OnOutcome(t.Context(), k.outcome("r"), at); err != nil {
			t.Fatal(k.name, err)
		}
		got := map[string]int{}
		for _, r := range "abcdefxyz" {
			s := state(t, e.store, HotRequest{Now: at}, string(r))
			if s.Version == 0 {
				continue
			}
			if s.Count != 1 || s.FailureStreak != 1 || s.FailureBits != 1 {
				t.Fatalf("%s: %c %+v", k.name, r, s)
			}
			got[string(r)] = s.Count
		}
		if want := letters(k.failed); !maps.Equal(got, want) {
			t.Fatalf("%s: got %v, want %v", k.name, got, want)
		}
	}
}

func TestOnlyAttemptedKeysFailOnTheColdSide(t *testing.T) {
	top := topology(map[string]float64{"a": .5, "b": .5, "c": .5, "d": .5})
	for _, k := range attemptCases {
		p := publisher(t)
		if _, err := p.Initialize(InitialInput{Version: 1, Now: at, Topology: top}); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Publish(PublishInput{Version: 2, Now: at.Add(time.Minute), Topology: top, Outcomes: []Outcome{k.outcome("r")}}); err != nil {
			t.Fatal(k.name, err)
		}
		bad, good := map[string]int{}, map[string]int{}
		for c, v := range p.c.(*cc).k {
			if v.n == 0 {
				continue
			}
			if v.n != 1 {
				t.Fatal(k.name, c, v.n)
			}
			if v.ff > .03 {
				bad[c.KeyID]++
			} else {
				good[c.KeyID]++
			}
		}
		if !maps.Equal(bad, letters(k.failed)) || !maps.Equal(good, letters(k.succeeded)) {
			t.Fatalf("%s: failed %v, succeeded %v", k.name, bad, good)
		}
	}
}

func TestAttemptedDoesNotChangeOtherUsesOfChain(t *testing.T) {
	top := topology(map[string]float64{"a": .5, "b": .5, "c": .5})
	k := attemptCase{chain: "abc", attempted: "ac", primary: "a", delivered: "c"}
	p := publisher(t)
	if _, err := p.Initialize(InitialInput{Version: 1, Now: at, Topology: top}); err != nil {
		t.Fatal(err)
	}
	o := k.outcome("r")
	o.SessionID = "s"
	if _, err := p.Publish(PublishInput{Version: 2, Now: at.Add(time.Minute), Topology: top, Outcomes: []Outcome{o}}); err != nil {
		t.Fatal(err)
	}
	turns := p.c.(*cc).e[ek{"s", "m"}].t
	if len(turns) != 1 || len(turns[0].c) != 3 {
		t.Fatal(turns)
	}
	ok := k.outcome("x")
	ok.PrimaryFailed, ok.Delivered = false, cell("a")
	e := engine(t, nil)
	if err := e.OnOutcome(t.Context(), ok, at); err != nil {
		t.Fatal(err)
	}
	if s := state(t, e.store, HotRequest{Now: at}, "c"); s.Version != 0 {
		t.Fatalf("%+v", s)
	}
}
