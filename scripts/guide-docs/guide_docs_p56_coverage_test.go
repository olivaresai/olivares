// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSplitAndRenderRegionP56(t *testing.T) {
	id := "test-surface"
	rendered := renderRegion(id, "\nhello world\n\n")
	if !strings.HasPrefix(rendered, beginMarker(id)+"\n\nhello world\n\n") || !strings.HasSuffix(rendered, endMarker(id)) {
		t.Fatalf("unexpected renderRegion output: %q", rendered)
	}

	page := "header\n" + rendered + "\nfooter\n"
	before, after, err := splitRegion(page, "doc.md", id)
	if err != nil {
		t.Fatalf("splitRegion: %v", err)
	}
	if before != "header\n" || after != "\nfooter\n" {
		t.Errorf("before=%q after=%q", before, after)
	}
	cur, err := currentRegion(page, "doc.md", id)
	if err != nil || cur != rendered {
		t.Errorf("currentRegion = %q, err=%v; want %q", cur, err, rendered)
	}

	reordered := endMarker(id) + "\n" + beginMarker(id)
	if _, _, err := splitRegion(reordered, "doc.md", id); !isCannotLook(err) {
		t.Errorf("reordered markers: want cannotLook, got %v", err)
	}
	doubled := beginMarker(id) + beginMarker(id) + endMarker(id)
	if _, _, err := splitRegion(doubled, "doc.md", id); !isCannotLook(err) {
		t.Errorf("doubled begin marker: want cannotLook, got %v", err)
	}
	if _, _, err := splitRegion("no markers here", "doc.md", id); !isCannotLook(err) {
		t.Errorf("missing markers: want cannotLook, got %v", err)
	}
}

func TestTableColumnAndSplitRowP56(t *testing.T) {
	region := strings.Join([]string{
		"Intro paragraph",
		"| Path | Permission | Notes |",
		"| :--- | --- | ---: |",
		"| `/v1/a` | `read` | alpha \\| beta |",
		"| `/v1/b` | `write` | gamma |",
		"",
		"| OnlyTwo | Cols |",
		"|---|---|",
		"| `x` | `y` |",
	}, "\n")

	col0 := tableColumn(region, 0)
	if len(col0) != 3 || col0[0] != "`/v1/a`" || col0[1] != "`/v1/b`" || col0[2] != "`x`" {
		t.Fatalf("tableColumn(0) = %#v", col0)
	}
	col2 := tableColumn(region, 2)
	if len(col2) != 2 || col2[0] != "alpha | beta" || col2[1] != "gamma" {
		t.Fatalf("tableColumn(2) = %#v, want escaped pipe preserved", col2)
	}

	cells := splitRow(`| one | two \| still two | three |`)
	if len(cells) != 3 || strings.TrimSpace(cells[1]) != "two | still two" {
		t.Fatalf("splitRow = %#v", cells)
	}
}

func TestLoadCatalogValidAndErrorsP56(t *testing.T) {
	root := t.TempDir()
	goodRel := "good.tsv"
	goodBody := "# comment\n\n/home\tOverview screen for operators\t-\n/settings\tSystem configuration controls\tadmin\n"
	if err := os.WriteFile(filepath.Join(root, goodRel), []byte(goodBody), 0o644); err != nil {
		t.Fatal(err)
	}
	rows, err := loadCatalog(root, goodRel, 3)
	if err != nil {
		t.Fatalf("loadCatalog good: %v", err)
	}
	if len(rows) != 2 || rows["/home"].line != 3 || rows["/settings"].fields[1] != "admin" {
		t.Fatalf("unexpected catalog rows: %+v", rows)
	}

	badCases := map[string]string{
		"wrong_cols.tsv":  "a\tb\n",
		"empty_key.tsv":   "\tvalue\textra\n",
		"dup_key.tsv":     "k\ta\tb\nk\tc\td\n",
		"only_header.tsv": "# just a comment\n\n",
	}
	for name, content := range badCases {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := loadCatalog(root, name, 3); !isCannotLook(err) {
			t.Errorf("%s: want cannotLook, got %v", name, err)
		}
	}
	if _, err := loadCatalog(root, "missing.tsv", 3); !isCannotLook(err) {
		t.Errorf("missing catalog: want cannotLook, got %v", err)
	}
}

func TestUpgradeVerifyClaimsAndRenderP56(t *testing.T) {
	u := &upgradeSurface{
		Channels: []channelDecl{
			{Name: "stable", Sym: "ChannelStable"},
			{Name: "security", Sym: "ChannelSecurity"},
		},
		flags: map[string]upgradeFlag{
			"channel": {Name: "channel", Usage: "Release channel to follow"},
			"check":   {Name: "check", Usage: "Check without applying"},
		},
	}

	reg := u.region()
	if !strings.Contains(reg, "| `stable` | `release.ChannelStable` |") || !strings.Contains(reg, "| `security` | `release.ChannelSecurity` |") {
		t.Fatalf("unexpected upgrade region:\n%s", reg)
	}

	var buf bytes.Buffer
	u.print(&buf)
	if !strings.Contains(buf.String(), "channel\tstable\tChannelStable") || !strings.Contains(buf.String(), "flag\t--check\tCheck without applying") {
		t.Fatalf("unexpected upgrade print output:\n%s", buf.String())
	}

	validPage := "$ olivares upgrade --channel=stable --check\n"
	if f := u.verifyClaims(validPage); len(f) != 0 {
		t.Fatalf("validPage findings = %v, want empty", f)
	}
	if len(u.claimed) != 2 || u.claimed[0] != "channel" || u.claimed[1] != "check" {
		t.Errorf("u.claimed = %v, want [channel check]", u.claimed)
	}

	u2 := &upgradeSurface{flags: u.flags}
	if f := u2.verifyClaims("prose without any upgrade invocation\n"); len(f) != 1 || !strings.Contains(f[0], "verified nothing") {
		t.Errorf("vacuous page findings = %v", f)
	}

	u3 := &upgradeSurface{flags: u.flags}
	if f := u3.verifyClaims("olivares upgrade --nonexistent\n"); len(f) == 0 || !strings.Contains(f[0], "--nonexistent") {
		t.Errorf("unknown flag findings = %v", f)
	}
}

func TestMDCellProviderAuthAndIsTODOP56(t *testing.T) {
	if got := mdCell(" a | b\nc "); got != `a \| b c` {
		t.Errorf("mdCell = %q, want %q", got, `a \| b c`)
	}
	if got := providerAuth("bearer"); got != "Bearer token" {
		t.Errorf("providerAuth(bearer) = %q", got)
	}
	if got := providerAuth("x-api-key"); got != "`x-api-key` header" {
		t.Errorf("providerAuth(x-api-key) = %q", got)
	}
	if got := providerAuth("custom"); got != "`custom`" {
		t.Errorf("providerAuth(custom) = %q", got)
	}

	markerT := "TO" + "DO"
	markerF := "FIX" + "ME"
	for _, s := range []string{markerT, markerT + ": fill in", markerT + " later", markerF, " " + markerF + " now"} {
		if !isTODO(s) {
			t.Errorf("isTODO(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"", "Completed summary sentence", "toddler"} {
		if isTODO(s) {
			t.Errorf("isTODO(%q) = true, want false", s)
		}
	}
}
