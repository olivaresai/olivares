// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/store"
)

// A database an earlier version, a restore or a shared volume left open to other accounts is
// narrowed once and the store opens; one its owner may not read and write is refused.
func TestAStoreOpensWithTheModesAnInstallationHasHadAndRefusesTheOthers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "olivares.db")
	open := func() error {
		s, err := Open(context.Background(), store.Config{Engine: store.EngineSQLite, DSN: path}, nil)
		if err == nil {
			err = s.Close()
		}
		return err
	}
	if err := open(); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	saved := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(saved) })
	const narrowed = "the database was open to other accounts"
	for _, side := range []string{"", "-wal"} {
		file := path + side
		if err := os.WriteFile(path+"-wal", nil, 0o600); err != nil {
			t.Fatal(err)
		}
		for _, mode := range []os.FileMode{0o640, 0o644, 0o660, 0o664, 0o666, 0o602} {
			log.Reset()
			if err := os.Chmod(file, mode); err != nil {
				t.Fatal(err)
			}
			if err := open(); err != nil {
				t.Fatalf("%s at %04o: %v, want it to open", file, mode, err)
			}
			if info, err := os.Stat(file); err == nil && info.Mode().Perm() != 0o600 {
				t.Errorf("%s at %04o is %04o after the store opened, want 0600", file, mode, info.Mode().Perm())
			}
			// An empty WAL is gone once the schema was read, before there is anything to narrow.
			said := strings.Count(log.String(), narrowed)
			if side == "" && said != 1 {
				t.Errorf("%s at %04o: %d log lines, want one:\n%s", file, mode, said, log.String())
			}
			if err := open(); err != nil || strings.Count(log.String(), narrowed) != said {
				t.Errorf("%s at %04o: the second open: %v, want no other log line", file, mode, err)
			}
			if err := os.WriteFile(path+"-wal", nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		for _, mode := range []os.FileMode{0o466, 0o000} {
			if os.Geteuid() == 0 {
				continue // root reads and writes it
			}
			if err := os.Chmod(file, mode); err != nil {
				t.Fatal(err)
			}
			if err := open(); err == nil || !strings.Contains(err.Error(), "chmod 0600 "+file) {
				t.Errorf("%s at %04o: %v, want a refusal with its repair", file, mode, err)
			}
			if info, err := os.Stat(file); err != nil || info.Mode().Perm() != mode {
				t.Errorf("the refusal changed %s from %04o", file, mode)
			}
			if err := os.Chmod(file, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
}
