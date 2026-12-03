// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// no-small-text: forbid text under 12 px written as an arbitrary Tailwind size.
//
// The console's type ladder ends at the 12 px floor, in `text-metadata` and `text-metadata-s`
// (src/styles/tokens.css). `text-[11px]` is a second decision about the same thing, and it
// sits below the floor: a person who raises the browser's text size is not helped by a class
// that fixes the pixels (WCAG 1.4.4), and 10 px and 11 px are what found in 84 places.
//
// The rule flags, in any string or template chunk, `text-[<n>px]`, `text-[<n>rem]` and
// `text-[<n>em]` whose size is under 12 px (1 rem and 1 em are taken as 16 px), with or without
// a variant prefix (`md:text-[10px]`). Other arbitrary values (`w-[11px]`, `leading-[11px]`,
// `text-[var(--size)]`, `text-[length:var(--size)]`, `text-[#fff]`) are not text sizes under
// this rule and pass.

const SMALL = /(?<![\w-])text-\[(\d*\.?\d+)(px|rem|em)\]/g
const FLOOR_PX = 12

/** @type {import('eslint').Rule.RuleModule} */
export default {
  meta: {
    type: 'problem',
    docs: {
      description:
        'Forbid arbitrary text sizes under 12 px in favor of the metadata step',
    },
    schema: [],
    messages: {
      small:
        'Text under 12 px ("{{cls}}"): use text-metadata (or text-metadata-s for a counter or a key hint), which sets 0.75rem.',
    },
  },
  create(context) {
    function check(node, text) {
      if (typeof text !== 'string') return
      for (const m of text.matchAll(SMALL)) {
        const size = Number.parseFloat(m[1]) * (m[2] === 'px' ? 1 : 16)
        // A zero size hides the text of a rule (`text-[0px]` on an hr); it is not text.
        if (size > 0 && size < FLOOR_PX)
          context.report({ node, messageId: 'small', data: { cls: m[0] } })
      }
    }
    return {
      Literal(node) {
        check(node, node.value)
      },
      TemplateElement(node) {
        check(node, node.value.raw)
      },
    }
  },
}
