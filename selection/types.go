package selection

import "time"

type Scope struct {
	OrganizationID string
	RequestType    string
}

type Cell struct {
	KeyID         string
	UpstreamModel string
}

type Price struct {
	Input        float64
	Output       float64
	CacheRead    float64
	CacheWrite5m float64
	CacheWrite1h float64
	Reasoning    float64
	PerUnit      float64
}

type PriceRule struct {
	Order        int
	InputOver    *float64
	InputUpTo    *float64
	OutputOver   *float64
	OutputUpTo   *float64
	Input        float64
	Output       float64
	CacheRead    float64
	CacheWrite5m float64
	CacheWrite1h float64
}

type Request struct {
	Scope
	RequestID       string
	GroupID         string
	Model           string
	Family          string
	Sequential      bool
	InputTokens     int64
	Theoretical     int64
	TurnIndex       int
	PreviousOutput  int64
	PreviousWrite1h bool
	ReasoningEffort string
	BillableUnits   float64
	PriceRules      []PriceRule
	Now             time.Time
}

type WarmKey struct {
	KeyID      string
	ProviderID string
	At         time.Time
}

type Session struct {
	ID       string
	BoundKey string
	Warm     []WarmKey
	// BoundPrefix is the number of input tokens of the request that the bound key itself already answered inside the
	// cache retention of its responses, 0 when that is not known.
	BoundPrefix int64
}

type Candidate struct {
	Cell
	ProviderID string
	Multiplier float64
	ZeroRate   bool
	Price      *Price
}

type Header struct {
	Scope
	Function   string
	Format     int
	Version    int64
	ComputedAt time.Time
}

type HotInput struct {
	Request    Request
	Session    Session
	Candidates []Candidate
	State      HotState
	Snapshot   *Snapshot
	ReadOnly   bool
}

type Decision struct {
	Order    []int
	Mutation *HotMutation
	Hold     Hold
}

// Hold tells whether a conversation kept the zero-rate key it is bound to when several zero-rate keys could serve it.
type Hold uint8

const (
	// HoldNone: the conversation has no warm zero-rate key with a reusable prefix among several zero-rate keys.
	HoldNone Hold = iota
	// HoldKept: the bound key was first on its own.
	HoldKept
	// HoldHeld: the bound key was put first although another zero-rate key ranked better.
	HoldHeld
	// HoldLeftAlarm: the bound key is in alarm or failed its first requests, so the conversation can move.
	HoldLeftAlarm
	// HoldLeftFailures: the bound key failed several requests in a row, so the conversation can move.
	HoldLeftFailures
)

// String returns the name of a result, empty for HoldNone.
func (h Hold) String() string {
	switch h {
	case HoldKept:
		return "kept"
	case HoldHeld:
		return "held"
	case HoldLeftAlarm:
		return "left_alarm"
	case HoldLeftFailures:
		return "left_failures"
	}
	return ""
}

type Outcome struct {
	Scope
	RequestID         string
	GroupID           string
	Model             string
	SessionID         string
	Chain             []Cell
	Rates             []float64
	Attempted         []Cell
	Primary           Cell
	Delivered         Cell
	PrimaryFailed     bool
	PrimaryFailureUSD float64
	PrimaryTTFT       time.Duration
	PrimaryElapsed    time.Duration
	Raced             bool
	RaceLostUSD       float64
	DeliveredUSD      float64
	TotalUSD          float64
	InputTokens       int64
	OutputTokens      int64
	TheoreticalTokens int64
	CacheReadTokens   int64
	CacheWriteTokens  int64
	DeliveredWarm     bool
	StartedAt         time.Time
}

type ModelInfo struct {
	Family string
	Price  *Price
	Rules  []PriceRule
}

type CellInfo struct {
	ProviderID string
	Multiplier float64
	ZeroRate   bool
}

type Member struct {
	Cell
	Tier   int
	Weight int
}

type Group struct {
	ID         string
	Model      string
	Sequential bool
	Members    []Member
}

type Topology struct {
	Models map[string]ModelInfo
	Cells  map[Cell]CellInfo
	Groups []Group
}

type UsageRow struct {
	Cell
	Model             string
	Start             time.Time
	Requests          int64
	Attempts          int64
	Failures          int64
	TTFTMillis        float64
	TTFTCount         int64
	SupplierUSD       float64
	CacheInput        int64
	CacheRead         int64
	CacheWrite        int64
	CacheTheoretical  int64
	CacheEligibleRead int64
}

type InitialInput struct {
	Version  int64
	Now      time.Time
	Cursor   string
	Topology Topology
	Usage    []UsageRow
}

type PublishInput struct {
	Version  int64
	Now      time.Time
	Cursor   string
	Topology Topology
	Outcomes []Outcome
	Previous *Snapshot
}

type Share struct {
	GroupID     string
	Model       string
	KeyID       string
	Probability float64
}

type CellPrice struct {
	Cell
	USD float64
}

type Publication struct {
	Snapshot *Snapshot
	Shares   []Share
	Prices   []CellPrice
}

type Snapshot struct {
	Header
	body any
}
