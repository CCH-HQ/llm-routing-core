// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clienttemplate

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/CCH-HQ/llm-routing-core/clienttemplate/derive"
	"github.com/CCH-HQ/llm-routing-core/headerclass"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
)

const (
	scopeRequest = "request"
	scopeSession = "session"

	formatUUIDv4    = "uuid_v4"
	formatUUIDv7    = "uuid_v7"
	formatUUID      = "uuid"
	formatULID      = "ulid"
	formatHex       = "hex"
	formatBase64URL = "base64url"
	formatPrefixed  = "prefixed"
	formatComposite = "composite"
	formatUnixSec   = "unix_sec"
	formatUnixMs    = "unix_ms"
	formatRFC3339   = "rfc3339"
	formatCounter   = "counter"
	formatOpaque    = "opaque"

	presenceBoth      = "both"
	presenceTurn1Only = "turn_1_only"
	presenceTurn2Plus = "turn_2_plus"
)

// knownSessionFieldNames lists lowercase JSON field and HTTP header names that
// carry session-scoped identifiers even when identical across Turn 1 and Turn 2.
var knownSessionFieldNames = map[string]struct{}{
	"x-claude-code-session-id": {},
	"session_id":               {},
	"session-id":               {},
	"sessionid":                {},
	"prompt_cache_key":         {},
	"thread_id":                {},
	"thread-id":                {},
	"threadid":                 {},
	"conversation_id":          {},
	"conversation-id":          {},
	"conversationid":           {},
	"x-session-id":             {},
	"x-session-affinity":       {},
	"x-opencode-session":       {},
	"x-opencode-session-id":    {},
	"x-codex-session-id":       {},
	"x-codex-thread-id":        {},
	"x-codex-conversation-id":  {},
	"chat_id":                  {},
	"chat-id":                  {},
}

func isKnownSessionFieldName(name string) bool {
	_, ok := knownSessionFieldNames[strings.ToLower(strings.TrimSpace(name))]
	return ok
}

// filterHeaders strips credential, transport, proxy, and gateway-internal
// headers using headerclass, returning retained headers in original order and
// deduplicated omitted headers.
func filterHeaders(headers []HeaderField) (retained []HeaderField, omitted []OmittedHeader) {
	var connVals []string
	for _, h := range headers {
		if strings.EqualFold(strings.TrimSpace(h.Name), "Connection") {
			connVals = append(connVals, h.Value)
		}
	}
	connTokens := headerclass.ConnectionTokens(connVals)
	seenOmitted := make(map[string]bool)
	for _, h := range headers {
		if cat, omit := headerclass.ClassifyTemplateHeader(h.Name, connTokens); omit {
			key := strings.ToLower(strings.TrimSpace(h.Name)) + "|" + string(cat)
			if !seenOmitted[key] {
				seenOmitted[key] = true
				omitted = append(omitted, OmittedHeader{
					Name:     h.Name,
					Category: string(cat),
				})
			}
			continue
		}
		retained = append(retained, h)
	}
	return retained, omitted
}

type headerKey struct {
	lower string
	occ   int
}

func filterAndAlignHeaders(h1, h2 []HeaderField) ([]HeaderTemplate, []OmittedHeader) {
	ret1, omit1 := filterHeaders(h1)
	ret2, omit2 := filterHeaders(h2)

	// Merge omitted headers preserving order, deduplicated.
	seenOmit := make(map[string]bool, len(omit1)+len(omit2))
	var omitted []OmittedHeader
	for _, list := range [][]OmittedHeader{omit1, omit2} {
		for _, oh := range list {
			k := strings.ToLower(strings.TrimSpace(oh.Name)) + "|" + oh.Category
			if !seenOmit[k] {
				seenOmit[k] = true
				omitted = append(omitted, oh)
			}
		}
	}

	h2Map := make(map[headerKey]HeaderField, len(ret2))
	h2Counts := make(map[string]int)
	var h2Order []headerKey
	for _, f := range ret2 {
		lower := strings.ToLower(strings.TrimSpace(f.Name))
		occ := h2Counts[lower]
		h2Counts[lower] = occ + 1
		key := headerKey{lower: lower, occ: occ}
		h2Map[key] = f
		h2Order = append(h2Order, key)
	}

	h1Counts := make(map[string]int)
	matchedH2 := make(map[headerKey]bool)
	var templates []HeaderTemplate
	for _, f := range ret1 {
		lower := strings.ToLower(strings.TrimSpace(f.Name))
		occ := h1Counts[lower]
		h1Counts[lower] = occ + 1
		key := headerKey{lower: lower, occ: occ}
		if f2, ok := h2Map[key]; ok {
			matchedH2[key] = true
			templates = append(templates, HeaderTemplate{
				Name:       f.Name,
				Occurrence: occ,
				Turn1Value: f.Value,
				Turn2Value: f2.Value,
				Presence:   presenceBoth,
			})
		} else {
			templates = append(templates, HeaderTemplate{
				Name:       f.Name,
				Occurrence: occ,
				Turn1Value: f.Value,
				Presence:   presenceTurn1Only,
			})
		}
	}
	for _, key := range h2Order {
		if matchedH2[key] {
			continue
		}
		f2 := h2Map[key]
		templates = append(templates, HeaderTemplate{
			Name:       f2.Name,
			Occurrence: key.occ,
			Turn2Value: f2.Value,
			Presence:   presenceTurn2Plus,
		})
	}
	return templates, omitted
}

// leafObs records one comparable leaf field (body or header, possibly inside
// embedded JSON) across Turn 1 and Turn 2.
type leafObs struct {
	location     string   // "body" or "header"
	pointer      string   // JSON Pointer in body (when location == "body")
	headerName   string   // original header name (when location == "header")
	headerOcc    int      // occurrence index for repeated headers
	embeddedPath []string // JSON Pointers inside JSON-in-string/header
	fieldName    string   // leaf key name (or header name)
	presence     string   // presenceBoth, presenceTurn1Only, presenceTurn2Plus
	val1         string
	val2         string
	isJSONNumber bool
}

func inferIdentitiesAndFields(
	adapter endpointAdapter,
	doc1, doc2 *jsondoc.Doc,
	headers []HeaderTemplate,
	prompt1, prompt2, mode string,
) ([]IdentitySlot, []TurnFieldRule, []PromptSlot, error) {
	entriesKey := adapter.EntriesKey()
	contField := ""
	if mode == ModeContinuation {
		contField = adapter.ContinuationField()
	}

	var leaves []leafObs
	var turnRules []TurnFieldRule
	var extraPrompts []PromptSlot

	const maxEmbedDepth = 8

	var walkEmbedded func(
		location, bodyPtr, headerName string,
		headerOcc int,
		embedChain []string,
		raw1, raw2 string,
		presence string,
		depth int,
	)

	var walkJSON func(
		location, bodyPtr, headerName string,
		headerOcc int,
		embedChain []string,
		v1, v2 jsondoc.Value,
		ptr string,
		depth int,
	)

	recordLeaf := func(obs leafObs) {
		// Check prompt occurrences in metadata / headers (outside entries).
		if obs.presence == presenceBoth && !obs.isJSONNumber {
			if strings.Contains(obs.val1, prompt1) && strings.Contains(obs.val2, prompt2) {
				parts1 := strings.Split(obs.val1, prompt1)
				parts2 := strings.Split(obs.val2, prompt2)
				if equalStringSlice(parts1, parts2) {
					extraPrompts = append(extraPrompts, PromptSlot{
						RelativePointer: obs.pointer,
						EmbeddedPath:    append([]string(nil), obs.embeddedPath...),
						HeaderName:      obs.headerName,
						HeaderOcc:       obs.headerOcc,
						Parts:           parts1,
						Scope:           "current",
					})
					return
				}
			}
			if obs.val1 == obs.val2 && strings.Contains(obs.val1, prompt1) {
				extraPrompts = append(extraPrompts, PromptSlot{
					RelativePointer: obs.pointer,
					EmbeddedPath:    append([]string(nil), obs.embeddedPath...),
					HeaderName:      obs.headerName,
					HeaderOcc:       obs.headerOcc,
					Parts:           strings.Split(obs.val1, prompt1),
					Scope:           "first",
				})
				return
			}
		} else if obs.presence == presenceTurn2Plus && !obs.isJSONNumber && strings.Contains(obs.val2, prompt2) {
			extraPrompts = append(extraPrompts, PromptSlot{
				RelativePointer: obs.pointer,
				EmbeddedPath:    append([]string(nil), obs.embeddedPath...),
				HeaderName:      obs.headerName,
				HeaderOcc:       obs.headerOcc,
				Parts:           strings.Split(obs.val2, prompt2),
				Scope:           "current",
			})
			return
		}

		// Skip Claude Code billing header strings (handled by derive.go).
		if !obs.isJSONNumber {
			if _, ok := derive.FindClaudeCodeBillingFingerprint(obs.val1); ok {
				return
			}
		}

		leaves = append(leaves, obs)
	}

	walkEmbedded = func(
		location, bodyPtr, headerName string,
		headerOcc int,
		embedChain []string,
		raw1, raw2 string,
		presence string,
		depth int,
	) {
		if depth >= maxEmbedDepth {
			return
		}
		switch presence {
		case presenceBoth:
			d1, err1 := jsondoc.New([]byte(raw1))
			d2, err2 := jsondoc.New([]byte(raw2))
			if err1 != nil || err2 != nil || !d1.Root().IsObject() || !d2.Root().IsObject() {
				return
			}
			walkJSON(location, bodyPtr, headerName, headerOcc, embedChain, d1.Root(), d2.Root(), "", depth+1)
		case presenceTurn2Plus:
			d2, err2 := jsondoc.New([]byte(raw2))
			if err2 != nil || !d2.Root().IsObject() {
				return
			}
			walkJSON(location, bodyPtr, headerName, headerOcc, embedChain, jsondoc.Value{}, d2.Root(), "", depth+1)
		case presenceTurn1Only:
			d1, err1 := jsondoc.New([]byte(raw1))
			if err1 != nil || !d1.Root().IsObject() {
				return
			}
			walkJSON(location, bodyPtr, headerName, headerOcc, embedChain, d1.Root(), jsondoc.Value{}, "", depth+1)
		}
	}

	makeLocation := func(location, bodyPtr string, embedChain []string, ptr string) (outBodyPtr string, outEmbed []string) {
		if location == "body" && len(embedChain) == 0 && bodyPtr == "" {
			return ptr, nil
		}
		if len(embedChain) == 0 {
			return bodyPtr, []string{ptr}
		}
		cp := make([]string, len(embedChain)+1)
		copy(cp, embedChain)
		cp[len(embedChain)] = ptr
		return bodyPtr, cp
	}

	leafFieldName := func(ptr, headerName string) string {
		parts := splitPointer(ptr)
		if len(parts) > 0 {
			return parts[len(parts)-1]
		}
		return headerName
	}

	walkJSON = func(
		location, bodyPtr, headerName string,
		headerOcc int,
		embedChain []string,
		v1, v2 jsondoc.Value,
		ptr string,
		depth int,
	) {
		inTopBody := location == "body" && bodyPtr == "" && len(embedChain) == 0

		switch {
		case v1.Exists() && !v2.Exists():
			if inTopBody {
				turnRules = append(turnRules, TurnFieldRule{Location: "body", Path: ptr, Kind: presenceTurn1Only})
			}
			if v1.IsObject() {
				for k, c1 := range v1.Members() {
					walkJSON(location, bodyPtr, headerName, headerOcc, embedChain, c1, jsondoc.Value{}, joinPointer(ptr, k), depth)
				}
				return
			}
			if v1.IsString() {
				s1 := v1.Str()
				if looksLikeJSONObject(s1) {
					bp, ec := makeLocation(location, bodyPtr, embedChain, ptr)
					walkEmbedded(location, bp, headerName, headerOcc, ec, s1, "", presenceTurn1Only, depth)
					return
				}
				bp, ec := makeLocation(location, bodyPtr, embedChain, ptr)
				recordLeaf(leafObs{
					location: location, pointer: bp, headerName: headerName, headerOcc: headerOcc,
					embeddedPath: ec, fieldName: leafFieldName(ptr, headerName),
					presence: presenceTurn1Only, val1: s1,
				})
			}
			return

		case !v1.Exists() && v2.Exists():
			if inTopBody {
				turnRules = append(turnRules, TurnFieldRule{Location: "body", Path: ptr, Kind: presenceTurn2Plus})
			}
			if v2.IsObject() {
				for k, c2 := range v2.Members() {
					walkJSON(location, bodyPtr, headerName, headerOcc, embedChain, jsondoc.Value{}, c2, joinPointer(ptr, k), depth)
				}
				return
			}
			if v2.IsString() {
				s2 := v2.Str()
				if looksLikeJSONObject(s2) {
					bp, ec := makeLocation(location, bodyPtr, embedChain, ptr)
					walkEmbedded(location, bp, headerName, headerOcc, ec, "", s2, presenceTurn2Plus, depth)
					return
				}
				bp, ec := makeLocation(location, bodyPtr, embedChain, ptr)
				recordLeaf(leafObs{
					location: location, pointer: bp, headerName: headerName, headerOcc: headerOcc,
					embeddedPath: ec, fieldName: leafFieldName(ptr, headerName),
					presence: presenceTurn2Plus, val2: s2,
				})
			}
			return
		}

		// Both v1 and v2 exist.
		if v1.IsObject() && v2.IsObject() {
			m1 := objectMemberMap(v1)
			m2 := objectMemberMap(v2)
			for _, k := range m1.order {
				if inTopBody && ptr == "" && (k == entriesKey || k == "model" || (contField != "" && k == contField)) {
					continue
				}
				childPtr := joinPointer(ptr, k)
				c2 := m2.values[k]
				walkJSON(location, bodyPtr, headerName, headerOcc, embedChain, m1.values[k], c2, childPtr, depth)
			}
			for _, k := range m2.order {
				if inTopBody && ptr == "" && (k == entriesKey || k == "model" || (contField != "" && k == contField)) {
					continue
				}
				if _, seen := m1.values[k]; seen {
					continue
				}
				childPtr := joinPointer(ptr, k)
				walkJSON(location, bodyPtr, headerName, headerOcc, embedChain, jsondoc.Value{}, m2.values[k], childPtr, depth)
			}
			return
		}

		if v1.IsArray() && v2.IsArray() {
			if v1.Len() == v2.Len() {
				for i := 0; i < v1.Len(); i++ {
					walkJSON(location, bodyPtr, headerName, headerOcc, embedChain, v1.Index(i), v2.Index(i), joinIndexPointer(ptr, i), depth)
				}
				return
			}
			if inTopBody {
				turnRules = append(turnRules, TurnFieldRule{Location: "body", Path: ptr, Kind: "turn_variant"})
			}
			return
		}

		if v1.IsString() && v2.IsString() {
			s1, s2 := v1.Str(), v2.Str()
			if looksLikeJSONObject(s1) && looksLikeJSONObject(s2) {
				bp, ec := makeLocation(location, bodyPtr, embedChain, ptr)
				walkEmbedded(location, bp, headerName, headerOcc, ec, s1, s2, presenceBoth, depth)
				return
			}
			bp, ec := makeLocation(location, bodyPtr, embedChain, ptr)
			recordLeaf(leafObs{
				location: location, pointer: bp, headerName: headerName, headerOcc: headerOcc,
				embeddedPath: ec, fieldName: leafFieldName(ptr, headerName),
				presence: presenceBoth, val1: s1, val2: s2,
			})
			return
		}

		if v1.Kind() == jsondoc.Number && v2.Kind() == jsondoc.Number {
			r1, r2 := string(v1.Raw()), string(v2.Raw())
			if r1 != r2 {
				bp, ec := makeLocation(location, bodyPtr, embedChain, ptr)
				recordLeaf(leafObs{
					location: location, pointer: bp, headerName: headerName, headerOcc: headerOcc,
					embeddedPath: ec, fieldName: leafFieldName(ptr, headerName),
					presence: presenceBoth, val1: r1, val2: r2, isJSONNumber: true,
				})
			}
			return
		}

		if !jsonValueEqual(v1.Raw(), v2.Raw()) && inTopBody {
			turnRules = append(turnRules, TurnFieldRule{Location: "body", Path: ptr, Kind: "turn_variant"})
		}
	}

	// 1. Walk top-level JSON bodies.
	walkJSON("body", "", "", 0, nil, doc1.Root(), doc2.Root(), "", 0)

	// 2. Walk retained headers.
	for _, ht := range headers {
		switch ht.Presence {
		case presenceTurn1Only:
			turnRules = append(turnRules, TurnFieldRule{Location: "header", Path: ht.Name, Kind: presenceTurn1Only})
			if looksLikeJSONObject(ht.Turn1Value) {
				walkEmbedded("header", "", ht.Name, ht.Occurrence, nil, ht.Turn1Value, "", presenceTurn1Only, 0)
			} else {
				recordLeaf(leafObs{
					location: "header", headerName: ht.Name, headerOcc: ht.Occurrence,
					fieldName: ht.Name, presence: presenceTurn1Only, val1: ht.Turn1Value,
				})
			}
		case presenceTurn2Plus:
			turnRules = append(turnRules, TurnFieldRule{Location: "header", Path: ht.Name, Kind: presenceTurn2Plus})
			if looksLikeJSONObject(ht.Turn2Value) {
				walkEmbedded("header", "", ht.Name, ht.Occurrence, nil, "", ht.Turn2Value, presenceTurn2Plus, 0)
			} else {
				recordLeaf(leafObs{
					location: "header", headerName: ht.Name, headerOcc: ht.Occurrence,
					fieldName: ht.Name, presence: presenceTurn2Plus, val2: ht.Turn2Value,
				})
			}
		case presenceBoth:
			if looksLikeJSONObject(ht.Turn1Value) && looksLikeJSONObject(ht.Turn2Value) {
				walkEmbedded("header", "", ht.Name, ht.Occurrence, nil, ht.Turn1Value, ht.Turn2Value, presenceBoth, 0)
			} else {
				recordLeaf(leafObs{
					location: "header", headerName: ht.Name, headerOcc: ht.Occurrence,
					fieldName: ht.Name, presence: presenceBoth, val1: ht.Turn1Value, val2: ht.Turn2Value,
				})
			}
		}
	}

	// 3. Classify all collected leaves into request-scoped identities,
	// session-scoped identities (known fields + repeated IDs + composite/substring),
	// or turn variants.
	slots, variantRules := classifyLeaves(leaves)
	turnRules = append(turnRules, variantRules...)

	return slots, turnRules, extraPrompts, nil
}

func classifyLeaves(leaves []leafObs) ([]IdentitySlot, []TurnFieldRule) {
	var slots []IdentitySlot
	var variants []TurnFieldRule

	reqGroups := make(map[string]string) // "v1\x00v2" -> groupID
	sessGroups := make(map[string]string)
	sessGroupMeta := make(map[string]IdentitySlot) // value -> canonical format info
	nextSlotIdx := 1
	nextReqGroup := 1
	nextSessGroup := 1

	newSlotID := func() string {
		id := fmt.Sprintf("id_%d", nextSlotIdx)
		nextSlotIdx++
		return id
	}
	getSessGroup := func(val string) string {
		if gid, ok := sessGroups[val]; ok {
			return gid
		}
		gid := fmt.Sprintf("sess_%d", nextSessGroup)
		nextSessGroup++
		sessGroups[val] = gid
		return gid
	}

	// Pass 1: Identify definite session-scoped values (known session fields with
	// val1 == val2) and collect strict ID candidates appearing in >= 2 places.
	strictCounts := make(map[string]int)
	usedLeaf := make([]bool, len(leaves))

	for i, obs := range leaves {
		if obs.presence != presenceBoth || obs.isJSONNumber || obs.val1 != obs.val2 {
			continue
		}
		if obs.val1 == "" {
			continue
		}
		if isKnownSessionFieldName(obs.fieldName) {
			slot := detectSingleIdentity(obs.val1, true)
			slot.ID = newSlotID()
			slot.GroupID = getSessGroup(obs.val1)
			slot.Scope = scopeSession
			slot.Location = obs.location
			slot.Pointer = obs.pointer
			slot.HeaderName = obs.headerName
			slot.HeaderOcc = obs.headerOcc
			slot.EmbeddedPath = obs.embeddedPath
			slot.RecordedTurn1 = obs.val1
			slot.RecordedTurn2 = obs.val2
			slot.Presence = presenceBoth
			slots = append(slots, slot)
			sessGroupMeta[obs.val1] = slot
			usedLeaf[i] = true
			strictCounts[obs.val1]++
			continue
		}
		if _, ok := detectStrictStandaloneID(obs.val1); ok {
			strictCounts[obs.val1]++
		}
	}

	// Pass 2: Promote repeated strict IDs (occurring in >= 2 places across headers
	// & body, including matches against known session IDs) to session-scoped!
	for i, obs := range leaves {
		if usedLeaf[i] || obs.presence != presenceBoth || obs.isJSONNumber || obs.val1 != obs.val2 {
			continue
		}
		if strictCounts[obs.val1] < 2 {
			continue
		}
		slot, ok := detectStrictStandaloneID(obs.val1)
		if !ok {
			if meta, hasMeta := sessGroupMeta[obs.val1]; hasMeta {
				slot = meta
			} else {
				continue
			}
		}
		slot.ID = newSlotID()
		slot.GroupID = getSessGroup(obs.val1)
		slot.Scope = scopeSession
		slot.Location = obs.location
		slot.Pointer = obs.pointer
		slot.HeaderName = obs.headerName
		slot.HeaderOcc = obs.headerOcc
		slot.EmbeddedPath = obs.embeddedPath
		slot.RecordedTurn1 = obs.val1
		slot.RecordedTurn2 = obs.val2
		slot.Presence = presenceBoth
		slots = append(slots, slot)
		sessGroupMeta[obs.val1] = slot
		usedLeaf[i] = true
	}

	// Pass 3: Check identical strings that embed a known session ID as a substring
	// (e.g. Claude Code legacy user_<hex>_account_<uuid>_session_<sessionID> or
	// <sessionID>:0 constant across both turns). Sort keys deterministically
	// (longest first, then lexicographically) so serialized Template digests are
	// 100% stable across runs.
	sessVals := make([]string, 0, len(sessGroups))
	for sessVal := range sessGroups {
		sessVals = append(sessVals, sessVal)
	}
	slices.SortFunc(sessVals, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
	for i, obs := range leaves {
		if usedLeaf[i] || obs.presence != presenceBoth || obs.isJSONNumber || obs.val1 != obs.val2 {
			continue
		}
		for _, sessVal := range sessVals {
			if len(sessVal) < 8 || obs.val1 == sessVal {
				continue
			}
			idx := strings.Index(obs.val1, sessVal)
			if idx < 0 {
				continue
			}
			gid := sessGroups[sessVal]
			meta := sessGroupMeta[sessVal]
			slots = append(slots, IdentitySlot{
				ID:             newSlotID(),
				GroupID:        gid,
				Location:       obs.location,
				Pointer:        obs.pointer,
				HeaderName:     obs.headerName,
				HeaderOcc:      obs.headerOcc,
				EmbeddedPath:   obs.embeddedPath,
				Scope:          scopeSession,
				Format:         meta.Format,
				Length:         meta.Length,
				Uppercase:      meta.Uppercase,
				RecordedTurn1:  obs.val1,
				RecordedTurn2:  obs.val2,
				Presence:       presenceBoth,
				SubstringStart: idx,
				SubstringEnd:   idx + len(sessVal),
			})
			usedLeaf[i] = true
			break
		}
	}

	// Pass 4: Classify Turn-1 vs Turn-2 differing leaves (request-scoped IDs,
	// counters, timestamps, composite <session_id>:<counter>, or turn_variant).
	for i, obs := range leaves {
		if usedLeaf[i] || obs.presence != presenceBoth || obs.val1 == obs.val2 {
			continue
		}
		slot, ok := detectDiffIdentity(obs.val1, obs.val2, obs.isJSONNumber)
		if !ok {
			path := obs.pointer
			if obs.location == "header" {
				path = obs.headerName
			}
			if len(obs.embeddedPath) > 0 {
				path += " -> " + strings.Join(obs.embeddedPath, " -> ")
			}
			variants = append(variants, TurnFieldRule{
				Location: obs.location,
				Path:     path,
				Kind:     "turn_variant",
			})
			continue
		}

		// Link prefixed IDs whose prefix (minus separator) is a known session ID!
		if slot.Format == formatPrefixed && len(slot.Prefix) > 1 {
			sep := slot.Prefix[len(slot.Prefix)-1:]
			prefixCore := slot.Prefix[:len(slot.Prefix)-1]
			if gid, exists := sessGroups[prefixCore]; exists {
				slot.Format = formatComposite
				slot.PrefixGroupID = gid
				slot.Separator = sep
				slot.Prefix = ""
			}
		}

		pairKey := obs.val1 + "\x00" + obs.val2
		gid, exists := reqGroups[pairKey]
		if !exists {
			gid = fmt.Sprintf("req_%d", nextReqGroup)
			nextReqGroup++
			reqGroups[pairKey] = gid
		}
		slot.ID = newSlotID()
		slot.GroupID = gid
		slot.Scope = scopeRequest
		slot.Location = obs.location
		slot.Pointer = obs.pointer
		slot.HeaderName = obs.headerName
		slot.HeaderOcc = obs.headerOcc
		slot.EmbeddedPath = obs.embeddedPath
		slot.IsJSONNumber = obs.isJSONNumber
		slot.RecordedTurn1 = obs.val1
		slot.RecordedTurn2 = obs.val2
		slot.Presence = presenceBoth
		slots = append(slots, slot)
		usedLeaf[i] = true
	}

	// Pass 5: Single-turn leaves that match a known session group (e.g. a Turn-2-only
	// header or field repeating the session ID).
	for i, obs := range leaves {
		if usedLeaf[i] || obs.presence == presenceBoth || obs.isJSONNumber {
			continue
		}
		val := obs.val1
		if obs.presence == presenceTurn2Plus {
			val = obs.val2
		}
		if val == "" {
			continue
		}
		if gid, exists := sessGroups[val]; exists {
			meta := sessGroupMeta[val]
			slots = append(slots, IdentitySlot{
				ID:            newSlotID(),
				GroupID:       gid,
				Location:      obs.location,
				Pointer:       obs.pointer,
				HeaderName:    obs.headerName,
				HeaderOcc:     obs.headerOcc,
				EmbeddedPath:  obs.embeddedPath,
				Scope:         scopeSession,
				Format:        meta.Format,
				Length:        meta.Length,
				Uppercase:     meta.Uppercase,
				RecordedTurn1: obs.val1,
				RecordedTurn2: obs.val2,
				Presence:      obs.presence,
			})
			usedLeaf[i] = true
		}
	}

	return slots, variants
}

// --- Format detection ---

func looksLikeJSONObject(s string) bool {
	trimmed := strings.TrimSpace(s)
	if len(trimmed) < 2 || trimmed[0] != '{' || trimmed[len(trimmed)-1] != '}' {
		return false
	}
	doc, err := jsondoc.New([]byte(trimmed))
	return err == nil && doc.Root().IsObject()
}

const maxIdentityValueLen = 512

func detectDiffIdentity(v1, v2 string, isNumber bool) (IdentitySlot, bool) {
	if slot, ok := detectUnprefixedStrongDiff(v1, v2, isNumber); ok {
		return slot, true
	}
	if isNumber {
		return IdentitySlot{}, false
	}
	// 6. Prefixed ID (common prefix ending in _, -, :, /) MUST run before
	// generic base64url so tokens like "req_AbCd..." preserve their prefix.
	if slot, ok := detectPrefixedDiff(v1, v2); ok {
		return slot, true
	}
	// 7. Fixed-length base64url token.
	if len(v1) <= maxIdentityValueLen && len(v1) == len(v2) && isBase64URLID(v1, 16) && isBase64URLID(v2, 16) {
		return IdentitySlot{Format: formatBase64URL, Length: len(v1)}, true
	}
	return IdentitySlot{}, false
}

func detectUnprefixedStrongDiff(v1, v2 string, isNumber bool) (IdentitySlot, bool) {
	if isNumber {
		return detectNumericDiff(v1, v2, true)
	}
	if len(v1) > maxIdentityValueLen || len(v2) > maxIdentityValueLen ||
		strings.ContainsAny(v1, " \t\r\n") || strings.ContainsAny(v2, " \t\r\n") {
		return IdentitySlot{}, false
	}
	// 1. UUID v7 / v4 / generic.
	if f1, up1, ok1 := parseUUIDFormat(v1); ok1 {
		if f2, _, ok2 := parseUUIDFormat(v2); ok2 {
			f := f1
			if f != f2 {
				f = formatUUID
			}
			return IdentitySlot{Format: f, Length: len(v1), Uppercase: up1}, true
		}
	}
	// 2. ULID.
	if up1, ok1 := parseULIDFormat(v1); ok1 {
		if _, ok2 := parseULIDFormat(v2); ok2 {
			return IdentitySlot{Format: formatULID, Length: len(v1), Uppercase: up1}, true
		}
	}
	// 3. RFC 3339 timestamp.
	if layout1, ok1 := parseRFC3339Layout(v1); ok1 {
		if _, ok2 := parseRFC3339Layout(v2); ok2 {
			return IdentitySlot{Format: formatRFC3339, TimeLayout: layout1}, true
		}
	}
	// 4. Numeric string (Unix ms, Unix sec, arithmetic counter).
	if slot, ok := detectNumericDiff(v1, v2, false); ok {
		return slot, true
	}
	// 5. Fixed-length hex.
	if len(v1) == len(v2) && isHexID(v1, 8) && isHexID(v2, 8) {
		return IdentitySlot{Format: formatHex, Length: len(v1), Uppercase: isUpperHex(v1)}, true
	}
	return IdentitySlot{}, false
}

func detectNumericDiff(v1, v2 string, isNumber bool) (IdentitySlot, bool) {
	n1, err1 := strconv.ParseInt(v1, 10, 64)
	n2, err2 := strconv.ParseInt(v2, 10, 64)
	if err1 != nil || err2 != nil {
		return IdentitySlot{}, false
	}
	// Avoid classifying zero-padded numeric strings (e.g. "001" vs "002") as plain int without care.
	if !isNumber && ((len(v1) > 1 && v1[0] == '0') || (len(v2) > 1 && v2[0] == '0')) {
		return IdentitySlot{}, false
	}
	const (
		minUnixSec = 1_000_000_000
		maxUnixSec = 4_102_444_800
		minUnixMs  = 1_000_000_000_000
		maxUnixMs  = 4_102_444_800_000
	)
	if n1 >= minUnixMs && n1 <= maxUnixMs && n2 >= minUnixMs && n2 <= maxUnixMs && n2 >= n1 && n2-n1 <= 86_400_000 {
		return IdentitySlot{Format: formatUnixMs, IsJSONNumber: isNumber}, true
	}
	if n1 >= minUnixSec && n1 <= maxUnixSec && n2 >= minUnixSec && n2 <= maxUnixSec && n2 >= n1 && n2-n1 <= 86_400 {
		return IdentitySlot{Format: formatUnixSec, IsJSONNumber: isNumber}, true
	}
	diff := n2 - n1
	if diff != 0 {
		return IdentitySlot{
			Format:       formatCounter,
			IsJSONNumber: isNumber,
			CounterBase:  n1,
			CounterStep:  diff,
		}, true
	}
	return IdentitySlot{}, false
}

func detectPrefixedDiff(v1, v2 string) (IdentitySlot, bool) {
	if len(v1) > maxIdentityValueLen || len(v2) > maxIdentityValueLen ||
		strings.ContainsAny(v1, " \t\r\n") || strings.ContainsAny(v2, " \t\r\n") {
		return IdentitySlot{}, false
	}
	lcp := 0
	limit := min(len(v1), len(v2))
	for lcp < limit && v1[lcp] == v2[lcp] {
		lcp++
	}
	// Try separator boundaries from longest to shortest prefix without recursing
	// into detectPrefixedDiff again (avoids exponential blowup on multi-separator strings).
	for cut := lcp; cut >= 2; cut-- {
		sep := v1[cut-1]
		if sep != '_' && sep != '-' && sep != ':' && sep != '/' {
			continue
		}
		s1, s2 := v1[cut:], v2[cut:]
		if s1 == "" || s2 == "" {
			continue
		}
		inner, ok := detectUnprefixedStrongDiff(s1, s2, false)
		if !ok && len(s1) == len(s2) && isBase64URLID(s1, 12) && isBase64URLID(s2, 12) {
			inner = IdentitySlot{Format: formatBase64URL, Length: len(s1)}
			ok = true
		}
		if !ok {
			continue
		}
		return IdentitySlot{
			Format:      formatPrefixed,
			Prefix:      v1[:cut],
			InnerFormat: inner.Format,
			Length:      inner.Length,
			Uppercase:   inner.Uppercase,
			TimeLayout:  inner.TimeLayout,
			CounterBase: inner.CounterBase,
			CounterStep: inner.CounterStep,
		}, true
	}
	return IdentitySlot{}, false
}

func detectStrictUnprefixedStrongID(v string) (IdentitySlot, bool) {
	if f, up, ok := parseUUIDFormat(v); ok {
		return IdentitySlot{Format: f, Length: len(v), Uppercase: up}, true
	}
	if up, ok := parseULIDFormat(v); ok {
		return IdentitySlot{Format: formatULID, Length: len(v), Uppercase: up}, true
	}
	if isHexID(v, 16) {
		return IdentitySlot{Format: formatHex, Length: len(v), Uppercase: isUpperHex(v)}, true
	}
	return IdentitySlot{}, false
}

func detectStrictStandaloneID(v string) (IdentitySlot, bool) {
	if len(v) == 0 || len(v) > maxIdentityValueLen || strings.ContainsAny(v, " \t\r\n") {
		return IdentitySlot{}, false
	}
	if slot, ok := detectStrictUnprefixedStrongID(v); ok {
		return slot, true
	}
	// Prefixed strict ID (e.g. sess_<uuid>, chat_<ulid>, thread_<hex16+>, sess_<base64url16+>).
	// Non-recursive scan over separator boundaries avoids O(3^k) blowup on prose strings.
	for i := 1; i+1 < len(v); i++ {
		if v[i] != '_' && v[i] != '-' && v[i] != ':' {
			continue
		}
		if inner, ok := detectStrictUnprefixedStrongID(v[i+1:]); ok {
			return IdentitySlot{
				Format:      formatPrefixed,
				Prefix:      v[:i+1],
				InnerFormat: inner.Format,
				Length:      inner.Length,
				Uppercase:   inner.Uppercase,
			}, true
		}
	}
	for _, sep := range []byte{'_', '-', ':'} {
		idx := strings.IndexByte(v, sep)
		if idx > 0 && idx+1 < len(v) {
			suffix := v[idx+1:]
			if isBase64URLID(suffix, 16) {
				return IdentitySlot{
					Format:      formatPrefixed,
					Prefix:      v[:idx+1],
					InnerFormat: formatBase64URL,
					Length:      len(suffix),
				}, true
			}
		}
	}
	if isBase64URLID(v, 16) {
		return IdentitySlot{Format: formatBase64URL, Length: len(v)}, true
	}
	return IdentitySlot{}, false
}

func detectSingleIdentity(v string, allowOpaque bool) IdentitySlot {
	if slot, ok := detectStrictStandaloneID(v); ok {
		return slot
	}
	if isHexID(v, 8) {
		return IdentitySlot{Format: formatHex, Length: len(v), Uppercase: isUpperHex(v)}
	}
	if isBase64URLID(v, 8) {
		return IdentitySlot{Format: formatBase64URL, Length: len(v)}
	}
	if allowOpaque {
		// Preserve prefix up to last separator if present.
		if cut := strings.LastIndexAny(v, "_-:"); cut >= 0 && cut+1 < len(v) {
			return IdentitySlot{
				Format:      formatPrefixed,
				Prefix:      v[:cut+1],
				InnerFormat: formatBase64URL,
				Length:      len(v) - (cut + 1),
			}
		}
		return IdentitySlot{Format: formatOpaque, Length: len(v)}
	}
	return IdentitySlot{}
}

func parseUUIDFormat(s string) (format string, uppercase bool, ok bool) {
	if len(s) != 36 {
		return "", false, false
	}
	if s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return "", false, false
	}
	hasUpper, hasLower := false, false
	for i := 0; i < 36; i++ {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			continue
		}
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
		case c >= 'a' && c <= 'f':
			hasLower = true
		case c >= 'A' && c <= 'F':
			hasUpper = true
		default:
			return "", false, false
		}
	}
	variant := s[19]
	validVariant := variant == '8' || variant == '9' ||
		variant == 'a' || variant == 'b' ||
		variant == 'A' || variant == 'B'
	uppercase = hasUpper && !hasLower
	if validVariant {
		switch s[14] {
		case '4':
			return formatUUIDv4, uppercase, true
		case '7':
			return formatUUIDv7, uppercase, true
		}
	}
	return formatUUID, uppercase, true
}

func parseULIDFormat(s string) (uppercase bool, ok bool) {
	if len(s) != 26 {
		return false, false
	}
	if s[0] < '0' || s[0] > '7' {
		return false, false
	}
	hasUpper, hasLower, hasDigit, hasLetter := false, false, false, false
	for i := 0; i < 26; i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			hasDigit = true
		case (c >= 'A' && c <= 'Z') && c != 'I' && c != 'L' && c != 'O' && c != 'U':
			hasUpper = true
			hasLetter = true
		case (c >= 'a' && c <= 'z') && c != 'i' && c != 'l' && c != 'o' && c != 'u':
			hasLower = true
			hasLetter = true
		default:
			return false, false
		}
	}
	if !hasDigit || !hasLetter {
		return false, false
	}
	if hasUpper && hasLower {
		return false, false
	}
	if _, err := ulid.Parse(strings.ToUpper(s)); err != nil {
		return false, false
	}
	return hasUpper, true
}

func isHexID(s string, minLen int) bool {
	if len(s) < minLen {
		return false
	}
	hasDigit, hasAlpha := false, false
	hasUpper, hasLower := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			hasDigit = true
		case c >= 'a' && c <= 'f':
			hasAlpha = true
			hasLower = true
		case c >= 'A' && c <= 'F':
			hasAlpha = true
			hasUpper = true
		default:
			return false
		}
	}
	if hasUpper && hasLower {
		return false
	}
	// Short hex strings (<16) must contain both digits and letters so words or
	// plain integers are not misclassified.
	if len(s) < 16 {
		return hasDigit && hasAlpha
	}
	return hasDigit || hasAlpha
}

func isUpperHex(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'F' {
			return true
		}
	}
	return false
}

func isBase64URLID(s string, minLen int) bool {
	if len(s) < minLen {
		return false
	}
	hasDigit, hasAlpha := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			hasDigit = true
		case (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z'):
			hasAlpha = true
		case c == '-' || c == '_':
		default:
			return false
		}
	}
	return hasDigit && hasAlpha
}

func parseRFC3339Layout(s string) (string, bool) {
	if len(s) < 20 || s[4] != '-' || s[7] != '-' || (s[10] != 'T' && s[10] != 't') {
		return "", false
	}
	if _, err := time.Parse(time.RFC3339Nano, s); err != nil {
		return "", false
	}
	// Infer exact layout (fractional precision + Z vs numeric offset).
	tzSuffix := "Z07:00"
	tzStart := len(s) - 1
	if s[len(s)-1] == 'Z' || s[len(s)-1] == 'z' {
		tzSuffix = "Z"
	} else if len(s) >= 6 && (s[len(s)-6] == '+' || s[len(s)-6] == '-') {
		tzSuffix = "-07:00"
		tzStart = len(s) - 6
	}
	frac := ""
	if dot := strings.IndexByte(s[:tzStart], '.'); dot >= 0 {
		fracDigits := tzStart - dot - 1
		if fracDigits > 0 {
			frac = "." + strings.Repeat("0", fracDigits)
		}
	}
	return "2006-01-02T15:04:05" + frac + tzSuffix, true
}

// --- Deterministic identity generation and SessionState ---

// NewSession allocates a fresh SessionState with session-scoped identity values
// generated for t using seed. Pass the same *SessionState across turns 1..N of
// one execution so session-scoped IDs remain identical across turns and slots.
func NewSession(t *Template, seed int64) *SessionState {
	sess := &SessionState{
		Seed:   seed,
		Values: make(map[string]string),
	}
	if t == nil {
		return sess
	}
	for _, slot := range t.Identities {
		if slot.Scope != scopeSession || slot.SubstringEnd > slot.SubstringStart {
			continue
		}
		if _, exists := sess.Values[slot.GroupID]; exists {
			continue
		}
		sess.Values[slot.GroupID] = generateIdentityValue(slot, seed, 1, sess.Values)
	}
	return sess
}

func resolveIdentityValues(t *Template, in RenderInput, turn int) map[string]string {
	sess := in.Session
	if sess == nil {
		sess = NewSession(t, in.Seed)
	}
	if sess.Values == nil {
		sess.Values = make(map[string]string)
	}

	resolved := make(map[string]string, len(t.Identities))
	groupVals := make(map[string]string, len(t.Identities))

	// First resolve all non-composite, non-substring slots so session groups are
	// populated before composite/substring slots reference them.
	for _, slot := range t.Identities {
		if slot.SubstringEnd > slot.SubstringStart || slot.Format == formatComposite {
			continue
		}
		if ov, ok := in.OverrideValues[slot.ID]; ok {
			resolved[slot.ID] = ov
			groupVals[slot.GroupID] = ov
			continue
		}
		if ov, ok := in.OverrideValues[slot.GroupID]; ok {
			resolved[slot.ID] = ov
			groupVals[slot.GroupID] = ov
			continue
		}
		if slot.Scope == scopeSession {
			val, exists := sess.Values[slot.GroupID]
			if !exists {
				val = generateIdentityValue(slot, sess.Seed, 1, sess.Values)
				sess.Values[slot.GroupID] = val
			}
			resolved[slot.ID] = val
			groupVals[slot.GroupID] = val
			continue
		}
		if val, exists := groupVals[slot.GroupID]; exists {
			resolved[slot.ID] = val
			continue
		}
		val := generateIdentityValue(slot, sess.Seed, turn, groupVals)
		groupVals[slot.GroupID] = val
		resolved[slot.ID] = val
	}

	// Second pass: resolve composite and substring-linked slots.
	for _, slot := range t.Identities {
		if slot.SubstringEnd <= slot.SubstringStart && slot.Format != formatComposite {
			continue
		}
		if ov, ok := in.OverrideValues[slot.ID]; ok {
			resolved[slot.ID] = ov
			continue
		}
		if slot.SubstringEnd > slot.SubstringStart {
			sessVal, ok := groupVals[slot.GroupID]
			if !ok {
				sessVal = sess.Values[slot.GroupID]
			}
			if ov, hasOv := in.OverrideValues[slot.GroupID]; hasOv {
				sessVal = ov
			}
			base := slot.RecordedTurn1
			if slot.SubstringStart >= 0 && slot.SubstringEnd <= len(base) {
				resolved[slot.ID] = base[:slot.SubstringStart] + sessVal + base[slot.SubstringEnd:]
			} else {
				resolved[slot.ID] = base
			}
			continue
		}
		// Composite format: <prefixGroupVal><Separator><innerGenerated>.
		if ov, ok := in.OverrideValues[slot.GroupID]; ok {
			resolved[slot.ID] = ov
			continue
		}
		prefixVal := groupVals[slot.PrefixGroupID]
		if prefixVal == "" {
			prefixVal = sess.Values[slot.PrefixGroupID]
		}
		innerSlot := slot
		innerSlot.Format = slot.InnerFormat
		innerVal := generateIdentityValue(innerSlot, sess.Seed, turn, groupVals)
		val := prefixVal + slot.Separator + innerVal
		groupVals[slot.GroupID] = val
		resolved[slot.ID] = val
	}

	return resolved
}

func generateIdentityValue(slot IdentitySlot, seed int64, turn int, _ map[string]string) string {
	if turn < 1 {
		turn = 1
	}
	entropy := deriveBytes(seed, slot.GroupID, turn)
	// Derive the starting timestamp from turn-invariant session entropy and
	// advance strictly monotonically by 5 seconds per turn (with sub-second
	// jitter in [0, 1s)) so Turn 1 < Turn 2 < ... < Turn N holds strictly for
	// unix_sec, unix_ms, rfc3339, uuid_v7, and ulid.
	baseEntropy := deriveBytes(seed, slot.GroupID, 0)
	baseSec := int64(1_760_000_000) + int64(binary.BigEndian.Uint32(baseEntropy[:4])%10_000_000)
	turnSec := baseSec + int64(turn-1)*5
	subSecNs := int64(binary.BigEndian.Uint32(entropy[4:8]) % 1_000_000_000)
	baseTime := time.Unix(turnSec, subSecNs).UTC()

	switch slot.Format {
	case formatUUIDv4:
		var b [16]byte
		copy(b[:], entropy[:16])
		b[6] = (b[6] & 0x0f) | 0x40
		b[8] = (b[8] & 0x3f) | 0x80
		return formatUUIDBytes(b, slot.Uppercase)

	case formatUUIDv7:
		var b [16]byte
		copy(b[:], entropy[:16])
		ms := uint64(baseTime.UnixMilli())
		b[0] = byte(ms >> 40)
		b[1] = byte(ms >> 32)
		b[2] = byte(ms >> 24)
		b[3] = byte(ms >> 16)
		b[4] = byte(ms >> 8)
		b[5] = byte(ms)
		b[6] = (b[6] & 0x0f) | 0x70
		b[8] = (b[8] & 0x3f) | 0x80
		return formatUUIDBytes(b, slot.Uppercase)

	case formatUUID:
		var b [16]byte
		copy(b[:], entropy[:16])
		b[6] = (b[6] & 0x0f) | 0x40
		b[8] = (b[8] & 0x3f) | 0x80
		return formatUUIDBytes(b, slot.Uppercase)

	case formatULID:
		// A ULID is a 48-bit big-endian millisecond timestamp followed by 80
		// bits of entropy; baseTime stays far below the 48-bit limit.
		var u ulid.ULID
		ms := uint64(baseTime.UnixMilli())
		u[0] = byte(ms >> 40)
		u[1] = byte(ms >> 32)
		u[2] = byte(ms >> 24)
		u[3] = byte(ms >> 16)
		u[4] = byte(ms >> 8)
		u[5] = byte(ms)
		copy(u[6:], entropy[:10])
		s := u.String()
		if !slot.Uppercase {
			return strings.ToLower(s)
		}
		return s

	case formatHex:
		n := slot.Length
		if n <= 0 {
			n = 32
		}
		raw := deriveBytesLen(seed, slot.GroupID, turn, (n+1)/2)
		s := hex.EncodeToString(raw)[:n]
		if slot.Uppercase {
			return strings.ToUpper(s)
		}
		return s

	case formatBase64URL, formatOpaque:
		const alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
		n := slot.Length
		if n <= 0 {
			n = 24
		}
		raw := deriveBytesLen(seed, slot.GroupID, turn, n)
		buf := make([]byte, n)
		for i := 0; i < n; i++ {
			buf[i] = alphabet[int(raw[i])%len(alphabet)]
		}
		return string(buf)

	case formatPrefixed:
		inner := slot
		inner.Format = slot.InnerFormat
		if inner.Format == "" {
			inner.Format = formatHex
		}
		return slot.Prefix + generateIdentityValue(inner, seed, turn, nil) + slot.Suffix

	case formatUnixSec:
		return strconv.FormatInt(baseTime.Unix(), 10)

	case formatUnixMs:
		return strconv.FormatInt(baseTime.UnixMilli(), 10)

	case formatRFC3339:
		layout := slot.TimeLayout
		if layout == "" {
			layout = time.RFC3339
		}
		return baseTime.Format(layout)

	case formatCounter:
		val := slot.CounterBase + int64(turn-1)*slot.CounterStep
		return strconv.FormatInt(val, 10)

	default:
		return slot.RecordedTurn1
	}
}

func formatUUIDBytes(b [16]byte, upper bool) string {
	var buf [36]byte
	hex.Encode(buf[0:8], b[0:4])
	buf[8] = '-'
	hex.Encode(buf[9:13], b[4:6])
	buf[13] = '-'
	hex.Encode(buf[14:18], b[6:8])
	buf[18] = '-'
	hex.Encode(buf[19:23], b[8:10])
	buf[23] = '-'
	hex.Encode(buf[24:36], b[10:16])
	s := string(buf[:])
	if upper {
		return strings.ToUpper(s)
	}
	return s
}

func deriveBytes(seed int64, groupID string, turn int) [32]byte {
	var buf strings.Builder
	buf.WriteString("cchp-clienttemplate-id|")
	buf.WriteString(strconv.FormatInt(seed, 10))
	buf.WriteByte('|')
	buf.WriteString(groupID)
	buf.WriteByte('|')
	buf.WriteString(strconv.Itoa(turn))
	return sha256.Sum256([]byte(buf.String()))
}

func deriveBytesLen(seed int64, groupID string, turn, length int) []byte {
	out := make([]byte, 0, length)
	for counter := 0; len(out) < length; counter++ {
		h := deriveBytes(seed, groupID+"#"+strconv.Itoa(counter), turn)
		out = append(out, h[:]...)
	}
	return out[:length]
}

func equalStringSlice(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
