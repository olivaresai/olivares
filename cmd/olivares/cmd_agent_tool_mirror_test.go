// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/internal/toolinstall"
	"github.com/olivaresai/olivares/modules/sessions"
)

func buildCLIMirrorTarGz(t *testing.T, name string, body []byte) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	hdr := &tar.Header{
		Name:     name,
		Mode:     0o755,
		Size:     int64(len(body)),
		Typeflag: tar.TypeReg,
	}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzw.Close(); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	sum := sha256.Sum256(data)
	return data, hex.EncodeToString(sum[:])
}

func TestAgentToolInstallUsesLocalMirrorWithoutNetwork(t *testing.T) {
	prevEngine := toolInstallEngine
	t.Cleanup(func() {
		toolInstallEngine = prevEngine
	})
	toolInstallEngine = func(context.Context) *toolinstall.Engine {
		t.Fatal("online toolInstallEngine must never be invoked when OLIVARES_TOOL_MIRROR_DIR is active")
		return nil
	}

	mirrorDir := t.TempDir()
	archiveRel := "current/codex/0.134.0/codex_0.134.0_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
	archivePath := filepath.Join(mirrorDir, filepath.FromSlash(archiveRel))
	if err := os.MkdirAll(filepath.Dir(archivePath), 0o755); err != nil {
		t.Fatal(err)
	}
	wantBin := []byte("#!/bin/sh\necho codex 0.134.0\n")
	tgz, sum := buildCLIMirrorTarGz(t, "bin/codex", wantBin)
	if err := os.WriteFile(archivePath, tgz, 0o644); err != nil {
		t.Fatal(err)
	}
	idx := sessions.ToolsIndex{
		Schema:        sessions.ToolsIndexSchema,
		SchemaVersion: 1,
		Tools: []sessions.ToolMirrorEntry{
			{
				ToolID:        "codex",
				Version:       "0.134.0",
				OS:            runtime.GOOS,
				Arch:          runtime.GOARCH,
				Path:          archiveRel,
				SHA256:        sum,
				SizeBytes:     int64(len(tgz)),
				BinaryRelPath: "bin/codex",
				LicenseSPDX:   "Apache-2.0",
			},
		},
	}
	idxBytes, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mirrorDir, sessions.ToolsIndexFilename), idxBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("OLIVARES_AIRGAP", "")
	t.Setenv(sessions.EnvToolMirrorDir, mirrorDir)

	destRoot := filepath.Join(t.TempDir(), "tools")
	root := newRootCmd()
	var stdout bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"agent", "tool", "install", "--driver", "codex", "--version", "latest", "--root", destRoot, "--yes", "-o", "json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("agent tool install from mirror failed: %v", err)
	}

	var out struct {
		Action     string                   `json:"action"`
		Source     string                   `json:"source"`
		BinaryPath string                   `json:"binary_path"`
		Entry      sessions.ToolMirrorEntry `json:"entry"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("decode install json: %v (raw=%q)", err, stdout.String())
	}
	if out.Source != "local-mirror" || out.Entry.Version != "0.134.0" {
		t.Fatalf("unexpected mirror install output: %+v", out)
	}
	gotBin, err := os.ReadFile(out.BinaryPath)
	if err != nil {
		t.Fatalf("read installed binary: %v", err)
	}
	if !bytes.Equal(gotBin, wantBin) {
		t.Fatalf("binary content mismatch: got %q, want %q", string(gotBin), string(wantBin))
	}
}

func TestAgentToolInstallFailsClosedInAirgapWhenToolMissing(t *testing.T) {
	prevEngine := toolInstallEngine
	t.Cleanup(func() {
		toolInstallEngine = prevEngine
	})
	toolInstallEngine = func(context.Context) *toolinstall.Engine {
		t.Fatal("online toolInstallEngine must never be invoked when OLIVARES_AIRGAP=1")
		return nil
	}

	mirrorDir := t.TempDir()
	idxBytes, _ := json.Marshal(sessions.ToolsIndex{
		Schema:        sessions.ToolsIndexSchema,
		SchemaVersion: 1,
		Tools:         []sessions.ToolMirrorEntry{},
	})
	if err := os.WriteFile(filepath.Join(mirrorDir, sessions.ToolsIndexFilename), idxBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("OLIVARES_AIRGAP", "1")
	t.Setenv(sessions.EnvToolMirrorDir, mirrorDir)

	root := newRootCmd()
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"agent", "tool", "install", "--driver", "opencode", "--version", "latest", "--root", filepath.Join(t.TempDir(), "tools"), "--yes"})
	err := root.Execute()
	if err == nil {
		t.Fatal("expected fail-closed error in air-gap mode when tool is absent from mirror, got nil")
	}
	if !errors.Is(err, sessions.ErrToolMirrorAirgapBlocked) {
		t.Fatalf("err = %v, want wrapped %v", err, sessions.ErrToolMirrorAirgapBlocked)
	}
}
