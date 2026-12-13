// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package jsondoc

import "sync/atomic"

// Observer defines the interface for observer.
type Observer interface {
	Scanned(raw []byte)
	Indexed(raw []byte)
}

var observer atomic.Pointer[Observer]

// Observe handles observe.
func Observe(o Observer) (stop func()) {
	if !observer.CompareAndSwap(nil, &o) {
		panic("jsondoc: an observer is already set")
	}
	return func() { observer.Store(nil) }
}

func observeScan(raw []byte) {
	if o := observer.Load(); o != nil {
		(*o).Scanned(raw)
	}
}

func observeIndex(raw []byte) {
	if o := observer.Load(); o != nil {
		(*o).Indexed(raw)
	}
}
