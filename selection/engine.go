package selection

import (
	"context"
	"errors"
	"hash/maphash"
	"math"
	"slices"
	"sync"
	"time"
)

var ErrContention = errors.New("routing state is busy")

const (
	readBudget    = 4 * time.Millisecond
	decideBudget  = 8 * time.Millisecond
	outcomeBudget = 250 * time.Millisecond
)

type Engine struct {
	name   string
	f      Functions
	store  HotStore
	local  *MemoryStore
	seed   maphash.Seed
	shards [64]sync.Mutex
}

func NewEngine(name string, store HotStore) (*Engine, error) {
	f, ok := Lookup(name)
	if !ok {
		return nil, ErrUnavailable
	}
	e := &Engine{name: name, f: f, store: store, local: NewMemoryStore(), seed: maphash.MakeSeed()}
	if store == nil {
		e.store = e.local
	}
	return e, nil
}

func (e *Engine) Decide(ctx context.Context, in HotInput) (d Decision) {
	d = originalOrder(in)
	defer func() {
		if recover() != nil {
			d = originalOrder(in)
		}
	}()
	r := in.Request
	if e == nil || e.name == BaselineName || len(in.Candidates) < 2 || r.OrganizationID == "" || r.RequestType == "" || r.Now.IsZero() {
		return d
	}
	ctx, cancel := context.WithTimeout(ctx, decideBudget)
	defer cancel()
	q := HotRequest{Scope: r.Scope, GroupID: r.GroupID, Model: r.Model, Cells: make([]Cell, len(in.Candidates)), Now: r.Now}
	for i, c := range in.Candidates {
		q.Cells[i] = c.Cell
	}
	last := in.ReadOnly
	for turn := 0; ; turn++ {
		state, err := e.read(ctx, q, readBudget)
		shared := err == nil
		in.State, in.ReadOnly = state, last || turn == 2
		x := e.f.decide(e.name, in)
		d = Decision{Order: x.Order, Hold: x.Hold}
		if x.Mutation == nil || in.ReadOnly {
			return d
		}
		m := *x.Mutation
		m.Scope, m.GroupID, m.Model, m.Now = r.Scope, r.GroupID, r.Model, r.Now
		if !shared {
			if v, _ := e.local.Commit(ctx, m); v != CommitConflict || !m.Urgent {
				return d
			}
			continue
		}
		v, err := e.store.Commit(ctx, m)
		if err == nil && v != CommitConflict {
			e.mirror(m)
			return d
		}
		if !m.Urgent {
			return d
		}
		last = err != nil
	}
}

func (e *Engine) OnOutcome(ctx context.Context, o Outcome, now time.Time) (err error) {
	if e == nil || e.name == BaselineName || !validOutcome(o) {
		return nil
	}
	defer func() {
		if recover() != nil {
			err = ErrUnavailable
		}
	}()
	o = clean(o)
	q := HotRequest{Scope: o.Scope, RequestID: o.RequestID, GroupID: o.GroupID, Model: o.Model, SessionID: o.SessionID, Now: now}
	back, _ := bf(&o)
	for _, c := range back {
		q.add(c)
	}
	q.add(o.Primary)
	q.add(o.Delivered)
	lock := &e.shards[e.shard(o.Scope, o.Model)]
	lock.Lock()
	defer lock.Unlock()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), outcomeBudget)
	defer cancel()
	failed := 0
	for turn := range 12 {
		if turn > 0 {
			time.Sleep(time.Duration(turn) * time.Millisecond)
		}
		state, lost := e.read(ctx, q, outcomeBudget/5)
		m := e.f.Outcome(state, o)
		m.Scope, m.GroupID, m.Model, m.SessionID, m.Now = o.Scope, o.GroupID, o.Model, o.SessionID, now
		m.Token = o.RequestID + "|" + o.GroupID + "|" + o.Model
		if lost != nil {
			_, _ = e.local.Commit(ctx, m)
			return lost
		}
		v, err := e.store.Commit(ctx, m)
		switch {
		case err != nil:
			if failed++; failed > 2 {
				_, _ = e.local.Commit(ctx, m)
				return err
			}
		case v == CommitApplied:
			e.mirror(m)
			return nil
		case v == CommitDuplicate:
			return nil
		}
	}
	return ErrContention
}

func (e *Engine) read(ctx context.Context, q HotRequest, budget time.Duration) (HotState, error) {
	c, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	s, err := e.store.Read(c, q)
	if err == nil && len(s.Cells) != len(q.Cells) {
		err = ErrState
	}
	if err != nil {
		s, _ = e.local.Read(ctx, q)
	}
	return s, err
}

func (e *Engine) mirror(m HotMutation) {
	if e.store != HotStore(e.local) {
		e.local.overwrite(m)
	}
}

func (e *Engine) shard(s Scope, model string) int {
	var h maphash.Hash
	h.SetSeed(e.seed)
	_, _ = h.WriteString(s.OrganizationID)
	_ = h.WriteByte(0)
	_, _ = h.WriteString(s.RequestType)
	_ = h.WriteByte(0)
	_, _ = h.WriteString(model)
	return int(h.Sum64() % 64)
}

func (q *HotRequest) add(c Cell) {
	if c.KeyID != "" && !slices.Contains(q.Cells, c) {
		q.Cells = append(q.Cells, c)
	}
}

func validOutcome(o Outcome) bool {
	return o.RequestID != "" && o.OrganizationID != "" && o.RequestType != "" && o.Model != "" && o.Primary.KeyID != "" && !o.StartedAt.IsZero()
}

func clean(o Outcome) Outcome {
	for _, v := range []*float64{&o.PrimaryFailureUSD, &o.RaceLostUSD, &o.DeliveredUSD, &o.TotalUSD} {
		if !(*v > 0) || math.IsInf(*v, 0) {
			*v = 0
		}
	}
	for _, v := range []*int64{&o.InputTokens, &o.OutputTokens, &o.TheoreticalTokens, &o.CacheReadTokens, &o.CacheWriteTokens} {
		*v = max(0, *v)
	}
	o.PrimaryTTFT = max(0, o.PrimaryTTFT)
	return o
}

func unixMilli(v int64) time.Time { return time.UnixMilli(v).UTC() }
