// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package kdf

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// derive runs one small derivation, whose result argon2's own tests publish.
func derive(ctx context.Context, rounds uint32) ([]byte, error) {
	return Argon2id(ctx, []byte("password"), []byte("somesalt"), rounds, 64, 1, 24)
}

const derived = "655ad15eac652dc59f7170a7332bf49b8469be1fdb9c28bb"

func TestNoMoreDerivationsAtOnceThanSlots(t *testing.T) {
	n := cap(slots)
	if n < 2 || n > 4 {
		t.Fatalf("%d slots, want 2 to 4", n)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	held := make([]func(), n)
	for i := range held {
		var err error
		if held[i], err = Acquire(ended); err != nil {
			t.Fatalf("slot %d of %d: %v, want a free slot taken at once", i+1, n, err)
		}
	}
	if _, err := Acquire(ended); !errors.Is(err, context.Canceled) {
		t.Fatalf("one more than the %d slots: %v, want context.Canceled", n, err)
	}
	late, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	if key, err := derive(late, 1); key != nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("deriving with every slot taken = (%x, %v), want no key and context.DeadlineExceeded", key, err)
	}

	// Whoever waits gets the slot that comes free, and gives it back.
	type result struct {
		key []byte
		err error
	}
	waited := make(chan result, 1)
	go func() {
		key, err := derive(context.Background(), 1)
		waited <- result{key, err}
	}()
	held[0]()
	if r := <-waited; r.err != nil || hex.EncodeToString(r.key) != derived {
		t.Fatalf("deriving once a slot came free = (%x, %v), want %s", r.key, r.err, derived)
	}
	for _, release := range held[1:] {
		release()
	}
	if len(slots) != 0 {
		t.Fatalf("%d slots still taken when nothing runs, want 0", len(slots))
	}
}

func TestADerivationThatPanicsGivesItsSlotBack(t *testing.T) {
	func() {
		defer func() {
			if recover() == nil {
				t.Error("zero rounds did not panic")
			}
		}()
		_, _ = derive(context.Background(), 0)
	}()
	if len(slots) != 0 {
		t.Fatalf("%d slots still taken after a panic, want 0", len(slots))
	}
}

// The slots bound the process only while every derivation takes one, so no other package of the
// repository may import argon2.
func TestNothingElseImportsArgon2(t *testing.T) {
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	var importers []string
	read := 0
	if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && (d.Name() == "node_modules" || d.Name() == "testdata" || (path != root && strings.HasPrefix(d.Name(), "."))):
			return fs.SkipDir
		case d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go"):
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		read++
		if bytes.Contains(src, []byte(`"golang.org/x/crypto/argon2"`)) {
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			importers = append(importers, filepath.ToSlash(rel))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"core/internal/kdf/kdf.go"}; !slices.Equal(importers, want) {
		t.Errorf("argon2 is imported by %q, want %q (%d files read)", importers, want, read)
	}
}
