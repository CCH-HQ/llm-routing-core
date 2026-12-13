// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package clienttemplate infers multi-turn request templates from recorded
// client exchanges and renders them for arbitrary prompts, models, and turn
// counts while preserving untouched raw request bytes via jsondoc splicing.
package clienttemplate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/jsondoc"
)

const (
	// TemplateSchemaVersion is the current wire schema version of Template.
	TemplateSchemaVersion = 1

	// Supported catalog endpoint IDs.
	EndpointAnthropicMessages  = "anthropic.conversation.anthropic_messages.create"
	EndpointOpenAIResponses    = "openai.conversation.responses.create"
	EndpointOpenAIChat         = "openai.conversation.chat_completions.create"
	EndpointGeminiGenerate     = "google.conversation.gemini_generate_content.create"
	EndpointGoogleInteractions = "google.conversation.interactions.create"

	// Delivery modes for RenderInput.Delivery.
	DeliveryTurns  = "turns"
	DeliverySingle = "single"

	// Conversation modes.
	ModeHistory      = "history"
	ModeContinuation = "continuation"

	// Structured error codes returned by Infer / HistoryItems / ReplayCheck.
	ErrCodeTurnPairNotFound       = "turn_pair_not_found"
	ErrCodeTurnFormUnexplained    = "turn_form_unexplained"
	ErrCodeOutputShapeUnexplained = "output_shape_unexplained"
	ErrCodeReplayMismatch         = "replay_mismatch"

	// Exchange roles recorded in Report.
	RoleTurn1     = "turn_1"
	RoleTurn2     = "turn_2"
	RoleAuxiliary = "auxiliary"
)

// Error is a structured inference, history-extraction, or replay failure with a
// stable machine-readable Code and optional JSON Pointer Path.
type Error struct {
	Code    string `json:"code"`
	Path    string `json:"path,omitempty"`
	Message string `json:"message"`
	Detail  any    `json:"detail,omitempty"`
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Path != "" {
		return fmt.Sprintf("clienttemplate: %s at %s: %s", e.Code, e.Path, e.Message)
	}
	return fmt.Sprintf("clienttemplate: %s: %s", e.Code, e.Message)
}

func newError(code, path, msg string) *Error {
	return &Error{Code: code, Path: path, Message: msg}
}

// HeaderField preserves exact header name casing, value, and order (including
// repeated header names).
type HeaderField struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Response represents the recorded or live upstream response of a turn.
// Streaming responses may populate Frames or populate Body with an SSE
// ContentType (or SSE/array-stream bytes).
type Response struct {
	StatusCode  int           `json:"statusCode"`
	ContentType string        `json:"contentType,omitempty"`
	Headers     []HeaderField `json:"headers,omitempty"`
	Body        []byte        `json:"body,omitempty"`
	Frames      []byte        `json:"frames,omitempty"`
}

// Exchange represents one recorded client HTTP request and its response.
type Exchange struct {
	EndpointID string        `json:"endpointId"`
	Method     string        `json:"method"`
	Path       string        `json:"path"`
	Query      string        `json:"query,omitempty"`
	Headers    []HeaderField `json:"headers"`
	Body       []byte        `json:"body"`
	Response   Response      `json:"response"`
}

// InferInput is the input to Infer and ReplayCheck.
type InferInput struct {
	Exchanges []Exchange `json:"exchanges"`
	Prompt1   string     `json:"prompt1"`
	Prompt2   string     `json:"prompt2"`
}

// OmittedHeader records a header stripped during inference together with its
// classification category (credential, transport, proxy, gateway_internal).
type OmittedHeader struct {
	Name     string `json:"name"`
	Category string `json:"category"`
}

// ExchangeReport describes how each recorded exchange was classified.
type ExchangeReport struct {
	Index             int    `json:"index"`
	EndpointID        string `json:"endpointId"`
	Method            string `json:"method"`
	Path              string `json:"path"`
	Role              string `json:"role"`
	Reason            string `json:"reason"`
	CommonPrefixBytes int    `json:"commonPrefixBytes,omitempty"`
}

// Annotation marks a structural region or slot in the inferred template for UI
// inspection (fixed, model, user_input, model_output, identity, derived,
// decoration, turn_presence, turn_variant).
type Annotation struct {
	Location string `json:"location"` // "body", "header", "path"
	Path     string `json:"path"`
	Kind     string `json:"kind"`
	Scope    string `json:"scope,omitempty"`
	Format   string `json:"format,omitempty"`
	GroupID  string `json:"groupId,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

// Report summarizes inference results, per-exchange roles/exclusion reasons,
// omitted headers, structural annotations, and replay verification.
type Report struct {
	Turn1Index        int              `json:"turn1Index"`
	Turn2Index        int              `json:"turn2Index"`
	Mode              string           `json:"mode,omitempty"`
	CommonPrefixBytes int              `json:"commonPrefixBytes,omitempty"`
	Exchanges         []ExchangeReport `json:"exchanges"`
	OmittedHeaders    []OmittedHeader  `json:"omittedHeaders,omitempty"`
	Annotations       []Annotation     `json:"annotations,omitempty"`
	Replay            *ReplayResult    `json:"replay,omitempty"`
}

// ReplayResult is returned by ReplayCheck and embedded in Report.
type ReplayResult struct {
	Passed            bool   `json:"passed"`
	Turn1ByteExact    bool   `json:"turn1ByteExact"`
	Turn2JSONEqual    bool   `json:"turn2JsonEqual"`
	Turn1HeadersMatch bool   `json:"turn1HeadersMatch"`
	Turn2HeadersMatch bool   `json:"turn2HeadersMatch"`
	Turn1PathMatch    bool   `json:"turn1PathMatch"`
	Turn2PathMatch    bool   `json:"turn2PathMatch"`
	FirstDiffPath     string `json:"firstDiffPath,omitempty"`
	DiffDetail        string `json:"diffDetail,omitempty"`
}

// RenderInput supplies dynamic parameters for rendering a Template turn.
type RenderInput struct {
	// Model overrides the recorded model name. Empty keeps the recorded model.
	Model string `json:"model,omitempty"`
	// Prompts holds the user prompt sequence. In DeliveryTurns mode, Turn N has
	// len(Prompts)==N and len(History)==N-1. In DeliverySingle mode, all prompts
	// are placed into Turn 1.
	Prompts []string `json:"prompts"`
	// Delivery is DeliveryTurns (default when empty) or DeliverySingle.
	Delivery string `json:"delivery,omitempty"`
	// History holds prior turns' history items (each element produced by
	// HistoryItems(t, resp)). In continuation mode, each entry is a 1-element
	// slice containing the JSON-encoded response ID string.
	History [][]json.RawMessage `json:"history,omitempty"`
	// Session holds session-scoped generated values reused across turns of a
	// single execution. If nil, a deterministic session is derived from Seed.
	Session *SessionState `json:"session,omitempty"`
	// TurnIndex optionally overrides the 1-based turn number (defaults to
	// len(Prompts) in turns mode and 1 in single mode).
	TurnIndex int `json:"turnIndex,omitempty"`
	// OverrideValues overrides generated identity values keyed by IdentitySlot.ID
	// or IdentitySlot.GroupID (used by ReplayCheck and deterministic tests).
	OverrideValues map[string]string `json:"overrideValues,omitempty"`
	// Seed seeds deterministic identity generation when Session is nil.
	Seed int64 `json:"seed,omitempty"`
}

// Rendered is a fully rendered HTTP request ready to dispatch into the gateway.
type Rendered struct {
	Method  string        `json:"method"`
	Path    string        `json:"path"`
	Query   string        `json:"query,omitempty"`
	Headers []HeaderField `json:"headers"`
	Body    []byte        `json:"body"`
}

// SessionState caches session-scoped generated identity values across turns of
// one execution so equality across turns and across slots is preserved.
type SessionState struct {
	Seed      int64             `json:"seed"`
	Values    map[string]string `json:"values"`
	TurnCount int               `json:"turnCount"`
}

// ModelSpec records where the model name lives in the request.
type ModelSpec struct {
	Location      string `json:"location"` // "body" or "path"
	JSONPointer   string `json:"jsonPointer,omitempty"`
	RecordedModel string `json:"recordedModel"`
	PathPrefix    string `json:"pathPrefix,omitempty"`
	PathSuffix    string `json:"pathSuffix,omitempty"`
}

// HeaderTemplate describes one retained header occurrence in original order.
type HeaderTemplate struct {
	Name       string `json:"name"`
	Occurrence int    `json:"occurrence"` // 0-based index among headers with the same lowercase name
	Turn1Value string `json:"turn1Value,omitempty"`
	Turn2Value string `json:"turn2Value,omitempty"`
	Presence   string `json:"presence"` // "both", "turn_1_only", "turn_2_plus"
}

// PromptSlot locates a string containing one or more user-prompt placeholders.
// Text segments interleave around placeholders:
//
//	rendered = Parts[0] + prompt + Parts[1] + prompt + ... + Parts[len-1]
type PromptSlot struct {
	// RelativePointer is a JSON Pointer relative to the containing entry (for
	// UserTurnForm) or relative to the document root (for ExtraPromptSlots).
	RelativePointer string   `json:"relativePointer"`
	EmbeddedPath    []string `json:"embeddedPath,omitempty"` // inner JSON Pointers when inside JSON-in-string
	HeaderName      string   `json:"headerName,omitempty"`
	HeaderOcc       int      `json:"headerOcc,omitempty"`
	Parts           []string `json:"parts"`           // len >= 2
	Scope           string   `json:"scope,omitempty"` // "current" or "first" (for ExtraPromptSlots)
}

// UserTurnForm stores a recorded or derived user-turn entry together with its
// prompt placeholder locations.
type UserTurnForm struct {
	Raw   string       `json:"raw"`
	Slots []PromptSlot `json:"slots"`
}

// SingleRepeatSpec identifies the innermost array element containing the user
// input placeholder in Turn 1 for DeliverySingle repetition.
type SingleRepeatSpec struct {
	// Mode is "content_array" (repeat an element inside a nested array such as
	// content/parts), "entries_array" (repeat the entire entry inside /messages),
	// or "string_join" (when /input is a plain string with no enclosing array).
	Mode string `json:"mode"`
	// ArrayPointer is the JSON Pointer to the innermost enclosing array relative
	// to the Turn 1 user entry (empty when Mode=="entries_array" or "string_join").
	ArrayPointer string `json:"arrayPointer,omitempty"`
	// ElementIndex is the 0-based index of the repeated element inside that array.
	ElementIndex int `json:"elementIndex,omitempty"`
	// ElementTemplate is the raw JSON of the repeated element with decoration
	// stripped so cache_control is only placed per DecorationRules.
	ElementTemplate string `json:"elementTemplate,omitempty"`
	// ElementSlots are prompt slots relative to ElementTemplate.
	ElementSlots []PromptSlot `json:"elementSlots,omitempty"`
}

// ConversationSpec captures the aligned conversation layout across Turn 1 and
// Turn 2+ for multi-turn and single-delivery rendering.
type ConversationSpec struct {
	EntriesPointer   string           `json:"entriesPointer"`
	EntriesIsString  bool             `json:"entriesIsString,omitempty"`
	PrefixItems      []string         `json:"prefixItems,omitempty"`
	Turn1Current     UserTurnForm     `json:"turn1Current"`
	Turn1History     UserTurnForm     `json:"turn1History"`
	AfterUserItems   []string         `json:"afterUserItems,omitempty"`
	BetweenItems     []string         `json:"betweenItems,omitempty"`
	Turn2Current     UserTurnForm     `json:"turn2Current"`
	Turn2History     UserTurnForm     `json:"turn2History"`
	SuffixItems      []string         `json:"suffixItems,omitempty"`
	Turn2PrefixItems []string         `json:"turn2PrefixItems,omitempty"`
	Turn2SuffixItems []string         `json:"turn2SuffixItems,omitempty"`
	SingleRepeat     SingleRepeatSpec `json:"singleRepeat"`
	ExtraPromptSlots []PromptSlot     `json:"extraPromptSlots,omitempty"`
}

// DecorationRule describes a cache_control placement rule inside the
// conversation entries array.
type DecorationRule struct {
	Kind               string `json:"kind"` // "from_end" or "fixed"
	Field              string `json:"field"`
	EntryIndex         int    `json:"entryIndex,omitempty"`
	BlockIndex         int    `json:"blockIndex,omitempty"` // -1 means on the entry object itself
	EntryOffsetFromEnd int    `json:"entryOffsetFromEnd,omitempty"`
	BlockOffsetFromEnd int    `json:"blockOffsetFromEnd,omitempty"` // -1 means on the entry object itself
	ContentKey         string `json:"contentKey,omitempty"`
	ValueRaw           string `json:"valueRaw"`
	MinTurn            int    `json:"minTurn,omitempty"`
	OnlyTurn           int    `json:"onlyTurn,omitempty"`
}

// OutputBlockShape describes how one content block/part type from a model
// response is projected into Turn 2's history representation.
type OutputBlockShape struct {
	SourceType     string            `json:"sourceType"`
	Fields         []string          `json:"fields"`
	ConstantFields map[string]string `json:"constantFields,omitempty"` // raw JSON values
	TypeOverride   string            `json:"typeOverride,omitempty"`
}

// OutputItemShape describes how one response output item (e.g. assistant
// message, reasoning item, Gemini content, Interactions step) is projected.
type OutputItemShape struct {
	SourceType     string            `json:"sourceType"`
	Fields         []string          `json:"fields"`
	ConstantFields map[string]string `json:"constantFields,omitempty"` // raw JSON values
	// CopiedFields maps a history field to the response field whose value the
	// client copies into it (Hermes writes the streamed reasoning_content into
	// both reasoning_content and reasoning).
	CopiedFields     map[string]string  `json:"copiedFields,omitempty"`
	ContentKey       string             `json:"contentKey,omitempty"`
	ContentAsString  bool               `json:"contentAsString,omitempty"`
	ContentFromStr   bool               `json:"contentFromStr,omitempty"` // response had string content, Turn 2 wrapped in block array
	WrapBlockType    string             `json:"wrapBlockType,omitempty"`
	WrapTextKey      string             `json:"wrapTextKey,omitempty"`
	KeepThinking     bool               `json:"keepThinking,omitempty"`
	KeepSignature    bool               `json:"keepSignature,omitempty"`
	BlockShapes      []OutputBlockShape `json:"blockShapes,omitempty"`
	RoleBasedWrapper bool               `json:"roleBasedWrapper,omitempty"` // e.g. Interactions {"role":"model","content":...}
}

// OutputShapeSpec describes how HistoryItems converts a model response into
// history items (or a response ID in continuation mode).
type OutputShapeSpec struct {
	Mode              string            `json:"mode"` // "history" or "continuation"
	ContinuationField string            `json:"continuationField,omitempty"`
	Items             []OutputItemShape `json:"items,omitempty"`
}

// IdentitySlot describes a request-scoped or session-scoped identifier,
// timestamp, or counter found in the body, headers, or embedded JSON.
type IdentitySlot struct {
	ID             string   `json:"id"`
	GroupID        string   `json:"groupId"`
	Location       string   `json:"location"`               // "body" or "header"
	Pointer        string   `json:"pointer,omitempty"`      // JSON Pointer in body (when Location=="body")
	HeaderName     string   `json:"headerName,omitempty"`   // original header name (when Location=="header")
	HeaderOcc      int      `json:"headerOcc,omitempty"`    // occurrence index for repeated header names
	EmbeddedPath   []string `json:"embeddedPath,omitempty"` // nested JSON Pointers inside JSON-in-string/header
	Scope          string   `json:"scope"`                  // "request" or "session"
	Format         string   `json:"format"`                 // uuid_v4, uuid_v7, uuid, ulid, hex, base64url, prefixed, composite, unix_sec, unix_ms, rfc3339, counter, opaque
	Prefix         string   `json:"prefix,omitempty"`
	Suffix         string   `json:"suffix,omitempty"`
	InnerFormat    string   `json:"innerFormat,omitempty"`
	PrefixGroupID  string   `json:"prefixGroupId,omitempty"` // for composite "<session_id>:<counter>"
	Separator      string   `json:"separator,omitempty"`
	Length         int      `json:"length,omitempty"`
	Uppercase      bool     `json:"uppercase,omitempty"`
	IsJSONNumber   bool     `json:"isJsonNumber,omitempty"`
	TimeLayout     string   `json:"timeLayout,omitempty"`
	CounterBase    int64    `json:"counterBase,omitempty"`
	CounterStep    int64    `json:"counterStep,omitempty"`
	RecordedTurn1  string   `json:"recordedTurn1"`
	RecordedTurn2  string   `json:"recordedTurn2,omitempty"`
	Presence       string   `json:"presence,omitempty"`       // "both", "turn_1_only", "turn_2_plus"
	SubstringStart int      `json:"substringStart,omitempty"` // non-zero when linked as substring of a larger string
	SubstringEnd   int      `json:"substringEnd,omitempty"`
}

// DerivedRule describes a deterministically recomputed value (such as Claude
// Code's system prompt billing fingerprint).
type DerivedRule struct {
	Kind           string `json:"kind"` // "claude_code_billing_fingerprint"
	Pointer        string `json:"pointer"`
	Version        string `json:"version"`
	Source         string `json:"source"` // "first_user_text", "first_prompt_block", "first_prompt"
	Scope          string `json:"scope"`  // "first_turn" or "current_turn"
	FingerprintPos int    `json:"fingerprintPos"`
	FingerprintLen int    `json:"fingerprintLen"`
	RecordedTurn1  string `json:"recordedTurn1"`
	RecordedTurn2  string `json:"recordedTurn2"`
}

// TurnFieldRule records non-entry fields that only appear on one turn or differ
// with an unrecognized format between Turn 1 and Turn 2.
type TurnFieldRule struct {
	Location string `json:"location"` // "body" or "header"
	Path     string `json:"path"`
	Kind     string `json:"kind"` // "turn_1_only", "turn_2_plus", "turn_variant"
}

// Template is a serializable multi-turn request template inferred from two
// recorded exchanges.
type Template struct {
	SchemaVersion      int              `json:"schemaVersion"`
	EndpointID         string           `json:"endpointId"`
	Method             string           `json:"method"`
	Path               string           `json:"path"`
	Query              string           `json:"query,omitempty"`
	Turn2Path          string           `json:"turn2Path,omitempty"`
	Turn2Query         string           `json:"turn2Query,omitempty"`
	Mode               string           `json:"mode"`
	ContinuationField  string           `json:"continuationField,omitempty"`
	Model              ModelSpec        `json:"model"`
	Turn1Body          string           `json:"turn1Body"`
	Turn2Body          string           `json:"turn2Body"`
	Headers            []HeaderTemplate `json:"headers,omitempty"`
	OmittedHeaders     []OmittedHeader  `json:"omittedHeaders,omitempty"`
	Conversation       ConversationSpec `json:"conversation"`
	Decorations        []DecorationRule `json:"decorations,omitempty"`
	OutputShape        OutputShapeSpec  `json:"outputShape"`
	Identities         []IdentitySlot   `json:"identities,omitempty"`
	Derived            []DerivedRule    `json:"derived,omitempty"`
	TurnFieldRules     []TurnFieldRule  `json:"turnFieldRules,omitempty"`
	RecordedTurn1Index int              `json:"recordedTurn1Index"`
	RecordedTurn2Index int              `json:"recordedTurn2Index"`
}

// endpointAdapter encapsulates endpoint-specific wire conventions for each of
// the 5 supported conversation endpoints.
type endpointAdapter interface {
	EndpointID() string
	TraceProtocol() string
	EntriesKey() string
	ContentKey() string
	ContinuationField() string
	ExtractModel(path string, doc *jsondoc.Doc) (ModelSpec, error)
	ReplaceModelPath(spec ModelSpec, origPath, newModel string) string
	ExtractResponseID(mergedResp *jsondoc.Doc) string
	ExtractResponseItems(mergedResp *jsondoc.Doc) ([]respHistoryItem, error)
	IsModelOutputEntry(entry jsondoc.Value) bool
	AllowConstantOutputField(itemType, blockType, field string, val jsondoc.Value) bool
	ExtractTextFromBlock(block jsondoc.Value) (text string, textKey string, ok bool)
}

type respHistoryItem struct {
	SourceType string
	Raw        []byte
	Value      jsondoc.Value
}

func adapterForEndpoint(endpointID string) (endpointAdapter, bool) {
	base, _, _ := strings.Cut(strings.TrimSpace(endpointID), "~")
	switch base {
	case EndpointAnthropicMessages:
		return anthropicAdapter{}, true
	case EndpointOpenAIResponses:
		return responsesAdapter{}, true
	case EndpointOpenAIChat:
		return chatAdapter{}, true
	case EndpointGeminiGenerate:
		return geminiAdapter{}, true
	case EndpointGoogleInteractions:
		return interactionsAdapter{}, true
	default:
		return nil, false
	}
}

// Infer analyzes a sequence of recorded exchanges and two marker prompts,
// identifies the main Turn 1 / Turn 2 pair, infers a reusable multi-turn
// Template, and verifies it via ReplayCheck. On error, Report is still returned
// whenever available so callers can present diagnostic details.
func Infer(in InferInput) (*Template, *Report, error) {
	loc, report, err := locateMainPair(in)
	if err != nil {
		return nil, report, err
	}

	ex1 := in.Exchanges[loc.turn1Idx]
	ex2 := in.Exchanges[loc.turn2Idx]
	adapter := loc.adapter

	doc1, err := jsondoc.New(ex1.Body)
	if err != nil {
		return nil, report, newError(ErrCodeTurnPairNotFound, "", "turn 1 body is invalid JSON")
	}
	doc2, err := jsondoc.New(ex2.Body)
	if err != nil {
		return nil, report, newError(ErrCodeTurnPairNotFound, "", "turn 2 body is invalid JSON")
	}

	modelSpec, err := adapter.ExtractModel(ex1.Path, doc1)
	if err != nil {
		return nil, report, err
	}

	headerTemplates, omittedHeaders := filterAndAlignHeaders(ex1.Headers, ex2.Headers)
	report.OmittedHeaders = omittedHeaders

	conv, decorRules, modelRegion, err := alignConversation(adapter, doc1, doc2, in.Prompt1, in.Prompt2, loc.mode)
	if err != nil {
		return nil, report, err
	}

	outputShape, err := inferOutputShape(adapter, loc.mode, ex1.Response, modelRegion, conv.EntriesPointer)
	if err != nil {
		return nil, report, err
	}

	identities, turnFieldRules, extraPrompts, err := inferIdentitiesAndFields(
		adapter, doc1, doc2, headerTemplates, in.Prompt1, in.Prompt2, loc.mode,
	)
	if err != nil {
		return nil, report, err
	}
	conv.ExtraPromptSlots = append(conv.ExtraPromptSlots, extraPrompts...)

	derivedRules := inferDerivedRules(adapter, doc1, doc2, in.Prompt1, in.Prompt2, conv)

	tpl := &Template{
		SchemaVersion:      TemplateSchemaVersion,
		EndpointID:         adapter.EndpointID(),
		Method:             ex1.Method,
		Path:               ex1.Path,
		Query:              ex1.Query,
		Turn2Path:          ex2.Path,
		Turn2Query:         ex2.Query,
		Mode:               loc.mode,
		ContinuationField:  outputShape.ContinuationField,
		Model:              modelSpec,
		Turn1Body:          string(ex1.Body),
		Turn2Body:          string(ex2.Body),
		Headers:            headerTemplates,
		OmittedHeaders:     omittedHeaders,
		Conversation:       conv,
		Decorations:        decorRules,
		OutputShape:        outputShape,
		Identities:         identities,
		Derived:            derivedRules,
		TurnFieldRules:     turnFieldRules,
		RecordedTurn1Index: loc.turn1Idx,
		RecordedTurn2Index: loc.turn2Idx,
	}

	report.Annotations = buildAnnotations(tpl)

	replayRes, err := ReplayCheck(tpl, in)
	report.Replay = replayRes
	if err != nil {
		return nil, report, err
	}

	return tpl, report, nil
}

func buildAnnotations(t *Template) []Annotation {
	var out []Annotation
	if t.Model.Location == "path" {
		out = append(out, Annotation{Location: "path", Path: t.Path, Kind: "model", Detail: t.Model.RecordedModel})
	} else if t.Model.JSONPointer != "" {
		out = append(out, Annotation{Location: "body", Path: t.Model.JSONPointer, Kind: "model", Detail: t.Model.RecordedModel})
	}
	out = append(out, Annotation{Location: "body", Path: t.Conversation.EntriesPointer, Kind: "user_input"})
	if t.OutputShape.Mode == ModeContinuation && t.ContinuationField != "" {
		out = append(out, Annotation{Location: "body", Path: "/" + escapePointerToken(t.ContinuationField), Kind: "model_output", Detail: "continuation_id"})
	} else {
		out = append(out, Annotation{Location: "body", Path: t.Conversation.EntriesPointer, Kind: "model_output"})
	}
	for _, slot := range t.Conversation.ExtraPromptSlots {
		loc := "body"
		p := slot.RelativePointer
		if slot.HeaderName != "" {
			loc = "header"
			p = slot.HeaderName
		}
		out = append(out, Annotation{Location: loc, Path: p, Kind: "user_input", Scope: slot.Scope})
	}
	for _, id := range t.Identities {
		p := id.Pointer
		if id.Location == "header" {
			p = id.HeaderName
		}
		if len(id.EmbeddedPath) > 0 {
			p += " -> " + strings.Join(id.EmbeddedPath, " -> ")
		}
		out = append(out, Annotation{
			Location: id.Location,
			Path:     p,
			Kind:     "identity",
			Scope:    id.Scope,
			Format:   id.Format,
			GroupID:  id.GroupID,
		})
	}
	for _, d := range t.Derived {
		out = append(out, Annotation{
			Location: "body",
			Path:     d.Pointer,
			Kind:     "derived",
			Scope:    d.Scope,
			Detail:   d.Kind,
		})
	}
	for _, dec := range t.Decorations {
		out = append(out, Annotation{
			Location: "body",
			Path:     t.Conversation.EntriesPointer,
			Kind:     "decoration",
			Detail:   dec.Kind + ":" + dec.Field,
		})
	}
	for _, tf := range t.TurnFieldRules {
		out = append(out, Annotation{
			Location: tf.Location,
			Path:     tf.Path,
			Kind:     tf.Kind,
		})
	}
	return out
}

// --- Shared RFC 6901 JSON Pointer and JSON encoding helpers ---

func escapePointerToken(tok string) string {
	tok = strings.ReplaceAll(tok, "~", "~0")
	return strings.ReplaceAll(tok, "/", "~1")
}

func unescapePointerToken(tok string) string {
	tok = strings.ReplaceAll(tok, "~1", "/")
	return strings.ReplaceAll(tok, "~0", "~")
}

func joinPointer(base, token string) string {
	return base + "/" + escapePointerToken(token)
}

func joinIndexPointer(base string, idx int) string {
	return base + "/" + strconv.Itoa(idx)
}

func splitPointer(ptr string) []string {
	if ptr == "" || ptr == "/" {
		return nil
	}
	raw := strings.TrimPrefix(ptr, "/")
	parts := strings.Split(raw, "/")
	for i, p := range parts {
		parts[i] = unescapePointerToken(p)
	}
	return parts
}

func lookupPointer(root jsondoc.Value, ptr string) (jsondoc.Value, bool) {
	if ptr == "" {
		return root, root.Exists()
	}
	cur := root
	for _, tok := range splitPointer(ptr) {
		switch cur.Kind() {
		case jsondoc.Object:
			cur = cur.Get(tok)
		case jsondoc.Array:
			idx, err := strconv.Atoi(tok)
			if err != nil {
				return jsondoc.Value{}, false
			}
			cur = cur.Index(idx)
		default:
			return jsondoc.Value{}, false
		}
		if !cur.Exists() {
			return jsondoc.Value{}, false
		}
	}
	return cur, true
}

func marshalJSONNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	b := buf.Bytes()
	if len(b) > 0 && b[len(b)-1] == '\n' {
		b = b[:len(b)-1]
	}
	return b, nil
}

func marshalJSONString(s string) []byte {
	b, err := marshalJSONNoEscape(s)
	if err != nil {
		// Marshaling a string cannot fail in encoding/json.
		panic(err)
	}
	return b
}

// orderedKV builds a JSON object preserving exact key order with raw JSON values.
type orderedKV struct {
	Key string
	Raw []byte
}

func marshalOrderedObject(fields []orderedKV) []byte {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, kv := range fields {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.Write(marshalJSONString(kv.Key))
		buf.WriteByte(':')
		buf.Write(kv.Raw)
	}
	buf.WriteByte('}')
	return buf.Bytes()
}

func extractBodyModel(doc *jsondoc.Doc) (ModelSpec, error) {
	m := doc.Root().Get("model")
	if !m.Exists() || m.Kind() != jsondoc.String {
		return ModelSpec{}, newError(ErrCodeTurnFormUnexplained, "/model", "missing string /model field in request body")
	}
	return ModelSpec{
		Location:      "body",
		JSONPointer:   "/model",
		RecordedModel: m.Str(),
	}, nil
}

func isNullOrEmptyArray(v jsondoc.Value) bool {
	if v.Kind() == jsondoc.Null {
		return true
	}
	if v.Kind() == jsondoc.Array && v.Len() == 0 {
		return true
	}
	return false
}
