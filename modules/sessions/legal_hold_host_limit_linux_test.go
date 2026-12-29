// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// hostLimitForTest is what a host without unprivileged user and mount namespaces answers a
// start in a held folder that must be bound read-only.
var hostLimitForTest = &confine.HostLimitError{Msg: "this host gives a program no user and mount namespace to bind the folder read-only (user namespaces disabled); olivares doctor names the step; the program was not started"}

// wireAnswer is what a client reads for err: the status, the error code and the message.
func wireAnswer(t *testing.T, err error) (int, string, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	writeRunErr(rec, httptest.NewRequest(http.MethodPost, "/", nil), err)
	var body struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if jerr := json.Unmarshal(rec.Body.Bytes(), &body); jerr != nil {
		t.Fatalf("answer %d is not an error body: %s", rec.Code, rec.Body.String())
	}
	return rec.Code, body.Error.Code, body.Error.Message
}

// A terminal or the console's Git that this host cannot confine as the folder needs is never a
// 500 that hides why: in a folder under a legal hold it is 423 legal_hold, saying the folder is
// held and the host cannot open it read-only, and what the host lacks; elsewhere it is 502, as
// a session launch the host refuses is. Any other error is left as it was.
func TestATerminalOrConsoleGitTheHostCannotConfineSaysWhy(t *testing.T) {
	held := []string{"/held"}
	for _, what := range []string{"terminal start", "Git"} {
		t.Run(what, func(t *testing.T) {
			lerr := fmt.Errorf("confine: %w", hostLimitForTest)

			status, code, msg := wireAnswer(t, childStartRefusal(held, what, lerr))
			if status != http.StatusLocked || code != "legal_hold" ||
				!strings.Contains(msg, "under a legal hold") || !strings.Contains(msg, "cannot open it read-only") ||
				!strings.Contains(msg, hostLimitForTest.Msg) {
				t.Fatalf("held folder: %d %s %q, want 423 legal_hold naming the hold and what the host lacks", status, code, msg)
			}
			status, _, msg = wireAnswer(t, childStartRefusal(nil, what, lerr))
			if status != http.StatusBadGateway || msg != what+" refused: "+hostLimitForTest.Msg {
				t.Fatalf("no hold: %d %q, want 502 naming what the host lacks", status, msg)
			}
			other := errors.New("some other failure")
			if got := childStartRefusal(held, what, other); got != other {
				t.Fatalf("another error became %v", got)
			}
		})
	}
}

// A session launched in a held folder that this host cannot confine read-only (missing mount
// namespaces or Landlock) is refused with 423 legal_hold naming the hold and what the host
// lacks; in a folder no hold covers it is 502 naming only what the host lacks.
func TestAnAgentLaunchTheHostCannotConfineInAHeldFolderNamesTheHold(t *testing.T) {
	for _, isHeld := range []bool{false, true} {
		t.Run(fmt.Sprintf("held=%v", isHeld), func(t *testing.T) {
			gate := &folderHolds{}
			m, _, tenant, _ := newRuntimeHarness(t,
				WithRunner(&fakeRunner{launchErr: fmt.Errorf("confine: %w", hostLimitForTest)}),
				WithCredentialSource(staticCred()), WithConfinement([]string{t.TempDir()}, false), WithHoldGate(gate))
			m.UseExecutionEnvironmentRef(testEnvRef)
			ws, err := m.createWorkspace(t.Context(), tenant, CreateWorkspaceParams{
				RootPath: t.TempDir(), MountMode: mountRW, Actor: "user:u1", ActorKind: model.ActorUser,
			})
			if err != nil {
				t.Fatal(err)
			}
			if isHeld {
				gate.hold(ws.WorkspaceRef)
			}
			_, err = createProfiledTestRun(t, m, context.Background(), tenant, CreateRunParams{
				Transport: TransportStreamJSON, Isolation: IsolationNative, WorkspaceRef: ws.WorkspaceRef,
				Actor: "user:u1", ActorKind: model.ActorUser,
			})
			if err == nil {
				t.Fatal("a launch the host refused started a session")
			}
			status, code, msg := wireAnswer(t, err)
			if isHeld {
				if status != http.StatusLocked || code != "legal_hold" || !strings.Contains(msg, "legal hold") || !strings.Contains(msg, hostLimitForTest.Msg) {
					t.Fatalf("held launch refusal = %d %s %q, want 423 legal_hold naming hold and what host lacks", status, code, msg)
				}
			} else {
				if status != http.StatusBadGateway || !strings.Contains(msg, hostLimitForTest.Msg) || strings.Contains(msg, "legal hold") {
					t.Fatalf("unheld launch refusal = %d %q, want 502 naming only what host lacks", status, msg)
				}
			}
		})
	}
}

// Shipping from a folder a legal hold keeps read-only is refused for the same cause as from
// any read-only folder: the refusal says read-only, not that the session refused.
func TestAShipRefusedByALegalHoldIsAReadOnlyRefusal(t *testing.T) {
	held := sessionGit{held: []string{"/held"}, workspace: &resolvedWorkspace{underHold: true, mountMode: mountRO}}
	if got := writeRefusalReason(held.writeRefusal("read-only")); got != gitpublish.CommitRefusedReadOnly {
		t.Fatalf("a held folder's refusal reason = %q, want %q", got, gitpublish.CommitRefusedReadOnly)
	}
}
