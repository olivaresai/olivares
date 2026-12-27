// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package approvalcore

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/governance"
)

// A spent approval must not hide an unspent one behind it. The governed API lists approved
// grants in pages, so the unspent grant may sit on a later page than the spent ones: the
// scan has to read on past them, through the JSON the service credential sees.
func TestFindReusableReadsPastSpentGrantsOnEarlierPages(t *testing.T) {
	base := time.Date(2026, 6, 7, 12, 0, 0, 0, time.UTC)
	tenant := model.TenantID("tenant-spent-grants")
	cred := ServiceCred{Tenant: tenant, TenantStr: tenant.String(), Token: "synthetic-proposer", ExpiresIn: 3600}
	b := NewWithCreds(map[model.TenantID]ServiceCred{tenant: cred}, func() time.Time { return base }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	subject := EncodeSubjectRef("workspace:w1", "plan-1")
	decided := model.NewTimestamp(base.Add(-time.Minute)).String()
	row := func(id string, consumed bool) string {
		return fmt.Sprintf(`{"id":%q,"subject_kind":"sessions.run","subject_ref":%q,"status":"approved","decided_at":%q,"consumed":%t}`, id, subject, decided, consumed)
	}
	b.UseHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		q := r.URL.Query()
		switch {
		case q.Get("status") == "pending":
			io.WriteString(w, `{"items":[],"has_more":false}`)
		case q.Get("status") == "approved" && q.Get("cursor") == "":
			io.WriteString(w, `{"items":[`+row("spent-1", true)+`,`+row("spent-2", true)+`],"has_more":true,"cursor":"page-2"}`)
		case q.Get("status") == "approved" && q.Get("cursor") == "page-2":
			io.WriteString(w, `{"items":[`+row("unspent-3", false)+`],"has_more":false}`)
		default:
			t.Errorf("unexpected request: %s", r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		mode Reuse
		want string
	}{
		{"a caller that may re-spend finds the first grant", ReuseApproved, "spent-1"},
		{"a caller under a fresh consumer reads past the spent ones", ReuseUnspent, "unspent-3"},
		{"a caller that reuses no approved grant finds none", ReuseNone, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ref, view, err := b.FindReusable(ctx, cred, "sessions.run.launch", "sessions.run", subject, tc.mode, Change{})
			if err != nil || ref != tc.want {
				t.Fatalf("found %q (%v), want %q", ref, err, tc.want)
			}
			if tc.want != "" && view.Consumed != (tc.want != "unspent-3") {
				t.Fatalf("view.Consumed = %v for %s", view.Consumed, tc.want)
			}
		})
	}
}

// Nor may one opened for another change: whoever may file a request can put one with the same
// subject ahead of the change's own, on an earlier page too.
func TestFindReusableReadsPastApprovalsOfAnotherChange(t *testing.T) {
	base := time.Date(2026, 6, 7, 12, 0, 0, 0, time.UTC)
	tenant := model.TenantID("tenant-other-changes")
	cred := ServiceCred{Tenant: tenant, TenantStr: tenant.String(), Token: "synthetic-proposer", ExpiresIn: 3600}
	b := NewWithCreds(map[model.TenantID]ServiceCred{tenant: cred}, func() time.Time { return base }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	subject := EncodeSubjectRef("target", "plan-1")
	change := Change{SessionRef: "osn_1", LaunchedBy: "user:ana", Class: "sensitive", Paths: []string{"billing/a.go", "billing/b.go"}}
	row := func(id, status, more string) string {
		return fmt.Sprintf(`{"id":%q,"subject_kind":"gitpublish.folder","subject_ref":%q,"status":%q,"decided_at":%q%s}`,
			id, subject, status, model.NewTimestamp(base.Add(-time.Minute)).String(), more)
	}
	others := []string{
		``, // what a request filed over the API says of its change
		`,"session_ref":"osn_1","launched_by":"user:ana"`,
		`,"session_ref":"osn_2","launched_by":"user:ana","change_class":"sensitive","change_paths":["billing/a.go","billing/b.go"]`,
		`,"session_ref":"osn_1","launched_by":"user:bea","change_class":"sensitive","change_paths":["billing/a.go","billing/b.go"]`,
		`,"session_ref":"osn_1","change_class":"sensitive","change_paths":["billing/a.go","billing/b.go"]`,
		`,"session_ref":"osn_1","launched_by":"user:ana","change_class":"code","change_paths":["billing/a.go","billing/b.go"]`,
		`,"session_ref":"osn_1","launched_by":"user:ana","change_class":"sensitive","change_paths":["billing/a.go"]`,
		`,"session_ref":"osn_1","launched_by":"user:ana","change_class":"sensitive"`,
	}
	const own = `,"session_ref":"osn_1","launched_by":"user:ana","change_class":"sensitive","change_paths":["billing/a.go","billing/b.go"]`
	for _, tc := range []struct{ name, status, last, want string }{
		{"its own waits behind them", Pending, own, "own"},
		{"its own is approved behind them", Approved, own, "own"},
		{"only others wait", Pending, others[0], ""},
		{"only others are approved", Approved, others[0], ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b.UseHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				q := r.URL.Query()
				switch {
				case q.Get("status") != tc.status:
					io.WriteString(w, `{"items":[],"has_more":false}`)
				case q.Get("cursor") == "":
					var rows []string
					for i, more := range others {
						rows = append(rows, row(fmt.Sprintf("other-%d", i), tc.status, more))
					}
					io.WriteString(w, `{"items":[`+strings.Join(rows, ",")+`],"has_more":true,"cursor":"page-2"}`)
				default:
					io.WriteString(w, `{"items":[`+row("own", tc.status, tc.last)+`],"has_more":false}`)
				}
			}))
			ref, view, err := b.FindReusable(context.Background(), cred, "gitpublish.push", "gitpublish.folder", subject, ReuseUnspent, change)
			if err != nil || ref != tc.want {
				t.Fatalf("found %q (%v), want %q", ref, err, tc.want)
			}
			if tc.want != "" && !view.answers(context.Background(), change) {
				t.Fatalf("view = %+v, want the change it was opened for", view)
			}
		})
	}
}

// An approval outside a session that names a person satisfies a request of that person alone:
// not another person's, and not one that names nobody. A session's approval names who launched
// the session, and answers its own requests alone. Break-glass asks whether anyone canceled the
// same call, so ScanForApproval still sees everyone's.
func TestFindReusableAnswersAPersonsRequestWithTheirApprovalAlone(t *testing.T) {
	base := time.Date(2026, 6, 7, 12, 0, 0, 0, time.UTC)
	tenant := model.TenantID("tenant-persons-approvals")
	cred := ServiceCred{Tenant: tenant, TenantStr: tenant.String(), Token: "synthetic-proposer", ExpiresIn: 3600}
	subject := EncodeSubjectRef("db_drop", "plan-1")
	for _, tc := range []struct {
		name, fields string // the stored approval's own fields
		person       model.ID
		change       Change
		found        bool
	}{
		{"a person finds theirs", `"launched_by":"user:ana"`, "ana", Change{}, true},
		{"a person does not find another's", `"launched_by":"user:ana"`, "ben", Change{}, false},
		{"a person does not find one that names nobody", `"consumed":false`, "ana", Change{}, false},
		{"a request that names nobody does not find a person's", `"launched_by":"user:ana"`, "", Change{}, false},
		{"a request that names nobody finds one that names nobody", `"consumed":false`, "", Change{}, true},
		{"a session's request finds the session's", `"launched_by":"user:ana","session_ref":"s1"`, "", Change{SessionRef: "s1", LaunchedBy: "user:ana"}, true},
		{"a request that names nobody does not find a session's", `"launched_by":"user:ana","session_ref":"s1"`, "", Change{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := NewWithCreds(map[model.TenantID]ServiceCred{tenant: cred}, func() time.Time { return base }, slog.New(slog.NewTextHandler(io.Discard, nil)))
			only := "" // the one status that has the approval
			b.UseHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Query().Get("status") != only {
					io.WriteString(w, `{"items":[],"has_more":false}`)
					return
				}
				fmt.Fprintf(w, `{"items":[{"id":"a1","subject_kind":"tool","subject_ref":%q,"status":%q,"decided_at":%q,%s}],"has_more":false}`,
					subject, only, model.NewTimestamp(base.Add(-time.Minute)).String(), tc.fields)
			}))
			ctx := governance.WithRequestPerson(t.Context(), tc.person)
			for _, only = range []string{Pending, Approved} {
				ref, _, err := b.FindReusable(ctx, cred, "mcp.tool.call", "tool", subject, ReuseApproved, tc.change)
				if err != nil || (ref == "a1") != tc.found {
					t.Errorf("%s: found %q (%v), want found = %v", only, ref, err, tc.found)
				}
			}
			only = Canceled
			if ref, found, _, err := b.ScanForApproval(ctx, cred, "mcp.tool.call", "tool", subject, Canceled, 0, false); err != nil || !found {
				t.Errorf("the scan of break-glass found %q, %v (%v), want the canceled approval", ref, found, err)
			}
		})
	}
}
