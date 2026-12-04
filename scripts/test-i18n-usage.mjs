// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const script =
  process.argv[2] ??
  fileURLToPath(new URL('./check-i18n-usage.mjs', import.meta.url))
const scratch = fs.mkdtempSync(
  path.join(process.env.TMPDIR ?? os.tmpdir(), 'i18n-usage-'),
)
function write(relative, body) {
  const file = path.join(scratch, relative)
  fs.mkdirSync(path.dirname(file), { recursive: true })
  fs.writeFileSync(file, body)
}
function run(status, message) {
  const result = spawnSync(
    process.execPath,
    [path.join(scratch, 'scripts/check-i18n-usage.mjs')],
    { encoding: 'utf8' },
  )
  assert.equal(result.error, undefined)
  assert.equal(result.signal, null)
  assert.equal(
    result.status,
    status,
    `${message}: ${result.stdout}${result.stderr}`,
  )
  return result
}
try {
  fs.mkdirSync(path.join(scratch, 'scripts'))
  fs.copyFileSync(script, path.join(scratch, 'scripts/check-i18n-usage.mjs'))
  write(
    'web/src/lib/i18n/locales/en/common.json',
    '{"actions":{"close":"Close"}}',
  )
  for (const [feature, namespace, bundle] of [
    ['console', 'console', { shared: { title: 'Shared' } }],
    [
      'extension-a',
      'console',
      { shared: { title: 'Replacement title', first: 'First' } },
    ],
    [
      'extension-b',
      'console',
      { shared: { second: 'Second', count_one: 'One', count_other: 'Many' } },
    ],
    ['foundation-extension', 'common', { actions: { extra: 'Extra' } }],
  ]) {
    write(
      `web/src/features/${feature}/i18n/index.ts`,
      `registerTranslations('${namespace}', { en })\n`,
    )
    write(`web/src/features/${feature}/i18n/en.json`, JSON.stringify(bundle))
  }
  for (const [feature, directory, key] of [
    ['console', 'business-i18n', 'identity'],
    ['extension-a', 'business-i18n', 'governance'],
    ['extension-b', 'business-i18n', 'agentops'],
    ['extension-b', 'executive-i18n', 'executive'],
  ]) {
    write(`web/src/features/${feature}/${directory}/index.ts`,
      `import en from './en.json'\nregisterTranslations('${directory === 'executive-i18n' ? 'executive' : 'console'}', { en })\n`)
    write(`web/src/features/${feature}/${directory}/en.json`,
      JSON.stringify({ paid: { [key]: key } }))
  }
  const calls =
    "const { t } = useTranslation('console')\nt('shared.title')\nt('shared.first')\nt('shared.second')\nt('shared.count')\nt('common:actions.close')\nt('common:actions.extra')\nt('paid.identity')\nt('paid.governance')\nt('paid.agentops')\nt('executive:paid.executive')\n"
  write('web/src/view.tsx', calls)
  const merged = run(
    0,
    'shared, multiple overlay and foundation extension keys resolve',
  )
  assert.match(
    merged.stdout,
    /10 literal t\(\) call\(s\), 3 English namespace\(s\)/,
  )
  write('web/src/features/console/unregistered/en.json', '{"ghost":"Not registered"}')
  for (const key of [
    'console:ghost',
    'console:paid.missing',
    'console:shared.missing',
    'common:actions.missing',
    'unknown:shared.title',
  ]) {
    write('web/src/view.tsx', calls + `t('${key}')\n`)
    assert.match(
      run(1, `${key} must still fail`).stderr,
      new RegExp(key.replaceAll('.', '\\.')),
    )
  }
  write('web/src/features/console/business-i18n/en.json', '{}')
  assert.match(run(1, 'removed registered additive key refuses').stderr, /paid\.identity/)
  write('web/src/features/console/business-i18n/en.json', '{"paid":{"identity":"Identity"}}')
  write('web/src/features/extension-a/i18n/en.json', '{"shared":"Replacement"}')
  write('web/src/view.tsx', "t('console:shared.title')\n")
  assert.match(
    run(1, 'a leaf replacing a shared subtree must fail').stderr,
    /conflicting English i18n key shape: shared/,
  )
  write('web/src/features/extension-a/i18n/en.json', '{}')
  write(
    'web/src/features/aaa-extension/i18n/index.ts',
    "registerTranslations('console', { en })\n",
  )
  write(
    'web/src/features/aaa-extension/i18n/en.json',
    '{"shared":"Replacement"}',
  )
  assert.match(
    run(1, 'a subtree replacing a shared leaf must fail').stderr,
    /conflicting English i18n key shape: shared/,
  )
  write('web/src/features/aaa-extension/i18n/en.json', '{}')
  write('web/src/view.tsx', calls)
  assert.match(
    run(1, 'a removed overlay key must fail').stderr,
    /shared\.first/,
  )
  // A component whose namespace comes from its caller: the file declares every caller's namespace, and each key
  // must resolve in one of them or in a literal fallback of the call; an undeclared one refuses.
  write('web/src/features/surface-a/i18n/index.ts', "registerTranslations('surface-a', { en })\n")
  write('web/src/features/surface-a/i18n/en.json', '{"policy":{"on":"On","off":"Off"}}')
  write('web/src/features/surface-b/i18n/index.ts', "registerTranslations('surface-b', { en })\n")
  write('web/src/features/surface-b/i18n/en.json', '{"policy":{"on":"On"}}')
  const editor = (head, keys) =>
    `${head}\nfunction Editor({ surface }) {\n  const { t } = useTranslation([surface.ns, 'common'])\n` +
    keys.map((k) => `  t('${k}')\n`).join('') + '}\n'
  write('web/src/editor.tsx', editor('// i18n-usage namespaces: surface-a surface-b', ['policy.on', 'actions.close']))
  write('web/src/view.tsx', "t('common:actions.close')\n")
  run(0, 'a caller-namespace key in a declared namespace, or in a literal fallback, resolves')
  write('web/src/editor.tsx', editor('// i18n-usage namespaces: surface-a surface-b', ['policy.missing']))
  assert.match(run(1, 'a caller-namespace key in no declared namespace must fail').stderr, /policy\.missing/)
  write('web/src/editor.tsx', editor('', ['policy.on']))
  assert.match(run(1, 'an undeclared caller namespace must fail').stderr, /undeclared/)
  fs.rmSync(path.join(scratch, 'web/src/editor.tsx'))
  write('web/src/view.tsx', '')
  assert.match(run(2, 'zero calls remain unverified').stderr, /COULD NOT LOOK/)
  // BASELINE_UNRESOLVED names only files that exist: a row for a file that is gone pins nothing,
  // and a typo in a new row would silently pin nothing too. The committed script is checked against
  // the real tree, and a scratch copy with a row for a missing file must refuse.
  const committed = fs.readFileSync(script, 'utf8')
  const repoRoot = path.resolve(path.dirname(script), '..')
  assert.match(committed, /const BASELINE_UNRESOLVED = new Map\(\[/)
  for (const [, file] of committed.matchAll(/'(web\/src\/[^'\\]+)\\0/g))
    assert.ok(
      fs.existsSync(path.join(repoRoot, file)),
      `BASELINE_UNRESOLVED names a file that does not exist: ${file}`,
    )
  const scratchScript = path.join(scratch, 'scripts/check-i18n-usage.mjs')
  fs.writeFileSync(
    scratchScript,
    committed.replace(
      'const BASELINE_UNRESOLVED = new Map([',
      "const BASELINE_UNRESOLVED = new Map([['web/src/gone.tsx\\0t(x)', 1],",
    ),
  )
  write('web/src/view.tsx', "t('common:actions.close')\n")
  assert.match(
    run(1, 'a baseline row for a missing file must refuse').stderr,
    /BASELINE_UNRESOLVED names a file that does not exist: web\/src\/gone\.tsx/,
  )
  fs.copyFileSync(script, scratchScript)
  console.log(
    'PASS: merged conventional and registered additive namespaces resolve all ten keys; unregistered JSON refuses; missing overlay/foundation/namespace and removed keys refuse; shape conflicts refuse in both orders; a caller namespace resolves in a declared one or refuses; zero calls remain unverified',
  )
} finally {
  fs.rmSync(scratch, { recursive: true, force: true })
}
