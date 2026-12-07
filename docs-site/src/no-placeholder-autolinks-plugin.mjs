// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Prevent GFM bare autolinks from turning placeholder, RFC 2606 example, or
// loopback URLs (for example in generated CLI flag descriptions) into clickable
// broken links. Explicit Markdown links `[label](url)` and real URLs are left
// unchanged.

const PLACEHOLDER_EXACT_HOSTS = new Set([
  'localhost',
  '::1',
  'example',
  'example.com',
  'example.net',
  'example.org',
  'invalid',
  'local',
  'lan',
  'test',
])

const PLACEHOLDER_SUFFIXES = [
  '.localhost',
  '.example',
  '.example.com',
  '.example.net',
  '.example.org',
  '.invalid',
  '.local',
  '.lan',
  '.test',
]

const LOOPBACK_IPV4 = /^127\.\d{1,3}\.\d{1,3}\.\d{1,3}$/

function decodeHtmlEntities(value) {
  return value.replaceAll('&lt;', '<').replaceAll('&gt;', '>').replaceAll('&amp;', '&')
}

export function isPlaceholderUrl(rawUrl) {
  if (typeof rawUrl !== 'string' || !/^https?:\/\//i.test(rawUrl)) return false

  const decoded = decodeHtmlEntities(rawUrl)
  if (/[<>]/.test(decoded) || /%3[ce]/i.test(decoded)) return true

  let parsed
  try {
    parsed = new URL(decoded)
  } catch {
    return false
  }

  const host = parsed.hostname.toLowerCase().replace(/^\[|\]$/g, '')
  if (PLACEHOLDER_EXACT_HOSTS.has(host)) return true
  if (LOOPBACK_IPV4.test(host)) return true
  return PLACEHOLDER_SUFFIXES.some((suffix) => host.endsWith(suffix))
}

function bareAutolinkText(node) {
  if (node.title) return null
  if (!Array.isArray(node.children) || node.children.length === 0) return null
  if (!node.children.every((child) => child && child.type === 'text' && typeof child.value === 'string')) {
    return null
  }
  const label = node.children.map((child) => child.value).join('')
  if (
    label === node.url ||
    decodeHtmlEntities(node.url) === label ||
    decodeHtmlEntities(node.url) === decodeHtmlEntities(label)
  ) {
    return label
  }
  return null
}

export function noPlaceholderAutolinksPlugin() {
  return {
    name: 'no-placeholder-autolinks',
    link(node, ctx) {
      if (typeof node.url !== 'string') return
      const label = bareAutolinkText(node)
      if (label === null) return
      if (isPlaceholderUrl(node.url)) {
        ctx.replaceNode(node, { type: 'text', value: label })
      }
    },
  }
}
