// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package enginetest

import (
	"fmt"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/internal/pgtest"
)

func p47SampleDSNs() DSNs {
	return DSNs{
		Database:  "olivares_test_p47_db",
		App:       "postgres://app_user:app_secret_p47@127.0.0.1:5432/olivares_test_p47_db",
		Owner:     "postgres://owner_user:owner_secret_p47@127.0.0.1:5432/olivares_test_p47_db",
		Admin:     "postgres://admin_user:admin_secret_p47@127.0.0.1:5432/olivares_test_p47_db",
		Superuser: "postgres://super_user:super_secret_p47@127.0.0.1:5432/olivares_test_p47_db",
	}
}

func TestDSNsStringRedactsSecretsP47(t *testing.T) {
	d := p47SampleDSNs()
	want := `enginetest.DSNs{Database: "olivares_test_p47_db", App/Owner/Admin/Superuser: <redacted DSNs>}`

	formats := []string{
		d.String(),
		fmt.Sprintf("%s", d), //nolint:staticcheck // intentionally verifying fmt %s formatting
		fmt.Sprintf("%v", d),
		fmt.Sprintf("%+v", d),
	}
	secrets := []string{
		"app_secret_p47",
		"owner_secret_p47",
		"admin_secret_p47",
		"super_secret_p47",
		"app_user",
		"owner_user",
		"admin_user",
		"super_user",
	}

	for i, got := range formats {
		if got != want {
			t.Fatalf("format[%d] = %q, want %q", i, got, want)
		}
		for _, secret := range secrets {
			if strings.Contains(got, secret) {
				t.Fatalf("format[%d] leaked credential token %q in %q", i, secret, got)
			}
		}
	}
}

func TestDSNsGoStringRedactsSecretsP47(t *testing.T) {
	d := p47SampleDSNs()
	if got, want := d.GoString(), d.String(); got != want {
		t.Fatalf("GoString() = %q, want %q", got, want)
	}
	sharp := fmt.Sprintf("%#v", d)
	if sharp != d.String() {
		t.Fatalf("%%#v = %q, want %q", sharp, d.String())
	}
	if strings.Contains(sharp, "secret") {
		t.Fatalf("%%#v leaked secret in %q", sharp)
	}

	var zero DSNs
	wantZero := `enginetest.DSNs{Database: "", App/Owner/Admin/Superuser: <redacted DSNs>}`
	if got := zero.GoString(); got != wantZero {
		t.Fatalf("zero GoString() = %q, want %q", got, wantZero)
	}
}

func TestConvertPreservesAllDSNFieldsP47(t *testing.T) {
	src := pgtest.DSNs{
		Database:  "iso_db_p47",
		App:       "postgres://a:p1@localhost/iso_db_p47",
		Owner:     "postgres://o:p2@localhost/iso_db_p47",
		Admin:     "postgres://ad:p3@localhost/iso_db_p47",
		Superuser: "postgres://su:p4@localhost/iso_db_p47",
	}
	got := convert(src)
	if got.Database != src.Database ||
		got.App != src.App ||
		got.Owner != src.Owner ||
		got.Admin != src.Admin ||
		got.Superuser != src.Superuser {
		t.Fatalf("convert(%v) did not preserve all fields", src)
	}

	empty := convert(pgtest.DSNs{})
	if empty != (DSNs{}) {
		t.Fatalf("convert(zero) = %v, want zero DSNs", empty)
	}
}

func TestEnvConstantsMatchPGTestP47(t *testing.T) {
	if EnvSuperuserDSN != pgtest.EnvSuperuserDSN {
		t.Fatalf("EnvSuperuserDSN = %q, want %q", EnvSuperuserDSN, pgtest.EnvSuperuserDSN)
	}
	if EnvAppDSN != pgtest.EnvAppDSN {
		t.Fatalf("EnvAppDSN = %q, want %q", EnvAppDSN, pgtest.EnvAppDSN)
	}
	if EnvSuperuserDSN == "" || EnvAppDSN == "" {
		t.Fatalf("env constants must be non-empty: super=%q app=%q", EnvSuperuserDSN, EnvAppDSN)
	}
	if EnvSuperuserDSN == EnvAppDSN {
		t.Fatalf("EnvSuperuserDSN and EnvAppDSN must be distinct, both %q", EnvSuperuserDSN)
	}
}

func TestPostgresAvailableUnconfiguredReturnsFalseP47(t *testing.T) {
	t.Setenv(EnvSuperuserDSN, "")
	t.Setenv(EnvAppDSN, "")
	t.Setenv(pgtest.EnvAdminDSN, "")

	if PostgresAvailable(t) {
		t.Fatal("PostgresAvailable(t) = true with all Postgres env vars unset, want false")
	}
}
