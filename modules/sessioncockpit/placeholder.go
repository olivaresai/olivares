// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package sessioncockpit holds the namespace of the Business build's cockpit module in a build
// without it: a descriptor, a declared read permission and nothing else.
//
// The cockpit of a person's own sessions is Olivares AI Engineer (EDITIONS.md K1) and is
// public: GET /v1/m/sessions/cockpit in modules/sessions, placed at Engineer by
// core/api placedRoutes, and the console's Sessions > Cockpit. What the Business build adds
// under /v1/m/session-cockpit (the inventory of other machines, the mTLS agent listener, the
// input sessions, the recorder and the CA) lives in the overlay under
// enterprise/sessioncockpit*, links only under `enterprise && addon_ids`, and does not belong
// in this artifact (docs/contracts/COCKPIT-07-edition-cut.md). Adding a route here that DOES
// something moves that code into the open artifact.
//
// It mounts no HTTP handler. The namespace is placed at Engineer (core/modulespec), so below
// Engineer the edition gate refuses a signed-in caller with 403 edition_required naming
// Engineer (core/api editionNamespace); at Engineer and above the router answers 404, since
// this build has no handler there. It provides no interactive console or CLI operation.
//
// Contract: docs/contracts/COCKPIT-06-api-cli.md §3.
package sessioncockpit

import (
	"context"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/sdk"
)

// Namespace is the module's API namespace. It is the ONE place the string lives, so
// the placeholder, the permission and the community allowlist cannot drift apart.
const Namespace = "session-cockpit"

// PermAvailabilityRead is the only permission the placeholder declares. A build without
// the add-on must not advertise operational permissions it cannot honor: a role that
// could be granted `session-cockpit:input:write` on a community binary would be a
// promise the artifact cannot keep.
const PermAvailabilityRead auth.Permission = "session-cockpit:availability:read"

// Placeholder is the availability-only module. It is what the moduleRegistrars edition port
// returns in a build without `addon_ids`; the overlay returns the real engine instead,
// under the SAME namespace, so exactly one module ever owns /v1/m/session-cockpit.
type Placeholder struct{}

// NewPlaceholder returns the availability-only module.
func NewPlaceholder() *Placeholder { return &Placeholder{} }

var (
	_ api.Module = (*Placeholder)(nil)
	_ sdk.Module = (*Placeholder)(nil)
)

// Descriptor / lifecycle (sdk.Module).
//
// ⛔ IT IMPLEMENTS sdk.Module TOO, AND THAT IS NOT BOILERPLATE — a gate refused the build
// without it. `scripts/check-schema-parity.sh` walks the modules the composition root
// registers and builds the schema manifest from each one's Descriptor; a registered module
// that satisfies only api.Module fails it with «does not satisfy sdk.Module», which is the
// parity gate doing exactly what it exists for: every module the binary mounts has to be
// describable in the manifest both editions are compared through.
//
// The lifecycle is genuinely empty and says so rather than pretending: this module owns no
// entities, no goroutines and no timers, and since the availability route was retired it
// answers nothing at all: it exists to prove the seam carries a real module.
func (p *Placeholder) Descriptor() sdk.Descriptor {
	return sdk.Descriptor{
		Name: "olivares.session-cockpit", Version: "0.1.0", APIVersion: sdk.APIVersion,
		Type: sdk.TypeModule, Title: "Session cockpit (availability)",
		Description: "Placeholder of the session cockpit's namespace in a build without the cockpit's Olivares AI Business module: it serves no route. Below Olivares AI Engineer the edition gate refuses a signed-in caller with 403 edition_required; at Olivares AI Engineer and above the namespace answers 404 here. A person's own cockpit is GET /v1/m/sessions/cockpit.",
	}
}

func (p *Placeholder) Init(context.Context, sdk.Host) error { return nil }
func (p *Placeholder) Start(context.Context) error          { return nil }
func (p *Placeholder) Stop(context.Context) error           { return nil }

// APINamespace mounts the module under /v1/m/session-cockpit.
func (p *Placeholder) APINamespace() string { return Namespace }

// Permissions declares the availability read, and it is NOT a routed permission.
//
// ⛔ IT WAS RETIRED ON 2026-09-04 AND RESTORED IN THE SAME SITTING, with the measurement that was
// missing. The reasoning of the retirement was correct in form (permsdump says a permission with
// no route that requires it is "a declaration nothing enforces", and the comment on
// nonRoutePermissions says to remove it IN THE DECLARATION, not to bless it in the exception) but
// its premise was FALSE: it measured that this literal existed only in this file, searching
// .go/.ts/.json and web/. There are SEVEN consumers, and one of them is a GATE:
//
//	scripts/check-community-cockpit-strings.sh   ← uses it as a POSITIVE CONTROL
//	scripts/community-session-cockpit-strings.allow
//	docs/contracts/COCKPIT-07-edition-cut.md     ← the edition contract
//	the session cockpit architecture note
//	Taskfile.yml · placeholder_test.go · this file
//
// Without this literal in the Community binary, that gate cannot tell "no unexpected trace" from
// "this binary never carried the placeholder": its green would be true only because nothing
// was there. Removing it did not close a hole — it blinded a control.
func (p *Placeholder) Permissions() []auth.Permission {
	return []auth.Permission{PermAvailabilityRead}
}

// APIRoutes mounts NOTHING, and that is the contract — not an omission.
//
// ⛔ IT USED TO MOUNT `GET /availability` ANSWERING 501, AND THAT ROUTE WAS RETIRED HERE
// on 2026-09-02 for a reason worth keeping, because the next person will want to add it
// back. Two facts collided:
//
//  1. `lint:public-counts` requires the set of module-registered routes to EQUAL the set
//     of operations in `web/openapi/openapi.beta.json`. It has no waiver — by design:
//     `scripts/openapi-op-descriptions/routes.go` says the mismatch is reported "instead
//     of skipped", so a route here means an edit to `web/`.
//  2. The change that retired the route could not touch `web/`, and the planned architecture
//     retires this stub outright: the edition cut closes by ABSENCE — a build without
//     `addon_ids` has no handler and the router answers 404 — not by a 501 from an AGPL
//     placeholder.
//
// So publishing the operation would have meant editing `web/` twice for an operation
// with a two-commit life: once to add it, once when the v4 deletes it. The honest move is
// not to register it.
//
// What survives is what phase 0 actually needs this package for: it proves the
// `moduleRegistrars` edition port carries a real `api.Module`, and its Descriptor strings
// are the literals the community-artifact gate hunts for in a build without the add-on.
func (p *Placeholder) APIRoutes(api.RouteRegistrar) {}
