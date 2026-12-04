// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
const methods = new Set([
  'toLocaleString',
  'toLocaleDateString',
  'toLocaleTimeString',
])
const formatters = new Set([
  'DateTimeFormat',
  'NumberFormat',
  'RelativeTimeFormat',
  'ListFormat',
  'PluralRules',
  'Collator',
  'DisplayNames',
])

export default {
  meta: {
    type: 'problem',
    schema: [],
    messages: {
      locale:
        'Use lib/format or pass currentLanguage(); browser-default formatting ignores the chosen language.',
    },
  },
  create(context) {
    function check(node) {
      const callee = node.callee
      if (callee.type !== 'MemberExpression') return
      const name = callee.computed
        ? callee.property.value
        : callee.property.name
      const intl =
        callee.object.type === 'Identifier' &&
        callee.object.name === 'Intl' &&
        formatters.has(name)
      if (!intl && !methods.has(name)) return
      // Discovering the browser's time zone is not formatting display text.
      const member = node.parent
      if (
        intl &&
        name === 'DateTimeFormat' &&
        member.type === 'MemberExpression' &&
        member.property.name === 'resolvedOptions' &&
        member.parent.type === 'CallExpression' &&
        member.parent.parent.type === 'MemberExpression' &&
        member.parent.parent.property.name === 'timeZone'
      )
        return
      const locale = node.arguments[0]
      if (
        !locale ||
        (locale.type === 'Identifier' && locale.name === 'undefined') ||
        (locale.type === 'Literal' && locale.value === null)
      )
        context.report({ node, messageId: 'locale' })
    }
    return { CallExpression: check, NewExpression: check }
  },
}
