// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"

	"github.com/olivaresai/olivares/core/api"
)

// launchConfig is the context a launch reads the organization's launch configuration with:
// the provider profile it runs on, the department standards and their templates,
// and a template of the shared catalog it names. That configuration is the organization's, so
// it is read with the engine's authority, never through the Scope of a person confined to a
// department, which holds none of it. What it admits is decided by the rule that decides it
// for any member, asked of the person explicitly and unchanged here:
//
//   - the provider profile, by its assignment (p.asks.profileAccess, askProfileAccess), and
//     the key's record behind it (its default model, the token the engine mints from it;
//     the key itself stays in the server);
//   - the department standards, by the person's departments (askStanding, AssignedTo);
//   - a template of the catalog, which the organization shares with every launcher;
//   - the tool version the organization selected (its pins and, in Business, its candidate
//     rings), which picks the program a launch or a person's terminal runs.
//
// The session's own rows (its identity, claim and run) are still written through the
// request's Scope, in the person's department. A person's direct read of a profile they may use
// follows the same assignment (readableProfile, handleListProfiles); their direct reads of the
// organization's keys and templates, and every write of its profiles, stay refused to a
// confined Scope. What is a person's own (an account, a key) they make and keep: its reservation
// and its sign-out use this authority too, once the route has established the owner.
func launchConfig(ctx context.Context) context.Context { return api.DetachRequestContext(ctx) }
