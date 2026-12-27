// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"cmp"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Whose folder a session works in, as governance asks before it shows what the session asks:
// the most private of its runs' folders, and unknown whenever the server cannot say.
func TestSessionFolderOfNamesTheMostPrivateFolder(t *testing.T) {
	f := newFolderAccessFixture(t)
	canonical := sidPrefix + model.NewID().String()
	runInOwn, runInShared := model.NewID().String(), model.NewID().String()
	runs := []struct{ sid, provider, folder, run string }{
		{"sid-own", "", f.homes["noah"], runInOwn},
		{"sid-shared", "", f.shared, runInShared},
		{"sid-read-only", "", f.ro, ""},
		{"sid-directory", "", "", ""},
		{"sid-gone", "", "ws-that-is-not-registered", ""},
		{"sid-moved", "", f.shared, ""}, {"sid-moved", "", f.homes["noah"], ""},
		{"sid-half-known", "", f.shared, ""}, {"sid-half-known", "", "ws-that-is-not-registered", ""},
		{"sid-of-provider", "provider-own", f.homes["noah"], ""},
		{"sid-of-provider-shared", "provider-shared", f.shared, ""},
		// A tool that says its id is another session's canonical identity claims nothing, and one
		// that says it is another's run does not make that run's folder the organization's.
		{"sid-of-a-liar", canonical, f.shared, ""},
		{"sid-of-another-liar", runInOwn, f.shared, ""},
	}
	if err := f.st.Mutate(t.Context(), f.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		for _, r := range runs {
			rec := model.Record{
				colRunRef: cmp.Or(r.run, model.NewID().String()), colTransport: string(TransportStreamJSON), colPermissionMode: "default",
				colIsolation: string(IsolationNative), colState: stateRunning, colLastEventSeq: int64(0), colRunClaimSID: r.sid,
			}
			setIf(rec, colClaudeSessionID, r.provider)
			setIf(rec, colWorkspaceRef, r.folder)
			if _, err := repo.Create(t.Context(), rec); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for ref, want := range map[string]SessionFolderKind{
		"sid-own": SessionFolderPersonal, "sid-shared": SessionFolderRegistered, "sid-read-only": SessionFolderRegistered,
		"sid-directory": SessionFolderUnregistered, "sid-gone": SessionFolderUnknown,
		"sid-moved": SessionFolderPersonal, "sid-half-known": SessionFolderUnknown,
		"provider-own": SessionFolderPersonal, "provider-shared": SessionFolderRegistered,
		// A publication to a folder's own remote names the run it publishes (gitpublish).
		runInOwn: SessionFolderPersonal, runInShared: SessionFolderRegistered,
		canonical: SessionFolderUnknown, "sid-nobody-holds": SessionFolderUnknown, "": SessionFolderUnknown,
	} {
		if err := f.st.View(t.Context(), f.tenant, func(sc store.Scope) error {
			got, err := f.m.SessionFolderOf(t.Context(), sc, ref)
			if got != want {
				t.Errorf("folder of session %q = %d, want %d", ref, got, want)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
}
