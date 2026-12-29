// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"bytes"
	"fmt"
	"runtime"
	"strings"
	"sync/atomic"

	"github.com/olivaresai/olivares/core/store"
)

// A SQLite store has one connection. Code that opens the store again while a store call of its
// own is open waits for itself, and every other request waits with it. Nothing ends that wait
// but the caller's own context, so a test that meets it hangs or passes slowly. In a test binary
// that asked for it, the second call panics at once and names both places. It sees the calls of
// one goroutine: a call that waits for another goroutine's store call is not found here.

// nestedCallsFail is false in every olivares program: only FailNestedCalls sets it.
var nestedCallsFail atomic.Bool

// FailNestedCalls turns this on for the whole test binary. Tests outside this package call it
// through enginetest.FailNestedStoreCalls.
func FailNestedCalls() { nestedCallsFail.Store(true) }

// enterCall marks the store's connection as taken by this goroutine and returns what gives it
// back; calling that twice is harmless. It does nothing on PostgreSQL, nor before FailNestedCalls.
func (s *sqlStore) enterCall() (leave func()) {
	if s.engine != store.EngineSQLite || !nestedCallsFail.Load() {
		return func() {}
	}
	pcs := make([]uintptr, 32)
	pcs = pcs[:runtime.Callers(2, pcs)]
	id := goroutineID()
	if outer, open := s.openCalls.LoadOrStore(id, pcs); open {
		panic(fmt.Sprintf("sqlstore: a store call was opened inside another one; on SQLite it waits for itself.\n"+
			"Ask or read before the outer call opens, or use its scope.\nopened first at:\n%sopened again at:\n%s",
			callPlaces(outer.([]uintptr)), callPlaces(pcs)))
	}
	return func() { s.openCalls.Delete(id) }
}

// callPlaces lists the callers outside this package, nearest first.
func callPlaces(pcs []uintptr) string {
	var b strings.Builder
	frames := runtime.CallersFrames(pcs)
	for shown := 0; shown < 6; {
		f, more := frames.Next()
		if f.Function != "" && (!strings.Contains(f.Function, "/core/internal/store/sqlstore.") || strings.HasSuffix(f.File, "_test.go")) {
			fmt.Fprintf(&b, "\t%s\n\t\t%s:%d\n", f.Function, f.File, f.Line)
			shown++
		}
		if !more {
			break
		}
	}
	return b.String()
}

// goroutineID is the number the runtime prints for this goroutine ("goroutine 12 [running]:").
func goroutineID() string {
	var buf [40]byte
	id, _, _ := bytes.Cut(bytes.TrimPrefix(buf[:runtime.Stack(buf[:], false)], []byte("goroutine ")), []byte(" "))
	return string(id)
}
