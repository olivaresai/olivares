// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package replay

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
)

func p66Serve(g *Guard, event, id string, code int) (bool, int) {
	ran := false
	w := httptest.NewRecorder()
	g.Once(w, event, id, func(rw http.ResponseWriter) {
		ran = true
		if code != 0 {
			rw.WriteHeader(code)
		} else {
			_, _ = rw.Write([]byte("ok"))
		}
	})
	return ran, w.Code
}

func TestOnceStatusBoundary300And2xxP66(t *testing.T) {
	g := New()

	// 2xx codes and implicit 200 (Write without WriteHeader) are remembered.
	for _, code := range []int{0, http.StatusOK, http.StatusCreated, http.StatusNoContent, 299} {
		id := "ok-" + strconv.Itoa(code)
		if ran, _ := p66Serve(g, "push", id, code); !ran {
			t.Fatalf("first delivery for code %d must run", code)
		}
		if ran, got := p66Serve(g, "push", id, code); ran || got != http.StatusOK {
			t.Fatalf("repeat for code %d: ran=%v got=%d, want skipped with 200", code, ran, got)
		}
	}

	// Status >= 300 is forgotten so retries execute.
	for _, code := range []int{http.StatusMultipleChoices, http.StatusFound, http.StatusBadRequest, http.StatusInternalServerError} {
		id := "fail-" + strconv.Itoa(code)
		if ran, _ := p66Serve(g, "push", id, code); !ran {
			t.Fatalf("first delivery for code %d must run", code)
		}
		if ran, _ := p66Serve(g, "push", id, http.StatusOK); !ran {
			t.Fatalf("retry after code %d must run", code)
		}
	}
}

func TestOnceStatusWriterFirstWriteWinsP66(t *testing.T) {
	g := New()

	// First WriteHeader is 201, second is 500 -> first status wins (remembered).
	w1 := httptest.NewRecorder()
	g.Once(w1, "push", "first-ok", func(rw http.ResponseWriter) {
		rw.WriteHeader(http.StatusCreated)
		rw.WriteHeader(http.StatusInternalServerError)
	})
	if ran, code := p66Serve(g, "push", "first-ok", http.StatusOK); ran || code != http.StatusOK {
		t.Fatalf("first-ok repeat: ran=%v code=%d, want skipped with 200", ran, code)
	}

	// First WriteHeader is 400, second is 200 -> first status wins (forgotten).
	w2 := httptest.NewRecorder()
	g.Once(w2, "push", "first-fail", func(rw http.ResponseWriter) {
		rw.WriteHeader(http.StatusBadRequest)
		rw.WriteHeader(http.StatusOK)
	})
	if ran, _ := p66Serve(g, "push", "first-fail", http.StatusOK); !ran {
		t.Fatal("first-fail retry must run because first WriteHeader was >= 300")
	}
}

func TestOnceEventSeparatorPreventsCollisionP66(t *testing.T) {
	g := New()

	if ran, _ := p66Serve(g, "ab", "c", http.StatusOK); !ran {
		t.Fatal("first (ab, c) must run")
	}
	if ran, _ := p66Serve(g, "a", "bc", http.StatusOK); !ran {
		t.Fatal("(a, bc) must not collide with (ab, c)")
	}
	if ran, _ := p66Serve(g, "", "signed-1", http.StatusOK); !ran {
		t.Fatal("empty event with signed id must run")
	}
	if ran, _ := p66Serve(g, "push", "signed-1", http.StatusOK); !ran {
		t.Fatal("non-empty event with same id must be distinct from empty event")
	}
	for i := 0; i < 3; i++ {
		if ran, _ := p66Serve(g, "any-event", "", http.StatusOK); !ran {
			t.Fatalf("empty id call %d must always run", i)
		}
	}
}

func TestOnceConcurrentInFlightAndCompletionP66(t *testing.T) {
	g := New()
	started := make(chan struct{})
	release := make(chan struct{})

	var firstDone sync.WaitGroup
	firstDone.Add(1)
	var serveCalls atomic.Int32

	go func() {
		defer firstDone.Done()
		w := httptest.NewRecorder()
		g.Once(w, "push", "concurrent-1", func(rw http.ResponseWriter) {
			serveCalls.Add(1)
			close(started)
			<-release
			rw.WriteHeader(http.StatusOK)
		})
	}()

	<-started

	const dupWorkers = 10
	var dupWG sync.WaitGroup
	dupWG.Add(dupWorkers)
	var conflicts atomic.Int32
	for i := 0; i < dupWorkers; i++ {
		go func() {
			defer dupWG.Done()
			ran, code := p66Serve(g, "push", "concurrent-1", http.StatusOK)
			if ran {
				t.Errorf("concurrent duplicate must not execute serve")
			}
			if code == http.StatusConflict {
				conflicts.Add(1)
			}
		}()
	}
	dupWG.Wait()
	if conflicts.Load() != dupWorkers {
		t.Fatalf("conflicts = %d, want %d", conflicts.Load(), dupWorkers)
	}

	close(release)
	firstDone.Wait()

	if serveCalls.Load() != 1 {
		t.Fatalf("serveCalls = %d, want 1", serveCalls.Load())
	}
	if ran, code := p66Serve(g, "push", "concurrent-1", http.StatusOK); ran || code != http.StatusOK {
		t.Fatalf("post-completion repeat: ran=%v code=%d, want skipped with 200", ran, code)
	}
}

func TestOnceRingWraparoundAndFailedSlotReuseP66(t *testing.T) {
	g := New()

	// Fill more than two full rings while interleaving failed deliveries.
	for i := 0; i < Capacity*2+10; i++ {
		id := "id-" + strconv.Itoa(i)
		code := http.StatusOK
		if i%5 == 0 {
			code = http.StatusInternalServerError
		}
		if ran, _ := p66Serve(g, "evt", id, code); !ran {
			t.Fatalf("delivery %d must run", i)
		}
	}

	if len(g.seen) > Capacity {
		t.Fatalf("len(seen) = %d, exceeds Capacity %d", len(g.seen), Capacity)
	}

	// An entry from the very start of the run has been evicted.
	if ran, _ := p66Serve(g, "evt", "id-1", http.StatusOK); !ran {
		t.Fatal("evicted id-1 must run again after wraparound")
	}
	// A recent successful entry is still remembered.
	recent := "id-" + strconv.Itoa(Capacity*2+9)
	if ran, code := p66Serve(g, "evt", recent, http.StatusOK); ran || code != http.StatusOK {
		t.Fatalf("recent entry %q: ran=%v code=%d, want skipped with 200", recent, ran, code)
	}
}
