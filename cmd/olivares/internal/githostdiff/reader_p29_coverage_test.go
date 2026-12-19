// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package githostdiff

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/sdk"
)

type stubRosterP29 struct {
	entries []api.SourceRosterEntry
	err     error
}

func (s stubRosterP29) ListSources(context.Context) ([]api.SourceRosterEntry, error) {
	return s.entries, s.err
}

type stubResolverP29 struct {
	cfg sdk.Config
	err error
}

func (s stubResolverP29) Resolve(context.Context, sdk.Descriptor, sdk.Config) (sdk.Config, error) {
	return s.cfg, s.err
}

type stubDiffSourceP29 struct {
	desc    sdk.Descriptor
	openErr error
	readErr error
	diff    gp.ContentDiff
	closed  bool
}

func (s *stubDiffSourceP29) Descriptor() sdk.Descriptor { return s.desc }
func (s *stubDiffSourceP29) Open(context.Context, sdk.Config) error {
	return s.openErr
}
func (s *stubDiffSourceP29) Close(context.Context) error {
	s.closed = true
	return nil
}
func (s *stubDiffSourceP29) ReadContentDiff(context.Context, string, string, string) (gp.ContentDiff, error) {
	return s.diff, s.readErr
}

type stubTooLargeP29 struct{}

func (stubTooLargeP29) Error() string        { return "diff exceeds bound" }
func (stubTooLargeP29) GitHostDiffTooLarge() {}

type stubRateLimitP29 struct{}

func (stubRateLimitP29) Error() string      { return "rate limited" }
func (stubRateLimitP29) RetryAfter() string { return "60" }

func TestRunningSourceFiltersByEnabledStatusAndPluginP29(t *testing.T) {
	t.Run("roster error maps to upstream", func(t *testing.T) {
		r := New(stubRosterP29{err: errors.New("db down")}, stubResolverP29{})
		if _, err := r.runningSource(context.Background(), "gh"); !errors.Is(err, api.ErrContentDiffUpstream) {
			t.Fatalf("err = %v, want ErrContentDiffUpstream", err)
		}
	})

	entries := []api.SourceRosterEntry{
		{Name: "disabled", Kind: "github", Enabled: false, Status: runningStatus},
		{Name: "stopped", Kind: "github", Enabled: true, Status: "stopped"},
		{Name: "plugin", Kind: "github", Enabled: true, Status: runningStatus, Plugin: &api.SourcePluginInput{}},
		{Name: "ok", Kind: "github", Enabled: true, Status: runningStatus, Config: map[string]string{"org": "acme"}},
	}
	r := New(stubRosterP29{entries: entries}, stubResolverP29{})

	for _, bad := range []string{"missing", "disabled", "stopped", "plugin"} {
		if _, err := r.runningSource(context.Background(), bad); !errors.Is(err, api.ErrContentDiffUnknownRef) {
			t.Errorf("runningSource(%q) err = %v, want ErrContentDiffUnknownRef", bad, err)
		}
	}

	got, err := r.runningSource(context.Background(), "ok")
	if err != nil || got.Name != "ok" {
		t.Fatalf("runningSource(ok) = (%+v, %v)", got, err)
	}
}

func TestReadContentDiffRejectsKindMismatchUnknownHostAndNilConnP29(t *testing.T) {
	ctx := context.Background()
	qBase := api.GitHostDiffQuery{Source: "src", Host: "github", Repository: "org/repo", Base: "main", Head: "feat"}

	t.Run("kind mismatch", func(t *testing.T) {
		r := New(stubRosterP29{entries: []api.SourceRosterEntry{
			{Name: "src", Kind: "gitlab", Enabled: true, Status: runningStatus},
		}}, stubResolverP29{})
		if _, err := r.ReadContentDiff(ctx, qBase); !errors.Is(err, api.ErrContentDiffUnknownRef) {
			t.Fatalf("err = %v, want ErrContentDiffUnknownRef", err)
		}
	})

	t.Run("unsupported host kind", func(t *testing.T) {
		r := New(stubRosterP29{entries: []api.SourceRosterEntry{
			{Name: "src", Kind: "bitbucket", Enabled: true, Status: runningStatus},
		}}, stubResolverP29{})
		q := qBase
		q.Host = "bitbucket"
		if _, err := r.ReadContentDiff(ctx, q); !errors.Is(err, api.ErrContentDiffUnknownRef) {
			t.Fatalf("err = %v, want ErrContentDiffUnknownRef", err)
		}
	})

	t.Run("nil connector from newSource", func(t *testing.T) {
		r := New(stubRosterP29{entries: []api.SourceRosterEntry{
			{Name: "src", Kind: "github", Enabled: true, Status: runningStatus},
		}}, stubResolverP29{})
		r.newSource = func(gp.TargetKind) gp.DiffSource { return nil }
		if _, err := r.ReadContentDiff(ctx, qBase); !errors.Is(err, api.ErrContentDiffUnknownRef) {
			t.Fatalf("err = %v, want ErrContentDiffUnknownRef", err)
		}
	})
}

func TestOpenHandlesResolverAndOpenErrorsWithoutLeakingP29(t *testing.T) {
	ctx := context.Background()
	entry := api.SourceRosterEntry{Name: "gh", Kind: "github", Enabled: true, Status: runningStatus}

	t.Run("resolver failure", func(t *testing.T) {
		conn := &stubDiffSourceP29{}
		r := New(stubRosterP29{}, stubResolverP29{err: errors.New("vault secret backend refused")})
		err := r.open(ctx, conn, entry)
		if !errors.Is(err, api.ErrContentDiffUpstream) {
			t.Fatalf("err = %v, want ErrContentDiffUpstream", err)
		}
		if err.Error() != api.ErrContentDiffUpstream.Error() {
			t.Errorf("error leaked resolver details: %q", err.Error())
		}
	})

	t.Run("conn open failure closes connector", func(t *testing.T) {
		conn := &stubDiffSourceP29{openErr: errors.New("bad resolved token")}
		r := New(stubRosterP29{}, stubResolverP29{cfg: sdk.Config{Settings: map[string]string{"pat": "tok"}}})
		err := r.open(ctx, conn, entry)
		if !errors.Is(err, api.ErrContentDiffUpstream) {
			t.Fatalf("err = %v, want ErrContentDiffUpstream", err)
		}
		if !conn.closed {
			t.Error("conn.Close was not called after Open error")
		}
	})
}

func TestRouteErrorMapsAllErrorCategoriesP29(t *testing.T) {
	if err := routeError(fmt.Errorf("wrap: %w", gp.ErrDiffUnknownRef)); !errors.Is(err, api.ErrContentDiffUnknownRef) {
		t.Errorf("unknown ref err = %v", err)
	}
	if err := routeError(fmt.Errorf("wrap: %w", gp.ErrDiffForbidden)); !errors.Is(err, api.ErrContentDiffForbidden) {
		t.Errorf("forbidden err = %v", err)
	}

	tl := stubTooLargeP29{}
	if err := routeError(tl); err != tl {
		t.Errorf("too large err = %v, want original", err)
	}

	rl := stubRateLimitP29{}
	if err := routeError(rl); err != rl {
		t.Errorf("rate limit err = %v, want original", err)
	}

	if err := routeError(errors.New("unexpected 502")); !errors.Is(err, api.ErrContentDiffUpstream) {
		t.Errorf("other err = %v, want ErrContentDiffUpstream", err)
	}
}

func TestFromDiffPreservesEmptyAndPopulatedFilesP29(t *testing.T) {
	empty := fromDiff(gp.ContentDiff{
		Repository: "acme/empty",
		Base:       "v1",
		Head:       "v2",
		BaseCommit: "aaa",
		HeadCommit: "bbb",
		HeadTree:   "ccc",
	})
	if empty.Files == nil || len(empty.Files) != 0 {
		t.Fatalf("empty.Files = %#v, want non-nil empty slice", empty.Files)
	}
	if empty.Repository != "acme/empty" || empty.HeadTree != "ccc" {
		t.Fatalf("empty metadata = %+v", empty)
	}

	populated := fromDiff(gp.ContentDiff{
		Repository: "acme/app",
		Base:       "main",
		Head:       "topic",
		Truncated:  true,
		Files: []gp.DiffFile{
			{Path: "b.go", PreviousPath: "a.go", Status: "renamed", Binary: false, Truncated: true, Hunks: []string{"@@ -1 +1 @@"}},
		},
	})
	wantFiles := []api.GitHostDiffFile{
		{Path: "b.go", PreviousPath: "a.go", Status: "renamed", Binary: false, Truncated: true, Hunks: []string{"@@ -1 +1 @@"}},
	}
	if !populated.Truncated || !reflect.DeepEqual(populated.Files, wantFiles) {
		t.Fatalf("populated = %+v", populated)
	}
}
