// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Puts every Markdown table inside a <div class="olv-table">. The frame scrolls sideways when a table is wider
// than the page, so the table keeps its own layout and its columns stay readable. The style is in content.css.

export function tableScrollPlugin() {
  return {
    // Astro keys its content cache on this name: change the number when the output changes.
    name: 'olivares-table-scroll-1',
    element: {
      filter: ['table'],
      visit(node, ctx) {
        ctx.wrapNode(node, { type: 'element', tagName: 'div', properties: { className: ['olv-table'] }, children: [] })
      },
    },
  }
}
