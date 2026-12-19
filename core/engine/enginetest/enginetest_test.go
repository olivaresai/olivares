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

func TestEnvConstants(t *testing.T) {
	if EnvSuperuserDSN == "" || EnvSuperuserDSN != pgtest.EnvSuperuserDSN {
		t.Errorf("EnvSuperuserDSN = %q, want %q", EnvSuperuserDSN, pgtest.EnvSuperuserDSN)
	}
	if EnvAppDSN == "" || EnvAppDSN != pgtest.EnvAppDSN {
		t.Errorf("EnvAppDSN = %q, want %q", EnvAppDSN, pgtest.EnvAppDSN)
	}
	if EnvSuperuserDSN == EnvAppDSN {
		t.Errorf("EnvSuperuserDSN and EnvAppDSN must be distinct, both are %q", EnvAppDSN)
	}
}

func TestDSNsRedaction(t *testing.T) {
	d := DSNs{
		Database:  "olivares_test_123",
		App:       "postgres://app:secret-app-pw@127.0.0.1:5432/olivares_test_123",
		Owner:     "postgres://owner:secret-owner-pw@127.0.0.1:5432/olivares_test_123",
		Admin:     "postgres://admin:secret-admin-pw@127.0.0.1:5432/olivares_test_123",
		Superuser: "postgres://postgres:secret-super-pw@127.0.0.1:5432/olivares_test_123",
	}

	secrets := []string{
		"secret-app-pw",
		"secret-owner-pw",
		"secret-admin-pw",
		"secret-super-pw",
	}

	outputs := map[string]string{
		"String":   d.String(),
		"GoString": d.GoString(),
		"%v":       fmt.Sprintf("%v", d),
		"%+v":      fmt.Sprintf("%+v", d),
		"%#v":      fmt.Sprintf("%#v", d),
	}

	want := `enginetest.DSNs{Database: "olivares_test_123", App/Owner/Admin/Superuser: <redacted DSNs>}`
	for name, out := range outputs {
		if out != want {
			t.Errorf("%s = %q, want %q", name, out, want)
		}
		for _, secret := range secrets {
			if strings.Contains(out, secret) {
				t.Errorf("%s leaked secret %q in %q", name, secret, out)
			}
		}
	}

	if got := (DSNs{}).String(); !strings.Contains(got, "<redacted DSNs>") {
		t.Errorf("empty DSNs.String() = %q, want redacted marker", got)
	}
}

func TestConvertCopiesAllFields(t *testing.T) {
	in := pgtest.DSNs{
		Database:  "db_one",
		App:       "dsn-app",
		Owner:     "dsn-owner",
		Admin:     "dsn-admin",
		Superuser: "dsn-super",
	}
	got := convert(in)
	want := DSNs{
		Database:  "db_one",
		App:       "dsn-app",
		Owner:     "dsn-owner",
		Admin:     "dsn-admin",
		Superuser: "dsn-super",
	}
	if got != want {
		t.Errorf("convert(%#v) = %#v, want %#v", in, got, want)
	}
}

func TestPostgresAvailableUnconfigured(t *testing.T) {
	t.Setenv(EnvSuperuserDSN, "")
	t.Setenv(EnvAppDSN, "")
	t.Setenv(pgtest.EnvAdminDSN, "")

	if PostgresAvailable(t) {
		t.Fatal("PostgresAvailable(t) = true with all Postgres env vars unset, want false")
	}
}
