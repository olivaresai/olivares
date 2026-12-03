// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/internal/store/dialect"
)

// An upgrade on PostgreSQL whose configured owner lacks the owner's rights on a relation
// the plan reconciles is refused at Open, before any DDL, and the estate is left exactly as
// it was (D7, J1.6b). TestUpgradePreflightRefusesWhenTheOwnerCannotAlterARelation
// holds the preflight's own answer when called directly; this holds the boot path an
// operator meets: Open, under the migration lock, with every relation, OID, owner, ACL,
// tracker row, guard and event fence read before and after (hcr1StateSnapshot).
// TestUpgradePreflightRefusesFutureRelationsAndChangesNothing holds the same at Open for an
// application role without its rights.
func TestOpenRefusesAnOwnerWithoutTheOwnersRightsBeforeAnyDDL(t *testing.T) {
	ctx := context.Background()
	f := hcr1Split(t, registerWidget)

	stranger := "hcr1_strgo_" + strings.TrimPrefix(f.pg.Database, "olv_")
	hcr1Exec(t, f.super, `CREATE ROLE `+quoteIdent(stranger)+` NOLOGIN NOSUPERUSER NOBYPASSRLS`)
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = f.super.ExecContext(bg, `ALTER TABLE `+dialect.EngineSchema+`.orgs OWNER TO `+quoteIdent(f.ownerRole))
		_, _ = f.super.ExecContext(bg, `DROP OWNED BY `+quoteIdent(stranger))
		_, _ = f.super.ExecContext(bg, `DROP ROLE `+quoteIdent(stranger))
	})
	hcr1Exec(t, f.super, `ALTER TABLE `+dialect.EngineSchema+`.orgs OWNER TO `+quoteIdent(stranger))
	// Every privilege, and still not the owner: what separates "may write it" from "may
	// administer it".
	hcr1Exec(t, f.super, `GRANT ALL PRIVILEGES ON `+dialect.EngineSchema+`.orgs TO `+quoteIdent(f.ownerRole))
	hcr1Exec(t, f.super, `GRANT ALL PRIVILEGES ON `+dialect.EngineSchema+`.orgs TO `+quoteIdent(f.appRole))

	before := hcr1StateSnapshot(t, f)
	st, err := Open(ctx, f.cfg, registerWidget)
	if err == nil {
		_ = st.Close()
		t.Fatal("Open accepted an upgrade whose owner cannot ALTER a relation the plan reconciles")
	}
	t.Logf("refusal: %v", err)
	hcr1RequireUnchanged(t, f, before, "the refused upgrade of an owner without the owner's rights")
	hcr1RequireNoProbeSurvived(t, f)
}
