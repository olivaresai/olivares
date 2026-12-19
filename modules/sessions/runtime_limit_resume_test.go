// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

type limitResumeClock struct {
	mu sync.Mutex
	at time.Time
}

func (c *limitResumeClock) Now() model.Timestamp {
	c.mu.Lock()
	defer c.mu.Unlock()
	return model.NewTimestamp(c.at)
}
