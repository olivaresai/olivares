// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

// What the person reads when a container's folder check did not pass. Only a folder
// that was read and differs is a replaced folder, with its ledger entry; a check that could
// not be made is a refusal that says so and names the runtime.
func TestTheContainerFolderAnswersSayWhatTheCheckFound(t *testing.T) {
	replaced := &containerFolderRefusal{runErr: folderRootChanged, cause: "/workspace is not the folder the engine checked"}
	if got := containerFolderAnswer(replaced, "podman"); got != error(replaced) {
		t.Errorf("a replaced folder's answer = %v, want the refusal itself, which the ledger records", got)
	}
	if containerFolderAnswer(nil, "podman") != nil {
		t.Error("a check that passed is refused")
	}
	for name, c := range map[string]struct {
		err    error
		status int
		says   []string
	}{
		"a mount it could not read": {&containerFolderUnchecked{Cause: "/workspace cannot be read in the container (permission denied)"},
			http.StatusConflict, []string{"could not be checked in the podman container", "permission denied"}},
		"a runtime in a virtual machine": {&containerFolderUnchecked{Cause: "the container shows the engine's own directory otherwise", Runtime: true},
			http.StatusUnprocessableEntity, []string{"podman cannot have the folder checked", "Docker Desktop", "podman machine"}},
		"a container that never reported": {errNoFolderReport,
			http.StatusBadGateway, []string{"podman started the container", "did not report its folder check", "rootless Docker"}},
		"an engine off Linux": {errContainerFoldersNeedLinux,
			http.StatusUnprocessableEntity, []string{"podman on ", "virtual machine", "Docker Desktop"}},
	} {
		t.Run(name, func(t *testing.T) {
			got := containerFolderAnswer(c.err, "podman")
			var answer *runErr
			var refused *containerFolderRefusal
			if !errors.As(got, &answer) || answer.status != c.status || errors.As(got, &refused) {
				t.Fatalf("answer = %#v, want status %d and no replaced-folder verdict", got, c.status)
			}
			for _, s := range c.says {
				if !strings.Contains(answer.msg, s) {
					t.Errorf("answer %q does not say %q", answer.msg, s)
				}
			}
			if strings.Contains(answer.msg, "replaced") {
				t.Errorf("a check that could not be made is said as a replaced folder: %q", answer.msg)
			}
		})
	}
}
