// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The plugins of the code blocks. They stand here and not with the other options in astro.config.mjs because the
// <Code> component, which the home page and the REST reference use, reads its plugins from this file only.
import { defineEcConfig } from '@astrojs/starlight/expressive-code'
import { codeBreaksPlugin } from './src/code-breaks-plugin.mjs'

export default defineEcConfig({ plugins: [codeBreaksPlugin()] })
