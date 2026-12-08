// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// test:install-license — enforces structural invariants across all 7 locales of how-to/install-a-license.md:
// 1. Every fenced command block (sh, bash, shell, dockerfile) is byte-identical across all 7 locales.
// 2. Every local relative file named in a command was introduced in prose earlier on the same page
//    (catches regressions like referencing ./customer.license when the steps only create olivares-license.key).
// 3. One reload form (no systemctl reload), one run-as form (no sudo -u olivares), explicit Compose -f,
//    BuildKit-free Dockerfile (no COPY --chmod), and no vendor sandbox rehearsal link.
// 4. A Windows PowerShell command runs a shell in WSL 2 only through `wsl.exe ... --exec sh -c '...'`: with `--` instead,
//    the distribution's login shell expands `$t` and `$rc` before `sh -c` runs and a failure exits 0, and the WSL 2
//    Linux environment of an earlier setup has no curl or wget (fetch with Windows' own curl.exe and pipe the bytes in).

import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import path from 'node:path'

export const LOCALES = ['en', 'de', 'es', 'fr', 'ja', 'ru', 'zh']
const COMMAND_LANGS = new Set(['sh', 'bash', 'shell', 'dockerfile', 'powershell'])

export function localePagePath(locale) {
  return locale === 'en'
    ? 'docs-site/src/content/docs/how-to/install-a-license.md'
    : `docs-site/src/content/docs/${locale}/how-to/install-a-license.md`
}

/** Parse every fenced code block (including indented blocks inside cautions/lists). */
export function parseFencedBlocks(markdown) {
  const lines = markdown.split(/\r?\n/)
  const blocks = []
  let i = 0
  while (i < lines.length) {
    const open = lines[i].match(/^([ \t]*)```([^\n]*)$/)
    if (!open) {
      i++
      continue
    }
    const indent = open[1]
    const lang = open[2].trim().toLowerCase()
    const startLine = i + 1
    const bodyLines = []
    i++
    let closed = false
    while (i < lines.length) {
      if (/^[ \t]*```\s*$/.test(lines[i])) {
        closed = true
        break
      }
      const line = indent && lines[i].startsWith(indent) ? lines[i].slice(indent.length) : lines[i]
      bodyLines.push(line)
      i++
    }
    if (!closed) {
      throw new Error(`unclosed code fence starting at line ${startLine}`)
    }
    blocks.push({ lang, body: bodyLines.join('\n'), line: startLine, endLine: i + 1 })
    i++
  }
  return blocks
}

function isLocalFilename(token) {
  if (!token) return false
  if (token === '-' || token === '.' || token === '..') return false
  if (token.startsWith('/') || token.startsWith('-') || token.startsWith('$') || token.startsWith('<')) return false
  if (/^https?:\/\//.test(token)) return false
  if (token.includes('://') || token.includes('...')) return false
  return true
}

function normalizeLocalFile(token) {
  return token.replace(/^['"]|['"]$/g, '').replace(/^\.\//, '')
}

/** Extract local relative files referenced in shell/dockerfile commands on a line. */
export function extractReferencedLocalFilesFromCommand(commandText) {
  const found = []
  const add = (raw) => {
    const clean = normalizeLocalFile(raw.replace(/[),;:`'"]+$/, ''))
    if (isLocalFilename(clean)) found.push(clean)
  }

  for (const m of commandText.matchAll(/(?:^|[\s<('|])\.\/([A-Za-z0-9._-]+)/g)) {
    add(m[1])
  }
  for (const m of commandText.matchAll(/\b(?:cat|Get-Content\s+-Raw)\s+([^\s|;&'"`]+)/g)) {
    add(m[1])
  }
  for (const m of commandText.matchAll(/<\s+([^\s|;&'"`]+)/g)) {
    add(m[1])
  }
  for (const m of commandText.matchAll(/\bchmod\s+[0-7]{3,4}\s+([^\s|;&'"`]+)/g)) {
    add(m[1])
  }
  for (const m of commandText.matchAll(/^\s*COPY\s+(?:--[^\s]+\s+)*([^\s]+)\s+\S+/gm)) {
    add(m[1])
  }
  for (const m of commandText.matchAll(/\bolivares\s+license\s+verify\s+--file\s+([^\s|;&'"`]+)/g)) {
    add(m[1])
  }
  for (const m of commandText.matchAll(/\bolivares\s+license\s+install\s+([^\s|;&'"`]+)/g)) {
    add(m[1])
  }
  return [...new Set(found)]
}

/** Check all invariants across a Map<locale, markdownText>. Returns an array of error strings. */
export function checkInstallLicenseDocs(pagesByLocale) {
  const errors = []
  const parsedByLocale = new Map()

  for (const locale of LOCALES) {
    const md = pagesByLocale.get(locale)
    if (typeof md !== 'string') {
      errors.push(`${locale}: missing page ${localePagePath(locale)}`)
      continue
    }
    try {
      parsedByLocale.set(locale, parseFencedBlocks(md))
    } catch (err) {
      errors.push(`${locale}: ${(err instanceof Error ? err.message : String(err))}`)
    }
  }

  // 1. Byte-identical fenced command blocks across all 7 locales.
  const enBlocks = (parsedByLocale.get('en') ?? []).filter((b) => COMMAND_LANGS.has(b.lang))
  if (enBlocks.length === 0) {
    errors.push('en: expected at least one fenced command block')
  }
  for (const locale of LOCALES) {
    if (locale === 'en' || !parsedByLocale.has(locale)) continue
    const locBlocks = parsedByLocale.get(locale).filter((b) => COMMAND_LANGS.has(b.lang))
    if (locBlocks.length !== enBlocks.length) {
      errors.push(`${locale}: has ${locBlocks.length} fenced command blocks, expected ${enBlocks.length} (matching en)`)
      continue
    }
    for (let idx = 0; idx < enBlocks.length; idx++) {
      const e = enBlocks[idx]
      const l = locBlocks[idx]
      if (l.lang !== e.lang) {
        errors.push(`${locale}: block #${idx} (line ${l.line}) has fence language "${l.lang}", expected "${e.lang}"`)
      }
      if (Buffer.compare(Buffer.from(l.body, 'utf8'), Buffer.from(e.body, 'utf8')) !== 0) {
        errors.push(`${locale}: block #${idx} (line ${l.line}) differs from en block #${idx} (line ${e.line})`)
      }
    }
  }

  // 2 & 3. Per-locale local-file introduction check and surface consistency guards.
  for (const locale of LOCALES) {
    const md = pagesByLocale.get(locale)
    const blocks = parsedByLocale.get(locale)
    if (typeof md !== 'string' || !blocks) continue
    const lines = md.split(/\r?\n/)

    // Build a mask of fenced lines so prose checks inspect only prose outside fenced blocks.
    const fencedLineSet = new Set()
    for (const b of blocks) {
      for (let ln = b.line; ln <= b.endLine; ln++) fencedLineSet.add(ln)
    }

    const proseUpTo = (beforeLine) => {
      const out = []
      for (let ln = 1; ln < beforeLine; ln++) {
        if (!fencedLineSet.has(ln)) out.push(lines[ln - 1])
      }
      return out.join('\n')
    }

    // Check local files referenced inside every fenced command block.
    for (const b of blocks) {
      if (!COMMAND_LANGS.has(b.lang)) continue
      const priorProse = proseUpTo(b.line)
      for (const file of extractReferencedLocalFilesFromCommand(b.body)) {
        if (!priorProse.includes(`\`${file}\``)) {
          errors.push(`${locale}:${b.line}: command references local file "${file}" which was not introduced in earlier prose as \`${file}\``)
        }
      }
    }

    // Check local files referenced inside inline code command spans outside fenced blocks.
    for (let ln = 1; ln <= lines.length; ln++) {
      if (fencedLineSet.has(ln)) continue
      const line = lines[ln - 1]
      for (const span of line.matchAll(/`([^`]+)`/g)) {
        const cmd = span[1]
        if (!/\b(?:olivares|docker|wsl\.exe|cat|Get-Content|chmod)\b/.test(cmd)) continue
        const priorProse = proseUpTo(ln) + '\n' + line.slice(0, span.index)
        for (const file of extractReferencedLocalFilesFromCommand(cmd)) {
          if (!priorProse.includes(`\`${file}\``)) {
            errors.push(`${locale}:${ln}: inline command references local file "${file}" which was not introduced in earlier prose as \`${file}\``)
          }
        }
      }
    }

    // Surface consistency guards (N-a, N-b, N-j, B2, B5).
    if (/\bsudo\s+-u\s+olivares\b/.test(md)) {
      errors.push(`${locale}: uses alternate "sudo -u olivares" form instead of the single "sudo olivares" form`)
    }
    if (/\bsystemctl\s+reload\b/.test(md)) {
      errors.push(`${locale}: uses alternate "systemctl reload" form instead of "sudo systemctl kill --signal=HUP olivares"`)
    }
    if (md.includes('/how-to/rehearse-commercial-cycle')) {
      errors.push(`${locale}: links to vendor sandbox rehearsal page /how-to/rehearse-commercial-cycle/`)
    }
    if (/COPY\s+--chmod/.test(md)) {
      errors.push(`${locale}: uses BuildKit-only COPY --chmod`)
    }
    for (const m of md.matchAll(/wsl\.exe\b[^\n`]*?\s--\s+sh\s+-c\b/g)) {
      errors.push(`${locale}: runs a shell through "wsl.exe ... -- sh -c", which expands its variables in the outer shell and exits 0 on failure; use "wsl.exe ... --exec sh -c": ${m[0]}`)
    }
    for (const m of md.matchAll(/wsl\.exe\b[^\n`]*?--exec\s+sh\s+-c\s+'[^'\n]*\b(?:curl|wget)\b/g)) {
      errors.push(`${locale}: fetches inside the WSL 2 Linux environment, which has no curl or wget; fetch with Windows' curl.exe and pipe it in: ${m[0]}`)
    }
    for (const m of md.matchAll(/docker compose[^\n`"]*/g)) {
      if (!m[0].includes('-f deploy/compose/docker-compose.yml')) {
        errors.push(`${locale}: docker compose command missing -f deploy/compose/docker-compose.yml: ${m[0]}`)
      }
    }
  }

  return errors
}

async function main() {
  const root = fileURLToPath(new URL('../../', import.meta.url))
  const pages = new Map()
  for (const locale of LOCALES) {
    const full = path.join(root, localePagePath(locale))
    pages.set(locale, await readFile(full, 'utf8'))
  }
  const errors = checkInstallLicenseDocs(pages)
  if (errors.length > 0) {
    for (const e of errors) console.error(`✗ install-license-docs: ${e}`)
    process.exit(1)
  }
  const count = parseFencedBlocks(pages.get('en')).filter((b) => COMMAND_LANGS.has(b.lang)).length
  console.log(`✓ install-license-docs: ${count} fenced command blocks byte-identical across ${LOCALES.length} locales, all local files introduced in prose, and reload/run-as/Compose/Dockerfile guards clean`)
}

if (process.argv[1] && fileURLToPath(import.meta.url) === path.resolve(process.argv[1])) await main()
