// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A session route words its own faults for the person who reads them: «filesystem error»,
// «the image could not be read». What failed was dropped there, and the log held the request
// and no reason. It is on one ERROR line now, and still not in the answer. A refusal that is
// no fault of the server's logs nothing.
func TestASessionRouteThatFailsLogsWhatFailed(t *testing.T) {
	var logged bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	for name, write := range map[string]func(http.ResponseWriter, *http.Request, error){
		"session": writeRunErr, "schedule": writeScheduleError,
	} {
		t.Run(name, func(t *testing.T) {
			logged.Reset()
			rec := httptest.NewRecorder()
			write(rec, stayingRequest(), fmt.Errorf("list files: %w", mapFSErr(errors.New("readdir /srv/work: input/output error"))))
			if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), `"filesystem error"`) || strings.Contains(rec.Body.String(), "/srv/work") {
				t.Errorf("answer = %d %s, want 500 «filesystem error» and no more", rec.Code, rec.Body.String())
			}
			if lines := strings.Split(strings.TrimSpace(logged.String()), "\n"); len(lines) != 1 ||
				!strings.Contains(lines[0], "level=ERROR") || !strings.Contains(lines[0], "filesystem error: readdir /srv/work: input/output error") {
				t.Errorf("logged %q, want one ERROR line that says what failed", logged.String())
			}

			logged.Reset()
			rec = httptest.NewRecorder()
			write(rec, stayingRequest(), mapFSErr(fmt.Errorf("open notes.txt: %w", fs.ErrNotExist)))
			if rec.Code != http.StatusNotFound || logged.Len() != 0 {
				t.Errorf("a file that is not there = %d and logged %q, want 404 and nothing", rec.Code, logged.String())
			}
		})
	}
}
