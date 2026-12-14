// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// no-hardcoded-text: no hardcoded sentence in the console's JSX (a member reads the console in their own language).
//
// Every word a person reads goes through `t()`: translated, reviewed, and held by the parity
// gate. A sentence typed into JSX is English in every language, and nothing says so. The rule
// flags, in the product's JSX:
//   - JSX text that holds two letters in a row (`<span>Save</span>`, `<p>{n} items</p>`'s
//     " items");
//   - the literal `placeholder`, `label`, `aria-label`, `description`, `title` and `alt` of an
//     element (`<input placeholder="Search" />`, `label={'Name'}`).
// HTML entities (`&gt;`) and text with no two letters (a count, a dot, an arrow) pass. A text
// that must stay as written (a product, a protocol, a key cap, a token or an example value that
// reads the same in every language) is listed, whole and exactly, in the `allow` option: an
// object of text -> { reason, files }, kept in eslint-rules/hardcoded-text-allowed.json. A row
// exempts its text in the files it names (paths under src/, as `features/a/b.tsx`) and in no
// other file, so a label that reads the same in one place is not exempt where it should be
// translated. Whitespace is collapsed before the comparison, so a text wrapped over lines is
// the same text.
import { relative, resolve, sep } from 'node:path'

const LETTERS = /[A-Za-z]{2}/
const ENTITY = /&(?:#\d+|#x[0-9a-fA-F]+|[A-Za-z][A-Za-z0-9]*);/g
const ATTRIBUTES = new Set([
  'placeholder',
  'label',
  'aria-label',
  'description',
  'title',
  'alt',
])

/** @type {import('eslint').Rule.RuleModule} */
export default {
  meta: {
    type: 'problem',
    docs: {
      description:
        'Forbid hardcoded text in JSX: it goes through t() or is listed with a reason',
    },
    schema: [
      {
        type: 'object',
        properties: {
          allow: {
            type: 'object',
            additionalProperties: {
              type: 'object',
              properties: {
                reason: { type: 'string' },
                files: { type: 'array', items: { type: 'string' } },
              },
              required: ['reason', 'files'],
              additionalProperties: false,
            },
          },
        },
        additionalProperties: false,
      },
    ],
    messages: {
      text: 'Hardcoded text "{{text}}": say it through t() so it is translated, or list it, with this file, in eslint-rules/hardcoded-text-allowed.json with the reason it reads the same in every language.',
    },
  },
  create(context) {
    const allow = context.options[0]?.allow ?? {}
    // This file as `src/features/a/b.tsx`, the form the rows name after `src/`.
    const file = relative(context.cwd, resolve(context.cwd, context.filename))
      .split(sep)
      .join('/')
    function allowed(text) {
      const row = Object.hasOwn(allow, text) ? allow[text] : undefined
      return row !== undefined && row.files.some((f) => file === `src/${f}`)
    }
    function check(node, raw) {
      if (typeof raw !== 'string') return
      const text = raw.replace(/\s+/g, ' ').trim()
      if (!LETTERS.test(text.replace(ENTITY, ' '))) return
      if (allowed(text)) return
      context.report({ node, messageId: 'text', data: { text } })
    }
    /** The string an attribute value holds, when it is one: "x", {'x'} or {`x`}. */
    function literalOf(value) {
      if (!value) return undefined
      if (value.type === 'Literal') return value.value
      if (value.type !== 'JSXExpressionContainer') return undefined
      const inner = value.expression
      if (inner.type === 'Literal') return inner.value
      if (inner.type === 'TemplateLiteral' && inner.expressions.length === 0)
        return inner.quasis[0].value.cooked
      return undefined
    }
    return {
      JSXText(node) {
        check(node, node.value)
      },
      JSXAttribute(node) {
        if (node.name.type !== 'JSXIdentifier') return
        if (!ATTRIBUTES.has(node.name.name)) return
        check(node.value, literalOf(node.value))
      },
    }
  },
}
