// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE ORANGE CENSUS ( V15, N1). Reads every shipped source of web/src and returns each
// place that names the brand orange: a Tailwind utility on an accent token (`bg-accent`,
// `text-accent-text`, `border-accent-line`, `accent-accent`, ...) or a CSS variable of one
// (`var(--accent)`, `var(--color-accent-text)`). The tests that hold the row
// (`components/ui/one-orange.test.ts`, `one-orange-decor.test.ts`) scan the tree with it, so a
// new orange fails wherever it is written and nobody keeps a list of file names.
//
// It walks the directories that are here. An edition folder the Community export withholds is
// simply absent from the exported tree, and its files are not read there, as the in-app link
// census does (`app-link.test.tsx`).
/// <reference types="node" />
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative } from 'node:path'

const SRC = join(__dirname, '..')

export interface AccentUse {
  /** Path under web/src, with slashes. */
  file: string
  line: number
  /** The utility or variable spelled. */
  use: string
  /** The source line, trimmed. */
  text: string
  /** The line and the two before it: a ternary is split across lines by the formatter. */
  context: string
}

const PROPERTY =
  '(?:bg|text|border(?:-[trblxy])?|ring|ring-offset|outline|fill|stroke|decoration|from|via|to|caret|divide|placeholder|shadow|accent)'
const TOKEN =
  'accent(?:-(?:text|soft|line|border|strong|hover|active|foreground|soft-foreground))?'
const UTILITY = new RegExp(`(?<![\\w-])${PROPERTY}-${TOKEN}(?![\\w-])`, 'g')
const VARIABLE = new RegExp(`var\\(--(?:color-)?${TOKEN}(?![\\w-])`, 'g')
/** A custom property read by name: `readVar(style, '--accent-text', ...)`. */
const READ = /(?<=['"`])--accent(?:-[\w-]+)?(?=['"`])/g

/** A comment line names the orange without painting it. */
const COMMENT = /^\s*(?:\/\/|\/\*|\*|\{\/\*)/

function shipped(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name)
    if (statSync(path).isDirectory())
      return name === 'test' && dir === SRC ? [] : shipped(path)
    return /\.(?:tsx?|css)$/.test(name) &&
      !/\.(?:test|spec)\./.test(name) &&
      !/(?:^|[\\/])tokens\.css$/.test(path)
      ? [path]
      : []
  })
}

/** Every use of the orange in the shipped sources, in file and line order. */
export function accentUses(): AccentUse[] {
  const uses: AccentUse[] = []
  for (const path of shipped(SRC).sort()) {
    const file = relative(SRC, path).split('\\').join('/')
    const lines = readFileSync(path, 'utf8').split('\n')
    // A stylesheet paints through variables only: its selectors may spell a class they match.
    const patterns = path.endsWith('.css')
      ? [VARIABLE]
      : [UTILITY, VARIABLE, READ]
    lines.forEach((text, i) => {
      if (COMMENT.test(text)) return
      for (const pattern of patterns)
        for (const hit of text.matchAll(pattern))
          uses.push({
            file,
            line: i + 1,
            use: hit[0],
            text: text.trim(),
            context: lines.slice(Math.max(0, i - 2), i + 1).join('\n'),
          })
    })
  }
  return uses
}

/**
 * The uses V15 and N1 keep, by file and a snippet of the line. The row: orange is the primary
 * action, the focus ring and the brand mark's flagged row; a link is text, a selection is
 * neutral, what waits for a person is amber, and nothing else is tinted. A new orange is not on
 * this list until the row names it.
 */
export const KEPT: ReadonlyArray<{
  file: string
  snippet: string
  why: string
}> = [
  {
    file: 'components/ui/button.tsx',
    snippet: "'bg-accent text-on-accent",
    why: 'the primary button',
  },
  {
    file: 'components/layout/sidebar.tsx',
    snippet: 'bg-accent text-on-accent',
    why: "the phone bar's new-session action: the primary action",
  },
  {
    file: 'components/layout/brand.tsx',
    snippet: 'stroke-accent',
    why: "the brand mark's flagged row",
  },
  {
    file: 'components/layout/app-frame.tsx',
    snippet: 'focus-visible:bg-accent',
    why: "the skip link's focus fill: focus",
  },
  {
    file: 'components/layout/auth-shell.tsx',
    snippet: 'focus-visible:bg-accent',
    why: "the skip link's focus fill: focus",
  },
  {
    file: 'dev/components-page/components-page.tsx',
    snippet: 'bg-accent-active text-on-accent',
    why: "the key hint inside the primary button's specimen",
  },
  {
    file: 'app/pages/settings.tsx',
    snippet: 'rounded-sm bg-accent',
    why: "the primary action in a theme's sample",
  },
  {
    file: 'stores/theme.ts',
    snippet: "'--accent",
    why: 'the variables a brand may set on the document: the list paints nothing',
  },
  {
    file: 'features/shared/graph/sigma-graph-build.ts',
    snippet: "'var(--color-accent",
    why: 'the table that resolves a CSS variable for WebGL: it paints nothing',
  },
]

/** Whether a use is one the row keeps. */
export function isKept(use: AccentUse): boolean {
  return KEPT.some((k) => k.file === use.file && use.text.includes(k.snippet))
}
