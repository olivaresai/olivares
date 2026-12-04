// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestQuickstartVerboseSurvivesFullLogFile(t *testing.T) {
	full, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
	if os.IsNotExist(err) {
		t.Skip("/dev/full is unavailable on this platform")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer full.Close()
	var terminal bytes.Buffer
	writer := &engineLogBuffer{console: &terminal}
	if err := writer.flushTo(full); err != nil {
		t.Fatal(err)
	}
	log := slog.New(engineLogHandler(writer, slog.LevelInfo))
	log.Error("diagnostic after log filesystem filled")
	if !strings.Contains(terminal.String(), "diagnostic after log filesystem filled") {
		t.Fatal("full log file suppressed verbose terminal diagnostics")
	}
}

// Measured 2026-09-18: ONE first hour produced TWO log formats from one
// binary — Go's default handler without --quiet and a TextHandler with it — and the
// same line carried a LOCAL timestamp with no zone beside UTC values.

// oneLogLine renders a line through the engine's handler.
func oneLogLine(t *testing.T, level slog.Level, emit func(*slog.Logger)) string {
	t.Helper()
	var buf bytes.Buffer
	emit(slog.New(engineLogHandler(&buf, level)))
	return buf.String()
}

func TestTheEngineLogHasOneFormatWithAUTCTimestamp(t *testing.T) {
	t.Parallel()

	// The shape, and the zone. `time=<RFC3339 with Z>` is the whole assertion: a
	// local prefix with no zone is what sat beside UTC values in the same line.
	utc := regexp.MustCompile(`^time=\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?Z level=`)
	for _, tc := range []struct {
		name  string
		level slog.Level
		emit  func(*slog.Logger)
	}{
		{"info", slog.LevelInfo, func(l *slog.Logger) { l.Info("boot: a posture", "key", "value") }},
		{"warn", slog.LevelWarn, func(l *slog.Logger) { l.Warn("boot: a warning") }},
		{"error", slog.LevelError, func(l *slog.Logger) { l.Error("boot: a failure") }},
	} {
		line := oneLogLine(t, tc.level, tc.emit)
		if !utc.MatchString(line) {
			t.Fatalf("%s line is not the one format with a UTC timestamp: %q", tc.name, line)
		}
		if strings.Contains(line, "+0") || strings.Contains(line, "+1") {
			t.Fatalf("%s line carries a local zone offset: %q", tc.name, line)
		}
	}

	// And the QUIET form is the same format at another level, not another format.
	quiet := oneLogLine(t, slog.LevelError, func(l *slog.Logger) {
		l.Info("boot: held back")
		l.Error("boot: the only line --quiet shows")
	})
	if strings.Contains(quiet, "held back") {
		t.Fatalf("--quiet's level did not hold back an INFO line: %q", quiet)
	}
	if !utc.MatchString(quiet) {
		t.Fatalf("--quiet changed the FORMAT, which is the defect: %q", quiet)
	}
}

func TestEngineLogLevelHonoursTheDocumentedVariable(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		raw   string
		want  slog.Level
		quiet bool
	}{
		{"", slog.LevelInfo, false},
		{"debug", slog.LevelDebug, false},
		{"info", slog.LevelInfo, false},
		{"WARN", slog.LevelWarn, false},
		{"error", slog.LevelError, false},
		{"nonsense", slog.LevelInfo, false},
		// --quiet is a per-invocation instruction and wins over the deployment-wide
		// variable, which is the only order that makes the flag mean what it says.
		{"debug", slog.LevelError, true},
	} {
		got, source := engineLogLevel(func(string) string { return tc.raw }, tc.quiet)
		if got != tc.want {
			t.Fatalf("OLIVARES_LOG_LEVEL=%q quiet=%v -> %v, want %v", tc.raw, tc.quiet, got, tc.want)
		}
		if tc.quiet && source != "--quiet" {
			t.Fatalf("the source of a quiet level reads as %q", source)
		}
	}
}
