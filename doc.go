// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package routingcore documents the llm-routing-core module.
//
// llm-routing-core is a standalone, self-contained Go module for multi-provider
// LLM and multimodal gateway routing, protocol detection, endpoint directory
// resolution, cross-format payload/stream translation, request/response overrides,
// and routing configuration contracts.
//
// Architectural boundaries:
//   - router, strategy: Candidate admission filtering, format tiering, provider-group
//     layered routing, session/cache affinity, and all four routing strategies
//     (manual priority-weighted/strict-order, price-first/cost, speed/TTFT, and
//     reliability/success-rate, plus custom multi-criterion weights).
//   - canonical, convert, protocol, bridge: Canonical wire representations,
//     ingress protocol detection, endpoint-bound format adapters, and bi-directional
//     request, response, and SSE/EventStream conversion across major AI protocols.
//   - catalog: Endpoint definitions, capability inference, path/version binding,
//     inbound path autocorrect, and upstream credential rendering.
//   - override, clienthints: Pluggable hooks and zero-copy body editing contracts
//     for inbound, model-routing, attempt, and response overrides, plus client hint
//     and W3C traceparent extraction.
//   - config: Typed configuration contracts, defaults, and validation for all
//     routing settings.
//
// Billing ledgers, tokenizers, authentication, rate limiting, and spend/quota
// enforcement intentionally live outside this module; hosts integrate them through
// minimal, optional interfaces (such as PriceQuote, TokenCounter, and CandidateFilter).
package routingcore
