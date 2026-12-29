// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package agenttoolsapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/toolinstall"
	"github.com/olivaresai/olivares/cmd/olivares/internal/toolinstall/toolinstalltest"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

// updateServer is a module whose Codex npm installed in a prefix of its own; npm is a
// script the test gives.
type updateServer struct {
	t       *testing.T
	m       *Module
	mc      api.ModuleContext
	st      store.Store
	prefix  string
	program string
}

func newUpdateServer(t *testing.T, npm string, options ...sessions.Option) *updateServer {
	t.Helper()
	prefix, err := filepath.EvalSymlinks(toolinstalltest.ExecCapableDir(t))
	if err != nil {
		t.Fatal(err)
	}
	m, err := New(t.Context(), toolinstall.NewEngine(toolinstall.NewCatalog(), toolinstall.EngineOptions{}), filepath.Join(t.TempDir(), "tools"), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	st := auditStore(t)
	s := &updateServer{t: t, m: m, st: st, prefix: prefix, program: filepath.Join(prefix, "bin", "codex"),
		mc: api.ModuleContext{Tenant: model.SystemTenantID, Principal: auth.Principal{Kind: auth.KindUser, Superadmin: true, AAL: auth.AAL1},
			Data: api.NewScopedData(st, model.SystemTenantID)}}
	s.write("lib/node_modules/@openai/codex/package.json", `{"name":"@openai/codex"}`, 0o644)
	s.write("lib/node_modules/@openai/codex/bin/codex.js", "#!/bin/sh\necho 'codex-cli 0.170.0'\n", 0o755)
	s.write("bin/npm", "#!/bin/sh\nset -e\nprefix="+prefix+"\n"+npm, 0o755)
	if err := os.Symlink(filepath.Join(prefix, "lib/node_modules/@openai/codex/bin/codex.js"), s.program); err != nil {
		t.Fatal(err)
	}
	m.SetSessions(sessions.New(options...))
	m.SetProgramResolver(func(driver string) string {
		if driver == "codex" {
			return s.program
		}
		return ""
	})
	return s
}

func (s *updateServer) write(path, body string, mode os.FileMode) {
	s.t.Helper()
	full := filepath.Join(s.prefix, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), mode); err != nil {
		s.t.Fatal(err)
	}
}

func (s *updateServer) state(driver string) ToolUpdate {
	s.t.Helper()
	w := httptest.NewRecorder()
	s.m.handleUpdateOwner(w, httptest.NewRequest(http.MethodGet, "/?driver="+driver, nil), s.mc)
	var state ToolUpdate
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &state) != nil {
		s.t.Fatalf("owner read = %d %s", w.Code, w.Body.String())
	}
	return state
}

func (s *updateServer) post(driver string, id model.ID) (int, Job, string) {
	s.t.Helper()
	w := httptest.NewRecorder()
	body, _ := json.Marshal(map[string]any{"driver": driver, "request_id": id})
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(body)))
	r = r.WithContext(auth.WithStepUpSource(r.Context(), func(context.Context) (string, error) { return auth.StepUpNone, nil }))
	s.m.handleUpdate(w, r, s.mc)
	var j Job
	_ = json.Unmarshal(w.Body.Bytes(), &j)
	return w.Code, j, w.Body.String()
}

func (s *updateServer) wait(id model.ID) Job {
	s.t.Helper()
	for deadline := time.Now().Add(testHangBound); ; {
		w := httptest.NewRecorder()
		s.m.job(w, withID(httptest.NewRequest(http.MethodGet, "/", nil), id), s.mc)
		var j Job
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &j) != nil {
			s.t.Fatalf("job = %d %s", w.Code, w.Body.String())
		}
		if j.State != "running" {
			return j
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("the update never ended: %+v", j)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (s *updateServer) audited() []string {
	s.t.Helper()
	var actions []string
	if err := s.st.View(s.t.Context(), model.SystemTenantID, func(sc store.Scope) error {
		return sc.Audit().Walk(s.t.Context(), 0, func(ev model.AuditEvent) error {
			if strings.HasPrefix(ev.Action, "agenttools.update.") {
				actions = append(actions, ev.Action)
			}
			return nil
		})
	}); err != nil {
		s.t.Fatal(err)
	}
	return actions
}

// npmTo replaces Codex with a release that reports version, as npm install does.
func npmTo(version string) string {
	return `echo "npm $*"
cat > "$prefix/lib/node_modules/@openai/codex/bin/codex.js" <<'TOOL'
#!/bin/sh
echo 'codex-cli ` + version + `'
TOOL
`
}

func TestAToolIsUpdatedByTheInstallerThatOwnsIt(t *testing.T) {
	s := newUpdateServer(t, npmTo("0.171.0"))
	state := s.state("codex")
	if state.Owner != "npm" || state.UpdateWith != updateWithOwner || state.Version != "0.170.0" || state.Package != "@openai/codex" || state.Pinned || state.LiveSessions != 0 ||
		!strings.HasSuffix(state.Command, "/bin/npm install -g --prefix "+s.prefix+" --no-fund --no-audit @openai/codex@latest") {
		t.Fatalf("state = %+v", state)
	}
	id := model.NewID()
	code, accepted, body := s.post("codex", id)
	if code != http.StatusAccepted || accepted.Kind != jobKindUpdate || accepted.State != "running" || accepted.FromVersion != "0.170.0" {
		t.Fatalf("update = %d %s", code, body)
	}
	j := s.wait(id)
	if j.State != "succeeded" || j.FromVersion != "0.170.0" || j.Version != "0.171.0" || j.Owner != "npm" || !strings.Contains(j.Progress, "@openai/codex@latest") || j.AuditError != "" {
		t.Fatalf("job = %+v", j)
	}
	// Updated in place: no second copy under the managed root.
	if inv, err := s.m.engine.List(t.Context(), s.m.root); err == nil && len(inv.Installed) != 0 {
		t.Fatalf("the update installed a second copy: %+v", inv.Installed)
	}
	if got := s.audited(); !slices.Contains(got, "agenttools.update.requested") || !slices.Contains(got, "agenttools.update.succeeded") {
		t.Fatalf("audit = %v", got)
	}
	// The same request again is the same job, not another run.
	if code, again, _ := s.post("codex", id); code != http.StatusAccepted || again.State != "succeeded" {
		t.Fatalf("replay = %d %+v", code, again)
	}
	// The hold ended with the job.
	release, err := s.m.sessions.HoldToolForUpdate("codex", s.program)
	if err != nil {
		t.Fatal(err)
	}
	release()
}

func TestAnUpdateThatChangesNothingFailsWithItsOutput(t *testing.T) {
	for _, tc := range []struct {
		name, npm, want, version string
	}{
		{"same version", "echo 'up to date'\n", "is still at 0.170.0", "0.170.0"},
		{"the installer failed", "echo 'npm ERR! network'\nexit 1\n", "The update failed (exit status 1). Codex is still at 0.170.0.", "0.170.0"},
		{"the tool no longer answers", "echo removed\nrm \"$prefix/bin/codex\"\n", "does not answer now", "0.170.0"},
		{"changed and failed", npmTo("0.171.0") + "exit 3\n", "now reports 0.171.0; it was at 0.170.0", "0.171.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newUpdateServer(t, tc.npm)
			id := model.NewID()
			if code, _, body := s.post("codex", id); code != http.StatusAccepted {
				t.Fatalf("update = %d %s", code, body)
			}
			j := s.wait(id)
			if j.State != "failed" || !strings.Contains(j.Error, tc.want) || j.Version != tc.version || j.Progress == "" {
				t.Fatalf("job = %+v", j)
			}
			if got := s.audited(); !slices.Contains(got, "agenttools.update.failed") {
				t.Fatalf("audit = %v", got)
			}
		})
	}
}

func TestAnUpdateIsRefusedBeforeItsInstallerRuns(t *testing.T) {
	ran := "touch \"$prefix/ran\"\n"
	refused := func(t *testing.T, s *updateServer, status int, want string) {
		t.Helper()
		code, _, body := s.post("codex", model.NewID())
		if code != status || !strings.Contains(body, want) {
			t.Fatalf("update = %d %s, want %d with %q", code, body, status, want)
		}
		s.m.wg.Wait()
		if _, err := os.Stat(filepath.Join(s.prefix, "ran")); err == nil {
			t.Fatal("the installer ran after a refusal")
		}
	}
	t.Run("the deployment pins the tool", func(t *testing.T) {
		s := newUpdateServer(t, ran, sessions.WithDriverProgram("codex", "/opt/codex"))
		if state := s.state("codex"); !state.Pinned || state.UpdateWith != updateWithNone {
			t.Fatalf("state = %+v", state)
		}
		refused(t, s, http.StatusConflict, "pins this tool's executable")
	})
	t.Run("a session or another update holds it", func(t *testing.T) {
		s := newUpdateServer(t, ran)
		release, err := s.m.sessions.HoldToolForUpdate("codex", s.program)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		refused(t, s, http.StatusConflict, "tool_in_use")
	})
	t.Run("no installer can be proven", func(t *testing.T) {
		s := newUpdateServer(t, ran)
		s.write("lib/node_modules/@openai/codex/package.json", `{"name":"other"}`, 0o644)
		if state := s.state("codex"); state.Owner != "unknown" || state.UpdateWith != updateWithNone || !strings.HasSuffix(state.Command, "/codex update") {
			t.Fatalf("state = %+v", state)
		}
		refused(t, s, http.StatusConflict, "cannot prove which installer")
	})
	t.Run("the tool does not report its version", func(t *testing.T) {
		s := newUpdateServer(t, ran)
		s.write("lib/node_modules/@openai/codex/bin/codex.js", "#!/bin/sh\nexit 1\n", 0o755)
		refused(t, s, http.StatusConflict, "does not report its version")
	})
	t.Run("an audit that cannot be kept", func(t *testing.T) {
		s := newUpdateServer(t, ran)
		s.mc.Data = nil
		refused(t, s, http.StatusServiceUnavailable, "unavailable")
	})
	t.Run("without the step-up", func(t *testing.T) {
		s := newUpdateServer(t, ran)
		w := httptest.NewRecorder()
		s.m.handleUpdate(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{}`)), s.mc)
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "step_up_required") {
			t.Fatalf("update = %d %s", w.Code, w.Body.String())
		}
	})
}

// Reading who owns a tool runs its --version only when its installer is proven and its file is
// safe, and runs nothing on a read-only server.
func TestReadingTheOwnerNeverRunsAProgramThatIsNotAdmitted(t *testing.T) {
	const tool = "lib/node_modules/@openai/codex/bin/codex.js"
	for name, tc := range map[string]struct {
		prepare func(*updateServer)
		runs    bool
		reason  string
	}{
		"a proven installer": {func(*updateServer) {}, true, ""},
		"no installer can be proven": {func(s *updateServer) {
			s.write("lib/node_modules/@openai/codex/package.json", `{"name":"other"}`, 0o644)
		}, false, "cannot prove which installer"},
		"a program anyone can rewrite": {func(s *updateServer) {
			if err := os.Chmod(filepath.Join(s.prefix, tool), 0o777); err != nil {
				s.t.Fatal(err)
			}
		}, false, "not safe to run"},
		"an updater anyone can rewrite": {func(s *updateServer) {
			if err := os.Chmod(filepath.Join(s.prefix, "bin/npm"), 0o777); err != nil {
				s.t.Fatal(err)
			}
		}, false, "not safe to run"},
		"a read-only server": {func(s *updateServer) { s.m.readOnly = true }, false, "read-only server"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newUpdateServer(t, "exit 1\n")
			marker := filepath.Join(s.prefix, "ran")
			ran := func() bool { _, err := os.Stat(marker); return err == nil }
			s.write(tool, "#!/bin/sh\ntouch "+marker+"\necho 'codex-cli 0.170.0'\n", 0o755)
			tc.prepare(s)
			state := s.state("codex")
			if ran() != tc.runs || (state.Version != "") != tc.runs || !strings.Contains(state.Reason, tc.reason) {
				t.Fatalf("GET ran the program: %t, state = %+v; want %t, with %q", ran(), state, tc.runs, tc.reason)
			}
			if tc.runs {
				return
			}
			if code, _, body := s.post("codex", model.NewID()); code/100 == 2 || ran() {
				t.Fatalf("POST = %d %s and ran the program: %t; want a refusal that runs nothing", code, body, ran())
			}
		})
	}
}

// A tool that is not here yet is installed by the verified installer, not by this route.
func TestAToolThatIsNotInstalledIsLeftToTheVerifiedInstaller(t *testing.T) {
	s := newUpdateServer(t, "exit 1\n")
	s.m.SetProgramResolver(func(string) string { return "" })
	if state := s.state("codex"); state.Installed || state.UpdateWith != updateWithInstall {
		t.Fatalf("state = %+v", state)
	}
	if code, _, body := s.post("codex", model.NewID()); code != http.StatusConflict || !strings.Contains(body, "Plan and install") {
		t.Fatalf("update = %d %s", code, body)
	}
}
