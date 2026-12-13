// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"sort"
	"sync"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

// VersionBase handles version base.
func VersionBase(ep *catgen.Endpoint) *catgen.Endpoint {
	if ep == nil || ep.VersionOf == nil {
		return ep
	}
	base, ok := Endpoint(ep.VersionOf.Endpoint)
	if !ok {
		return ep
	}
	return base
}

// EndpointVersion handles endpoint version.
func EndpointVersion(ep *catgen.Endpoint) string {
	if ep == nil || ep.VersionOf == nil {
		return ""
	}
	return ep.VersionOf.Version
}

var versionIndex = sync.OnceValue(func() map[string]map[string]*catgen.Endpoint {
	out := map[string]map[string]*catgen.Endpoint{}
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		if ep.VersionOf == nil {
			continue
		}
		byVersion := out[ep.VersionOf.Endpoint]
		if byVersion == nil {
			byVersion = map[string]*catgen.Endpoint{}
			out[ep.VersionOf.Endpoint] = byVersion
		}
		byVersion[ep.VersionOf.Version] = ep
	}
	return out
})

// VersionOfEndpoint handles version of endpoint.
func VersionOfEndpoint(ep *catgen.Endpoint, version string) (*catgen.Endpoint, bool) {
	base := VersionBase(ep)
	if base == nil {
		return nil, false
	}
	if version == "" {
		return base, true
	}
	sibling, ok := versionIndex()[base.Key][version]
	return sibling, ok
}

// VersionGroup handles version group.
func VersionGroup(ep *catgen.Endpoint) []*catgen.Endpoint {
	base := VersionBase(ep)
	if base == nil {
		return nil
	}
	byVersion := versionIndex()[base.Key]
	versions := make([]string, 0, len(byVersion))
	for v := range byVersion {
		versions = append(versions, v)
	}
	sort.Strings(versions)
	out := []*catgen.Endpoint{base}
	for _, v := range versions {
		out = append(out, byVersion[v])
	}
	return out
}

func Versioned(ep *catgen.Endpoint) bool {
	if ep == nil {
		return false
	}
	if ep.VersionOf != nil {
		return true
	}
	_, ok := versionIndex()[ep.Key]
	return ok
}

// VersionSibling handles version sibling.
func VersionSibling(outbound, inbound *catgen.Endpoint) *catgen.Endpoint {
	if outbound == nil || inbound == nil || !SameFormat(inbound, outbound) {
		return outbound
	}
	sibling, ok := VersionOfEndpoint(outbound, EndpointVersion(inbound))
	if !ok {
		return outbound
	}
	return sibling
}

// VersionVariantFamily handles version variant family.
func VersionVariantFamily(ep *catgen.Endpoint) string {
	return VersionBase(ep).Variant
}
