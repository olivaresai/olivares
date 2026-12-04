// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"context"
	"os"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// holdingSessions is a session reader that also holds the run's repository.
type holdingSessions struct {
	*fakeSessions
	repository string // the directory handed out held; "" answers that there is none to hold
	opened     int
}

func (s *holdingSessions) OpenRunRepository(_ context.Context, _ model.TenantID, workspace model.ID, run string) (*os.Root, error) {
	if workspace != s.workspace || run != s.run {
		return nil, store.ErrNotFound
	}
	s.opened++
	if s.repository == "" {
		return nil, nil
	}
	return os.OpenRoot(s.repository)
}

// holdingGit is a Git port that also fetches from a held repository; it records which fetch
// the module chose.
type holdingGit struct {
	*fakeGit
	held []string
}

func (g *holdingGit) FetchHeld(ctx context.Context, repo string, common *os.Root, commit string) error {
	g.held = append(g.held, repo+"|"+common.Name()+"|"+commit)
	return g.Fetch(ctx, repo, "held:"+common.Name(), commit)
}

// When the session reader holds the run's repository and the Git port can fetch from a held
// repository, a push naming a session run feeds from the handle, never from the folder's
// path. A reader with no repository to hold leaves the path fetch as it was.
func TestPushNamingASessionRunFeedsFromTheHeldRepository(t *testing.T) {
	h, s := sessionHarness(t)
	repository := t.TempDir()
	sessions := &holdingSessions{fakeSessions: s, repository: repository}
	git := &holdingGit{fakeGit: h.git}
	h.m.UseSessions(sessions)
	h.m.UseGit(git)
	r, err := h.pushSession(h.user(), "op-held", runOne)
	if err != nil || r.Intent.State != StateApplied {
		t.Fatalf("push = %+v %v, want applied", r.Intent, err)
	}
	want := "/srv/olivares/gitpublish/r1.git|" + repository + "|" + shaSession
	if len(git.held) != 1 || git.held[0] != want {
		t.Fatalf("held fetches = %v, want [%s]", git.held, want)
	}
	for _, fetch := range h.git.fetches {
		if fetch == "/srv/olivares/gitpublish/r1.git|/srv/work/run-1|"+shaSession {
			t.Fatalf("the module fetched from the folder's path although the repository was held: %v", h.git.fetches)
		}
	}
}

func TestPushNamingASessionRunWithNoRepositoryToHoldFeedsByPath(t *testing.T) {
	h, s := sessionHarness(t)
	sessions := &holdingSessions{fakeSessions: s}
	git := &holdingGit{fakeGit: h.git}
	h.m.UseSessions(sessions)
	h.m.UseGit(git)
	if r, err := h.pushSession(h.user(), "op-path", runOne); err != nil || r.Intent.State != StateApplied {
		t.Fatalf("push = %+v %v, want applied", r.Intent, err)
	}
	want := "/srv/olivares/gitpublish/r1.git|/srv/work/run-1|" + shaSession
	if sessions.opened != 1 || len(git.held) != 0 || len(h.git.fetches) != 1 || h.git.fetches[0] != want {
		t.Fatalf("opened=%d held=%v fetches=%v, want one ask, no held fetch and [%s]", sessions.opened, git.held, h.git.fetches, want)
	}
}
