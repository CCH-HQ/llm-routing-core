// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package composite

import "fmt"

type validator interface {
	Validate() error
}

func check(path string, v any) error {
	x, ok := v.(validator)
	if !ok {
		return nil
	}
	if err := x.Validate(); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func checkEach[T any](path string, items []T) error {
	for i := range items {
		if err := check(fmt.Sprintf("%s[%d]", path, i), &items[i]); err != nil {
			return err
		}
	}
	return nil
}
