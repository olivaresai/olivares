// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

const (
	// runIdempotencyHeader carries the client-chosen retry token for POST /v1/m/sessions/runs.
	runIdempotencyHeader = "Idempotency-Key"
	// runIdempotencyReplayedHeader marks a response replayed from an earlier completed launch.
	runIdempotencyReplayedHeader = "Idempotency-Replayed"
	// runIdempotencyKeyMaxLen bounds header key length to keep scope keys small and safe.
	runIdempotencyKeyMaxLen = 128
	// runIdempotencyTTL bounds how long a completed run launch result is retained for retry replay.
	runIdempotencyTTL = 15 * time.Minute
	// runIdempotencyMaxEntries bounds in-memory ledger size across all tenants.
	runIdempotencyMaxEntries = 4096
)

type runCreateIdempotencyScope struct {
	tenant   model.TenantID
	actor    string
	agentRef string
	keyHash  [32]byte
}

func runCreateIdempotencyScopeFor(tenant model.TenantID, principal auth.Principal, key string) runCreateIdempotencyScope {
	return runCreateIdempotencyScope{
		tenant:   tenant,
		actor:    principal.Actor(),
		agentRef: principal.AgentIdentity,
		keyHash:  sha256.Sum256([]byte(key)),
	}
}

// parseRunIdempotencyKey reads and validates the optional Idempotency-Key header on POST /runs.
// Absence keeps non-idempotent creation for callers that do not send one; a malformed header is refused.
func parseRunIdempotencyKey(r *http.Request) (string, bool, error) {
	vals := r.Header.Values(runIdempotencyHeader)
	if len(vals) == 0 {
		return "", false, nil
	}
	if len(vals) > 1 {
		return "", false, badRequest("Idempotency-Key header must appear at most once")
	}
	key := strings.TrimSpace(vals[0])
	if key == "" {
		return "", false, badRequest("Idempotency-Key header must not be empty")
	}
	if len(key) > runIdempotencyKeyMaxLen {
		return "", false, badRequest("Idempotency-Key header exceeds 128 characters")
	}
	for i := 0; i < len(key); i++ {
		if key[i] < 0x21 || key[i] > 0x7e {
			return "", false, badRequest("Idempotency-Key header must contain printable non-whitespace ASCII characters")
		}
	}
	return key, true, nil
}

// runCreateRequestFingerprint digests the client-supplied launch request before server-side
// defaults (default profile, personal folder) fill empty fields, so a retry with the same
// client payload always matches and a different payload under the same key is refused.
func runCreateRequestFingerprint(body createRunRequest) ([32]byte, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256(raw), nil
}

type runIdempotencyEntry struct {
	fingerprint [32]byte
	createdAt   time.Time
	expiresAt   time.Time
	done        chan struct{}
	completed   bool
	status      int
	location    string
	body        []byte
}

type runIdempotencyReplay struct {
	status   int
	location string
	body     []byte
}

// runIdempotencyLedger deduplicates POST /runs retries for a bounded window so a lost response
// after session creation replays the created session instead of spawning an orphan duplicate.
type runIdempotencyLedger struct {
	mu      sync.Mutex
	entries map[runCreateIdempotencyScope]*runIdempotencyEntry
}

type runIdempotencyClaim struct {
	ledger  *runIdempotencyLedger
	scope   runCreateIdempotencyScope
	entry   *runIdempotencyEntry
	now     func() time.Time
	settled bool
}

func (l *runIdempotencyLedger) claim(
	ctx context.Context,
	now func() time.Time,
	scope runCreateIdempotencyScope,
	fp [32]byte,
) (*runIdempotencyClaim, *runIdempotencyReplay, error) {
	for {
		ts := now()
		l.mu.Lock()
		l.pruneLocked(ts)
		existing, ok := l.entries[scope]
		if ok {
			if existing.completed && !existing.expiresAt.After(ts) {
				delete(l.entries, scope)
				ok = false
			}
		}
		if ok {
			if existing.fingerprint != fp {
				l.mu.Unlock()
				return nil, nil, &codedRunErr{
					conflictErr("Idempotency-Key was already used for a different session launch request"),
					"idempotency_key_reused",
				}
			}
			if existing.completed {
				replay := &runIdempotencyReplay{
					status:   existing.status,
					location: existing.location,
					body:     append([]byte(nil), existing.body...),
				}
				l.mu.Unlock()
				return nil, replay, nil
			}
			done := existing.done
			l.mu.Unlock()
			select {
			case <-done:
				continue
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			}
		}
		if l.entries == nil {
			l.entries = make(map[runCreateIdempotencyScope]*runIdempotencyEntry)
		}
		entry := &runIdempotencyEntry{
			fingerprint: fp,
			createdAt:   ts,
			done:        make(chan struct{}),
		}
		l.entries[scope] = entry
		l.mu.Unlock()
		return &runIdempotencyClaim{
			ledger: l,
			scope:  scope,
			entry:  entry,
			now:    now,
		}, nil, nil
	}
}

func (l *runIdempotencyLedger) pruneLocked(now time.Time) {
	if len(l.entries) == 0 {
		return
	}
	for k, e := range l.entries {
		if e.completed && !e.expiresAt.After(now) {
			delete(l.entries, k)
		}
	}
	for len(l.entries) >= runIdempotencyMaxEntries {
		var oldestKey runCreateIdempotencyScope
		var oldestTime time.Time
		found := false
		for k, e := range l.entries {
			if !e.completed {
				continue
			}
			if !found || e.createdAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = e.createdAt
				found = true
			}
		}
		if !found {
			break
		}
		delete(l.entries, oldestKey)
	}
}

// complete records the created run response before writing to the socket so a response lost
// in transit still replays on retry.
func (c *runIdempotencyClaim) complete(status int, location string, dto runDTO) {
	if c == nil {
		return
	}
	raw, err := json.Marshal(dto)
	if err != nil {
		c.abort()
		return
	}
	ts := c.now()
	c.ledger.mu.Lock()
	if !c.settled {
		c.entry.status = status
		c.entry.location = location
		c.entry.body = raw
		c.entry.expiresAt = ts.Add(runIdempotencyTTL)
		c.entry.completed = true
		close(c.entry.done)
		c.settled = true
	}
	c.ledger.mu.Unlock()
}

// abort releases an in-flight claim when creation fails so the same key is not poisoned.
func (c *runIdempotencyClaim) abort() {
	if c == nil {
		return
	}
	c.ledger.mu.Lock()
	if !c.settled {
		if c.ledger.entries[c.scope] == c.entry {
			delete(c.ledger.entries, c.scope)
		}
		close(c.entry.done)
		c.settled = true
	}
	c.ledger.mu.Unlock()
}
