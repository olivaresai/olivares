// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

import test from 'node:test'
import assert from 'node:assert/strict'
import { LOCALES, checkInstallLicenseDocs } from './check-install-license-docs.mjs'

const CLEAN_PAGE = `---
title: Install a license
---

Save the attached file as \`olivares-license.key\`.

\`\`\`sh
olivares license verify --file ./olivares-license.key
sudo olivares license install ./olivares-license.key --data-dir /var/lib/olivares
sudo systemctl kill --signal=HUP olivares
\`\`\`

\`\`\`sh
cat olivares-license.key | docker compose -f deploy/compose/docker-compose.yml exec -T olivares olivares license install --data-dir /var/lib/olivares -
\`\`\`

Place the verified binary named \`olivares\` in a directory:

\`\`\`dockerfile
ARG COMMUNITY_IMAGE
FROM \${COMMUNITY_IMAGE}
COPY olivares /usr/local/bin/olivares
\`\`\`

\`\`\`sh
chmod 0755 olivares
\`\`\`
`

function allLocales(overrides = {}) {
  const m = new Map()
  for (const loc of LOCALES) m.set(loc, overrides[loc] ?? CLEAN_PAGE)
  return m
}

test('passes when all 7 locales carry byte-identical command blocks and introduce every local file', () => {
  assert.deepEqual(checkInstallLicenseDocs(allLocales()), [])
})

test('fails when any translation alters a single byte inside a fenced command block', () => {
  const brokenDe = CLEAN_PAGE.replace(
    'sudo systemctl kill --signal=HUP olivares',
    'sudo systemctl kill --signal=HUP olivares # comment',
  )
  const errs = checkInstallLicenseDocs(allLocales({ de: brokenDe }))
  assert.ok(errs.some((e) => e.includes('de: block #0') && e.includes('differs from en')), `got: ${errs}`)
})

test('fails when a translation drops or splits a fenced command block', () => {
  const brokenFr = CLEAN_PAGE.replace(/```sh\nchmod 0755 olivares\n```/, '')
  const errs = checkInstallLicenseDocs(allLocales({ fr: brokenFr }))
  assert.ok(errs.some((e) => e.includes('fr: has 3 fenced command blocks, expected 4')), `got: ${errs}`)
})

test('fails when a command references a local file the steps never told the reader to create (B1 ./customer.license)', () => {
  const bad = CLEAN_PAGE.replace('./olivares-license.key', './customer.license')
  const errs = checkInstallLicenseDocs(allLocales({ en: bad }))
  assert.ok(errs.some((e) => e.includes('customer.license') && e.includes('not introduced in earlier prose')), `got: ${errs}`)
})

test('fails when an inline command references an uncreated local file', () => {
  const bad = CLEAN_PAGE + '\nRun `sudo olivares license install ./mystery.key --data-dir /var/lib/olivares`.\n'
  const errs = checkInstallLicenseDocs(allLocales({ es: bad }))
  assert.ok(errs.some((e) => e.includes('mystery.key') && e.includes('not introduced')), `got: ${errs}`)
})

test('fails on alternate run-as, alternate reload, rehearsal link, Compose without -f, or COPY --chmod', () => {
  assert.ok(checkInstallLicenseDocs(allLocales({ en: CLEAN_PAGE + '\nRun `sudo -u olivares olivares license status`.\n' })).some((e) => e.includes('sudo -u olivares')))
  assert.ok(checkInstallLicenseDocs(allLocales({ en: CLEAN_PAGE + '\nRun `sudo systemctl reload olivares`.\n' })).some((e) => e.includes('systemctl reload')))
  assert.ok(checkInstallLicenseDocs(allLocales({ en: CLEAN_PAGE + '\nSee [rehearse](/how-to/rehearse-commercial-cycle/).\n' })).some((e) => e.includes('rehearse-commercial-cycle')))
  assert.ok(checkInstallLicenseDocs(allLocales({ en: CLEAN_PAGE + '\nRun `docker compose restart olivares`.\n' })).some((e) => e.includes('-f deploy/compose/docker-compose.yml')))
  assert.ok(checkInstallLicenseDocs(allLocales({ en: CLEAN_PAGE.replace('COPY olivares', 'COPY --chmod=0755 olivares') })).some((e) => e.includes('COPY --chmod')))
})
