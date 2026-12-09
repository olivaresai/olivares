#!/usr/bin/env node
// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Writes the README's banner, .github/assets/olivares-banner-light.svg and -dark.svg: the console's
// lockup (BrandMark beside the outlined wordmark, web/src/components/layout/brand.tsx) on a clear
// ground, so the page's own light or dark background shows through. The wordmark is read from
// web/src/components/layout/wordmark-path.ts and the mark's four rows are BrandMark's, so the banner
// cannot drift from the console. Dark ink on the light page, light ink on the dark one; the second
// row is the brand orange in both.
//
//   node scripts/readme-banner.mjs           write both files
//   node scripts/readme-banner.mjs --check   exit 1 when a committed banner differs or any shipped
//                                            Markdown file opens a multi-line <picture> where GFM
//                                            closes it empty (CommonMark Type 6 / Type 7 break)
//   node scripts/readme-banner.mjs --selftest  verify the Markdown <picture> guard on red and green cases
import { existsSync, readdirSync, readFileSync, writeFileSync } from 'node:fs'
import { join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'

// GitHub renders Markdown with cmark-gfm, and whether a multi-line <picture> stays whole depends on the
// blocks its lines land in. parseBlocks follows cmark-gfm's block parsing closely enough to know, for each
// line, the leaf block it lands in (paragraph, HTML block, code, heading, table), the container that holds
// it (block quote, list item) and whether that item's list is tight: a tight list prints its paragraphs
// without <p>, so a <picture> opened in one is not closed by a </p>.
const HTML_STARTS = [
  null,
  /^<(?:script|pre|style|textarea)(?:[ >]|$)/i,
  /^<!--/,
  /^<\?/,
  /^<![A-Za-z]/,
  /^<!\[CDATA\[/,
  /^<\/?(?:address|article|aside|base|basefont|blockquote|body|caption|center|col|colgroup|dd|details|dialog|dir|div|dl|dt|fieldset|figcaption|figure|footer|form|frame|frameset|h[1-6]|head|header|hr|html|iframe|legend|li|link|main|menu|menuitem|nav|noframes|ol|optgroup|option|p|param|section|source|summary|table|tbody|td|tfoot|th|thead|title|tr|track|ul)(?: |\/?>|$)/i,
  /^(?:<[A-Za-z][A-Za-z0-9-]*(?: +[A-Za-z_:][\w.:-]*(?: *= *(?:[^ "'=<>`]+|'[^']*'|"[^"]*"))?)* *\/?>|<\/[A-Za-z][A-Za-z0-9-]* *>) *$/,
]
const HTML_ENDS = [null, /<\/(?:script|pre|style|textarea)>/i, /-->/, /\?>/, />/, /\]\]>/]
const ATX_RE = /^#{1,6}(?: |$)/
const FENCE_RE = /^(`{3,}|~{3,})(.*)$/
const SETEXT_RE = /^(?:=+|-+) *$/
const BREAK_RE = /^(?:(?:\* *){3,}|(?:- *){3,}|(?:_ *){3,})$/
const DELIM_ROW_RE = /^\|? *:?-+:? *(?:\| *:?-+:? *)*\|? *$/
const LEAVES = new Set(['paragraph', 'heading', 'break', 'fence', 'code', 'html', 'table'])

const expandTabs = (line) => {
  let out = ''
  for (const ch of line) out += ch === '\t' ? ' '.repeat(4 - (out.length % 4)) : ch
  return out
}
const cells = (row) => row.trim().replace(/^\|/, '').replace(/\|$/, '').split('|').length
const lastChild = (b) => b.children[b.children.length - 1]

function parseBlocks(text) {
  const lines = text.replace(/^\uFEFF/, '').split(/\r\n|\r|\n/).map(expandTabs)
  const doc = { type: 'document', parent: null, children: [], open: true }
  const leafOf = lines.map(() => null) // the leaf block each line lands in (null: blank or marker only)
  const textOf = lines.map(() => '') // the part of the line that belongs to that leaf
  const opensContainer = lines.map(() => false)
  const close = (b) => {
    for (let x = b; x && x.open; x = lastChild(x)) x.open = false
  }
  const canContain = (parent, type) =>
    parent.type === 'list' ? type === 'item' : !LEAVES.has(parent.type) && type !== 'item'
  const addChild = (parent, block) => {
    while (!canContain(parent, block.type)) {
      close(parent)
      parent = parent.parent
    }
    if (lastChild(parent)) close(lastChild(parent))
    Object.assign(block, { parent, children: [], open: true, lastLineBlank: false })
    parent.children.push(block)
    return block
  }
  for (let n = 0; n < lines.length; n++) {
    const ln = lines[n]
    let offset = 0
    let first = 0
    let indent = 0
    let blank = false
    const scan = () => {
      for (first = offset; ln[first] === ' '; ) first++
      indent = first - offset
      blank = first >= ln.length
    }
    let current = doc
    while (lastChild(current) && lastChild(current).open) current = lastChild(current)
    // 1. The open blocks this line continues.
    let container = doc
    let allMatched = true
    let fenceClosed = false
    for (let b = lastChild(container); b && b.open; b = lastChild(container)) {
      scan()
      let ok = false
      if (b.type === 'quote') {
        ok = indent < 4 && ln[first] === '>'
        if (ok) offset = first + (ln[first + 1] === ' ' ? 2 : 1)
      } else if (b.type === 'item') {
        if (!blank && indent >= b.markerOffset + b.padding) {
          ok = true
          offset += b.markerOffset + b.padding
        } else if (blank && b.children.length) {
          ok = true
          offset = first
        }
      } else if (b.type === 'list') {
        ok = true
      } else if (b.type === 'fence') {
        const m = indent < 4 && ln.slice(first).match(/^(`{3,}|~{3,}) *$/)
        if (m && m[1][0] === b.fenceChar && m[1].length >= b.fenceLength) {
          leafOf[n] = b
          close(b)
          fenceClosed = true
          break
        }
        ok = true
        for (let k = 0; k < b.fenceOffset && ln[offset] === ' '; k++) offset++
      } else if (b.type === 'code') {
        if (indent >= 4) {
          ok = true
          offset += 4
        } else if (blank) {
          ok = true
          offset = first
        }
      } else if (b.type === 'html') {
        ok = !(blank && b.htmlType >= 6)
      } else if (b.type === 'paragraph' || b.type === 'table') {
        ok = !blank
      }
      if (!ok) {
        allMatched = false
        break
      }
      container = b
    }
    if (fenceClosed) continue
    const lastMatched = container
    // 2. The new blocks this line opens.
    let maybeLazy = current.type === 'paragraph'
    while (container.type !== 'fence' && container.type !== 'code' && container.type !== 'html') {
      scan()
      const rest = ln.slice(first)
      const t = container.type
      let m
      if (indent < 4 && rest[0] === '>') {
        offset = first + (ln[first + 1] === ' ' ? 2 : 1)
        container = addChild(container, { type: 'quote' })
        opensContainer[n] = true
      } else if (indent < 4 && ATX_RE.test(rest)) {
        offset = first
        container = addChild(container, { type: 'heading' })
      } else if (indent < 4 && (m = rest.match(FENCE_RE)) && !(m[1][0] === '`' && m[2].includes('`'))) {
        offset = first
        container = addChild(container, { type: 'fence', fenceChar: m[1][0], fenceLength: m[1].length, fenceOffset: indent })
      } else if (indent < 4 && rest[0] === '<' && (m = HTML_STARTS.findIndex((re, k) => re && re.test(rest) && (k < 7 || t !== 'paragraph'))) > 0) {
        offset = first
        container = addChild(container, { type: 'html', htmlType: m })
      } else if (indent < 4 && t === 'paragraph' && SETEXT_RE.test(rest)) {
        container.type = 'heading' // the paragraph becomes a setext heading
        offset = first
      } else if (indent < 4 && !(t === 'paragraph' && !allMatched) && BREAK_RE.test(rest)) {
        offset = first
        container = addChild(container, { type: 'break' })
      } else if (indent < 4 && (m = rest.match(/^(?:[-+*]|(\d{1,9})([.)]))(?= |$)/)) &&
        !(t === 'paragraph' && (/^ *$/.test(rest.slice(m[0].length)) || (m[1] !== undefined && Number(m[1]) !== 1)))) {
        const width = m[0].length
        let spaces = 0
        while (rest[width + spaces] === ' ') spaces++
        const empty = width + spaces >= rest.length
        const markerOffset = indent
        const padding = spaces >= 5 || spaces < 1 || empty ? width + 1 : width + spaces
        offset = first + width + (spaces >= 5 || empty ? Math.min(spaces, 1) : spaces)
        const kind = m[1] === undefined ? m[0] : m[2]
        if (t !== 'list' || container.kind !== kind) container = addChild(container, { type: 'list', kind })
        container = addChild(container, { type: 'item', markerOffset, padding, startLine: n })
        opensContainer[n] = true
      } else if (indent >= 4 && !maybeLazy && !blank) {
        offset += 4
        container = addChild(container, { type: 'code' })
      } else if (t === 'paragraph' && allMatched && DELIM_ROW_RE.test(rest) && rest.includes('-') &&
        (rest.includes('|') || textOf[n - 1].includes('|')) && cells(rest) === cells(textOf[n - 1])) {
        container.type = 'table' // the paragraph's line was a table's header row
        offset = first
      } else {
        break
      }
      if (LEAVES.has(container.type)) break
      maybeLazy = false
    }
    // 3. The rest of the line is text for the container it reached.
    scan()
    if (blank && lastChild(container)) lastChild(container).lastLineBlank = true
    container.lastLineBlank =
      blank && !['quote', 'heading', 'break', 'fence'].includes(container.type) &&
      !(container.type === 'item' && !container.children.length && container.startLine === n)
    for (let p = container.parent; p; p = p.parent) p.lastLineBlank = false
    if (current !== lastMatched && container === lastMatched && !blank && current.type === 'paragraph') {
      leafOf[n] = current // a lazy continuation line
      textOf[n] = ln.slice(first)
      continue
    }
    if (container === lastMatched && lastChild(container) && lastChild(container).open) close(lastChild(container))
    if (container.type === 'fence' || container.type === 'code' || container.type === 'html') {
      leafOf[n] = container
      textOf[n] = ln.slice(offset)
      if (container.type === 'html' && container.htmlType <= 5 && HTML_ENDS[container.htmlType].test(textOf[n])) close(container)
    } else if (blank) {
      // nothing to add
    } else if (LEAVES.has(container.type)) {
      leafOf[n] = container
      textOf[n] = ln.slice(first)
    } else {
      container = addChild(container, { type: 'paragraph' })
      leafOf[n] = container
      textOf[n] = ln.slice(first)
    }
    if (container.type === 'heading' || container.type === 'break') close(container)
  }
  // A list is loose when an item, or a block inside an item, ends with a blank line and more follows.
  const endsWithBlankLine = (b) => {
    for (; b; b = b.type === 'list' || b.type === 'item' ? lastChild(b) : null) if (b.lastLineBlank) return true
    return false
  }
  const visit = (b) => {
    if (b.type === 'list') {
      b.tight = !b.children.some((item, k) => {
        const more = k + 1 < b.children.length
        return (item.lastLineBlank && more) ||
          item.children.some((sub, s) => (more || s + 1 < item.children.length) && endsWithBlankLine(sub))
      })
    }
    b.children.forEach(visit)
  }
  visit(doc)
  return { lines, leafOf, textOf, opensContainer }
}

// The part of a line that GitHub reads as HTML: code spans are text and comments are hidden. A comment
// block (it starts with <!--) ends on its first line holding -->, and only what follows that is HTML.
const htmlText = (leaf, text) => {
  if (!leaf || leaf.type === 'fence' || leaf.type === 'break') return ''
  if (leaf.type === 'html' && leaf.htmlType === 2) {
    const end = text.indexOf('-->')
    text = end < 0 ? '' : text.slice(end + 3)
  }
  if (leaf.type === 'paragraph' || leaf.type === 'heading' || leaf.type === 'table') {
    text = text.replace(/(`+)(?!`)[^]*?(?<!`)\1(?!`)/g, '')
  }
  return text.replace(/<!--[^]*?(?:-->|$)/g, '')
}
const unwrapped = (leaf) => leaf.type === 'paragraph' && leaf.parent.type === 'item' && leaf.parent.parent.tight

// Refuses a <picture> that GitHub does not render whole:
//   - one written in capitals (GitHub drops <PICTURE>), or never closed;
//   - one indented four spaces from where its block starts (GitHub shows it as code);
//   - one opened on a heading or table line;
//   - one whose lines, up to </picture>, do not stay in one paragraph or in HTML blocks of one container:
//     a <source> line, a blank line or code ends the paragraph it opened in, so GitHub closes <picture>
//     empty (a paragraph in a tight list prints without <p> and does not close it); the end of a list item
//     or block quote closes it too.
// A <picture> in a fenced code block or an HTML comment is text, not checked.
function checkMarkdownPictures(text, label) {
  const { lines, leafOf, textOf, opensContainer } = parseBlocks(text)
  const findings = []
  const refuse = (i, why) => findings.push(`${label}:${i + 1}: <picture> ${why}`)
  const html = (i) => htmlText(leafOf[i], textOf[i])
  for (let i = 0; i < lines.length; i++) {
    const leaf = leafOf[i]
    const t = html(i)
    if (!/<\/?picture(?=[\s/>]|$)/i.test(t)) continue
    if (/<\/?picture(?=[\s/>]|$)/i.test(t.replace(/<\/?picture(?=[\s/>]|$)/g, ''))) {
      refuse(i, 'is written in capitals, and GitHub drops it; write <picture> in lowercase')
      continue
    }
    const open = t.lastIndexOf('<picture')
    if (open < 0 || open < t.lastIndexOf('</picture')) continue // closed on its own line
    if (leaf.type === 'code') {
      refuse(i, 'is indented four spaces from where its block starts, so GitHub shows it as code; indent it less')
      continue
    }
    if (leaf.type !== 'paragraph' && leaf.type !== 'html') {
      refuse(i, 'opens on a heading or table line; put it on a line of its own after a blank line')
      continue
    }
    let j = i + 1
    while (j < lines.length && !/<\/picture\s*>/.test(html(j))) j++
    if (j === lines.length) {
      refuse(i, 'has no </picture>')
      continue
    }
    const leaves = [...new Set(leafOf.slice(i, j + 1).filter(Boolean))]
    if (leaves.length === 1) continue
    if (opensContainer.slice(i + 1, j + 1).some(Boolean) || leaves.some((b) => b.parent !== leaf.parent)) {
      refuse(i, 'is cut by the end of a list item or block quote before </picture>; keep all of it inside one, indented to its text')
    } else if (leaves.some((b) => b.type !== 'html' && !unwrapped(b))) {
      refuse(i, leaf.type === 'paragraph' && !unwrapped(leaf)
        ? 'opens inside a paragraph that ends before </picture> (a <source> line, a blank line or code ends it), so GitHub closes <picture> empty; put the opening tag in an HTML block: directly under <div>/<p>, or alone on its line after a blank line'
        : 'is cut before </picture> by a blank line followed by text or code (indented four spaces); remove the blank line')
    }
  }
  return findings
}

function collectMarkdownRecursive(dir, out) {
  if (!existsSync(dir)) return
  for (const entry of readdirSync(dir, { withFileTypes: true }).sort((a, b) =>
    a.name.localeCompare(b.name),
  )) {
    if (entry.name === 'node_modules' || entry.name === '.git') continue
    const full = join(dir, entry.name)
    if (entry.isDirectory()) {
      collectMarkdownRecursive(full, out)
    } else if (entry.isFile() && entry.name.endsWith('.md')) {
      out.push(full)
    }
  }
}

function publicMarkdownFiles(rootDir) {
  const files = []
  for (const entry of readdirSync(rootDir, { withFileTypes: true }).sort((a, b) =>
    a.name.localeCompare(b.name),
  )) {
    if (entry.isFile() && entry.name.endsWith('.md')) {
      files.push(join(rootDir, entry.name))
    }
  }
  for (const dirRel of [
    '.github',
    'docs/i18n',
    'appliance/server-repo',
    'connectors',
    'deploy',
    'examples',
    'sdk',
    'clients',
  ]) {
    collectMarkdownRecursive(join(rootDir, dirRel), files)
  }
  return files
}

if (process.argv.includes('--selftest')) {
  // The 28 forms of the first re-check and 3 extra cases, then the 66 forms of the second re-check; each
  // was measured against POST https://api.github.com/markdown (mode gfm), with the link and image values
  // shortened here. No network call during --selftest.
  const cases = [
    {
      name: '01 red: text line, then <picture>',
      wantError: true,
      md: 'Intro text\n<picture>\n  <source media="(prefers-color-scheme: dark)" srcset="d.webp">\n  <img src="l.webp" alt="x">\n</picture>\n',
    },
    {
      name: '02 green: text, blank line, <picture>',
      wantError: false,
      md: 'Intro text\n\n<picture>\n  <source media="(prefers-color-scheme: dark)" srcset="d.webp">\n  <img src="l.webp" alt="x">\n</picture>\n',
    },
    {
      name: '03 green: <div align>, blank line, <picture>',
      wantError: false,
      md: '<div align="center">\n\n<picture>\n  <source media="(prefers-color-scheme: dark)" srcset="d.webp">\n  <img src="l.webp" alt="x">\n</picture>\n\n</div>\n',
    },
    {
      name: '04a green: <p align>, then <picture> on the next line',
      wantError: false,
      md: '<p align="center">\n<picture>\n  <source media="(prefers-color-scheme: dark)" srcset="d.webp">\n  <img src="l.webp" alt="x">\n</picture>\n</p>\n',
    },
    {
      name: '04b green: <p align="center"><picture> on one line',
      wantError: false,
      md: '<p align="center"><picture>\n  <source media="(prefers-color-scheme: dark)" srcset="d.webp">\n  <img src="l.webp" alt="x">\n</picture></p>\n',
    },
    {
      name: '04c green: <div align="center"><a href><picture> on one line',
      wantError: false,
      md: '<div align="center"><a href="https://olivares.ai"><picture>\n  <source media="(prefers-color-scheme: dark)" srcset="d.webp">\n  <img src="l.webp" alt="x">\n</picture></a></div>\n',
    },
    {
      name: '05a green: <div align>, then <a href><picture> (hero form)',
      wantError: false,
      md: '<div align="center">\n<a href="https://olivares.ai"><picture>\n  <source media="(prefers-color-scheme: dark)" srcset="d.webp">\n  <img src="l.webp" alt="x">\n</picture></a>\n\n**Tagline**\n\n</div>\n',
    },
    {
      name: '05b red: <div align>, blank line, <a href><picture> (broken hero)',
      wantError: true,
      md: '<div align="center">\n\n<a href="https://olivares.ai"><picture>\n  <source media="(prefers-color-scheme: dark)" srcset="d.webp">\n  <img src="l.webp" alt="x">\n</picture></a>\n\n</div>\n',
    },
    {
      name: '05c red: <a href><picture> at start of file',
      wantError: true,
      md: '<a href="https://olivares.ai"><picture>\n  <source media="(prefers-color-scheme: dark)" srcset="d.webp">\n  <img src="l.webp" alt="x">\n</picture></a>\n',
    },
    {
      name: '05d green: text, blank line, lone <a href> line, then <picture>',
      wantError: false,
      md: 'Intro\n\n<a href="https://olivares.ai">\n<picture>\n  <source media="(prefers-color-scheme: dark)" srcset="d.webp">\n  <img src="l.webp" alt="x">\n</picture>\n</a>\n',
    },
    {
      name: '05e green: <a href><picture><source> on one line, <img> below',
      wantError: false,
      md: 'Intro\n\n<a href="https://olivares.ai"><picture><source media="(prefers-color-scheme: dark)" srcset="d.webp">\n  <img src="l.webp" alt="x">\n</picture></a>\n',
    },
    {
      name: '06a green: <picture> with dark then light <source>',
      wantError: false,
      md: '<picture>\n  <source media="(prefers-color-scheme: dark)" srcset="d.webp">\n  <source media="(prefers-color-scheme: light)" srcset="l.webp">\n  <img src="l.webp" alt="x">\n</picture>\n',
    },
    {
      name: '06b green: <picture> with light then dark <source>',
      wantError: false,
      md: '<picture>\n  <source media="(prefers-color-scheme: light)" srcset="l.webp">\n  <source media="(prefers-color-scheme: dark)" srcset="d.webp">\n  <img src="l.webp" alt="x">\n</picture>\n',
    },
    {
      name: '07a red: <picture> indented four spaces after blank line (code)',
      wantError: true,
      md: 'Intro\n\n    <picture>\n    <source media="(prefers-color-scheme: dark)" srcset="d.webp">\n    <img src="l.webp" alt="x">\n    </picture>\n',
    },
    {
      name: '07b green: <picture> indented four spaces inside <div>',
      wantError: false,
      md: '<div align="center">\n    <picture>\n      <source media="(prefers-color-scheme: dark)" srcset="d.webp">\n      <img src="l.webp" alt="x">\n    </picture>\n</div>\n',
    },
    {
      name: '08a green: list item - <picture>, continuation indented two',
      wantError: false,
      md: '- <picture>\n  <source media="(prefers-color-scheme: dark)" srcset="d.webp">\n  <img src="l.webp" alt="x">\n  </picture>\n',
    },
    {
      name: '08b green: list item text, blank line, <picture> indented two',
      wantError: false,
      md: '- Item text\n\n  <picture>\n    <source media="(prefers-color-scheme: dark)" srcset="d.webp">\n    <img src="l.webp" alt="x">\n  </picture>\n',
    },
    {
      name: '09 green: table cell with one-line <picture>',
      wantError: false,
      md: '| Col |\n|---|\n| <picture><source media="(prefers-color-scheme: dark)" srcset="d.png"><img src="l.png" alt="x"></picture> |\n',
    },
    {
      name: '10a green: HTML comment line, then <picture>',
      wantError: false,
      md: '<!-- note -->\n<picture>\n  <source media="(prefers-color-scheme: dark)" srcset="d.webp">\n  <img src="l.webp" alt="x">\n</picture>\n',
    },
    {
      name: '10b red: HTML comment line, then <a href><picture>',
      wantError: true,
      md: '<!-- note -->\n<a href="https://olivares.ai"><picture>\n  <source media="(prefers-color-scheme: dark)" srcset="d.webp">\n  <img src="l.webp" alt="x">\n</picture></a>\n',
    },
    {
      name: '11a green: CRLF, hero form',
      wantError: false,
      md: '<div align="center">\r\n<a href="https://olivares.ai"><picture>\r\n  <source media="(prefers-color-scheme: dark)" srcset="d.webp">\r\n  <img src="l.webp" alt="x">\r\n</picture></a>\r\n\r\n</div>\r\n',
    },
    {
      name: '11b red: CRLF, broken hero form',
      wantError: true,
      md: '<div align="center">\r\n\r\n<a href="https://olivares.ai"><picture>\r\n  <source media="(prefers-color-scheme: dark)" srcset="d.webp">\r\n  <img src="l.webp" alt="x">\r\n</picture></a>\r\n',
    },
    {
      name: '11c red: CRLF, text then <picture>',
      wantError: true,
      md: 'Intro text\r\n<picture>\r\n  <source media="(prefers-color-scheme: dark)" srcset="d.webp">\r\n  <img src="l.webp" alt="x">\r\n</picture>\r\n',
    },
    {
      name: '12 green: <div>, blank line, <a href><img></a>, no <picture>',
      wantError: false,
      md: '<div align="center">\n\n<a href="https://olivares.ai"><img src="m.svg" alt="x" width="64" height="64"></a>\n\n</div>\n',
    },
    {
      name: '13 green: ## heading, then <picture>',
      wantError: false,
      md: '## Screens\n<picture>\n  <source media="(prefers-color-scheme: dark)" srcset="d.webp">\n  <img src="l.webp" alt="x">\n</picture>\n',
    },
    {
      name: '14 green: closing </div> line, then <a href><picture>',
      wantError: false,
      md: '</div>\n<a href="https://olivares.ai"><picture>\n  <source media="(prefers-color-scheme: dark)" srcset="d.webp">\n  <img src="l.webp" alt="x">\n</picture></a>\n',
    },
    {
      name: '15 green: block quote > <picture>',
      wantError: false,
      md: '> <picture>\n> <source media="(prefers-color-scheme: dark)" srcset="d.webp">\n> <img src="l.webp" alt="x">\n> </picture>\n',
    },
    {
      name: '16 green: <a href><picture> with <source> and <img> indented four',
      wantError: false,
      md: '<a href="https://olivares.ai"><picture>\n    <source media="(prefers-color-scheme: dark)" srcset="d.webp">\n    <img src="l.webp" alt="x">\n</picture></a>\n',
    },
    {
      name: 'extra red: paragraph + blank line + <a href><picture>',
      wantError: true,
      md: 'Intro\n\n<a href="https://olivares.ai"><picture>\n  <source media="(prefers-color-scheme: dark)" srcset="d.webp">\n  <img src="l.webp" alt="x">\n</picture></a>\n',
    },
    {
      name: 'extra green: single-line <picture> badges inside <p>',
      wantError: false,
      md: '<p>\n<picture><source media="(prefers-color-scheme: dark)" srcset="d.png"><img src="l.png" alt="x"></picture>\n</p>\n',
    },
    {
      name: 'extra green: <picture> inside a fenced code block',
      wantError: false,
      md: '```html\n<a href="https://olivares.ai"><picture>\n  <source media="(prefers-color-scheme: dark)" srcset="d.webp">\n</picture></a>\n```\n',
    },
    {
      name: "N01 green (GitHub whole): tight bullet item: text, then <picture> indented two, <source> indented four",
      wantError: false,
      md: "- Open the console.\n  <picture>\n    <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n    <img src=\"l.webp\" alt=\"Sample screen\">\n  </picture>\n",
    },
    {
      name: "N02 green (GitHub whole): tight numbered item: text, <picture> indented three, <source> five",
      wantError: false,
      md: "1. Open the console.\n   <picture>\n     <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n     <img src=\"l.webp\" alt=\"Sample screen\">\n   </picture>\n",
    },
    {
      name: "N03 green (GitHub whole): bullet item, blank line, <picture> indented four (item content at two)",
      wantError: false,
      md: "- Open the console.\n\n    <picture>\n      <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n      <img src=\"l.webp\" alt=\"Sample screen\">\n    </picture>\n",
    },
    {
      name: "N04 green (GitHub whole): numbered item, blank line, <picture> indented four",
      wantError: false,
      md: "1. Open the console.\n\n    <picture>\n      <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n      <img src=\"l.webp\" alt=\"Sample screen\">\n    </picture>\n",
    },
    {
      name: "N05 green (GitHub whole): nested item, blank line, <picture> indented four (its content column)",
      wantError: false,
      md: "- Setup\n  - Open the console.\n\n    <picture>\n      <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n      <img src=\"l.webp\" alt=\"Sample screen\">\n    </picture>\n",
    },
    {
      name: "N06 green (GitHub whole): tight nested item: text, <picture> indented four, <source> six",
      wantError: false,
      md: "- Setup\n  - Open the console.\n    <picture>\n      <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n      <img src=\"l.webp\" alt=\"Sample screen\">\n    </picture>\n",
    },
    {
      name: "N07 green (GitHub whole): numbered item, blank line, <picture> indented three",
      wantError: false,
      md: "1. Open the console.\n\n   <picture>\n     <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n     <img src=\"l.webp\" alt=\"Sample screen\">\n   </picture>\n",
    },
    {
      name: "N08 red (GitHub code): - and six spaces, then <picture>",
      wantError: true,
      md: "-      <picture>\n       <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n       <img src=\"l.webp\" alt=\"Sample screen\">\n       </picture>\n",
    },
    {
      name: "N09 red (GitHub code): <picture> indented with a tab after a blank line",
      wantError: true,
      md: "Some intro text\n\n\t<picture>\n\t<source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n\t<img src=\"l.webp\" alt=\"Sample screen\">\n\t</picture>\n",
    },
    {
      name: "N10 green (GitHub whole): bullet item, blank line, <picture> indented with a tab",
      wantError: false,
      md: "- Open the console.\n\n\t<picture>\n\t  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n\t  <img src=\"l.webp\" alt=\"Sample screen\">\n\t</picture>\n",
    },
    {
      name: "N11 green (GitHub whole): <picture> after a blank line, <source>/<img> indented with tabs",
      wantError: false,
      md: "Some intro text\n\n<picture>\n\t<source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n\t<img src=\"l.webp\" alt=\"Sample screen\">\n</picture>\n",
    },
    {
      name: "N12 green (GitHub whole): CRLF, N01",
      wantError: false,
      md: "- Open the console.\r\n  <picture>\r\n    <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\r\n    <img src=\"l.webp\" alt=\"Sample screen\">\r\n  </picture>\r\n",
    },
    {
      name: "N13 green (GitHub whole): CRLF, N03",
      wantError: false,
      md: "- Open the console.\r\n\r\n    <picture>\r\n      <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\r\n      <img src=\"l.webp\" alt=\"Sample screen\">\r\n    </picture>\r\n",
    },
    {
      name: "N14 green (inside a fenced code block): ~~~ fenced block holding the old broken form",
      wantError: false,
      md: "~~~html\n<div align=\"center\">\n\n<a href=\"https://olivares.ai\"><picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n</picture></a>\n~~~\n",
    },
    {
      name: "N15 red (GitHub partial): block quote with a fenced block, then the old broken hero",
      wantError: true,
      md: "> Example:\n>\n> ```html\n> <img src=\"x.png\" alt=\"x\">\n> ```\n\n<div align=\"center\">\n\n<a href=\"https://olivares.ai\"><picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n  <img src=\"l.webp\" alt=\"Sample screen\">\n</picture></a>\n\n</div>\n",
    },
    {
      name: "N16 red (GitHub partial): fence opened on a nested list marker line, then the old broken hero",
      wantError: true,
      md: "- Install:\n  - ```bash\n    echo example\n    ```\n\n<div align=\"center\">\n\n<a href=\"https://olivares.ai\"><picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n  <img src=\"l.webp\" alt=\"Sample screen\">\n</picture></a>\n\n</div>\n",
    },
    {
      name: "N17 green (inside an HTML comment): multi-line HTML comment holding the broken form",
      wantError: false,
      md: "<!--\n<div align=\"center\">\n\n<a href=\"https://olivares.ai\"><picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n</picture></a>\n-->\nSome text\n",
    },
    {
      name: "N18 green (GitHub whole): <!-- \u2026 --> and text on one line, then <picture>",
      wantError: false,
      md: "<!-- a comment --> Some text\n<picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n  <img src=\"l.webp\" alt=\"Sample screen\">\n</picture>\n",
    },
    {
      name: "N19 red (GitHub partial):    fence closed by four backticks, then the old broken hero",
      wantError: true,
      md: "```html\n<p>x</p>\n````\n\n<div align=\"center\">\n\n<a href=\"https://olivares.ai\"><picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n  <img src=\"l.webp\" alt=\"Sample screen\">\n</picture></a>\n\n</div>\n",
    },
    {
      name: "N20 red (GitHub drops <picture>): the hero form in capitals (<DIV>, <A>, <PICTURE>, <SOURCE>, <IMG>)",
      wantError: true,
      md: "<DIV align=\"center\">\n<A href=\"https://olivares.ai\"><PICTURE>\n  <SOURCE media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n  <IMG src=\"l.webp\" alt=\"Sample screen\">\n</PICTURE></A>\n\n**A tagline**\n\n</DIV>\n",
    },
    {
      name: "N21 red (GitHub drops <picture>): the old broken form in capitals",
      wantError: true,
      md: "<DIV align=\"center\">\n\n<A href=\"https://olivares.ai\"><PICTURE>\n  <SOURCE media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n  <IMG src=\"l.webp\" alt=\"Sample screen\">\n</PICTURE></A>\n\n</DIV>\n",
    },
    {
      name: "N22 red (GitHub drops <picture>): text then <PICTURE> in capitals",
      wantError: true,
      md: "Some intro text\n<PICTURE>\n  <SOURCE media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n  <IMG src=\"l.webp\" alt=\"Sample screen\">\n</PICTURE>\n",
    },
    {
      name: "N23 green (GitHub whole): <picture> after a blank line, <source>/<img> attributes on several lines",
      wantError: false,
      md: "Some intro text\n\n<picture>\n  <source\n    media=\"(prefers-color-scheme: dark)\"\n    srcset=\"d.webp\">\n  <img\n    src=\"l.webp\"\n    alt=\"Sample screen\">\n</picture>\n",
    },
    {
      name: "N24 red (GitHub empty): text, blank, <a href><picture>, <source attributes on several lines",
      wantError: true,
      md: "Some intro text\n\n<a href=\"https://olivares.ai\"><picture>\n  <source\n    media=\"(prefers-color-scheme: dark)\"\n    srcset=\"d.webp\">\n  <img src=\"l.webp\" alt=\"Sample screen\">\n</picture></a>\n",
    },
    {
      name: "N25 red (GitHub empty): text, blank, <picture with attributes on the next line",
      wantError: true,
      md: "Some intro text\n\n<picture\n  class=\"hero\">\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n  <img src=\"l.webp\" alt=\"Sample screen\">\n</picture>\n",
    },
    {
      name: "N26 green (GitHub whole): <div>, then <a with href on the next line and <picture>",
      wantError: false,
      md: "<div align=\"center\">\n<a\n  href=\"https://olivares.ai\"><picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n  <img src=\"l.webp\" alt=\"Sample screen\">\n</picture></a>\n</div>\n",
    },
    {
      name: "N27 green (GitHub whole): hero form, text after </picture></a>",
      wantError: false,
      md: "<div align=\"center\">\n<a href=\"https://olivares.ai\"><picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n  <img src=\"l.webp\" alt=\"Sample screen\">\n</picture></a> A caption\n\n</div>\n",
    },
    {
      name: "N28 green (GitHub whole): paragraph <a href><picture><source> form, text after the closing tags",
      wantError: false,
      md: "Some intro text\n\n<a href=\"https://olivares.ai\"><picture><source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n<img src=\"l.webp\" alt=\"Sample screen\">\n</picture></a> and more text.\n",
    },
    {
      name: "N29 green (GitHub whole): <picture> block, text after </picture>",
      wantError: false,
      md: "<picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n  <img src=\"l.webp\" alt=\"Sample screen\">\n</picture> A caption\n",
    },
    {
      name: "N30 green (named in inline code): prose naming  <picture>  in inline code",
      wantError: false,
      md: "The hero uses a `<picture>` element, so the image follows the theme.\n\nMore text.\n",
    },
    {
      name: "N31 green (named in inline code in a list): list item naming  <picture>  in inline code (a changelog entry)",
      wantError: false,
      md: "- README: the hero `<picture>` renders again.\n- Another entry.\n",
    },
    {
      name: "N32 green (GitHub whole): setext heading (=====), then <picture>",
      wantError: false,
      md: "Screens\n=======\n<picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n  <img src=\"l.webp\" alt=\"Sample screen\">\n</picture>\n",
    },
    {
      name: "N33 green (GitHub whole): UTF-8 BOM, then the hero form",
      wantError: false,
      md: "\ufeff<div align=\"center\">\n<a href=\"https://olivares.ai\"><picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n  <img src=\"l.webp\" alt=\"Sample screen\">\n</picture></a>\n\n**A tagline**\n\n</div>\n",
    },
    {
      name: "N34 green (GitHub whole): <details><summary>, blank line, <picture>",
      wantError: false,
      md: "<details>\n<summary>Screens</summary>\n\n<picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n  <img src=\"l.webp\" alt=\"Sample screen\">\n</picture>\n\n</details>\n",
    },
    {
      name: "N35 green (GitHub whole): <table><tr><td>, then <picture>",
      wantError: false,
      md: "<table>\n<tr>\n<td>\n<picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n  <img src=\"l.webp\" alt=\"Sample screen\">\n</picture>\n</td>\n</tr>\n</table>\n",
    },
    {
      name: "N36 green (GitHub whole): table rows, then <picture> with no blank line",
      wantError: false,
      md: "| A |\n|---|\n| b |\n<picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n  <img src=\"l.webp\" alt=\"Sample screen\">\n</picture>\n",
    },
    {
      name: "N37 red (GitHub empty): <p align>, blank line, <a href><picture>",
      wantError: true,
      md: "<p align=\"center\">\n\n<a href=\"https://olivares.ai\"><picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n  <img src=\"l.webp\" alt=\"Sample screen\">\n</picture></a>\n\n</p>\n",
    },
    {
      name: "N38 green (GitHub whole): <div>, lone <a href> line, <picture>",
      wantError: false,
      md: "<div align=\"center\">\n<a href=\"https://olivares.ai\">\n<picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n  <img src=\"l.webp\" alt=\"Sample screen\">\n</picture>\n</a>\n</div>\n",
    },
    {
      name: "N39 green (GitHub whole): block quote paragraph, then <picture> unquoted (no blank line)",
      wantError: false,
      md: "> Note text\n<picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n  <img src=\"l.webp\" alt=\"Sample screen\">\n</picture>\n",
    },
    {
      name: "N40 green (GitHub whole): <div>, a line holding only a no-break space, <a href><picture>",
      wantError: false,
      md: "<div align=\"center\">\n\u00a0\n<a href=\"https://olivares.ai\"><picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n  <img src=\"l.webp\" alt=\"Sample screen\">\n</picture></a>\n</div>\n",
    },
    {
      name: "N41 red (GitHub code): <div>, blank line, <picture> indented four",
      wantError: true,
      md: "<div align=\"center\">\n\n    <picture>\n      <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n      <img src=\"l.webp\" alt=\"Sample screen\">\n    </picture>\n\n</div>\n",
    },
    {
      name: "N42 green (GitHub whole): GitHub alert > [!NOTE], blank line, <picture>",
      wantError: false,
      md: "> [!NOTE]\n> A note.\n\n<picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n  <img src=\"l.webp\" alt=\"Sample screen\">\n</picture>\n",
    },
    {
      name: "L1 red (GitHub empty): loose bullet list: N01 then a second item after a blank line",
      wantError: true,
      md: "- Open the console.\n  <picture>\n    <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n    <img src=\"l.webp\" alt=\"Sample screen\">\n  </picture>\n\n- Next step.\n",
    },
    {
      name: "L2 red (GitHub empty): loose numbered list: N02 then 2. after a blank line",
      wantError: true,
      md: "1. Open the console.\n   <picture>\n     <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n     <img src=\"l.webp\" alt=\"Sample screen\">\n   </picture>\n\n2. Next step.\n",
    },
    {
      name: "L3 green (GitHub whole): tight bullet item: text, <picture> and <source> both indented two",
      wantError: false,
      md: "- Open the console.\n  <picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n  <img src=\"l.webp\" alt=\"Sample screen\">\n  </picture>\n",
    },
    {
      name: "L4 green (GitHub whole): tight bullet item - <a href><picture>, <source> indented two",
      wantError: false,
      md: "- <a href=\"https://olivares.ai\"><picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n  <img src=\"l.webp\" alt=\"Sample screen\">\n  </picture></a>\n",
    },
    {
      name: "L5 red (GitHub empty): L4 in a loose list",
      wantError: true,
      md: "- <a href=\"https://olivares.ai\"><picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n  <img src=\"l.webp\" alt=\"Sample screen\">\n  </picture></a>\n\n- Next step.\n",
    },
    {
      name: "L6 red (GitHub empty): loose nested list: N06 then a sibling after a blank line",
      wantError: true,
      md: "- Setup\n  - Open the console.\n    <picture>\n      <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n      <img src=\"l.webp\" alt=\"Sample screen\">\n    </picture>\n\n  - Next step.\n",
    },
    {
      name: "B1 green (GitHub whole): hero form with a blank line between <a href><picture> and <source>",
      wantError: false,
      md: "<div align=\"center\">\n<a href=\"https://olivares.ai\"><picture>\n\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n  <img src=\"l.webp\" alt=\"Sample screen\">\n</picture></a>\n</div>\n",
    },
    {
      name: "B2 green (GitHub whole): <picture>, blank line, <source>, <img>",
      wantError: false,
      md: "<picture>\n\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n  <img src=\"l.webp\" alt=\"Sample screen\">\n</picture>\n",
    },
    {
      name: "B3 green (GitHub whole): <picture>, <source>, blank line, <img>",
      wantError: false,
      md: "<picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n\n  <img src=\"l.webp\" alt=\"Sample screen\">\n</picture>\n",
    },
    {
      name: "B4 red (GitHub partial): <picture>, <source>, blank line, <img> indented four",
      wantError: true,
      md: "<picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n\n    <img src=\"l.webp\" alt=\"Sample screen\">\n</picture>\n",
    },
    {
      name: "U1 red (GitHub drops <picture>): one-line <PICTURE><SOURCE><IMG></PICTURE> in a paragraph",
      wantError: true,
      md: "Some text <PICTURE><SOURCE media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\"><IMG src=\"l.webp\" alt=\"Sample screen\"></PICTURE> more text.\n",
    },
    {
      name: "U2 red (GitHub drops <picture>): <Picture> in mixed case after a blank line",
      wantError: true,
      md: "Some intro text\n\n<Picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n  <img src=\"l.webp\" alt=\"Sample screen\">\n</Picture>\n",
    },
    {
      name: "P1 red (GitHub empty): <picture> named in plain prose, never closed",
      wantError: true,
      md: "Use the <picture> element for themed images.\n\nMore text.\n",
    },
    {
      name: "V01 red (GitHub empty): - <picture>, <source> not indented",
      wantError: true,
      md: "- <picture>\n<source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n<img src=\"l.webp\" alt=\"Sample screen\">\n</picture>\n",
    },
    {
      name: "V04 green (GitHub whole): tight numbered list, <a href><picture> on its own item line",
      wantError: false,
      md: "1. Open the console.\n   <a href=\"https://olivares.ai\"><picture>\n   <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n   <img src=\"l.webp\" alt=\"Sample screen\">\n   </picture></a>\n2. Next step.\n",
    },
    {
      name: "V05 red (GitHub empty): quote: paragraph, then > <picture>",
      wantError: true,
      md: "> A note.\n> <picture>\n> <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n> <img src=\"l.webp\" alt=\"Sample screen\">\n> </picture>\n",
    },
    {
      name: "V06 red (GitHub empty): > <picture>, then unquoted <source> lines",
      wantError: true,
      md: "> <picture>\n<source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n<img src=\"l.webp\" alt=\"Sample screen\">\n</picture>\n",
    },
    {
      name: "V07 red (GitHub empty): GitHub alert > [!NOTE] then > <picture>",
      wantError: true,
      md: "> [!NOTE]\n> <picture>\n>   <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n>   <img src=\"l.webp\" alt=\"Sample screen\">\n> </picture>\n",
    },
    {
      name: "V08 green (GitHub whole): <details><summary>\u2026</summary> then <picture>",
      wantError: false,
      md: "<details><summary>Screens</summary>\n<picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n  <img src=\"l.webp\" alt=\"Sample screen\">\n</picture>\n</details>\n",
    },
    {
      name: "V13 green (GitHub whole): CRLF, L4",
      wantError: false,
      md: "- <a href=\"https://olivares.ai\"><picture>\r\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\r\n  <img src=\"l.webp\" alt=\"Sample screen\">\r\n  </picture></a>\r\n",
    },
    {
      name: "V15 red (GitHub empty): <picture> opened in one item, <img> in the next item",
      wantError: true,
      md: "- <picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n- <img src=\"l.webp\" alt=\"Sample screen\">\n  </picture>\n",
    },
    {
      name: "V16 green (inside an inline HTML comment): prose naming <picture> inside an inline HTML comment",
      wantError: false,
      md: "Some text <!-- the <picture> hero --> and more.\n\nMore text.\n",
    },
    {
      name: "V17 green (GitHub whole): loose nested list, <picture> in an HTML block of the nested item",
      wantError: false,
      md: "- Setup\n\n  - Open the console.\n\n    <picture>\n      <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n      <img src=\"l.webp\" alt=\"Sample screen\">\n    </picture>\n\n  - Next step.\n",
    },
    {
      name: "V18 green (GitHub whole): 1) item, blank line, <picture> indented four",
      wantError: false,
      md: "1) Open the console.\n\n    <picture>\n      <source media=\"(prefers-color-scheme: dark)\" srcset=\"d.webp\">\n      <img src=\"l.webp\" alt=\"Sample screen\">\n    </picture>\n",
    },
  ]
  let failed = 0
  for (const c of cases) {
    const got = checkMarkdownPictures(c.md, c.name)
    const ok = c.wantError ? got.length > 0 : got.length === 0
    if (!ok) {
      console.error(`readme-banner --selftest FAIL: ${c.name}: got ${JSON.stringify(got)}`)
      failed++
    }
  }
  if (failed) process.exit(1)
  console.log(`readme-banner --selftest PASS: ${cases.length}/${cases.length} cases`)
  process.exit(0)
}

const root = new URL('../', import.meta.url)
const source = readFileSync(
  new URL('web/src/components/layout/wordmark-path.ts', root),
  'utf8',
)
const viewBox = source.match(/OLIVARES_WORDMARK_VIEW_BOX = '([^']+)'/)?.[1]
const path = source
  .match(/OLIVARES_WORDMARK_PATH =\s*((?:'[^']*'\s*\+?\s*)+)/)?.[1]
  ?.match(/'([^']*)'/g)
  ?.map((part) => part.slice(1, -1))
  .join('')
if (!viewBox || !path) {
  console.error('readme-banner: could not read the wordmark from wordmark-path.ts')
  process.exit(2)
}

// The console's lockup: a 20 px mark, an 8 px gap, a 14 px tall wordmark; drawn here 3.6 times larger
// and centred on a 720 x 144 canvas, the width the README shows it at.
const SCALE = 3.6
const MARK = 20 * SCALE
const GAP = 8 * SCALE
const WORD_HEIGHT = 14 * SCALE
const [, , vbWidth, vbHeight] = viewBox.split(/\s+/).map(Number)
const WORD_WIDTH = (WORD_HEIGHT * vbWidth) / vbHeight
const WIDTH = 720
const HEIGHT = 144
const left = (WIDTH - (MARK + GAP + WORD_WIDTH)) / 2
const round = (n) => Math.round(n * 100) / 100

const THEMES = {
  light: { inkTop: '#28282B', inkBottom: '#3A3A3D', orangeEnd: '#B45500', word: '#28282B' },
  dark: { inkTop: '#FFFFFF', inkBottom: '#E4DFD7', orangeEnd: '#DF6D00', word: '#FAFAF9' },
}

const banner = (theme) => {
  const t = THEMES[theme]
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${WIDTH} ${HEIGHT}" width="${WIDTH}" height="${HEIGHT}" fill="none" role="img" aria-label="Olivares AI">
<!-- SPDX-FileCopyrightText: 2026 Olivares AI -->
<!-- SPDX-License-Identifier: AGPL-3.0-only -->
<!-- Generated by scripts/readme-banner.mjs from the console's lockup; ${theme === 'light' ? 'dark ink for a light page' : 'light ink for a dark page'}. -->
<defs>
<linearGradient id="i" gradientUnits="userSpaceOnUse" x1="16" y1="4" x2="16" y2="28"><stop offset="0" stop-color="${t.inkTop}"/><stop offset="1" stop-color="${t.inkBottom}"/></linearGradient>
<linearGradient id="o" gradientUnits="userSpaceOnUse" x1="8" y1="13.4" x2="16.4" y2="15.8"><stop offset="0" stop-color="#FFA257"/><stop offset="0.5" stop-color="#F08000"/><stop offset="1" stop-color="${t.orangeEnd}"/></linearGradient>
</defs>
<svg x="${round(left)}" y="${round((HEIGHT - MARK) / 2)}" width="${round(MARK)}" height="${round(MARK)}" viewBox="3.5 2 28 28" stroke-linecap="round">
<path d="M16 5.5A10.5 10.5 0 0 1 16 26.5" stroke="url(#i)" stroke-width="3"/>
<path d="M8.4 10.5H13.2" stroke="url(#i)" stroke-width="2.6"/>
<path d="M8.4 14.5H15.4" stroke="url(#o)" stroke-width="3.1"/>
<path d="M8.4 18.5H15" stroke="url(#i)" stroke-width="2.6"/>
<path d="M8.4 22.5H13.4" stroke="url(#i)" stroke-width="2.6"/>
</svg>
<svg x="${round(left + MARK + GAP)}" y="${round((HEIGHT - WORD_HEIGHT) / 2)}" width="${round(WORD_WIDTH)}" height="${round(WORD_HEIGHT)}" viewBox="${viewBox}">
<path fill="${t.word}" d="${path}"/>
</svg>
</svg>
`
}

const rootDir = fileURLToPath(root)
let stale = 0
for (const theme of Object.keys(THEMES)) {
  const file = fileURLToPath(new URL(`.github/assets/olivares-banner-${theme}.svg`, root))
  const want = banner(theme)
  if (process.argv.includes('--check')) {
    let have = ''
    try {
      have = readFileSync(file, 'utf8')
    } catch {
      // missing: stale
    }
    if (have !== want) {
      console.error(`readme-banner: ${file} differs from what scripts/readme-banner.mjs writes`)
      stale++
    }
  } else {
    writeFileSync(file, want)
  }
}

if (process.argv.includes('--check')) {
  for (const file of publicMarkdownFiles(rootDir)) {
    const findings = checkMarkdownPictures(readFileSync(file, 'utf8'), relative(rootDir, file))
    for (const f of findings) {
      console.error(`readme-banner: ${f}`)
      stale++
    }
  }
}
process.exit(stale ? 1 : 0)
