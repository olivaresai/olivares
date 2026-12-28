// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/store"
)

// Several first starts at once on one empty directory: one makes the store and the others wait
// for it and open what it made. It holds for a plain Open and for a boot's admission. The lock
// is per open description, so goroutines stand for processes.
func TestConcurrentFirstStartsMakeOneSQLiteStore(t *testing.T) {
	for name, open := range map[string]func(context.Context, store.Config) (store.Store, error){
		"open": func(ctx context.Context, cfg store.Config) (store.Store, error) {
			return Open(ctx, cfg, nil)
		},
		"boot": func(ctx context.Context, cfg store.Config) (store.Store, error) {
			adm, err := BeginLocalAdmission(ctx, cfg, filepath.Dir(cfg.DSN))
			if err != nil {
				return nil, err
			}
			defer adm.Close()
			return adm.Open(ctx, nil, CustodyObservation{}, nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			var made atomic.Int32
			cfg := store.Config{
				Engine: store.EngineSQLite, DSN: filepath.Join(t.TempDir(), "olivares.db"),
				InitializeDirectoryWriter: func() error { made.Add(1); return nil },
			}
			start := make(chan struct{})
			var wg sync.WaitGroup
			for range 4 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					st, err := open(context.Background(), cfg)
					if err != nil {
						t.Errorf("a first start beside others: %v", err)
						return
					}
					if err := st.Close(); err != nil {
						t.Errorf("close: %v", err)
					}
				}()
			}
			close(start)
			wg.Wait()
			if n := made.Load(); n != 1 {
				t.Errorf("the store was made %d times, want once", n)
			}
		})
	}
}

// An open that cannot wait any longer says that another command is setting up the directory,
// and leaves nothing in it. Once the other is done the same open makes the store, and a store
// that is there is opened by several at once.
func TestAnOpenBesideAFirstStartSaysSo(t *testing.T) {
	dir := t.TempDir()
	cfg := store.Config{Engine: store.EngineSQLite, DSN: filepath.Join(dir, "olivares.db")}
	other, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	if held, err := tryLockDir(other); err != nil || !held {
		t.Fatalf("lock %s: %v, %v", dir, held, err)
	}
	refused := func(ctx context.Context) error {
		t.Helper()
		st, err := Open(ctx, cfg, nil)
		if err == nil {
			_ = st.Close()
			t.Fatal("the store was opened while another process was making it")
		}
		if !strings.Contains(err.Error(), "another command is setting up the data directory") {
			t.Errorf("the refusal does not say why: %v", err)
		}
		if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
			t.Errorf("the refused open left %v (%v)", left, err)
		}
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := refused(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("a canceled wait = %v", err)
	}
	wait := sqliteSetupWait
	t.Cleanup(func() { sqliteSetupWait = wait })
	sqliteSetupWait = 100 * time.Millisecond
	if err := refused(context.Background()); !strings.Contains(err.Error(), "run this command again") {
		t.Errorf("the refusal does not say what to do: %v", err)
	}

	if err := other.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		st, err := Open(context.Background(), cfg, nil)
		if err != nil {
			t.Fatalf("open after the other process: %v", err)
		}
		defer func() { _ = st.Close() }()
	}
}
