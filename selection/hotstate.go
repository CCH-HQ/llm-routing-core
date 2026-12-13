package selection

import (
	"context"
	"hash/maphash"
	"sync"
	"time"
)

const (
	StateTTL   = 24 * time.Hour
	SessionTTL = 10 * time.Minute
	TokenTTL   = 2 * time.Hour
)

const (
	maxCells    = 65536
	maxGroups   = 16384
	maxModels   = 16384
	maxSessions = 65536
	maxPending  = 16384
	maxTokens   = 131072
)

type CellState struct {
	Version          int64      `json:"v,omitempty"`
	Count            int        `json:"a,omitempty"`
	FailureRate      float64    `json:"b,omitempty"`
	FailureCostRatio float64    `json:"c,omitempty"`
	SlowRate         float64    `json:"d,omitempty"`
	TTFTMillis       float64    `json:"e,omitempty"`
	CacheRate        float64    `json:"f,omitempty"`
	CacheKnown       bool       `json:"g,omitempty"`
	CacheGood        int        `json:"h,omitempty"`
	FailureStreak    int        `json:"i,omitempty"`
	SlowStreak       int        `json:"j,omitempty"`
	CacheMissStreak  int        `json:"k,omitempty"`
	FailureBits      uint8      `json:"l,omitempty"`
	BaseCache        float64    `json:"m,omitempty"`
	BaseFailure      float64    `json:"n,omitempty"`
	BaseSlow         float64    `json:"o,omitempty"`
	Weights          [5]float64 `json:"p"`
	Alarm            int        `json:"q,omitempty"`
	AlarmAt          int64      `json:"r,omitempty"`
	CheckedAt        int64      `json:"s,omitempty"`
	CheckDelay       int64      `json:"t,omitempty"`
	CleanStreak      int        `json:"u,omitempty"`
	TrustedUntil     int64      `json:"w,omitempty"`
	SeedSession      string     `json:"x,omitempty"`
	SeedAt           int64      `json:"y,omitempty"`
	TrialCount       int        `json:"z,omitempty"`
	TrialSum         float64    `json:"aa,omitempty"`
	TrialResult      int        `json:"ab,omitempty"`
	TrialAt          int64      `json:"ac,omitempty"`
	Warmup           bool       `json:"ad,omitempty"`
	Seeds            [6]Seed    `json:"ae,omitzero"`
	MissAt           int64      `json:"af,omitempty"`
	AuditAt          int64      `json:"ag,omitempty"`
	OkAt             int64      `json:"ah,omitempty"`
	FailAts          [4]int64   `json:"ai,omitzero"`
}

type Seed struct {
	Session string `json:"a"`
	At      int64  `json:"b"`
}

type GroupState struct {
	Version   int64   `json:"v,omitempty"`
	Reference float64 `json:"a,omitempty"`
	Known     bool    `json:"b,omitempty"`
	Budget    float64 `json:"c,omitempty"`
	Funded    bool    `json:"d,omitempty"`
}

type ModelState struct {
	Version    int64   `json:"v,omitempty"`
	SlowMillis float64 `json:"a,omitempty"`
}

type SessionState struct {
	Version int64  `json:"v,omitempty"`
	KeyID   string `json:"a,omitempty"`
	At      int64  `json:"b,omitempty"`
}

type Pending struct {
	RequestID string  `json:"a"`
	Kind      int     `json:"b,omitempty"`
	Cell      Cell    `json:"c"`
	Excess    float64 `json:"d,omitempty"`
}

type CellEntry struct {
	Cell  Cell
	State CellState
}

type HotRequest struct {
	Scope
	RequestID string
	GroupID   string
	Model     string
	SessionID string
	Cells     []Cell
	Now       time.Time
}

type HotState struct {
	Cells   []CellEntry
	Group   GroupState
	Model   ModelState
	Session SessionState
	Pending *Pending
}

type HotMutation struct {
	Scope
	Token     string
	GroupID   string
	Model     string
	SessionID string
	Now       time.Time
	Urgent    bool

	Cells      []CellEntry
	Group      *GroupState
	ModelState *ModelState
	Session    *SessionState
	Pending    *Pending
	Settled    string
}

type CommitResult int

const (
	CommitConflict CommitResult = iota
	CommitApplied
	CommitDuplicate
)

type HotStore interface {
	Read(context.Context, HotRequest) (HotState, error)
	Commit(context.Context, HotMutation) (CommitResult, error)
}

type cellID struct {
	Scope
	Cell
}

type groupID struct {
	Scope
	group, model string
}

type nameID struct {
	Scope
	name string
}

type stamped[T any] struct {
	v  T
	at int64
}

type part[K comparable, V any] struct {
	cur, old map[K]stamped[V]
	at       int64
}

type aged[K comparable, V any] struct {
	parts []part[K, V]
	seed  maphash.Seed
	ttl   int64
	half  int
}

func newAged[K comparable, V any](ttl time.Duration, limit int) aged[K, V] {
	n := min(512, max(1, limit/256))
	return aged[K, V]{parts: make([]part[K, V], n), seed: maphash.MakeSeed(), ttl: ttl.Milliseconds(), half: limit / n / 2}
}

func (m *aged[K, V]) part(k K) *part[K, V] {
	if len(m.parts) == 1 {
		return &m.parts[0]
	}
	return &m.parts[maphash.Comparable(m.seed, k)%uint64(len(m.parts))]
}

func (m *aged[K, V]) get(k K, now int64) (V, bool) {
	p := m.part(k)
	v, ok := p.cur[k]
	if !ok {
		v, ok = p.old[k]
	}
	if !ok || now-v.at >= m.ttl {
		var zero V
		return zero, false
	}
	return v.v, true
}

func (m *aged[K, V]) put(k K, v V, now int64) {
	p := m.part(k)
	if p.cur == nil || now-p.at >= m.ttl || len(p.cur) >= m.half {
		if _, ok := p.cur[k]; !ok || now-p.at >= m.ttl {
			p.cur, p.old, p.at = map[K]stamped[V]{}, p.cur, now
		}
	}
	p.cur[k] = stamped[V]{v, now}
}

func (m *aged[K, V]) remove(k K) {
	p := m.part(k)
	delete(p.cur, k)
	delete(p.old, k)
}

func (m *aged[K, V]) size() (n int) {
	for i := range m.parts {
		n += len(m.parts[i].cur) + len(m.parts[i].old)
	}
	return n
}

type MemoryStore struct {
	mu       sync.Mutex
	cells    aged[cellID, CellState]
	groups   aged[groupID, GroupState]
	models   aged[nameID, ModelState]
	sessions aged[nameID, SessionState]
	pending  aged[nameID, Pending]
	tokens   aged[nameID, struct{}]
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		cells:    newAged[cellID, CellState](StateTTL, maxCells),
		groups:   newAged[groupID, GroupState](StateTTL, maxGroups),
		models:   newAged[nameID, ModelState](StateTTL, maxModels),
		sessions: newAged[nameID, SessionState](SessionTTL, maxSessions),
		pending:  newAged[nameID, Pending](TokenTTL, maxPending),
		tokens:   newAged[nameID, struct{}](TokenTTL, maxTokens),
	}
}

func (s *MemoryStore) Read(_ context.Context, q HotRequest) (HotState, error) {
	now := q.Now.UnixMilli()
	out := HotState{Cells: make([]CellEntry, len(q.Cells))}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, c := range q.Cells {
		out.Cells[i].Cell = c
		out.Cells[i].State, _ = s.cells.get(cellID{q.Scope, c}, now)
	}
	out.Group, _ = s.groups.get(groupID{q.Scope, q.GroupID, q.Model}, now)
	out.Model, _ = s.models.get(nameID{q.Scope, q.Model}, now)
	if q.SessionID != "" {
		out.Session, _ = s.sessions.get(nameID{q.Scope, q.SessionID}, now)
	}
	if q.RequestID != "" {
		if p, ok := s.pending.get(nameID{q.Scope, q.RequestID}, now); ok {
			out.Pending = &p
		}
	}
	return out, nil
}

func (s *MemoryStore) Commit(_ context.Context, m HotMutation) (CommitResult, error) {
	now := m.Now.UnixMilli()
	s.mu.Lock()
	defer s.mu.Unlock()
	if m.Token != "" {
		if _, ok := s.tokens.get(nameID{m.Scope, m.Token}, now); ok {
			return CommitDuplicate, nil
		}
	}
	for _, e := range m.Cells {
		if v, _ := s.cells.get(cellID{m.Scope, e.Cell}, now); v.Version != e.State.Version {
			return CommitConflict, nil
		}
	}
	if m.Group != nil {
		if v, _ := s.groups.get(groupID{m.Scope, m.GroupID, m.Model}, now); v.Version != m.Group.Version {
			return CommitConflict, nil
		}
	}
	if m.ModelState != nil {
		if v, _ := s.models.get(nameID{m.Scope, m.Model}, now); v.Version != m.ModelState.Version {
			return CommitConflict, nil
		}
	}
	if m.Session != nil {
		if v, _ := s.sessions.get(nameID{m.Scope, m.SessionID}, now); v.Version != m.Session.Version {
			return CommitConflict, nil
		}
	}
	s.apply(m, now)
	return CommitApplied, nil
}

func (s *MemoryStore) overwrite(m HotMutation) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.apply(m, m.Now.UnixMilli())
}

func (s *MemoryStore) apply(m HotMutation, now int64) {
	if m.Token != "" {
		s.tokens.put(nameID{m.Scope, m.Token}, struct{}{}, now)
	}
	for _, e := range m.Cells {
		e.State.Version++
		s.cells.put(cellID{m.Scope, e.Cell}, e.State, now)
	}
	if m.Group != nil {
		v := *m.Group
		v.Version++
		s.groups.put(groupID{m.Scope, m.GroupID, m.Model}, v, now)
	}
	if m.ModelState != nil {
		v := *m.ModelState
		v.Version++
		s.models.put(nameID{m.Scope, m.Model}, v, now)
	}
	if m.Session != nil {
		v := *m.Session
		v.Version++
		s.sessions.put(nameID{m.Scope, m.SessionID}, v, now)
	}
	if m.Pending != nil {
		s.pending.put(nameID{m.Scope, m.Pending.RequestID}, *m.Pending, now)
	}
	if m.Settled != "" {
		s.pending.remove(nameID{m.Scope, m.Settled})
	}
}
