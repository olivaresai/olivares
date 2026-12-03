// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package model

import "encoding/json"

// JSONArray renders a nil collection as [], preserving the API array contract.
type JSONArray[T any] []T

// MarshalJSON renders the array, substituting [] for a nil slice.
func (a JSONArray[T]) MarshalJSON() ([]byte, error) {
	if a == nil {
		return []byte("[]"), nil
	}
	// The conversion to []T is what stops this from recursing: the plain slice
	// type carries no MarshalJSON method.
	return json.Marshal([]T(a))
}
