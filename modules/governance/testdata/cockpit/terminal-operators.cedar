// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
//
// §7.3 of the cockpit architecture: the two positive permits of the governed terminal.
//
// No role, tenant admin included, gets a remote terminal through the breadth of RBAC: the
// shell:open and input:write routes declare RequireScopedGrant, which drops the RBAC term, so the
// decision is Grant ∧ ¬Forbid ∧ ¬deny-overlay and one of these permits IS REQUIRED.
//
// The target is in attributes of the resource because the server materializes them from
// administrative bindings, never from the request body. `context.aal >= 3` is the
// authentication-level precondition; it is written here too so that a badly copied policy is not
// the only place where AAL3 is required.
//
// `unix_uid` is compared as a STRING because Resource.Extra is map[string]string and the resolver
// copies those pairs as cedar.String (baseResourceAttrs). Written as an integer, the condition
// would ERROR and Cedar would SKIP the rule silently: the permit would grant nothing and nobody
// would see an error. That silence is exactly the failure mode baseResourceAttrs documents for
// missing attributes.
permit(
  principal in Group::"<<TERMINAL_OPERATORS_GROUP_ID>>",
  action == Action::"session-cockpit:shell:write",
  resource
)
when {
  resource.kind == "shell_target" &&
  resource.host_id == "host-prod-01" &&
  resource.unix_uid == "1007" &&
  resource.classification == "internal" &&
  resource.shell_enum == "bash" &&
  context.aal >= 3
};

permit(
  principal in Group::"<<TERMINAL_OPERATORS_GROUP_ID>>",
  action == Action::"session-cockpit:input:write",
  resource
)
when {
  resource.kind == "input_target" &&
  resource.host_id == "host-prod-01" &&
  resource.unix_uid == "1007" &&
  resource.pane_generation == "pg_opaque_42" &&
  resource.classification == "internal" &&
  context.aal >= 3
};
