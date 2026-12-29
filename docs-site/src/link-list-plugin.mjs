// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The first page of a section lists its guides, one link for each line. Such a list gets the class that content.css
// lays out in columns, with a full row to click. A list with any other text stays a list.

/** A shorter list reads better as a plain list. */
const ENOUGH = 4

const inked = (nodes) => nodes.filter((node) => node.type !== 'text' || node.value.trim() !== '')

function onlyLink(item) {
  let nodes = inked(item.children)
  if (nodes.length === 1 && nodes[0].tagName === 'p') nodes = inked(nodes[0].children)
  return nodes.length === 1 && nodes[0].tagName === 'a'
}

export function linkListPlugin() {
  return {
    // Astro keys its content cache on this name: change the number when the output changes.
    name: 'olivares-link-list-1',
    element: {
      filter: ['ul'],
      visit(node, ctx) {
        const items = inked(node.children)
        if (items.length < ENOUGH || !items.every((item) => item.tagName === 'li' && onlyLink(item))) return
        ctx.setProperty(node, 'className', ['olv-links'])
      },
    },
  }
}
