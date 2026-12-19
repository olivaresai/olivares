// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mcpb

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p28Sink struct {
	obs []model.Observation
	err error
}

func (s *p28Sink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	s.obs = append(s.obs, obs)
	return nil
}

func p28BuildZipBundle(t *testing.T, manifestJSON string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	if manifestJSON != "" {
		w, err := zw.Create("manifest.json")
		if err != nil {
			t.Fatalf("zip create: %v", err)
		}
		if _, err := w.Write([]byte(manifestJSON)); err != nil {
			t.Fatalf("zip write: %v", err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func p28AppendSigBlock(zipBytes, der []byte) []byte {
	out := make([]byte, 0, len(zipBytes)+len(sigMarkerStart)+4+len(der)+len(sigMarkerEnd))
	out = append(out, zipBytes...)
	out = append(out, []byte(sigMarkerStart)...)
	var lenBuf [4]byte
	binary.LittleEndian.PutUint32(lenBuf[:], uint32(len(der)))
	out = append(out, lenBuf[:]...)
	out = append(out, der...)
	out = append(out, []byte(sigMarkerEnd)...)
	return out
}

func TestSourceOpenValidationP28(t *testing.T) {
	s := New()
	if d := s.Descriptor(); d.Name != Name || d.Type != sdk.TypeSource {
		t.Fatalf("unexpected descriptor: %+v", d)
	}

	// Missing both observation directories.
	if err := New().Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err == nil {
		t.Fatalf("expected error when neither extensions_dir nor bundles_dir is set")
	}

	// Unknown field in expected_policy.
	if err := New().Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgExtensionsDir: t.TempDir(),
		cfgExpected:      `{"allowlist_enabled":true,"unknown_key":1}`,
	}}); err == nil {
		t.Fatalf("expected error on unknown field in expected_policy")
	}

	// Empty allowed extension name.
	if err := New().Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgExtensionsDir: t.TempDir(),
		cfgExpected:      `{"allowlist_enabled":true,"allowed":[{"name":"  "}]}`,
	}}); err == nil {
		t.Fatalf("expected error on empty allowed[0].name")
	}

	// Invalid PEM trusted_roots.
	if err := New().Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgBundlesDir:   t.TempDir(),
		cfgTrustedRoots: "not a pem certificate",
	}}); err == nil {
		t.Fatalf("expected error on invalid trusted_roots PEM")
	}

	// Valid config with custom scope and default hostname fallback.
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgExtensionsDir: t.TempDir(),
		cfgScope:         "workstation-7",
	}}); err != nil {
		t.Fatalf("Open valid: %v", err)
	}
	if s.cfg.scope != "workstation-7" {
		t.Fatalf("scope = %q, want workstation-7", s.cfg.scope)
	}
	s2 := New()
	if err := s2.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgBundlesDir: t.TempDir(),
	}}); err != nil || s2.cfg.scope == "" {
		t.Fatalf("Open default scope: err=%v scope=%q", err, s2.cfg.scope)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestObserveInstalledAndBundlesP28(t *testing.T) {
	// Missing directories are benign.
	if exts, err := observeInstalled(filepath.Join(t.TempDir(), "absent")); err != nil || len(exts) != 0 {
		t.Fatalf("observeInstalled absent = (%v, %v)", exts, err)
	}
	if exts, err := observeBundles(filepath.Join(t.TempDir(), "absent"), nil); err != nil || len(exts) != 0 {
		t.Fatalf("observeBundles absent = (%v, %v)", exts, err)
	}

	// Unpacked extensions directory.
	extDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(extDir, "valid-ext"), 0o750)
	_ = os.WriteFile(filepath.Join(extDir, "valid-ext", "manifest.json"),
		[]byte(`{"manifest_version":"0.2","name":"acme-docs","version":"1.0.0","description":"Reads docs"}`), 0o600)
	_ = os.MkdirAll(filepath.Join(extDir, "broken-ext"), 0o750)
	_ = os.WriteFile(filepath.Join(extDir, "broken-ext", "manifest.json"), []byte(`{bad-json`), 0o600)
	_ = os.MkdirAll(filepath.Join(extDir, "no-manifest"), 0o750)
	_ = os.WriteFile(filepath.Join(extDir, "stray.txt"), []byte("ignore"), 0o600)

	installed, err := observeInstalled(extDir)
	if err != nil {
		t.Fatalf("observeInstalled: %v", err)
	}
	if len(installed) != 2 {
		t.Fatalf("expected 2 installed extensions, got %d", len(installed))
	}

	// Bundles directory with unsigned .mcpb, legacy .dxt with malformed sig framing, and signed unverified .mcpb.
	bunDir := t.TempDir()
	zipGood := p28BuildZipBundle(t, `{"mcpb_version":"0.3","name":"acme-search","version":"2.1.0","description":"Search tool"}`)
	_ = os.WriteFile(filepath.Join(bunDir, "search.mcpb"), zipGood, 0o600)

	zipDXT := p28BuildZipBundle(t, `{"dxt_version":"0.1","name":"legacy-tool","version":"0.9.0","description":"Legacy"}`)
	// Overrun length prefix framing.
	badFrame := append(append([]byte{}, zipDXT...), []byte(sigMarkerStart)...)
	badFrame = append(badFrame, 0xff, 0xff, 0xff, 0x7f)
	badFrame = append(badFrame, []byte(sigMarkerEnd)...)
	_ = os.WriteFile(filepath.Join(bunDir, "legacy.dxt"), badFrame, 0o600)

	signedNoRoots := p28AppendSigBlock(zipGood, []byte{0x30, 0x03, 0x01, 0x02, 0x03})
	_ = os.WriteFile(filepath.Join(bunDir, "signed.mcpb"), signedNoRoots, 0o600)
	_ = os.WriteFile(filepath.Join(bunDir, "readme.txt"), []byte("skip"), 0o600)

	bundles, err := observeBundles(bunDir, nil)
	if err != nil {
		t.Fatalf("observeBundles: %v", err)
	}
	if len(bundles) != 3 {
		t.Fatalf("expected 3 bundles, got %d", len(bundles))
	}
	byFile := map[string]observedExtension{}
	for _, b := range bundles {
		byFile[b.fileName] = b
	}
	if byFile["search.mcpb"].sig != sigAbsent || byFile["search.mcpb"].manifest.name() != "acme-search" {
		t.Fatalf("unexpected search.mcpb: %+v", byFile["search.mcpb"])
	}
	if !byFile["legacy.dxt"].legacyDXT || byFile["legacy.dxt"].sig != sigInvalid {
		t.Fatalf("unexpected legacy.dxt: %+v", byFile["legacy.dxt"])
	}
	if byFile["signed.mcpb"].sig != sigUnverified {
		t.Fatalf("expected sigUnverified when no trusted_roots configured, got %v", byFile["signed.mcpb"].sig)
	}

	// Helper checks: specVersion & ref.
	if v, k := (manifest{ManifestVersion: "0.2"}).specVersion(); v != "0.2" || k != "manifest_version" {
		t.Errorf("specVersion manifest_version = (%q, %q)", v, k)
	}
	if v, k := (manifest{MCPBVersion: "0.3"}).specVersion(); v != "0.3" || k != "mcpb_version" {
		t.Errorf("specVersion mcpb_version = (%q, %q)", v, k)
	}
	if v, k := (manifest{DXTVersion: "0.1"}).specVersion(); v != "0.1" || k != "dxt_version" {
		t.Errorf("specVersion dxt_version = (%q, %q)", v, k)
	}
	if v, k := (manifest{}).specVersion(); v != "" || k != "" {
		t.Errorf("specVersion empty = (%q, %q)", v, k)
	}
	if got := (observedExtension{dirName: "d", fileName: "f"}).ref(); got != "d" {
		t.Errorf("ref dir fallback = %q", got)
	}
	if got := (observedExtension{fileName: "f.mcpb"}).ref(); got != "f.mcpb" {
		t.Errorf("ref file fallback = %q", got)
	}
	if _, ok := extractSignatureDER([]byte(sigMarkerStart), 0); ok {
		t.Errorf("expected extractSignatureDER to reject truncated header")
	}
}

func TestSourceGatherPermittedObservedAndDriftP28(t *testing.T) {
	extDir := t.TempDir()
	bunDir := t.TempDir()

	// Installed extension matches allowlist name but wrong version.
	_ = os.MkdirAll(filepath.Join(extDir, "approved"), 0o750)
	_ = os.WriteFile(filepath.Join(extDir, "approved", "manifest.json"),
		[]byte(`{"manifest_version":"0.2","name":"approved-ext","version":"2.0.0","description":"Approved"}`), 0o600)

	// Unsigned rogue bundle not on allowlist.
	rogueZip := p28BuildZipBundle(t, `{"manifest_version":"0.2","name":"rogue-ext","version":"1.0.0","description":"Rogue"}`)
	_ = os.WriteFile(filepath.Join(bunDir, "rogue.mcpb"), rogueZip, 0o600)

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgExtensionsDir: extDir,
		cfgBundlesDir:    bunDir,
		cfgScope:         "fleet-host",
		cfgExpected:      `{"allowlist_enabled":true,"require_signed":true,"allowed":[{"name":"approved-ext","version":"1.0.0"}]}`,
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p28Sink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}

	var permittedEdges, observedEdges, driftCount int
	var driftTitles []string
	for _, obs := range sink.obs {
		switch v := obs.(type) {
		case model.EdgeObservation:
			if v.OriginKind == originManagedPolicy {
				permittedEdges++
			}
			if v.OriginKind == originWorkspace {
				observedEdges++
			}
		case model.FindingReport:
			if v.Kind == findingDrift {
				driftCount++
				driftTitles = append(driftTitles, v.Title)
			}
		}
	}
	if permittedEdges != 1 || observedEdges != 2 {
		t.Fatalf("edges permitted=%d observed=%d, want 1 and 2", permittedEdges, observedEdges)
	}
	if driftCount == 0 {
		t.Fatalf("expected drift findings for version mismatch / unlisted / unsigned, got 0")
	}
	joined := strings.Join(driftTitles, " | ")
	if !strings.Contains(strings.ToLower(joined), "version") {
		t.Fatalf("expected version drift in titles: %s", joined)
	}

	// Sink error propagation.
	if err := s.Gather(context.Background(), &p28Sink{err: errors.New("boom")}); err == nil {
		t.Fatalf("expected sink error propagation")
	}
}
