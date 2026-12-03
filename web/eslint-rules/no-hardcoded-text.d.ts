// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The type of the rule, for the TypeScript test that runs it (src/lint/no-hardcoded-text.test.ts).
import type { Rule } from 'eslint'

declare const rule: Rule.RuleModule
export default rule
