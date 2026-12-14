// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
//
// §7.3 of the cockpit architecture: confinement by department.
//
// It is a FORBID-UNLESS and not a permit, and that is the whole lesson of this fixture: under
// Allow = (RBAC ∨ Grant) ∧ ¬Forbid a permit is POSITIVE. It can authorize; it never narrows an
// editor that RBAC already authorized. Every confinement has to be a forbid, or drop the RBAC
// term (RequireScopedGrant).
//
// PRINCIPAL SIDE: `Group::` (a DIRECTORY group). The principal gets one parent Group:: for each
// group it is a member of; it NEVER gets an AgentGroup, so `principal in AgentGroup::…`, as the
// design's example writes it, would match nobody.
//
// RESOURCE SIDE: `AgentGroup::`, which groups AGENTS. It reaches a session because the resolver
// gives a Session the groups of its agent as parents. Without that transitive step the rule
// matches NO session, the unless is never met, and the forbid denies everyone.
//
// The test suite replaces <<DEPARTMENT_MEMBERS_GROUP_ID>> with the group's real id: this engine
// refers to directory groups by ID, not by slug.
forbid(
  principal in Group::"<<DEPARTMENT_MEMBERS_GROUP_ID>>",
  action,
  resource
)
when { resource.kind == "session" }
unless { resource in AgentGroup::"finance-ops" };
