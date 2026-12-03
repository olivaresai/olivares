// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"github.com/olivaresai/olivares/core/model"
)

func recordID(r model.Record) model.ID { return model.ID(r.String(model.ColID)) }

func nullableString(s string) any { //nolint:unused // used by modules/sessions/work_lease.go (//go:build enterprise)
	if s == "" {
		return nil
	}
	return s
}
