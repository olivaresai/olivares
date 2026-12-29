// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"google.golang.org/grpc/status"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/store"
)

// An answer below 500 carries a message the code chose, never the error's whole text.
// A handler wraps a public sentinel over whatever failed under it: a store's
// statement, the key custody. Until this test, writeError answered err.Error() for every
// such code, so the cause reached the caller with the sentinel.

// The internal causes these tests wrap: what a store and the key custody say, with the
// marks a client must never read.
var (
	errInternalStoreCause   = errors.New(`sqlstore: insert secret_entries: UNIQUE constraint failed: secret_entries.name (postgres://olivares@db.internal:5432/olivares)`)
	errInternalCustodyCause = errors.New(`custody: the directory key could not be opened: open /var/lib/olivares/keys/directory.key: permission denied`)
)

var internalCauseMarks = []string{"sqlstore", "UNIQUE constraint", "db.internal", "custody", "directory key", "/var/lib/olivares"}

func internalCauseIn(msg string) (string, bool) {
	for _, mark := range internalCauseMarks {
		if strings.Contains(msg, mark) {
			return mark, true
		}
	}
	return "", false
}

// overInternalCause is a sentinel the three ways a handler puts it over a cause.
func overInternalCause(sentinel error) map[string]error {
	return map[string]error{
		"store cause wrapped with %w":  fmt.Errorf("%w: %w", sentinel, errInternalStoreCause),
		"custody cause joined":         errors.Join(sentinel, errInternalCustodyCause),
		"custody cause first, wrapped": fmt.Errorf("revoke: %w", errors.Join(errInternalCustodyCause, sentinel)),
	}
}

func restAnswer(t *testing.T, s *Server, r *http.Request, err error) (int, string, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	s.writeError(rec, r, err)
	code, msg := decodeErrorBody(t, rec)
	return rec.Code, code, msg
}

func grpcMessage(ctx context.Context, err error) string {
	return status.Convert(grpcErrorFor(ctx, err)).Message()
}

// The issue's case: a 4xx whose error wraps a store or a custody cause, by %w and by
// errors.Join, under a public sentinel. The code and the status stay; the message is the
// sentinel's own text; the cause goes to the server log at DEBUG, and nowhere else.
func TestRefusalBelow500DoesNotCarryItsStoreOrCustodyCause(t *testing.T) {
	cases := []struct {
		name    string
		err     error
		status  int
		code    string
		message string
		cause   string
	}{
		{"custody cause joined under a held disposition", errors.Join(&store.HeldError{HoldID: "confidential-order"}, errInternalCustodyCause),
			http.StatusLocked, "legal_hold", store.ErrDispositionHeld.Error(), "directory key"},
		{"store cause wrapped under a version conflict", fmt.Errorf("%w: %w", store.ErrConflict, errInternalStoreCause),
			http.StatusConflict, "conflict", store.ErrConflict.Error(), "UNIQUE constraint"},
		{"store cause wrapped under a concealed row", fmt.Errorf("get secret: %w", fmt.Errorf("%w: %w", store.ErrNotFound, errInternalStoreCause)),
			http.StatusNotFound, "not_found", store.ErrNotFound.Error(), "db.internal"},
		{"custody cause joined under a bad request", errors.Join(errBadRequest, errInternalCustodyCause),
			http.StatusBadRequest, "bad_request", errBadRequest.Error(), "directory key"},
		{"custody cause joined under refused credentials", fmt.Errorf("sign in: %w", errors.Join(auth.ErrInvalidCredentials, errInternalCustodyCause)),
			http.StatusUnauthorized, "unauthenticated", auth.ErrInvalidCredentials.Error(), "directory key"},
		{"custody cause wrapped under a denial", fmt.Errorf("%w: %w", errForbidden, errInternalCustodyCause),
			http.StatusForbidden, "forbidden", errForbidden.Error(), "/var/lib/olivares"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var logs bytes.Buffer
			s := &Server{log: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))}
			st, code, msg := restAnswer(t, s, httptest.NewRequest(http.MethodPost, "/v1/secrets", nil), c.err)
			if st != c.status || code != c.code {
				t.Fatalf("answer = %d %q, want %d %q: the code and the status must not change", st, code, c.status, c.code)
			}
			if mark, leaked := internalCauseIn(msg); leaked {
				t.Errorf("message %q carries the internal cause (%q) to the client", msg, mark)
			}
			if msg != c.message {
				t.Errorf("message = %q, want the sentinel's own text %q", msg, c.message)
			}
			logged := logs.String()
			if !strings.Contains(logged, c.cause) || !strings.Contains(logged, "level=DEBUG") {
				t.Errorf("the cause %q is not in the server log at DEBUG: %q", c.cause, logged)
			}
			for _, level := range []string{"level=INFO", "level=WARN", "level=ERROR"} {
				if strings.Contains(logged, level) {
					t.Errorf("a refusal below 500 logged at %s: %q", level, logged)
				}
			}
			if mark, leaked := internalCauseIn(grpcMessage(context.Background(), c.err)); leaked {
				t.Errorf("gRPC message carries the internal cause (%q)", mark)
			}
		})
	}
}

// A refusal whose detail is public by construction keeps it: the permission a denial
// names, and the add-on and operation a license refusal names (in the sentence that also
// names the edition including the add-on). Green before and after the fix; it holds that
// the fix did not buy safety by muting them.
func TestRefusalBelow500KeepsItsPublicDetail(t *testing.T) {
	s := &Server{log: slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))}
	for _, c := range []struct {
		err  error
		want string
	}{
		{forbiddenFor(auth.PermAuthzRead, false), forbiddenFor(auth.PermAuthzRead, false).Error()},
		{errAgentRemoval, errAgentRemoval.Error()},
		{agentBoundMeanwhile{}, agentBoundMeanwhile{}.Error()},
		{agentExternalIDTaken{}, agentExternalIDTaken{}.Error()},
		{forbiddenFor(auth.PermSystemAdmin, true), forbiddenFor(auth.PermSystemAdmin, true).Error()},
		{license.AddonRequired("compliance-packs", "compliance.depth.export"), AddonRefusalMessage("compliance-packs", "compliance.depth.export")},
		{errAgentPlacement, errAgentPlacement.Error()},
		{agentMovedMeanwhile{}, agentMovedMeanwhile{}.Error()},
		{errAgentBinding, errAgentBinding.Error()},
		{agentReboundMeanwhile{}, agentReboundMeanwhile{}.Error()},
		{agentGroupingRefusal{}, agentGroupingRefusal{}.Error()},
	} {
		_, _, msg := restAnswer(t, s, httptest.NewRequest(http.MethodGet, "/x", nil), c.err)
		if msg != c.want {
			t.Errorf("message = %q, want the public detail %q", msg, c.want)
		}
	}
}

// The caller left (408 request_abandoned): what the store was doing under it is the
// server's, and once it was «custody: the directory key could not be opened …».
func TestAbandonedRefusalDoesNotCarryItsCause(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	requestCtx := auth.WithRequest(ctx)
	cancel()
	err := fmt.Errorf("restore directory writer: %w", errors.Join(errInternalCustodyCause, context.Canceled))
	s := &Server{log: slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))}
	r := httptest.NewRequest(http.MethodPost, "/v1/auth/login", nil).WithContext(requestCtx)
	st, code, msg := restAnswer(t, s, r, err)
	if st != http.StatusRequestTimeout || code != "request_abandoned" {
		t.Fatalf("answer = %d %q, want 408 request_abandoned", st, code)
	}
	if mark, leaked := internalCauseIn(msg); leaked || msg != "request abandoned" {
		t.Errorf("message = %q (internal cause %q), want %q", msg, mark, "request abandoned")
	}
	if mark, leaked := internalCauseIn(grpcMessage(requestCtx, err)); leaked {
		t.Errorf("gRPC message carries the internal cause (%q)", mark)
	}
}

// CENSUS. Every arm of statusForRequest that answers below 500 is read from the source,
// and each sentinel it names is driven through writeError and grpcErrorFor over an
// internal cause, three ways. The message must not carry the cause and must be the
// message of the bare sentinel: it is the code's choice, never the chain's text. A new
// arm below 500 fails here until its sentinel is in publicSentinelsBelow500, and then
// fails again if its answer echoes err.Error().
func TestEveryCodeBelow500AnswersAChosenMessage(t *testing.T) {
	s := &Server{log: slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))}
	seen := map[string]bool{}
	for _, arm := range statusArmsBelow500(t) {
		if len(arm.sentinels) == 0 {
			switch arm.code {
			case "edition_required", "request_abandoned":
				// Not a sentinel: the route gate's typed refusal (EditionRefusalBody) and
				// the caller who left (TestAbandonedRefusalDoesNotCarryItsCause).
				continue
			}
			t.Errorf("arm %q answers %d with no sentinel this census can drive: give it one, or a test of its own here", arm.code, arm.status)
			continue
		}
		for _, name := range arm.sentinels {
			sentinel, ok := publicSentinelsBelow500[name]
			if !ok {
				t.Errorf("arm %q (%d) names %s, which publicSentinelsBelow500 does not hold: add it", arm.code, arm.status, name)
				continue
			}
			seen[name] = true
			req := httptest.NewRequest(http.MethodGet, "/x", nil)
			bareStatus, bareCode, bareMsg := restAnswer(t, s, req, sentinel)
			if bareMsg == "" {
				t.Errorf("%s (%s): empty message", name, bareCode)
			}
			bareGRPC := grpcMessage(context.Background(), sentinel)
			for form, err := range overInternalCause(sentinel) {
				st, code, msg := restAnswer(t, s, req, err)
				if st != bareStatus || code != bareCode {
					t.Errorf("%s, %s: answer = %d %q, want %d %q", name, form, st, code, bareStatus, bareCode)
				}
				if mark, leaked := internalCauseIn(msg); leaked {
					t.Errorf("%s (%s), %s: message %q carries the internal cause (%q)", name, code, form, msg, mark)
				} else if msg != bareMsg {
					t.Errorf("%s (%s), %s: message %q, want the code's own %q", name, code, form, msg, bareMsg)
				}
				got := grpcMessage(context.Background(), err)
				if mark, leaked := internalCauseIn(got); leaked {
					t.Errorf("%s (%s), %s: gRPC message %q carries the internal cause (%q)", name, code, form, got, mark)
				} else if got != bareGRPC {
					t.Errorf("%s (%s), %s: gRPC message %q, want %q", name, code, form, got, bareGRPC)
				}
			}
		}
	}
	for name := range publicSentinelsBelow500 {
		if !seen[name] {
			t.Errorf("publicSentinelsBelow500 holds %s, which no arm below 500 names: remove it", name)
		}
	}
}

type statusArm struct {
	code      string
	status    int
	sentinels []string
}

var httpStatusByName = map[string]int{
	"StatusBadRequest":            http.StatusBadRequest,
	"StatusUnauthorized":          http.StatusUnauthorized,
	"StatusForbidden":             http.StatusForbidden,
	"StatusNotFound":              http.StatusNotFound,
	"StatusRequestTimeout":        http.StatusRequestTimeout,
	"StatusConflict":              http.StatusConflict,
	"StatusRequestEntityTooLarge": http.StatusRequestEntityTooLarge,
	"StatusUnprocessableEntity":   http.StatusUnprocessableEntity,
	"StatusLocked":                http.StatusLocked,
	"StatusTooManyRequests":       http.StatusTooManyRequests,
	"StatusInternalServerError":   http.StatusInternalServerError,
	"StatusNotImplemented":        http.StatusNotImplemented,
	"StatusServiceUnavailable":    http.StatusServiceUnavailable,
}

// statusArmsBelow500 reads statusForRequest's switch from errors.go: each case that
// returns a status below 500, its code, and the sentinels its errors.Is calls name.
func statusArmsBelow500(t *testing.T) []statusArm {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "errors.go", nil, 0)
	if err != nil {
		t.Fatalf("parse errors.go: %v", err)
	}
	var sw *ast.SwitchStmt
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "statusForRequest" {
			continue
		}
		for _, stmt := range fn.Body.List {
			if found, ok := stmt.(*ast.SwitchStmt); ok {
				sw = found
			}
		}
	}
	if sw == nil {
		t.Fatal("statusForRequest's switch not found in errors.go")
	}
	var arms []statusArm
	sentinels := 0
	for _, stmt := range sw.Body.List {
		clause := stmt.(*ast.CaseClause)
		var ret *ast.ReturnStmt
		for _, b := range clause.Body {
			if r, ok := b.(*ast.ReturnStmt); ok {
				ret = r
			}
		}
		if ret == nil || len(ret.Results) != 2 {
			t.Fatalf("a case of statusForRequest does not end in `return status, code`")
		}
		sel, ok := ret.Results[0].(*ast.SelectorExpr)
		lit, litOK := ret.Results[1].(*ast.BasicLit)
		if !ok || !litOK {
			t.Fatalf("a case of statusForRequest returns something other than http.StatusX, \"code\"")
		}
		st, known := httpStatusByName[sel.Sel.Name]
		if !known {
			t.Fatalf("statusForRequest returns http.%s, which this census does not know: add it to httpStatusByName", sel.Sel.Name)
		}
		code, err := strconv.Unquote(lit.Value)
		if err != nil {
			t.Fatalf("code literal %s: %v", lit.Value, err)
		}
		if st >= http.StatusInternalServerError {
			continue
		}
		arm := statusArm{code: code, status: st}
		for _, e := range clause.List {
			call, ok := e.(*ast.CallExpr)
			if !ok || len(call.Args) != 2 {
				continue
			}
			if fn, ok := call.Fun.(*ast.SelectorExpr); !ok || fn.Sel.Name != "Is" || exprName(fn.X) != "errors" {
				continue
			}
			arm.sentinels = append(arm.sentinels, exprName(call.Args[1]))
			sentinels++
		}
		arms = append(arms, arm)
	}
	if len(arms) < 50 || sentinels < 50 {
		t.Fatalf("read %d arms and %d sentinels below 500 from statusForRequest: the census read the wrong thing", len(arms), sentinels)
	}
	return arms
}

func exprName(e ast.Expr) string {
	switch v := e.(type) {
	case *ast.Ident:
		return v.Name
	case *ast.SelectorExpr:
		return exprName(v.X) + "." + v.Sel.Name
	}
	return fmt.Sprintf("%T", e)
}

// publicSentinelsBelow500 is every sentinel an arm below 500 names, by its name in
// errors.go.
var publicSentinelsBelow500 = map[string]error{
	"auth.ErrAccountExists":                auth.ErrAccountExists,
	"auth.ErrAccountHasOwnCredentials":     auth.ErrAccountHasOwnCredentials,
	"auth.ErrAddressStrandsPasskeys":       auth.ErrAddressStrandsPasskeys,
	"auth.ErrAlreadyMember":                auth.ErrAlreadyMember,
	"auth.ErrBadDisplayName":               auth.ErrBadDisplayName,
	"auth.ErrBadFederationAlias":           auth.ErrBadFederationAlias,
	"auth.ErrBadFederationConfig":          auth.ErrBadFederationConfig,
	"auth.ErrBadGroupExternalID":           auth.ErrBadGroupExternalID,
	"auth.ErrBadSecretName":                auth.ErrBadSecretName,
	"auth.ErrBadSourceDef":                 auth.ErrBadSourceDef,
	"auth.ErrBadSourceName":                auth.ErrBadSourceName,
	"auth.ErrCredentialBindingCeiling":     auth.ErrCredentialBindingCeiling,
	"auth.ErrCredentialBindingConflict":    auth.ErrCredentialBindingConflict,
	"auth.ErrCredentialBindingInvalid":     auth.ErrCredentialBindingInvalid,
	"auth.ErrDomainClaimed":                auth.ErrDomainClaimed,
	"auth.ErrEmptySecretValue":             auth.ErrEmptySecretValue,
	"auth.ErrExposureNeedsStepUp":          auth.ErrExposureNeedsStepUp,
	"auth.ErrForeignDomain":                auth.ErrForeignDomain,
	"auth.ErrGlobalIdPMustBeDefault":       auth.ErrGlobalIdPMustBeDefault,
	"auth.ErrGroupCycle":                   auth.ErrGroupCycle,
	"auth.ErrGroupHasNestedGroups":         auth.ErrGroupHasNestedGroups,
	"auth.ErrGroupOriginAdopted":           auth.ErrGroupOriginAdopted,
	"auth.ErrGroupOriginReadOnly":          auth.ErrGroupOriginReadOnly,
	"auth.ErrInvalidCredentials":           auth.ErrInvalidCredentials,
	"auth.ErrInvalidEmail":                 auth.ErrInvalidEmail,
	"auth.ErrInvalidRole":                  auth.ErrInvalidRole,
	"auth.ErrInvalidToken":                 auth.ErrInvalidToken,
	"auth.ErrInviteDeliveryUnavailable":    auth.ErrInviteDeliveryUnavailable,
	"auth.ErrInviteInvalid":                auth.ErrInviteInvalid,
	"auth.ErrLastOwner":                    auth.ErrLastOwner,
	"auth.ErrLastSuperadmin":               auth.ErrLastSuperadmin,
	"auth.ErrLastWebAuthnCredential":       auth.ErrLastWebAuthnCredential,
	"auth.ErrLockedOut":                    auth.ErrLockedOut,
	"auth.ErrMCPGatewayFileOwned":          auth.ErrMCPGatewayFileOwned,
	"auth.ErrMCPGatewayInvalid":            auth.ErrMCPGatewayInvalid,
	"auth.ErrMCPGatewayNameTaken":          auth.ErrMCPGatewayNameTaken,
	"auth.ErrMultiIDPRequiresEnterprise":   auth.ErrMultiIDPRequiresEnterprise,
	"auth.ErrNetworkNotAllowed":            auth.ErrNetworkNotAllowed,
	"auth.ErrNotSuperadmin":                auth.ErrNotSuperadmin,
	"auth.ErrNotTenantGoverned":            auth.ErrNotTenantGoverned,
	"auth.ErrNoWebAuthnCredential":         auth.ErrNoWebAuthnCredential,
	"auth.ErrOwnPassword":                  auth.ErrOwnPassword,
	"auth.ErrPasswordChangeRequired":       auth.ErrPasswordChangeRequired,
	"auth.ErrPasswordConfirmationRequired": auth.ErrPasswordConfirmationRequired,
	"auth.ErrPasswordOptions":              auth.ErrPasswordOptions,
	"auth.ErrPIVVerification":              auth.ErrPIVVerification,
	"auth.ErrRecoveryRequired":             auth.ErrRecoveryRequired,
	"auth.ErrRetirementPending":            auth.ErrRetirementPending,
	"auth.ErrRightsDataStale":              auth.ErrRightsDataStale,
	"auth.ErrRoleCeiling":                  auth.ErrRoleCeiling,
	"auth.ErrScopeActiveIdPExists":         auth.ErrScopeActiveIdPExists,
	"auth.ErrSecretNotFound":               auth.ErrSecretNotFound,
	"auth.ErrSecretTooShort":               auth.ErrSecretTooShort,
	"auth.ErrSelfRemoval":                  auth.ErrSelfRemoval,
	"auth.ErrSelfRoleChange":               auth.ErrSelfRoleChange,
	"auth.ErrSessionScopeMismatch":         auth.ErrSessionScopeMismatch,
	"auth.ErrSetupComplete":                auth.ErrSetupComplete,
	"auth.ErrSourceDefNotFound":            auth.ErrSourceDefNotFound,
	"auth.ErrSSOAccount":                   auth.ErrSSOAccount,
	"auth.ErrSSOGroupsIndeterminate":       auth.ErrSSOGroupsIndeterminate,
	"auth.ErrSSORequired":                  auth.ErrSSORequired,
	"auth.ErrStepUpRequired":               auth.ErrStepUpRequired,
	"auth.ErrStoredRestriction":            auth.ErrStoredRestriction,
	"auth.ErrSubjectErased":                auth.ErrSubjectErased,
	"auth.ErrSubjectErasing":               auth.ErrSubjectErasing,
	"auth.ErrSubjectRetired":               auth.ErrSubjectRetired,
	"auth.ErrSubjectRetirementActive":      auth.ErrSubjectRetirementActive,
	"auth.ErrTOTPEnrolmentRequired":        auth.ErrTOTPEnrolmentRequired,
	"auth.ErrTOTPNotEnrolled":              auth.ErrTOTPNotEnrolled,
	"auth.ErrTOTPRequired":                 auth.ErrTOTPRequired,
	"auth.ErrTOTPVerification":             auth.ErrTOTPVerification,
	"auth.ErrUnauthenticated":              auth.ErrUnauthenticated,
	"auth.ErrUserCapRequiresEnterprise":    auth.ErrUserCapRequiresEnterprise,
	"auth.ErrVaultItem":                    auth.ErrVaultItem,
	"auth.ErrVaultNoTOTP":                  auth.ErrVaultNoTOTP,
	"auth.ErrWeakPassword":                 auth.ErrWeakPassword,
	"auth.ErrWebAuthnVerification":         auth.ErrWebAuthnVerification,
	"auth.ErrWorkspaceConfined":            auth.ErrWorkspaceConfined,
	"ErrActivationInvalidRequest":          ErrActivationInvalidRequest,
	"errBadRequest":                        errBadRequest,
	"ErrConnectorTestFailed":               ErrConnectorTestFailed,
	"errForbidden":                         errForbidden,
	"ErrLicenseDowngrade":                  ErrLicenseDowngrade,
	"ErrLicenseInvalid":                    ErrLicenseInvalid,
	"ErrLicenseManagedExternally":          ErrLicenseManagedExternally,
	"ErrNotifyDestinationInvalid":          ErrNotifyDestinationInvalid,
	"ErrNotifyDestinationNotFound":         ErrNotifyDestinationNotFound,
	"ErrNotifyDestinationTestFailed":       ErrNotifyDestinationTestFailed,
	"errRateLimited":                       errRateLimited,
	"ErrRecordingConsentRequired":          ErrRecordingConsentRequired,
	"errRequestBodyTooLarge":               errRequestBodyTooLarge,
	"errSetupRequired":                     errSetupRequired,
	"errTenantRequired":                    errTenantRequired,
	"ErrUnknownModule":                     ErrUnknownModule,
	"ErrUpdateRefused":                     ErrUpdateRefused,
	"license.ErrAddonRequiresLicense":      license.ErrAddonRequiresLicense,
	"license.ErrNotActivated":              license.ErrNotActivated,
	"license.ErrNotRenewed":                license.ErrNotRenewed,
	"license.ErrRenewalRefused":            license.ErrRenewalRefused,
	"store.ErrConflict":                    store.ErrConflict,
	"store.ErrCursorWithSort":              store.ErrCursorWithSort,
	"store.ErrDispositionHeld":             store.ErrDispositionHeld,
	"store.ErrNotFound":                    store.ErrNotFound,
	"store.ErrResidencyViolation":          store.ErrResidencyViolation,
	"store.ErrTenantNotInService":          store.ErrTenantNotInService,
	"store.ErrTenantSuspended":             store.ErrTenantSuspended,
	"store.ErrUnknownEntity":               store.ErrUnknownEntity,
	"store.ErrWorkspaceConfinement":        store.ErrWorkspaceConfinement,
	"store.ErrWorkspaceCycle":              store.ErrWorkspaceCycle,
	"store.ErrWorkspaceLineageRequired":    store.ErrWorkspaceLineageRequired,
}

// A validation detail made public by auth.ClientError is the answer, under a wrapper and
// beside an internal cause; the cause is not.
func TestClientErrorDetailIsTheAnswer(t *testing.T) {
	s := &Server{log: slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))}
	refusal := auth.ClientErrorf(auth.ErrBadFederationConfig, "oidc requires issuer and client_id")
	if want := auth.ErrBadFederationConfig.Error() + ": oidc requires issuer and client_id"; refusal.Error() != want {
		t.Fatalf("ClientErrorf text = %q, want %q (the text fmt.Errorf(\"%%w: …\") wrote)", refusal.Error(), want)
	}
	for _, err := range []error{
		refusal,
		fmt.Errorf("save federation config: %w", refusal),
		errors.Join(refusal, errInternalStoreCause),
	} {
		st, code, msg := restAnswer(t, s, httptest.NewRequest(http.MethodPut, "/x", nil), err)
		if st != http.StatusBadRequest || code != "bad_request" || msg != refusal.Error() {
			t.Errorf("%v: answer = %d %q %q, want 400 bad_request %q", err, st, code, msg, refusal.Error())
		}
		if got := grpcMessage(context.Background(), err); got != "bad_request: "+refusal.Error() {
			t.Errorf("%v: gRPC message = %q", err, got)
		}
	}
}

// testAddonRefusal stands for a refusal of the Business overlay (addongate.NotEntitled): its
// own public sentence, and the open AddonRequiredError beneath it.
type testAddonRefusal struct{}

func (testAddonRefusal) Error() string {
	return "Turning on Compliance packs needs a valid Olivares license that covers it. Install one: olivares license install <file>"
}

func (testAddonRefusal) Unwrap() []error {
	return []error{errors.New("addongate: not entitled"), license.AddonRequired("compliancedepth", "promote-addon")}
}

func (e testAddonRefusal) ClientMessage() string { return e.Error() }

// An outer refusal that is public by construction keeps its sentence over the
// AddonRequiredError it carries: the contract the Business overlay's refusals meet with
// their own ClientMessage.
func TestOuterAddonRefusalKeepsItsSentence(t *testing.T) {
	s := &Server{log: slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))}
	refusal := testAddonRefusal{}
	st, code, msg := restAnswer(t, s, httptest.NewRequest(http.MethodPost, "/v1/console/activation/apply", nil), refusal)
	if st != http.StatusForbidden || code != "addon_requires_license" || msg != refusal.Error() {
		t.Errorf("answer = %d %q %q, want 403 addon_requires_license %q", st, code, msg, refusal.Error())
	}
	if got := grpcMessage(context.Background(), refusal); got != "addon_requires_license: "+refusal.Error() {
		t.Errorf("gRPC message = %q", got)
	}
}

// A public detail answers only for the code it was written for: a chain whose code another
// sentinel chose answers that sentinel's text, so the message and the code agree.
func TestPublicDetailAnswersOnlyForItsOwnCode(t *testing.T) {
	s := &Server{log: slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))}
	err := errors.Join(store.ErrConflict, auth.ClientErrorf(auth.ErrInvalidToken, "superadmin token must be unbound"))
	st, code, msg := restAnswer(t, s, httptest.NewRequest(http.MethodPost, "/x", nil), err)
	if st != http.StatusConflict || code != "conflict" || msg != store.ErrConflict.Error() {
		t.Errorf("answer = %d %q %q, want 409 conflict %q", st, code, msg, store.ErrConflict.Error())
	}
}
