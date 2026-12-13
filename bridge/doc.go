// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package bridge connects the schema-driven conversion engine (convert) to
// protocol.Adapter on cross-protocol conversation routes while delegating
// same-protocol passthrough operations, error envelopes, outbound headers, and
// non-conversation modalities to the wrapped native protocol adapters.
//
// Inbound conversation request decoding runs a content-shortened skeleton through
// the native adapter to preserve field-presence and audit metadata while sourcing
// normalized conversation messages, tools, reasoning, response format, and
// sampling options from the conversion engine.
package bridge
