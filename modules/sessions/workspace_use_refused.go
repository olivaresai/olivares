// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"os"
	"path/filepath"
	"sync"
	"time"
)

// useRefusedRecordInterval is how often the ledger records the refused use of one folder.
// Every use of a folder whose registered path crosses a link is refused, and a session view
// polls two such routes every five seconds, so an entry per refusal would be about 24 a minute
// for each open view. One entry per folder an hour says the same thing; this server starting
// again records the next refusal at once.
const useRefusedRecordInterval = time.Hour

// useRefusedLedger remembers when each folder's refused use was last recorded.
type useRefusedLedger struct {
	mu   sync.Mutex
	last map[string]time.Time
}

// take reports whether the refused use of key is to be recorded at now, and if so counts it
// as recorded.
func (l *useRefusedLedger) take(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if at, ok := l.last[key]; ok && now.Sub(at) < useRefusedRecordInterval && !now.Before(at) {
		return false
	}
	if l.last == nil {
		l.last = map[string]time.Time{}
	}
	l.last[key] = now
	return true
}

// forget lets the next refused use of key be recorded: the last one was not.
func (l *useRefusedLedger) forget(key string) {
	l.mu.Lock()
	delete(l.last, key)
	l.mu.Unlock()
}

// pathCrossesLink reports whether p, or a directory above it, is a symbolic link now. A
// folder's root is stored canonical, so a link anywhere in it was put there since, even one
// that leads nowhere.
func pathCrossesLink(p string) bool {
	for p = filepath.Clean(p); ; {
		if fi, err := os.Lstat(p); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return true
		}
		parent := filepath.Dir(p)
		if parent == p {
			return false
		}
		p = parent
	}
}
