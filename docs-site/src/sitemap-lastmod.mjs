// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// sitemap-lastmod — maps built docs URL pathnames to honest `<lastmod>` ISO timestamps derived
// from frontmatter `lastUpdated` or a single `git log` pass over `src/content/docs/`.
//
// Never invents "today": in a shallow checkout (where git only sees the boundary commit) or for
// generated pages without a source file, unverifiable dates are omitted.

import { execFileSync } from 'node:child_process'
import { existsSync, readdirSync, readFileSync } from 'node:fs'
import path from 'node:path'

const FRONTMATTER = /^---\r?\n([\s\S]*?)\r?\n---/
const LAST_UPDATED_LINE = /^lastUpdated:\s*(.+?)\s*$/m

/**
 * Parses a YAML frontmatter `lastUpdated` value into an ISO-8601 string, or `null` when absent,
 * boolean (`true`/`false`), or unparseable.
 *
 * @param {string} content
 * @returns {string | null}
 */
export function parseFrontmatterLastUpdated(content) {
  const fm = FRONTMATTER.exec(content)?.[1]
  if (!fm) return null
  const raw = LAST_UPDATED_LINE.exec(fm)?.[1]?.replace(/^['"]|['"]$/g, '').trim()
  if (!raw || /^(?:true|false|null|~)$/i.test(raw)) return null
  const parsed = new Date(raw)
  if (Number.isNaN(parsed.getTime())) return null
  return parsed.toISOString()
}

/**
 * Normalizes a docs-relative file path (`es/start/index.md`) to its URL slug (`es/start`).
 *
 * @param {string} relativeFile
 * @returns {string}
 */
export function fileToSlug(relativeFile) {
  return relativeFile
    .split(/[\\/]/)
    .join('/')
    .replace(/\.mdx?$/, '')
    .replace(/(^|\/)index$/, '')
}

/**
 * Normalizes a built URL pathname (`/es/start/quickstart/`) to its docs slug (`es/start/quickstart`).
 *
 * @param {string} pathname
 * @returns {string}
 */
export function pathnameToSlug(pathname) {
  return pathname.split(/[?#]/)[0].replace(/^\/+|\/+$/g, '')
}

function loadGitDates(docsDir) {
  const dates = new Map()
  try {
    const shallow = execFileSync('git', ['rev-parse', '--is-shallow-repository'], {
      cwd: docsDir,
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'ignore'],
    }).trim()
    // Shallow checkouts stamp unrelated files with the boundary commit date; refuse to emit that.
    if (shallow !== 'false') return dates

    const prefix = execFileSync('git', ['rev-parse', '--show-prefix'], {
      cwd: docsDir,
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'ignore'],
    }).trim()

    const out = execFileSync('git', ['log', '--format=__DATE__%cI', '--name-only', '--', '.'], {
      cwd: docsDir,
      encoding: 'utf8',
      maxBuffer: 64 * 1024 * 1024,
      stdio: ['ignore', 'pipe', 'ignore'],
    })

    let current = null
    for (const line of out.split(/\r?\n/)) {
      if (line.startsWith('__DATE__')) {
        const parsed = new Date(line.slice(8).trim())
        current = Number.isNaN(parsed.getTime()) ? null : parsed.toISOString()
      } else if (line && current && line.startsWith(prefix)) {
        const rel = line.slice(prefix.length)
        if (!/\.mdx?$/.test(rel)) continue
        const slug = fileToSlug(rel)
        if (!dates.has(slug)) dates.set(slug, current)
      }
    }
  } catch {
    // Git unavailable or not a repository: omit unverifiable git dates.
  }
  return dates
}

/**
 * Walks `docsDir` and returns `Map<slug, isoTimestamp>` using frontmatter `lastUpdated` first,
 * then git commit date (only in a non-shallow checkout). Pages with neither are omitted.
 *
 * @param {string} docsDir
 * @returns {Map<string, string>}
 */
export function buildLastmodMap(docsDir) {
  const result = new Map()
  if (!existsSync(docsDir)) return result

  const gitDates = loadGitDates(docsDir)

  const walk = (dir) => {
    for (const entry of readdirSync(dir, { withFileTypes: true })) {
      const full = path.join(dir, entry.name)
      if (entry.isDirectory()) {
        walk(full)
      } else if (/\.mdx?$/.test(entry.name) && !entry.name.startsWith('_')) {
        const rel = path.relative(docsDir, full)
        const slug = fileToSlug(rel)
        const fmDate = parseFrontmatterLastUpdated(readFileSync(full, 'utf8'))
        const chosen = fmDate ?? gitDates.get(slug) ?? null
        if (chosen) result.set(slug, chosen)
      }
    }
  }
  walk(docsDir)

  return result
}
