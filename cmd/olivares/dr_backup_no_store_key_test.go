// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A backup with no store key in effect cannot open the values the store holds, so it cannot
// mask the tools' homes. It does not refuse outright, which would leave the server with no
// copy to recover from: it carries everything else, leaves every tool home out, named in the
// manifest with the reason and the step that brings them in, says that line, and records it in
// its ledger entry. A store that holds no value has nothing to mask: the homes go in as usual.
func TestABackupWithNoStoreKeyLeavesTheToolHomesOutAndSaysHowToBringThemIn(t *testing.T) {
	t.Run("the store holds values", func(t *testing.T) {
		e := newRotateEstate(t, false)
		if err := os.Remove(filepath.Join(e.dir, rotateStoreKeyFileName)); err != nil {
			t.Fatal(err)
		}
		t.Setenv(secretStoreKeyEnv, "")
		writeToolHomeFile(t, e.dir)
		for _, tree := range drDataTrees {
			writeDataTreeFile(t, e.dir, tree)
		}
		pf := l3Passphrase(t)
		bundle := filepath.Join(t.TempDir(), "no-key.drbundle")
		out, err := runDR(t, "backup", "--data-dir", e.dir, "--out", bundle, "--passphrase-file", pf)
		if err != nil {
			t.Fatalf("a backup with no store key in effect is refused: %v\n%s", err, out)
		}
		const step = "make the store key available"
		if !strings.Contains(out, step) {
			t.Fatalf("the backup does not say the data trees are left out and how to bring them in:\n%s", out)
		}
		raw, err := runDR(t, "inspect", "--in", bundle)
		if err != nil {
			t.Fatal(err)
		}
		var m struct {
			Trees       []struct{ ID, Kind, Name string }     `json:"trees"`
			NotIncluded []struct{ Kind, Name, Reason string } `json:"not_included"`
			Masking     *struct {
				DataTreesLeftOut []string `json:"data_trees_left_out"`
			} `json:"masking"`
		}
		if err := json.Unmarshal([]byte(raw[strings.Index(raw, "{"):]), &m); err != nil {
			t.Fatalf("the manifest: %v\n%s", err, raw)
		}
		// No data tree is proven unable to hold a stored value: every one is left out, named
		// with the step; the store and every other part go in.
		for _, tree := range m.Trees {
			if tree.Kind == "data" {
				t.Errorf("the bundle carries the data tree %s it could not mask", tree.Name)
			}
		}
		reasons := map[string]string{}
		for _, n := range m.NotIncluded {
			if n.Kind == "data" {
				reasons[n.Name] = n.Reason
			}
		}
		for _, tree := range drDataTrees {
			if !strings.Contains(reasons[tree], step) {
				t.Errorf("the manifest does not name %s as left out with the step: %q", tree, reasons[tree])
			}
		}
		for _, step := range []string{"activate the license again after restore", "enter each add-on's configuration again"} {
			if !strings.Contains(reasons[drActivationConfigTree], step) {
				t.Errorf("the activation tree's reason does not name the restore step %q: %q", step, reasons[drActivationConfigTree])
			}
		}
		want := slices.Sorted(slices.Values(drDataTrees))
		if m.Masking == nil || !slices.Equal(m.Masking.DataTreesLeftOut, want) {
			t.Errorf("the manifest's masking does not list the data trees left out: %+v, want %v", m.Masking, want)
		}
		dst := filepath.Join(t.TempDir(), "restored")
		if out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf); err != nil {
			t.Fatalf("the bundle without its data trees does not restore the store: %v\n%s", err, out)
		}
		entries := drBackupCreatedEntries(t, e.dir)
		if len(entries) != 1 || fmt.Sprint(entries[0]["data_trees_left_out"]) != fmt.Sprint(want) || entries[0]["tool_homes_left_out"] != nil {
			t.Fatalf("the backup's ledger entry = %v, want data_trees_left_out %v", entries, want)
		}
	})
	t.Run("the store holds no value", func(t *testing.T) {
		src := t.TempDir()
		seedDataDir(t, src)
		if err := os.Remove(filepath.Join(src, secretStoreKeyFile)); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		t.Setenv(secretStoreKeyEnv, "")
		writeToolHomeFile(t, src)
		for _, tree := range drDataTrees {
			writeDataTreeFile(t, src, tree)
		}
		pf := l3Passphrase(t)
		bundle := filepath.Join(t.TempDir(), "empty.drbundle")
		if out, err := runDR(t, "backup", "--data-dir", src, "--out", bundle, "--passphrase-file", pf); err != nil {
			t.Fatalf("backup: %v\n%s", err, out)
		}
		manifest, err := runDR(t, "inspect", "--in", bundle)
		if err != nil {
			t.Fatal(err)
		}
		for _, tree := range drDataTrees {
			if !strings.Contains(manifest, `"id": "data-`+tree+`"`) {
				t.Errorf("a store with nothing to mask does not carry the data tree %s:\n%s", tree, manifest)
			}
		}
	})
}

// writeToolHomeFile puts a file in a tool's home under dir.
func writeToolHomeFile(t *testing.T, dir string) {
	t.Helper()
	home := filepath.Join(dir, "profile-homes", "p1", "claude", ".claude")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "settings.json"), []byte(`{"theme":"dark"}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

// writeDataTreeFile puts a file in the data tree named tree under dir. In tools.jobs it is a
// temporary write the journal keeps as evidence: the server refuses at its start a journal
// record whose name is not a job's.
func writeDataTreeFile(t *testing.T, dir, tree string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, tree), 0o700); err != nil {
		t.Fatal(err)
	}
	name := "kept.json"
	if tree == "tools.jobs" {
		name = "kept.tmp"
	}
	if err := os.WriteFile(filepath.Join(dir, tree, name), []byte(`{"kept":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
}
