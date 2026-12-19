// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package pgtest

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestClassifyAndMisconfiguredMsgMatrixP48(t *testing.T) {
	cases := []struct {
		name     string
		super    string
		app      string
		admin    string
		wantGate gate
	}{
		{name: "all empty skips", wantGate: gateSkip},
		{name: "superuser only runs", super: "postgres://su:pw@localhost/db", wantGate: gateRun},
		{name: "all three runs", super: "postgres://su:pw@localhost/db", app: "postgres://app:pw@localhost/db", admin: "postgres://adm:pw@localhost/db", wantGate: gateRun},
		{name: "app without superuser misconfigured", app: "postgres://app:pw@localhost/db", wantGate: gateMisconfigured},
		{name: "admin without superuser misconfigured", admin: "postgres://adm:pw@localhost/db", wantGate: gateMisconfigured},
		{name: "both app and admin without superuser misconfigured", app: "postgres://app:pw@localhost/db", admin: "postgres://adm:pw@localhost/db", wantGate: gateMisconfigured},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classify(tc.super, tc.app, tc.admin); got != tc.wantGate {
				t.Fatalf("classify() = %v, want %v", got, tc.wantGate)
			}
		})
	}

	onlyApp := misconfiguredMsg("postgres://app:pw@localhost/db", "")
	if !strings.Contains(onlyApp, EnvAppDSN) || strings.Contains(onlyApp, EnvAdminDSN) {
		t.Errorf("misconfiguredMsg(app only) = %q, want only %s", onlyApp, EnvAppDSN)
	}
	onlyAdmin := misconfiguredMsg("", "postgres://adm:pw@localhost/db")
	if !strings.Contains(onlyAdmin, EnvAdminDSN) || strings.Contains(onlyAdmin, EnvAppDSN) {
		t.Errorf("misconfiguredMsg(admin only) = %q, want only %s", onlyAdmin, EnvAdminDSN)
	}
	both := misconfiguredMsg("postgres://app:pw@localhost/db", "postgres://adm:pw@localhost/db")
	if !strings.Contains(both, EnvAppDSN+" and "+EnvAdminDSN) || !strings.Contains(both, EnvSuperuserDSN) {
		t.Errorf("misconfiguredMsg(both) = %q, want both env vars and %s", both, EnvSuperuserDSN)
	}
}

func TestClassifyMajorClaimAndPostgresRequiredEdgeCasesP48(t *testing.T) {
	if got := classifyMajorClaim(""); got != majorClaimNone {
		t.Errorf("classifyMajorClaim(\"\") = %v, want majorClaimNone", got)
	}
	if got := classifyMajorClaim("   \t\n  "); got != majorClaimNone {
		t.Errorf("classifyMajorClaim(whitespace) = %v, want majorClaimNone", got)
	}
	if got := classifyMajorClaim("16"); got != majorClaimDeclared {
		t.Errorf("classifyMajorClaim(\"16\") = %v, want majorClaimDeclared", got)
	}
	if got := classifyMajorClaim(" 17 "); got != majorClaimDeclared {
		t.Errorf("classifyMajorClaim(\" 17 \") = %v, want majorClaimDeclared", got)
	}

	for _, tc := range []struct {
		raw     string
		wantVal bool
		wantErr bool
	}{
		{raw: "", wantVal: false, wantErr: false},
		{raw: "   ", wantVal: false, wantErr: false},
		{raw: "true", wantVal: true, wantErr: false},
		{raw: "1", wantVal: true, wantErr: false},
		{raw: "false", wantVal: false, wantErr: false},
		{raw: "0", wantVal: false, wantErr: false},
		{raw: "yes", wantVal: false, wantErr: true},
		{raw: "maybe", wantVal: false, wantErr: true},
	} {
		t.Run("required_"+tc.raw, func(t *testing.T) {
			t.Setenv(EnvRequired, tc.raw)
			got, err := postgresRequired()
			if tc.wantErr {
				if err == nil {
					t.Fatalf("postgresRequired(%q) expected error, got nil", tc.raw)
				}
				return
			}
			if err != nil {
				t.Fatalf("postgresRequired(%q) unexpected error: %v", tc.raw, err)
			}
			if got != tc.wantVal {
				t.Fatalf("postgresRequired(%q) = %v, want %v", tc.raw, got, tc.wantVal)
			}
		})
	}
}

func TestDSNsRedactionFormattingP48(t *testing.T) {
	d := DSNs{
		Database:  "olv_t_p48_demo",
		App:       "postgres://app:s3cr3t-app@db.internal:5432/olv_t_p48_demo",
		Owner:     "postgres://own:s3cr3t-own@db.internal:5432/olv_t_p48_demo",
		Admin:     "postgres://adm:s3cr3t-adm@db.internal:5432/olv_t_p48_demo",
		Superuser: "postgres://su:s3cr3t-su@db.internal:5432/olv_t_p48_demo",
	}

	formats := []string{
		d.String(),
		d.GoString(),
		fmt.Sprintf("%v", d),
		fmt.Sprintf("%+v", d),
		fmt.Sprintf("%#v", d),
	}
	secrets := []string{"s3cr3t-app", "s3cr3t-own", "s3cr3t-adm", "s3cr3t-su"}
	for _, rendered := range formats {
		if !strings.Contains(rendered, "olv_t_p48_demo") {
			t.Errorf("rendered DSNs %q missing database name", rendered)
		}
		if !strings.Contains(rendered, "<redacted DSNs>") {
			t.Errorf("rendered DSNs %q missing redaction marker", rendered)
		}
		for _, secret := range secrets {
			if strings.Contains(rendered, secret) {
				t.Errorf("rendered DSNs leaked secret %q: %s", secret, rendered)
			}
		}
	}
}

func TestRoleDSNPreservesQueryAndEscapesCredentialsP48(t *testing.T) {
	super, err := parseDSN("postgres://postgres:superpw@pg.local:5433/postgres?sslmode=require&connect_timeout=5")
	if err != nil {
		t.Fatalf("parseDSN valid: %v", err)
	}

	rewritten := roleDSN(super, "olv_to_test", "p@ss:w/rd#1?", "olv_t_test")
	parsed, err := url.Parse(rewritten)
	if err != nil {
		t.Fatalf("url.Parse rewritten DSN: %v", err)
	}
	if parsed.Host != "pg.local:5433" {
		t.Errorf("host = %q, want pg.local:5433", parsed.Host)
	}
	if parsed.Path != "/olv_t_test" {
		t.Errorf("path = %q, want /olv_t_test", parsed.Path)
	}
	if parsed.User.Username() != "olv_to_test" {
		t.Errorf("username = %q, want olv_to_test", parsed.User.Username())
	}
	pw, ok := parsed.User.Password()
	if !ok || pw != "p@ss:w/rd#1?" {
		t.Errorf("password = (%q, %v), want exact round-trip", pw, ok)
	}
	if parsed.Query().Get("sslmode") != "require" || parsed.Query().Get("connect_timeout") != "5" {
		t.Errorf("query params not preserved: %q", parsed.RawQuery)
	}

	if _, err := parseDSN("postgres://"); err == nil {
		t.Error("parseDSN accepted missing host")
	}
	if _, err := parseDSN("localhost:5432/db"); err == nil {
		t.Error("parseDSN accepted missing scheme")
	}
}

func TestRefuseUnownedAndForeignFixtureObjectBoundariesP48(t *testing.T) {
	selfPID := os.Getpid()
	otherPID := selfPID + 100000

	selfDB := "olv_t_p" + strconv.Itoa(selfPID) + "_0123456789abcdef"
	otherDB := "olv_t_p" + strconv.Itoa(otherPID) + "_0123456789abcdef"
	selfRole := "olv_to_p" + strconv.Itoa(selfPID) + "_0123456789abcdef"

	if ForeignFixtureObject(selfDB) {
		t.Errorf("ForeignFixtureObject(%q) = true, want false for current PID", selfDB)
	}
	if !ForeignFixtureObject(otherDB) {
		t.Errorf("ForeignFixtureObject(%q) = false, want true for foreign PID", otherDB)
	}
	for _, nonForeign := range []string{"", "olv_t_0123456789abcdef", "olv_t_pabc_01234567", "olv_t_p_01234567", "olv_t_p12345"} {
		if ForeignFixtureObject(nonForeign) {
			t.Errorf("ForeignFixtureObject(%q) = true, want false", nonForeign)
		}
	}

	if msg := refuseUnowned("database", selfDB); msg != "" {
		t.Errorf("refuseUnowned(database, %q) = %q, want empty", selfDB, msg)
	}
	if msg := refuseUnowned("role", selfRole); msg != "" {
		t.Errorf("refuseUnowned(role, %q) = %q, want empty", selfRole, msg)
	}
	for _, tc := range []struct {
		kind string
		name string
	}{
		{kind: "database", name: "postgres"},
		{kind: "database", name: "olivares"},
		{kind: "role", name: "olivares_app"},
		{kind: "role", name: "olv_t_0123456789abcdef"},
		{kind: "database", name: "olv_t_short"},
	} {
		if msg := refuseUnowned(tc.kind, tc.name); msg == "" {
			t.Errorf("refuseUnowned(%q, %q) = empty, want refusal message", tc.kind, tc.name)
		}
	}
}
