// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package tak

import (
	"encoding/xml"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestCoTParseDecimalValidationP49(t *testing.T) {
	valid := []struct {
		in   string
		want float64
	}{
		{"0", 0},
		{"42", 42},
		{"-12.5", -12.5},
		{"+90.0", 90},
		{"  .25 ", 0.25},
		{"10.", 10},
	}
	for _, tc := range valid {
		got, err := parseDecimal(tc.in)
		if err != nil {
			t.Fatalf("parseDecimal(%q) unexpected error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("parseDecimal(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}

	invalid := []string{
		"",
		"   ",
		"+",
		"-",
		".",
		"-.",
		"1.2.3",
		"NaN",
		"Inf",
		"-Inf",
		"1_000",
		"0x1p-2",
		"1e5",
		"abc",
	}
	for _, in := range invalid {
		if _, err := parseDecimal(in); !errors.Is(err, ErrBadValue) {
			t.Fatalf("parseDecimal(%q) err = %v, want ErrBadValue", in, err)
		}
	}
}

func TestCoTParseTimeAndSafeTokenP49(t *testing.T) {
	ts, err := parseCoTTime("time", " 2026-05-01T12:30:00+02:00 ")
	if err != nil {
		t.Fatalf("parseCoTTime valid offset unexpected error: %v", err)
	}
	want := time.Date(2026, 5, 1, 10, 30, 0, 0, time.UTC)
	if !ts.Equal(want) || ts.Location() != time.UTC {
		t.Fatalf("parseCoTTime = %v (%v), want %v (UTC)", ts, ts.Location(), want)
	}

	badTimes := []string{
		"",
		"   ",
		"2026-05-01T12:30:00",
		"not-a-time",
		"0001-01-01T00:00:00Z",
	}
	for _, in := range badTimes {
		if _, err := parseCoTTime("start", in); !errors.Is(err, ErrBadValue) {
			t.Fatalf("parseCoTTime(%q) err = %v, want ErrBadValue", in, err)
		}
	}

	tok, err := safeToken("  unit-alpha-1  ", 16, "uid")
	if err != nil || tok != "unit-alpha-1" {
		t.Fatalf("safeToken valid = (%q, %v), want (unit-alpha-1, nil)", tok, err)
	}
	if _, err := safeToken("   ", 16, "uid"); !errors.Is(err, ErrBadValue) {
		t.Fatalf("safeToken blank err = %v, want ErrBadValue", err)
	}
	if _, err := safeToken(strings.Repeat("a", 17), 16, "uid"); !errors.Is(err, ErrBadValue) {
		t.Fatalf("safeToken over-limit err = %v, want ErrBadValue", err)
	}
	if _, err := safeToken("bad\nline", 16, "uid"); !errors.Is(err, ErrBadValue) {
		t.Fatalf("safeToken newline err = %v, want ErrBadValue", err)
	}
	if _, err := safeToken("bad\x7fdel", 16, "uid"); !errors.Is(err, ErrBadValue) {
		t.Fatalf("safeToken DEL err = %v, want ErrBadValue", err)
	}
}

func TestCoTTypeAndEventHelpersP49(t *testing.T) {
	for _, good := range []string{"a-f-G-U-C", "b-m-p-s-p-i", "a-h-G_1.2"} {
		if !validCoTType(good) {
			t.Fatalf("validCoTType(%q) = false, want true", good)
		}
	}
	for _, bad := range []string{"", "-a-f", "a-f-", "a--f", "a-f/G", "a-f G"} {
		if validCoTType(bad) {
			t.Fatalf("validCoTType(%q) = true, want false", bad)
		}
	}

	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	ev := Event{
		Type:  "a-h-G-E-V",
		Start: now,
		Stale: now.Add(-time.Minute),
		Point: Point{CE: UnboundedError, LE: 10.0},
	}
	if !ev.IsDropTrack() {
		t.Fatalf("expected IsDropTrack true when stale < start")
	}
	if !ev.IsStaleAt(now) {
		t.Fatalf("expected IsStaleAt true when now > stale")
	}
	if ev.IsStaleAt(now.Add(-2 * time.Minute)) {
		t.Fatalf("expected IsStaleAt false before stale")
	}
	if got := ev.Affiliation(); got != "h" {
		t.Fatalf("Affiliation() = %q, want h", got)
	}
	if atoms := ev.TypeAtoms(); len(atoms) != 5 || atoms[0] != "a" || atoms[4] != "V" {
		t.Fatalf("TypeAtoms() = %v, want 5 atoms", atoms)
	}
	if !ev.Point.CEUnbounded() || ev.Point.LEUnbounded() {
		t.Fatalf("unexpected unbounded flags: CE=%v LE=%v", ev.Point.CEUnbounded(), ev.Point.LEUnbounded())
	}

	empty := Event{Type: ""}
	if empty.TypeAtoms() != nil || empty.Affiliation() != "" {
		t.Fatalf("empty Event TypeAtoms/Affiliation should be empty")
	}
	nonAtom := Event{Type: "b-m-p"}
	if nonAtom.Affiliation() != "" {
		t.Fatalf("non-atom Affiliation() = %q, want empty", nonAtom.Affiliation())
	}

	raw := []byte("<detail>abc</detail>")
	if got := detailSpan(raw, -1, 5); got != nil {
		t.Fatalf("detailSpan negative start = %q, want nil", got)
	}
	if got := detailSpan(raw, 5, 3); got != nil {
		t.Fatalf("detailSpan inverted bounds = %q, want nil", got)
	}
	if got := detailSpan(raw, 0, int64(len(raw)+1)); got != nil {
		t.Fatalf("detailSpan past end = %q, want nil", got)
	}
	if got := string(detailSpan(raw, 8, 11)); got != "abc" {
		t.Fatalf("detailSpan valid = %q, want abc", got)
	}
}

func TestCoTParsePointAttrsAndLimitsP49(t *testing.T) {
	mkAttrsP49 := func(pairs ...[2]string) []xml.Attr {
		out := make([]xml.Attr, 0, len(pairs))
		for _, p := range pairs {
			out = append(out, xml.Attr{Name: xml.Name{Local: p[0]}, Value: p[1]})
		}
		return out
	}

	pt, err := parsePointAttrs(mkAttrsP49(
		[2]string{"lat", "38.8977"},
		[2]string{"lon", "-77.0365"},
		[2]string{"hae", "15.5"},
		[2]string{"ce", "5.0"},
		[2]string{"le", "10.0"},
	))
	if err != nil {
		t.Fatalf("parsePointAttrs valid unexpected error: %v", err)
	}
	if pt.Lat != 38.8977 || pt.Lon != -77.0365 || pt.HAE != 15.5 || pt.CE != 5.0 || pt.LE != 10.0 {
		t.Fatalf("parsePointAttrs = %+v", pt)
	}

	if _, err := parsePointAttrs(mkAttrsP49([2]string{"xmlns", "urn:x"})); !errors.Is(err, ErrNamespaced) {
		t.Fatalf("xmlns err = %v, want ErrNamespaced", err)
	}
	if _, err := parsePointAttrs(mkAttrsP49([2]string{"extra", "1"})); !errors.Is(err, ErrUnknownAttr) {
		t.Fatalf("unknown attr err = %v, want ErrUnknownAttr", err)
	}
	if _, err := parsePointAttrs(mkAttrsP49([2]string{"lat", "1"}, [2]string{"lat", "2"})); !errors.Is(err, ErrBadValue) {
		t.Fatalf("duplicate attr err = %v, want ErrBadValue", err)
	}
	if _, err := parsePointAttrs(mkAttrsP49([2]string{"lat", "1"})); !errors.Is(err, ErrMissingAttr) {
		t.Fatalf("missing attr err = %v, want ErrMissingAttr", err)
	}
	if _, err := parsePointAttrs(mkAttrsP49(
		[2]string{"lat", "91"}, [2]string{"lon", "0"}, [2]string{"hae", "0"}, [2]string{"ce", "0"}, [2]string{"le", "0"},
	)); !errors.Is(err, ErrBadValue) {
		t.Fatalf("lat out of range err = %v, want ErrBadValue", err)
	}
	if _, err := parsePointAttrs(mkAttrsP49(
		[2]string{"lat", "0"}, [2]string{"lon", "-181"}, [2]string{"hae", "0"}, [2]string{"ce", "0"}, [2]string{"le", "0"},
	)); !errors.Is(err, ErrBadValue) {
		t.Fatalf("lon out of range err = %v, want ErrBadValue", err)
	}
	if _, err := parsePointAttrs(mkAttrsP49(
		[2]string{"lat", "0"}, [2]string{"lon", "0"}, [2]string{"hae", "0"}, [2]string{"ce", "-1"}, [2]string{"le", "0"},
	)); !errors.Is(err, ErrBadValue) {
		t.Fatalf("negative ce err = %v, want ErrBadValue", err)
	}

	def := (Limits{}).withDefaults()
	if def.MaxEventBytes != DefaultMaxEventBytes || def.MaxDetailBytes != DefaultMaxDetailBytes {
		t.Fatalf("default limits = %+v", def)
	}
	clamped := (Limits{MaxEventBytes: 1024, MaxDetailBytes: 4096}).withDefaults()
	if clamped.MaxDetailBytes != 1024 {
		t.Fatalf("clamped detail limit = %d, want 1024", clamped.MaxDetailBytes)
	}
}
