// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package fallbackcatalog

import (
	_ "embed"
	"fmt"
	"sync"

	"github.com/bytedance/sonic"

	"github.com/CCH-HQ/llm-routing-core/catalog"
)

//go:embed data/role_capabilities.json
var roleCapabilitiesJSON []byte

//go:embed data/role_fallbacks.json
var roleFallbacksJSON []byte

//go:embed data/reasoning_capabilities.json
var reasoningCapabilitiesJSON []byte

//go:embed data/reasoning_fallbacks.json
var reasoningFallbacksJSON []byte

//go:embed data/reasoning_profiles.json
var reasoningProfilesJSON []byte

var strictJSON = sonic.Config{DisallowUnknownFields: true}.Froze()

var (
	roleOnce    sync.Once
	roleCatalog RoleCatalog
	roleErr     error

	reasoningOnce    sync.Once
	reasoningCatalog ReasoningCatalog
	reasoningErr     error
)

// Roles handles roles.
func Roles() (RoleCatalog, error) {
	roleOnce.Do(func() {
		roleCatalog, roleErr = loadRoles()
	})
	return RoleCatalog{
		Capabilities: append([]RoleCapability(nil), roleCatalog.Capabilities...),
		Fallbacks:    append([]RoleFallback(nil), roleCatalog.Fallbacks...),
	}, roleErr
}

// Reasoning handles reasoning.
func Reasoning() (ReasoningCatalog, error) {
	reasoningOnce.Do(func() {
		reasoningCatalog, reasoningErr = loadReasoning()
	})
	return ReasoningCatalog{
		Capabilities: append([]ReasoningCapability(nil), reasoningCatalog.Capabilities...),
		Fallbacks:    append([]ReasoningFallback(nil), reasoningCatalog.Fallbacks...),
		Profiles:     append([]ReasoningProfile(nil), reasoningCatalog.Profiles...),
	}, reasoningErr
}

func loadRoles() (RoleCatalog, error) {
	var cat RoleCatalog
	if err := decode("role_capabilities.json", roleCapabilitiesJSON, &cat.Capabilities); err != nil {
		return RoleCatalog{}, err
	}
	if err := decode("role_fallbacks.json", roleFallbacksJSON, &cat.Fallbacks); err != nil {
		return RoleCatalog{}, err
	}
	if err := ValidateRoles(cat); err != nil {
		return RoleCatalog{}, err
	}
	return cat, nil
}

func loadReasoning() (ReasoningCatalog, error) {
	var cat ReasoningCatalog
	if err := decode("reasoning_capabilities.json", reasoningCapabilitiesJSON, &cat.Capabilities); err != nil {
		return ReasoningCatalog{}, err
	}
	if err := decode("reasoning_fallbacks.json", reasoningFallbacksJSON, &cat.Fallbacks); err != nil {
		return ReasoningCatalog{}, err
	}
	if err := decode("reasoning_profiles.json", reasoningProfilesJSON, &cat.Profiles); err != nil {
		return ReasoningCatalog{}, err
	}
	if err := ValidateReasoning(cat); err != nil {
		return ReasoningCatalog{}, err
	}
	return cat, nil
}

func decode(name string, data []byte, dst any) error {
	if err := strictJSON.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("fallbackcatalog: decode %s: %w", name, err)
	}
	return nil
}

// ValidateRoles validates validate roles invariants.
func ValidateRoles(cat RoleCatalog) error {
	if len(cat.Capabilities) == 0 || len(cat.Fallbacks) == 0 {
		return fmt.Errorf("fallbackcatalog: role catalog has %d capabilities and %d fallbacks, want both non-empty", len(cat.Capabilities), len(cat.Fallbacks))
	}
	for _, capability := range cat.Capabilities {
		if err := checkOperation("role capability", capability.ID, capability.OperationID, capability.EndpointType); err != nil {
			return err
		}
		if capability.SDK == "" || capability.RequestFormat == "" || len(capability.SupportedRoles) == 0 {
			return fmt.Errorf("fallbackcatalog: role capability %s missing SDK, request format or roles", capability.ID)
		}
	}
	for _, fallback := range cat.Fallbacks {
		if err := checkOperation("role fallback", fallback.ID, fallback.TargetOperationID, fallback.TargetEndpointType); err != nil {
			return err
		}
		if fallback.SourceRole == "" || len(fallback.FallbackOrder) == 0 {
			return fmt.Errorf("fallbackcatalog: role fallback %s missing source role or fallback order", fallback.ID)
		}
	}
	return nil
}

// ValidateReasoning validates validate reasoning invariants.
func ValidateReasoning(cat ReasoningCatalog) error {
	if len(cat.Capabilities) == 0 || len(cat.Fallbacks) == 0 || len(cat.Profiles) == 0 {
		return fmt.Errorf("fallbackcatalog: reasoning catalog has %d capabilities, %d fallbacks and %d profiles, want all non-empty", len(cat.Capabilities), len(cat.Fallbacks), len(cat.Profiles))
	}
	profiles := make(map[string]struct{}, len(cat.Profiles))
	for _, profile := range cat.Profiles {
		if profile.ID == "" || profile.ModelProfileKey == "" {
			return fmt.Errorf("fallbackcatalog: reasoning profile %q missing id or model profile key", profile.ID)
		}
		if _, dup := profiles[profile.ID]; dup {
			return fmt.Errorf("fallbackcatalog: duplicate reasoning profile %s", profile.ID)
		}
		profiles[profile.ID] = struct{}{}
	}
	for _, capability := range cat.Capabilities {
		if err := checkOperation("reasoning capability", capability.ID, capability.OperationID, capability.EndpointType); err != nil {
			return err
		}
		if capability.ModelProfileKey == "" || len(capability.SupportedFields)+len(capability.UnsupportedFields) == 0 {
			return fmt.Errorf("fallbackcatalog: reasoning capability %s missing profile or field data", capability.ID)
		}
	}
	for _, fallback := range cat.Fallbacks {
		if err := checkOperation("reasoning fallback", fallback.ID, fallback.TargetOperationID, fallback.TargetEndpointType); err != nil {
			return err
		}
		if fallback.SourceField == "" || len(fallback.FallbackOrder) == 0 || len(fallback.ProfileIDs) == 0 {
			return fmt.Errorf("fallbackcatalog: reasoning fallback %s missing source field, profiles or fallback order", fallback.ID)
		}
		for _, profileID := range fallback.ProfileIDs {
			if _, ok := profiles[profileID]; !ok {
				return fmt.Errorf("fallbackcatalog: reasoning fallback %s references missing profile %s", fallback.ID, profileID)
			}
		}
	}
	return nil
}

func checkOperation(kind, id, operationID, endpointType string) error {
	operation, ok := catalog.Operation(operationID)
	if !ok {
		return fmt.Errorf("fallbackcatalog: %s %s references operation %q missing from the endpoint catalog", kind, id, operationID)
	}
	if operation.EndpointType != endpointType {
		return fmt.Errorf("fallbackcatalog: %s %s endpoint type %q, operation %s has %q", kind, id, endpointType, operationID, operation.EndpointType)
	}
	return nil
}
