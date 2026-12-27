// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package kdf runs the engine's argon2id derivations a few at a time.
//
// One derivation holds its whole memory cost, 64 MiB at the engine's settings, from its start
// to its end. How many run at once is therefore what bounds the memory that password checks and
// backup passphrases take, and that number must not follow the number of requests. Every
// derivation of the process goes through here; nothing else imports argon2.
package kdf

import (
	"context"
	"runtime"

	"golang.org/x/crypto/argon2"
)

// Argon2Version is the version of Argon2 that Argon2id computes, as an encoded hash names it.
const Argon2Version = argon2.Version

// slots holds one token per derivation in progress in this process: four at most, fewer where
// the process has fewer CPUs, since more at once would only make each one slower, and never
// under two.
var slots = make(chan struct{}, min(max(2, runtime.GOMAXPROCS(0)), 4))

// Acquire takes a slot and returns the func that gives it back, to be called once. A free slot
// is taken at once. Without one it waits until ctx ends, and returns ctx.Err().
func Acquire(ctx context.Context) (release func(), err error) {
	select {
	case slots <- struct{}{}:
	default:
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return func() { <-slots }, nil
}

// Argon2id is argon2.IDKey in a slot. An error is Acquire's, and then nothing was derived. The
// caller holds nothing a derivation in progress could need, so waiting here cannot deadlock.
func Argon2id(ctx context.Context, password, salt []byte, time, memory uint32, threads uint8, keyLen uint32) ([]byte, error) {
	release, err := Acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	return argon2.IDKey(password, salt, time, memory, threads, keyLen), nil
}
