//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import "net/http"

// nativeWorkProbeStatus and nativeWorkProbeRefusal are what the native task's MCP work probe
// answers in the Community build: the bearer is admitted, and the work port refuses the list
// with 403 edition_required naming Engineer and work-items. Work items are placed at Engineer
// (an internal design note (not shipped) section 3, row K2: Community «-», Engineer «yes»), and the Community build
// does not carry the code of a capability placed above Community (rule 5): what was stored stays
// in the store and in `olivares dr backup`, and the same server reads it again with a license.
// An admission failure would answer forbidden without the edition refusal, so the probe still
// shows the bearer reached the work port.
const nativeWorkProbeStatus = http.StatusForbidden

var nativeWorkProbeRefusal = nativeWorkRefusal{Code: "edition_required", Edition: "engineer", Capability: "work-items"}
