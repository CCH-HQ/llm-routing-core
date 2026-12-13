// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package structure

type OutputKind string

const (
	OutputText      OutputKind = "text"
	OutputReasoning OutputKind = "reasoning"
	OutputToolCall  OutputKind = "tool-call"
)

type OutputFragment struct {
	Key  string
	Kind OutputKind

	Name string

	Text string
}

type StreamOutputReader func(event string, data []byte) []OutputFragment

// OutputReader handles output reader.
func (r *Registry) OutputReader(codecID string, f StreamOutputReader) {
	if _, ok := r.outputReaders[codecID]; ok {
		panic("structure: duplicate stream output reader for " + codecID)
	}
	r.outputReaders[codecID] = f
}

// LookupOutputReader handles lookup output reader.
func (r *Registry) LookupOutputReader(codecID string) (StreamOutputReader, bool) {
	f, ok := r.outputReaders[codecID]
	return f, ok
}
