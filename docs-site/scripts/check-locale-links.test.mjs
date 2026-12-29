// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import assert from 'node:assert/strict'
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import test from 'node:test'
import { englishLinks } from './check-locale-links.mjs'

test('finds a link to the English page of a translated page, and only that', (t) => {
  const docs = mkdtempSync(path.join(tmpdir(), 'locale-links-'))
  t.after(() => rmSync(docs, { recursive: true }))
  const write = (file, text) => {
    mkdirSync(path.dirname(path.join(docs, file)), { recursive: true })
    writeFileSync(path.join(docs, file), text)
  }
  for (const page of ['how-to/a.md', 'start/index.mdx', 'how-to/only-english.md', 'de/start/index.mdx']) write(page, 'x\n')
  write(
    'de/how-to/a.md',
    [
      '[same page](/how-to/a/#part) and [German](/de/how-to/a/)',
      '<a href="/start/">start</a>',
      '[no translation](/how-to/only-english/) [file](/openapi/openapi.yaml) [outside](https://example.com/how-to/a/)',
      '```md',
      '[in a block](/how-to/a/)',
      '```',
    ].join('\n'),
  )
  write('how-to/b.md', '[English in English](/how-to/a/)\n')
  assert.deepEqual(englishLinks(docs), [
    { file: 'de/how-to/a.md', line: 1, url: '/how-to/a/' },
    { file: 'de/how-to/a.md', line: 2, url: '/start/' },
  ])
})
