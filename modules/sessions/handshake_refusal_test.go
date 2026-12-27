// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"log/slog"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every refusal of a start or a resume by its tool writes one log line with the session and
// the handshake's own error: every driver_* failure reason is set through endHandshake, the
// only place that logs it.
func TestEveryDriverRefusalIsLoggedWithItsCause(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	reason := regexp.MustCompile(`^"driver_[a-z_]+_(refused|failed)"$`)
	fset := token.NewFileSet()
	seen := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		// Literals passed to endHandshake are logged there.
		logged := map[*ast.BasicLit]bool{}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "endHandshake" && len(call.Args) == 3 {
				if lit, ok := call.Args[2].(*ast.BasicLit); ok {
					logged[lit] = true
				}
			}
			return true
		})
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING || !reason.MatchString(lit.Value) {
				return true
			}
			seen++
			if !logged[lit] {
				t.Errorf("%s: the refusal %s is set without endHandshake, so its cause reaches no log line", fset.Position(lit.Pos()), lit.Value)
			}
			return true
		})
	}
	if seen < 2 {
		t.Fatalf("found %d driver refusal reasons; the census reads nothing", seen)
	}
	// endHandshake itself logs.
	src, err := parser.ParseFile(fset, "runtime.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	logs := false
	for _, d := range src.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "endHandshake" {
			continue
		}
		ast.Inspect(fn, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "warnf" {
					logs = true
				}
			}
			return true
		})
	}
	if !logs {
		t.Fatal("endHandshake writes no log line")
	}
}

// The handshake's own error reaches the log line, masked of what the launch handed the tool;
// a person reads what to do.
func TestARefusedHandshakeLogsItsCauseAndTellsThePersonWhatToDo(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		m, _, _, _ := newRuntimeHarness(t)
		var buf lockedBuffer
		m.log = slog.New(slog.NewTextHandler(&buf, nil))
		lr := &liveRun{runRef: "r-log", finalizedCh: make(chan struct{})}
		err := m.endHandshake(lr, errors.New("acp: session/new: database migration failed: duplicate column name"), "driver_resume_refused")
		var re *runErr
		if !errors.As(err, &re) || re.status != http.StatusBadGateway || !strings.Contains(re.msg, "start it again") {
			t.Fatalf("the person reads %v", err)
		}
		joined := buf.String()
		if !strings.Contains(joined, "r-log") || !strings.Contains(joined, "duplicate column name") || !strings.Contains(joined, "driver_resume_refused") {
			t.Fatalf("the log line lacks the session, the code or the cause: %s", joined)
		}
		_, err = func() (struct{}, error) {
			return struct{}{}, m.endHandshake(lr, context.DeadlineExceeded, "driver_handshake_failed")
		}()
		if !errors.As(err, &re) || re.status != http.StatusGatewayTimeout {
			t.Fatalf("a handshake past its budget answers %v", err)
		}
	})
}

// A refusal a driver worded keeps the tool's own error behind it: the log line names it, the
// person reads the refusal alone. Before, the resume's error (OpenCode's answer to
// session/resume) was dropped and the log said only cause=unavailable.
func TestADriverRefusalLogsTheToolsOwnError(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		m, _, _, _ := newRuntimeHarness(t)
		lr := &liveRun{runRef: "r-resume", finalizedCh: make(chan struct{})}
		refusal := &runErr{http.StatusConflict, "the provider could not resume the stored conversation for this session; refusing to start a different one"}
		for _, herr := range []error{
			refusalWithCause(refusal, errors.New("acp: session/resume: SQLiteError: database is locked")),
			acpHandshakeErr("session/new", errors.New("acp: session/new: SQLiteError: database is locked")),
			codexHandshakeErr("thread/start", errors.New("codex: thread/start: database is locked")),
		} {
			buf := &lockedBuffer{}
			m.log = slog.New(slog.NewTextHandler(buf, nil))
			err := m.endHandshake(lr, herr, "driver_resume_refused")
			var re *runErr
			if !errors.As(err, &re) || strings.Contains(err.Error(), "database is locked") {
				t.Fatalf("the person reads %q", err)
			}
			if !strings.Contains(buf.String(), "database is locked") {
				t.Fatalf("the log line lacks the tool's own error: %s", buf.String())
			}
		}
	})
}

// An ACP tool answers a failure of its own with the message «Internal error» and says what
// failed in the error's data. The log line kept the message alone, so nobody could read why a
// session did not start (Antigravity 1.5.0, whose answer this is).
func TestARefusedHandshakeLogsTheReasonInTheErrorsData(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		m, _, _, _ := newRuntimeHarness(t)
		lr := &liveRun{runRef: "r-data", finalizedCh: make(chan struct{})}
		for name, tc := range map[string]struct{ data, want string }{
			"details":    {`{"details":"Could not find default localharness binary."}`, "Internal error: Could not find default localharness binary."},
			"reason":     {`{"reason":"no license","code":7}`, "Internal error: no license"},
			"a text":     {`"the store is locked"`, "Internal error: the store is locked"},
			"a secret":   {`{"details":"refused with Bearer sk-live-abcdef0123456789"}`, "Internal error: refused with"},
			"no reason":  {`{"code":7}`, "Internal error"},
			"no data":    {``, "Internal error"},
			"not a text": {`{"details":["a"]}`, "Internal error"},
		} {
			buf := &lockedBuffer{}
			m.log = slog.New(slog.NewTextHandler(buf, nil))
			err := m.endHandshake(lr, acpHandshakeErr("session/new", &rpcError{Code: -32603, Message: "Internal error", Data: json.RawMessage(tc.data)}), "driver_handshake_failed")
			if err == nil || strings.Contains(err.Error(), "Internal error") {
				t.Errorf("%s: the person reads %v", name, err)
			}
			if !strings.Contains(buf.String(), tc.want) || strings.Contains(buf.String(), "sk-live-abcdef0123456789") {
				t.Errorf("%s: the log line is %s, want %q in it", name, buf.String(), tc.want)
			}
		}
	})
}
