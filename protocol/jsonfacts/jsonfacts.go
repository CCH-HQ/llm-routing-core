// Package jsonfacts provides jsonfacts primitives.
package jsonfacts

import (
	"bytes"
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"github.com/bytedance/sonic"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	catjsonfacts "github.com/CCH-HQ/llm-routing-core/catalog/jsonfacts"
)

type UnknownSpec struct {
	WireLocation string
	WirePath     string
	WireName     string
	Reason       string
	Value        any
}

type UnknownSizeFact struct {
	Reason        string
	WirePath      string
	WireName      string
	ValueBytes    int64
	TotalBytes    int64
	LimitBytes    int64
	DisableReplay bool
}

type ProviderScopedSpec struct {
	WireLocation string
	WirePath     string
	WireName     string
	MappingName  string
	Value        any
}

// ApplyDuplicateKeyFacts handles apply duplicate key facts.
func ApplyDuplicateKeyFacts(req *canonical.Request, body []byte) {
	if req == nil || len(bytes.TrimSpace(body)) == 0 {
		return
	}
	if catjsonfacts.HasDuplicateObjectKeys(body) {
		req.AddUnsafeReplayReason(canonical.ReplayUnsafeDuplicateJSONKey)
	}
}

type UnknownFieldIdentity struct {
	SDKType       string
	RequestFormat string
	EndpointType  string
	Operation     string
}

// AddUnknownFields handles add unknown fields.
func AddUnknownFields(req *canonical.Request, specs []UnknownSpec) {
	if req == nil {
		return
	}
	id := UnknownFieldIdentity{
		SDKType:       req.InboundSDKType,
		RequestFormat: req.InboundRequestFormat,
		EndpointType:  req.InboundEndpointType,
		Operation:     req.InboundOperation,
	}
	for _, spec := range specs {
		spec = normalizeUnknownSpec(spec)
		req.UnknownFields = append(req.UnknownFields, canonical.UnknownField{
			SDKType:              id.SDKType,
			InboundRequestFormat: id.RequestFormat,
			EndpointType:         id.EndpointType,
			Operation:            id.Operation,
			WireLocation:         spec.WireLocation,
			WirePath:             spec.WirePath,
			WireName:             spec.WireName,
			Reason:               spec.Reason,
			Value:                normalizeJSONValue(spec.Value),
		})
		req.AddFieldAudit(unknownFieldAudit(id, spec))
	}
}

// UnknownMemberFieldAudit handles unknown member field audit.
func UnknownMemberFieldAudit(id UnknownFieldIdentity, name string) canonical.FieldAuditEntry {
	return unknownFieldAudit(id, normalizeUnknownSpec(topLevelUnknownSpec(name, nil)))
}

func normalizeUnknownSpec(spec UnknownSpec) UnknownSpec {
	spec.WireLocation = firstNonEmpty(spec.WireLocation, "json_body")
	spec.WireName = strings.TrimSpace(spec.WireName)
	spec.WirePath = firstNonEmpty(spec.WirePath, "$."+spec.WireName)
	spec.Reason = firstNonEmpty(spec.Reason, "sdk_unknown")
	return spec
}

func unknownFieldAudit(id UnknownFieldIdentity, spec UnknownSpec) canonical.FieldAuditEntry {
	return canonical.FieldAuditEntry{
		Direction:     "request",
		SDKType:       id.SDKType,
		RequestFormat: id.RequestFormat,
		EndpointType:  id.EndpointType,
		Operation:     id.Operation,
		WireLocation:  spec.WireLocation,
		WirePath:      spec.WirePath,
		WireName:      spec.WireName,
		FieldClass:    canonical.FieldClassSDKUnknown,
		Reason:        spec.Reason,
	}
}

// AddProviderScopedFields handles add provider scoped fields.
func AddProviderScopedFields(req *canonical.Request, specs []ProviderScopedSpec) {
	if req == nil {
		return
	}
	if req.ProviderScopedFields == nil {
		req.ProviderScopedFields = map[string]any{}
	}
	for _, spec := range specs {
		wireLocation := firstNonEmpty(spec.WireLocation, "json_body")
		wireName := strings.TrimSpace(spec.WireName)
		wirePath := firstNonEmpty(spec.WirePath, "$."+wireName)
		mappingName := firstNonEmpty(spec.MappingName, "provider."+req.InboundSDKType+"."+wireName)
		req.ProviderScopedFields[mappingName] = normalizeJSONValue(spec.Value)
		req.AddFieldAudit(canonical.FieldAuditEntry{
			Direction:      "request",
			SDKType:        req.InboundSDKType,
			RequestFormat:  req.InboundRequestFormat,
			EndpointType:   req.InboundEndpointType,
			Operation:      req.InboundOperation,
			WireLocation:   wireLocation,
			WirePath:       wirePath,
			WireName:       wireName,
			MappingName:    mappingName,
			ProviderScoped: true,
			FieldClass:     canonical.FieldClassProviderScoped,
			Reason:         "provider_scoped",
			Extracted:      true,
			PresenceKind:   canonical.PresenceKindFromValue(spec.Value),
		})
	}
}

// ProviderScopedSpecsFromProbe handles provider scoped specs from probe.
func ProviderScopedSpecsFromProbe(probe map[string]json.RawMessage, mappingNames map[string]string) []ProviderScopedSpec {
	return ProviderScopedSpecsFromProbeAt(probe, "$", mappingNames)
}

// ProviderScopedSpecsFromProbeAt handles provider scoped specs from probe at.
func ProviderScopedSpecsFromProbeAt(probe map[string]json.RawMessage, basePath string, mappingNames map[string]string) []ProviderScopedSpec {
	if len(probe) == 0 || len(mappingNames) == 0 {
		return nil
	}
	if basePath == "" {
		basePath = "$"
	}
	keys := make([]string, 0, len(mappingNames))
	for key := range mappingNames {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]ProviderScopedSpec, 0, len(keys))
	for _, key := range keys {
		raw, ok := probe[key]
		if !ok {
			continue
		}
		out = append(out, ProviderScopedSpec{
			WireLocation: "json_body",
			WirePath:     jsonPathJoin(basePath, key),
			WireName:     key,
			MappingName:  mappingNames[key],
			Value:        DecodeRawValue(raw),
		})
	}
	return out
}

type RequestMapping struct {
	Key     string
	Mapping string
}

// MarkRequestMappings handles mark request mappings.
func MarkRequestMappings(req *canonical.Request, probe map[string]json.RawMessage, basePath string, mappings []RequestMapping) {
	for _, m := range mappings {
		if raw, ok := probe[m.Key]; ok {
			req.MarkPresentRaw(m.Mapping, jsonPathJoin(basePath, m.Key), raw)
		}
	}
}

// MappingNames handles mapping names.
func MappingNames(tables ...map[string]string) []string {
	set := map[string]struct{}{}
	for _, table := range tables {
		for _, name := range table {
			set[name] = struct{}{}
		}
	}
	names := make([]string, 0, len(set))
	for name := range set {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func jsonPathJoin(basePath, key string) string {
	if basePath == "" || basePath == "$" {
		return "$." + key
	}
	return basePath + "." + key
}

// UnknownSpecsFromProbe handles unknown specs from probe.
func UnknownSpecsFromProbe(probe map[string]json.RawMessage, known func(string) bool) []UnknownSpec {
	if len(probe) == 0 {
		return nil
	}
	keys := make([]string, 0, len(probe))
	for key := range probe {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]UnknownSpec, 0, len(keys))
	for _, key := range keys {
		if known != nil && known(key) {
			continue
		}
		out = append(out, topLevelUnknownSpec(key, DecodeRawValue(probe[key])))
	}
	return out
}

func topLevelUnknownSpec(key string, value any) UnknownSpec {
	return UnknownSpec{WireLocation: "json_body", WirePath: "$." + key, WireName: key, Reason: "sdk_unknown", Value: value}
}

// DecodeRawValue decodes raw value from wire format.
func DecodeRawValue(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	dec := sonic.ConfigDefault.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return string(raw)
	}
	return normalizeJSONValue(value)
}

func normalizeJSONValue(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, nested := range v {
			out[key] = normalizeJSONValue(nested)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, nested := range v {
			out[i] = normalizeJSONValue(nested)
		}
		return out
	case json.Number:
		if i, err := strconv.ParseInt(v.String(), 10, 64); err == nil {
			return i
		}
		if f, err := strconv.ParseFloat(v.String(), 64); err == nil {
			return f
		}
		return v.String()
	default:
		return value
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
