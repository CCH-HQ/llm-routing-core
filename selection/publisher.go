package selection

import (
	"errors"
	"sync"
	"time"
)

const DefaultStateLimit = 16 << 20

var (
	ErrUnavailable = errors.New("routing functions are unavailable")
	ErrNotReady    = errors.New("routing publisher is not initialized")
	ErrState       = errors.New("routing state is invalid")
)

type Publisher struct {
	mu     sync.Mutex
	h      Header
	cursor string
	f      Functions
	c      Calculator
}

func NewPublisher(name string, scope Scope) (*Publisher, error) {
	f, ok := Lookup(name)
	if !ok || scope.OrganizationID == "" || scope.RequestType == "" {
		return nil, ErrUnavailable
	}
	return &Publisher{h: Header{Scope: scope, Function: name, Format: f.Version}, f: f}, nil
}

func (p *Publisher) Cursor() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cursor
}

func (p *Publisher) Initialize(in InitialInput) (Publication, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if in.Version <= 0 || in.Now.IsZero() {
		return Publication{}, ErrUnavailable
	}
	p.c = p.f.New()
	return p.run(in.Version, in.Now, in.Cursor, func() Publication { return p.c.Initialize(in) })
}

func (p *Publisher) Publish(in PublishInput) (Publication, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if in.Version <= 0 || in.Now.IsZero() {
		return Publication{}, ErrUnavailable
	}
	if p.c == nil {
		return Publication{}, ErrNotReady
	}
	if s := in.Previous; s != nil && !s.matches(p.h) {
		in.Previous = nil
	}
	kept := in.Outcomes[:0:0]
	for _, o := range in.Outcomes {
		if o.Scope == p.h.Scope && validOutcome(o) {
			kept = append(kept, clean(o))
		}
	}
	in.Outcomes = kept
	return p.run(in.Version, in.Now, in.Cursor, func() Publication { return p.c.Publish(in) })
}

func (p *Publisher) run(version int64, now time.Time, cursor string, f func() Publication) (out Publication, err error) {
	defer func() {
		if recover() != nil {
			p.c = nil
			out, err = Publication{}, ErrUnavailable
		}
	}()
	out = f()
	if cursor != "" {
		p.cursor = cursor
	}
	s := Snapshot{}
	if out.Snapshot != nil {
		s = *out.Snapshot
	}
	if s.Version == 0 {
		s.Header = p.h
		s.Version, s.ComputedAt = version, now.UTC()
		out.Snapshot = &s
	}
	return out, nil
}

func (p *Publisher) MarshalState(limit int) (b []byte, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.c == nil {
		return nil, ErrNotReady
	}
	defer func() {
		if recover() != nil {
			b, err = nil, ErrState
		}
	}()
	if limit <= 0 {
		limit = DefaultStateLimit
	}
	head := p.h.pack(p.cursor)
	raw, err := p.c.MarshalState(limit - len(head) - 1024)
	if err != nil {
		return nil, err
	}
	b = seal(head, raw)
	if len(b) > limit {
		return nil, ErrState
	}
	return b, nil
}

func (p *Publisher) UnmarshalState(b []byte) (err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.c, p.cursor = nil, ""
	defer func() {
		if recover() != nil {
			err = ErrState
		}
	}()
	head, raw, err := unseal(b)
	if err != nil {
		return err
	}
	h, cursor, ok := unpack(head)
	if !ok || h.Scope != p.h.Scope || h.Function != p.h.Function || h.Format != p.h.Format {
		return ErrState
	}
	c := p.f.New()
	if c.UnmarshalState(raw) != nil {
		return ErrState
	}
	p.c, p.cursor = c, cursor
	return nil
}

func (s *Snapshot) matches(h Header) bool {
	return s.Scope == h.Scope && s.Function == h.Function && s.Format == h.Format
}

func (s *Snapshot) MarshalBinary() ([]byte, error) {
	var raw []byte
	if v, ok := s.body.(interface{ bytes() []byte }); ok {
		raw = v.bytes()
	}
	return seal(s.pack(""), raw), nil
}

func (s *Snapshot) UnmarshalBinary(b []byte) (err error) {
	defer func() {
		if recover() != nil {
			err = ErrState
		}
	}()
	head, raw, err := unseal(b)
	if err != nil {
		return err
	}
	h, _, ok := unpack(head)
	if !ok {
		return ErrState
	}
	t := Snapshot{Header: h}
	if h.Function == DefaultName {
		v, err := readSnapshot(raw)
		if err != nil {
			return err
		}
		t.body = v
	}
	*s = t
	return nil
}
