// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package replay

import (
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOnceStatusBoundaryAndImplicit200Coverage(t *testing.T) {
	g := New()

	// Handler that writes body without calling WriteHeader gets implicit 200 and is remembered.
	ran := false
	w := httptest.NewRecorder()
	g.Once(w, "push", "implicit-200", func(w http.ResponseWriter) {
		ran = true
		_, _ = w.Write([]byte("ok"))
	})
	if !ran || w.Code != http.StatusOK {
		t.Fatalf("implicit 200: ran=%v code=%d", ran, w.Code)
	}
	if dupRan, code := serveWith(g, "push", "implicit-200", http.StatusOK); dupRan || code != http.StatusOK {
		t.Fatalf("repeat after implicit 200: ran=%v code=%d, want false/200", dupRan, code)
	}

	// 299 (< 300) is remembered as done.
	if ran, _ := serveWith(g, "push", "status-299", 299); !ran {
		t.Fatal("first delivery for 299 must run")
	}
	if ran, code := serveWith(g, "push", "status-299", http.StatusOK); ran || code != http.StatusOK {
		t.Fatalf("repeat after 299: ran=%v code=%d, want false/200", ran, code)
	}

	// 300 (>= 300) is forgotten so retry runs.
	if ran, _ := serveWith(g, "push", "status-300", http.StatusMultipleChoices); !ran {
		t.Fatal("first delivery for 300 must run")
	}
	if ran, _ := serveWith(g, "push", "status-300", http.StatusOK); !ran {
		t.Fatal("retry after 300 must run")
	}

	// 400 (>= 300) is forgotten so retry runs.
	if ran, _ := serveWith(g, "push", "status-400", http.StatusBadRequest); !ran {
		t.Fatal("first delivery for 400 must run")
	}
	if ran, _ := serveWith(g, "push", "status-400", http.StatusOK); !ran {
		t.Fatal("retry after 400 must run")
	}
}

func TestOnceMultipleWriteHeaderUsesFirstCodeCoverage(t *testing.T) {
	g := New()

	// First WriteHeader 201 wins over a subsequent 500 -> delivery remembered.
	w1 := httptest.NewRecorder()
	g.Once(w1, "push", "multi-ok", func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusCreated)
		w.WriteHeader(http.StatusInternalServerError)
	})
	if ran, _ := serveWith(g, "push", "multi-ok", http.StatusOK); ran {
		t.Fatal("first WriteHeader 201 should have marked delivery done")
	}

	// First WriteHeader 500 wins over a subsequent 200 -> delivery forgotten.
	w2 := httptest.NewRecorder()
	g.Once(w2, "push", "multi-fail", func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusInternalServerError)
		w.WriteHeader(http.StatusOK)
	})
	if ran, _ := serveWith(g, "push", "multi-fail", http.StatusOK); !ran {
		t.Fatal("first WriteHeader 500 should have forgotten delivery")
	}
}

func TestOnceSignedEmptyEventMatchesCoverage(t *testing.T) {
	g := New()
	if ran, _ := serveWith(g, "", "signed-1", http.StatusOK); !ran {
		t.Fatal("first signed delivery must run")
	}
	if ran, code := serveWith(g, "", "signed-1", http.StatusOK); ran || code != http.StatusOK {
		t.Fatalf("repeat signed delivery: ran=%v code=%d, want false/200", ran, code)
	}
	// NUL separator prevents ("a", "b") colliding with ("", "ab").
	if ran, _ := serveWith(g, "a", "b", http.StatusOK); !ran {
		t.Fatal("first (a, b) must run")
	}
	if ran, _ := serveWith(g, "", "ab", http.StatusOK); !ran {
		t.Fatal("('', 'ab') must not collide with ('a', 'b')")
	}
}

func TestOnceFinishUnknownKeyNoOpCoverage(t *testing.T) {
	g := New()
	k := sha256.Sum256([]byte("never-claimed"))
	g.finish(k, true)
	g.finish(k, false)
	if len(g.seen) != 0 {
		t.Fatalf("finish on unknown key mutated seen: len=%d", len(g.seen))
	}
}
