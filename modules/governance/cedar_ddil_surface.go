// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

// surfaceCedarDDIL is the third Cedar authoring surface: policy ADOPTED from a signed DDIL
// bundle. It is kept separate from the operator's free-form `cedar` surface and the
// structured `cedar-managed` projection so an adoption never clobbers local authoring and the
// revision history shows exactly what arrived by bundle.
const surfaceCedarDDIL = "cedar-ddil"
