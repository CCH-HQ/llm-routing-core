// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package router

// FormatTier classifies an outbound candidate's wire relationship to the inbound request.
type FormatTier string

const (
	// FormatTierPassthrough indicates outbound protocol, endpoint type, and
	// operation match the inbound request so payloads forward without translation.
	FormatTierPassthrough FormatTier = "passthrough"
	// FormatTierConversion indicates cross-protocol or cross-operation translation is required.
	FormatTierConversion FormatTier = "conversion"
)

func formatTierRank(t FormatTier) int {
	if t == FormatTierPassthrough {
		return 0
	}
	return 1
}

// PassthroughFirstWithinKey reorders items in-place so that within each partition
// key K (typically (groupIndex, providerKeyID, crossEndpointType)), passthrough
// items precede conversion items while preserving the relative order of distinct
// keys K (determined by each key's earliest item) and preserving relative order
// within passthrough and conversion subsets of the same key.
//
// Returns the set of partition keys K where at least one passthrough item was
// promoted ahead of an earlier conversion item, or nil when no item moved.
func PassthroughFirstWithinKey[T any, K comparable](items []T, partition func(T) (key K, passthrough bool)) map[K]bool {
	if len(items) < 2 {
		return nil
	}
	type bucket struct {
		passthrough []T
		conversion  []T
		sawConv     bool
		moved       bool
	}
	buckets := make(map[K]*bucket, len(items))
	for _, item := range items {
		k, pass := partition(item)
		b, ok := buckets[k]
		if !ok {
			b = &bucket{}
			buckets[k] = b
		}
		if pass {
			if b.sawConv {
				b.moved = true
			}
			b.passthrough = append(b.passthrough, item)
		} else {
			b.sawConv = true
			b.conversion = append(b.conversion, item)
		}
	}
	var moved map[K]bool
	for k, b := range buckets {
		if b.moved {
			if moved == nil {
				moved = make(map[K]bool)
			}
			moved[k] = true
		}
	}
	if moved == nil {
		return nil
	}
	// Emit each key's reordered items into the exact slice slots originally occupied by that key.
	cursors := make(map[K]int, len(buckets))
	for i, item := range items {
		k, _ := partition(item)
		b := buckets[k]
		if !b.moved {
			continue
		}
		pos := cursors[k]
		cursors[k] = pos + 1
		if pos < len(b.passthrough) {
			items[i] = b.passthrough[pos]
		} else {
			items[i] = b.conversion[pos-len(b.passthrough)]
		}
	}
	return moved
}
