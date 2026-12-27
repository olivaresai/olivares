// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"bytes"
	"context"
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"
)

// TestABurstOfSignInsChecksFewPasswordsAtOnce: a password check holds its memory cost from its
// start to its end, so the number of checks in progress is what a burst of sign-ins costs the
// server in memory. It must not follow the number of requests, whichever accounts they name and
// wherever they come from.
func TestABurstOfSignInsChecksFewPasswordsAtOnce(t *testing.T) {
	const signIns, most = 50, 4
	// A check that is small enough for all of them to run at once, and long enough to be seen.
	SetTestHashParams(1024, 40, 1)
	t.Cleanup(func() { SetTestHashParams(DefaultArgonMemKiB, DefaultArgonTime, DefaultArgonThreads) })
	a, _ := throttledLoginFixture(t)

	start, done := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	for i := range signIns {
		email := "root@example.test" // the fixture's account, with its own password
		if i%2 == 1 {
			email = fmt.Sprintf("nobody-%d@example.test", i)
		}
		wg.Go(func() {
			<-start
			_, _, _ = a.Login(context.Background(), email, "bootstrap-pass-123", fmt.Sprintf("192.0.2.%d", i+1))
		})
	}
	go func() {
		wg.Wait()
		close(done)
	}()
	close(start)

	peak, stacks := 0, make([]byte, 8<<20)
	for sampling := true; sampling; {
		select {
		case <-done:
			sampling = false
		case <-time.After(time.Millisecond):
			// Each check in progress is one goroutine inside this function, from start to end.
			n := runtime.Stack(stacks, true)
			peak = max(peak, bytes.Count(stacks[:n], []byte("golang.org/x/crypto/argon2.deriveKey(")))
		}
	}
	if peak < 1 || peak > most {
		t.Fatalf("%d sign-ins at once ran up to %d password checks at once, want 1 to %d", signIns, peak, most)
	}
}
