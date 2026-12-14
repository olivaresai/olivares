// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/store"
)

// Community links no decoy engine: the port is nil, which plants no decoy credentials and
// watches for none (edition_ports.go). A set key is a stored control (stored_controls.go).
func TestCommunityLinksNoDecoyEngine(t *testing.T) {
	if thisEdition.sessionDecoys != nil {
		t.Fatal("the community edition links a sessionDecoys port: olivares doctor and the start would read it as planting")
	}
}

// An unset key keeps every Community boot quiet about decoys.
func TestCommunityDecoyKeyUnsetIsSilent(t *testing.T) {
	cfg := store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true}
	sink := &syncBuffer{}
	eng, err := boot(context.Background(), bootConfigOn(t, cfg, slog.New(slog.NewTextHandler(sink, nil))))
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	if eng.sessionDecoys != nil {
		t.Fatalf("community binary built a decoy engine with no key: %T", eng.sessionDecoys)
	}
	if out := sink.String(); strings.Contains(out, "OLIVARES_DECOY_CREDENTIALS_CONFIG") {
		t.Fatalf("an unset key must not be named at boot, got:\n%s", out)
	}
}

// The composition root reaches the decoy seam on a real boot: the engine boots with the
// key set, and its boot log names the key and the edition.
func TestCommunityBootNamesASetDecoyKey(t *testing.T) {
	t.Setenv("OLIVARES_DECOY_CREDENTIALS_CONFIG", "/etc/olivares/decoys.json")
	cfg := store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true}
	sink := &syncBuffer{}
	eng, err := boot(context.Background(), bootConfigOn(t, cfg, slog.New(slog.NewTextHandler(sink, nil))))
	if err != nil {
		t.Fatalf("a Community boot with the key set must still boot: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	if eng.sessionDecoys != nil {
		t.Fatalf("community binary built a decoy engine: %T", eng.sessionDecoys)
	}
	out := sink.String()
	if !strings.Contains(out, "OLIVARES_DECOY_CREDENTIALS_CONFIG") || !strings.Contains(out, "edition=community") {
		t.Fatalf("boot log must name the key and edition=community, got:\n%s", out)
	}
	if !strings.Contains(out, "plants none and watches for none") {
		t.Fatalf("boot log must say that nothing is planted, got:\n%s", out)
	}
}
