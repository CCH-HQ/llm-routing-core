// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package catalog indexes provider endpoint definitions, path templates, credentials, capabilities, and cross-format conversion routes.
package catalog

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

// Endpoint handles endpoint.
func Endpoint(key string) (*catgen.Endpoint, bool) {
	i, ok := catgen.EndpointIndex[key]
	if !ok {
		return nil, false
	}
	return &catgen.Endpoints[i], true
}

// MustEndpoint handles must endpoint.
func MustEndpoint(key string) *catgen.Endpoint {
	ep, ok := Endpoint(key)
	if !ok {
		panic(fmt.Sprintf("catalog: unknown endpoint %q", key))
	}
	return ep
}

// Operation handles operation.
func Operation(id string) (*catgen.Operation, bool) {
	i, ok := catgen.OperationIndex[id]
	if !ok {
		return nil, false
	}
	return &catgen.Operations[i], true
}

// EndpointType handles endpoint type.
func EndpointType(id string) (*catgen.EndpointType, bool) {
	i, ok := catgen.EndpointTypeIndex[id]
	if !ok {
		return nil, false
	}
	return &catgen.EndpointTypes[i], true
}

// Provider handles provider.
func Provider(id string) (*catgen.Provider, bool) {
	i, ok := catgen.ProviderIndex[id]
	if !ok {
		return nil, false
	}
	return &catgen.Providers[i], true
}

// OperationOf handles operation of.
func OperationOf(ep *catgen.Endpoint) *catgen.Operation {
	op, ok := Operation(ep.Operation)
	if !ok {
		panic(fmt.Sprintf("catalog: endpoint %q references unknown operation %q", ep.Key, ep.Operation))
	}
	return op
}

// Credential handles credential.
func Credential(ep *catgen.Endpoint) catgen.Credential {
	return ep.Credential
}

// EndpointsOf handles endpoints of.
func EndpointsOf(provider string) []*catgen.Endpoint {
	var out []*catgen.Endpoint
	for i := range catgen.Endpoints {
		if catgen.Endpoints[i].Provider == provider {
			out = append(out, &catgen.Endpoints[i])
		}
	}
	return out
}

// EndpointFor handles endpoint for.
func EndpointFor(provider, operation string) (*catgen.Endpoint, bool) {
	return Endpoint(provider + "." + operation)
}

func RequiresModelName(ep *catgen.Endpoint) bool {
	return OperationOf(ep).RequiresModelName
}

func OperationsInclude(operations []string, operationID string) bool {
	if len(operations) == 0 {
		return true
	}
	endpointType, _, _ := strings.Cut(operationID, ".")
	for _, op := range operations {
		if op == operationID || op == endpointType+".*" {
			return true
		}
	}
	return false
}

func ModelOperationAllowed(operations []string, operationID string) bool {
	op, ok := Operation(operationID)
	if !ok || (!op.RequiresModelName && !op.Inference) {
		return true
	}
	if op.ModelOperationRequired && len(operations) == 0 {
		return false
	}
	return OperationsInclude(operations, operationID)
}

func EndpointServesModelOperations(ep *catgen.Endpoint, operations []string) bool {
	if ep == nil || len(operations) == 0 {
		return false
	}
	for _, op := range ep.ModelOperations {
		if OperationsInclude(operations, op) {
			return true
		}
	}
	return false
}

func SameFormat(inbound, outbound *catgen.Endpoint) bool {
	return inbound.Format == outbound.Format &&
		inbound.EndpointType == outbound.EndpointType &&
		inbound.Operation == outbound.Operation
}

// ResponsePassthrough handles response passthrough.
func ResponsePassthrough(ep *catgen.Endpoint) catgen.ResponsePassthrough {
	op, ok := Operation(ep.Operation)
	if !ok {
		panic(fmt.Sprintf("catalog: endpoint %q references unknown operation %q", ep.Key, ep.Operation))
	}
	return op.ResponsePassthrough
}

func OwnRequestShape(ep *catgen.Endpoint) bool {
	if ep.Variant == "" {
		return false
	}
	provider, ok := Provider(ep.Provider)
	if !ok {
		panic(fmt.Sprintf("catalog: endpoint %q references unknown provider %q", ep.Key, ep.Provider))
	}
	for _, variant := range provider.Variants {
		if variant.ID == ep.Variant {
			return variant.OwnRequestShape
		}
	}
	panic(fmt.Sprintf("catalog: endpoint %q references unknown variant %q", ep.Key, ep.Variant))
}

func RequestShapeCompatible(inbound, outbound *catgen.Endpoint) bool {
	if !OwnRequestShape(inbound) && !OwnRequestShape(outbound) {
		return true
	}
	if inbound.Provider != outbound.Provider {
		return SameRequestShape(inbound, outbound)
	}
	return inbound.Variant == outbound.Variant
}

func SameRequestShape(a, b *catgen.Endpoint) bool {
	if a.Provider == b.Provider || a.EndpointType != b.EndpointType || !SameOperation(a.Operation, b.Operation) {
		return false
	}
	if a.Codec != "" || b.Codec != "" {
		return a.Codec == b.Codec
	}
	return a.Format == b.Format
}

func ResourceAddressCompatible(inbound, outbound *catgen.Endpoint) bool {
	return resourceVarsCarried(outbound, inbound) && resourceVarsCarried(inbound, outbound)
}

func resourceVarsCarried(locator, other *catgen.Endpoint) bool {
	if locator.TaskBinding == nil && locator.Method != http.MethodGet && locator.Method != http.MethodDelete && !StoredConversationOperation(locator) {
		return true
	}
	if locator.Transport == catgen.EndpointTransportWebsocket && OperationOf(locator).Inference {
		return true
	}
	for _, p := range locator.Parameters {
		if p.In != catgen.ParameterInPath || p.ModelBinding || p.HasDefault || fixedPathVar(locator, p.Name) {
			continue
		}
		if !slices.ContainsFunc(other.Parameters, func(q catgen.Parameter) bool {
			return q.In == catgen.ParameterInPath && q.Name == p.Name && !fixedPathVar(other, q.Name)
		}) {
			return false
		}
	}
	return true
}

func fixedPathVar(ep *catgen.Endpoint, name string) bool {
	_, ok := fixedPathValue(ep, name)
	return ok
}

func fixedPathValue(ep *catgen.Endpoint, name string) (string, bool) {
	for _, s := range ep.Template.Segments {
		if s.Kind == catgen.PathSegmentKindResource && s.Var == name {
			if slices.Contains(s.Resource, "*") {
				return "", false
			}
			return strings.Join(s.Resource, "/"), true
		}
	}
	return "", false
}

func SameRequestTarget(inbound, outbound *catgen.Endpoint) bool {
	if inbound == nil || outbound == nil {
		return false
	}
	return inbound.Format == outbound.Format && SameOperation(inbound.Operation, outbound.Operation) &&
		inbound.Method == outbound.Method && inbound.Transport == outbound.Transport &&
		samePathTemplate(inbound.Template, outbound.Template)
}

func samePathTemplate(a, b catgen.PathTemplate) bool {
	if len(a.Segments) != len(b.Segments) || len(a.Query) != len(b.Query) {
		return false
	}
	for i, sa := range a.Segments {
		sb := b.Segments[i]
		if sa.Kind != sb.Kind || sa.Literal != sb.Literal || sa.Prefix != sb.Prefix || sa.Suffix != sb.Suffix || !slices.Equal(sa.Resource, sb.Resource) {
			return false
		}
	}
	for i, qa := range a.Query {
		if qa != b.Query[i] {
			return false
		}
	}
	return true
}

func CrossFormatAllowed(inbound, outbound *catgen.Endpoint) bool {
	if inbound.Codec == "" || outbound.Codec == "" {
		return false
	}
	if inbound.EndpointType != outbound.EndpointType {
		return false
	}
	return routeDeclared(catgen.CrossFormatIndex, inbound, outbound)
}

func CrossEndpointTypeAllowed(inbound, outbound *catgen.Endpoint) bool {
	if inbound.EndpointType == outbound.EndpointType {
		return false
	}
	return routeDeclared(catgen.CrossEndpointTypeIndex, inbound, outbound)
}

func CrossEndpointProjection(inbound, outbound string) bool {
	return crossEndpointProjectionTypes()[catgen.RouteKey{Inbound: inbound, Outbound: outbound}]
}

var crossEndpointProjectionTypes = sync.OnceValue(func() map[catgen.RouteKey]bool {
	out := make(map[catgen.RouteKey]bool, len(catgen.CrossEndpointTypeRoutes))
	for _, route := range catgen.CrossEndpointTypeRoutes {
		out[catgen.RouteKey{Inbound: routeEndpointType(route.Inbound), Outbound: routeEndpointType(route.Outbound)}] = true
	}
	return out
})

func routeEndpointType(ref string) string {
	if ep, ok := Endpoint(ref); ok {
		return ep.EndpointType
	}
	return ref
}

func CrossEndpointBridge(inbound, outbound string) bool {
	_, ok := catgen.CrossEndpointBridgeIndex[catgen.RouteKey{Inbound: inbound, Outbound: outbound}]
	return ok
}

func EndpointTypesRoutable(inbound, outbound string) bool {
	return inbound == outbound || CrossEndpointProjection(inbound, outbound) || CrossEndpointBridge(inbound, outbound)
}

func routeDeclared(index map[catgen.RouteKey]int32, inbound, outbound *catgen.Endpoint) bool {
	for _, in := range []string{inbound.Key, VersionBase(inbound).Key, inbound.EndpointType} {
		for _, out := range []string{outbound.Key, VersionBase(outbound).Key, outbound.EndpointType} {
			if _, ok := index[catgen.RouteKey{Inbound: in, Outbound: out}]; ok {
				return true
			}
		}
	}
	return false
}

// LegacyEndpointID handles legacy endpoint ID.
func LegacyEndpointID(old string) (key string, removed bool, reason string, ok bool) {
	return legacyLookup(catgen.LegacyEndpointIDIndex, catgen.LegacyEndpointIDs, old)
}

// LegacyOperationID handles legacy operation ID.
func LegacyOperationID(old string) (key string, removed bool, reason string, ok bool) {
	return legacyLookup(catgen.LegacyOperationIDIndex, catgen.LegacyOperationIDs, old)
}

// LegacyFormatKey handles legacy format key.
func LegacyFormatKey(old string) (key string, removed bool, reason string, ok bool) {
	return legacyLookup(catgen.LegacyFormatKeyIndex, catgen.LegacyFormatKeys, old)
}

func legacyLookup(index map[string]int32, table []catgen.LegacyID, old string) (string, bool, string, bool) {
	i, ok := index[old]
	if !ok {
		return "", false, "", false
	}
	entry := table[i]
	switch entry.Status {
	case catgen.LegacyIDStatusRemoved:
		return "", true, entry.Reason, true
	case catgen.LegacyIDStatusUnchanged:
		return entry.Old, false, "", true
	default:
		return entry.New, false, "", true
	}
}
