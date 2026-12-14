// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
//
// §7.3 of the cockpit architecture: positive delegation of reading a transcript.
//
// Enables an explicitly delegated principal (a viewer, for example) on the sessions of an
// agent group. It does NOT narrow an editor: a permit never narrows. The department forbid,
// where it applies, still prevails: forbid overrides permit.
//
// `action ==` carries the ROUTE PERMISSION because actionUID builds it today from
// req.Permission. When the per-route action boundary lands, this left side changes and
// nothing else.
permit(
  principal,
  action == Action::"session-cockpit:transcript:read",
  resource
)
when {
  resource.kind == "session" &&
  resource in AgentGroup::"finance-ops"
};
