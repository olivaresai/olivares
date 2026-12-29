// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A browser breaks a line after a hyphen, so `--data-dir` could end a line as `--` or `--data-`. Inline code that
// fits on any line keeps to one: it gets the class that content.css does not wrap. Longer code still wraps. A name in
// bold without a space, such as **AGPL-3.0-only**, is the same case.

/** The longest code that fits on a line of a phone, inside a table cell or a list. */
const ONE_WORD = 28

export function inlineCodePlugin() {
  return {
    // Astro keys its content cache on this name: change the number when the output changes.
    name: 'olivares-inline-code-2',
    element: {
      filter: ['code', 'strong'],
      visit(node, ctx) {
        const [text, more] = node.children
        if (more || text?.type !== 'text' || text.value.length > ONE_WORD || !/[-/ ]/.test(text.value)) return
        if (node.tagName === 'strong' && /\s/.test(text.value)) return
        if (ctx.parent(node)?.tagName === 'pre') return
        ctx.setProperty(node, 'className', ['olv-word'])
      },
    },
  }
}
