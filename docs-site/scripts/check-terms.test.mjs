// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import test from 'node:test'
import assert from 'node:assert/strict'
import { findTerms, pageLanguage } from './check-terms.mjs'

const terms = (text, lang = 'en') => findTerms(text, lang).map((h) => h.text)

test('«pre-1.0» is found in every spelling the pages used', () => {
  // language-data-begin: page lines in the documentation languages that the check reads
  assert.deepEqual(terms('Olivares AI is **pre-1.0**.'), ['pre-1.0'])
  assert.deepEqual(terms(':::note[Pre-1.0-Status]', 'de'), ['Pre-1.0'])
  assert.deepEqual(terms('Olivares AI est en pré-1.0.', 'fr'), ['pré-1.0'])
  assert.deepEqual(terms('un bundle pré-v26.9 authentifié', 'fr'), ['pré-v26.9'])
  assert.deepEqual(terms('Olivares AI は 1.0 以前です', 'ja'), ['1.0 以前'])
  assert.deepEqual(terms('## 設計段階または 1.0 未満のもの', 'ja'), ['1.0 未満'])
  assert.deepEqual(terms('Olivares AI 处于 1.0 之前', 'zh'), ['1.0 之前'])
  assert.deepEqual(terms('尚未到 1.0 的项目', 'zh'), ['尚未到 1.0'])
  assert.deepEqual(terms('Olivares AI находится **до версии 1.0**', 'ru'), ['до версии 1.0'])
  assert.deepEqual(terms('## Qué está en fase de diseño o es anterior a 1.0', 'es'), ['anterior a 1.0'])
  // language-data-end
})

test('a version before 1.0 named as a time is found', () => {
  // language-data-begin: page lines in the documentation languages that the check reads
  assert.deepEqual(terms('Budgets stored before 0.1 remain readable'), ['before 0.1'])
  assert.deepEqual(terms('Vor 0.1 gespeicherte Budgets', 'de'), ['Vor 0.1'])
  assert.deepEqual(terms('Бюджеты, сохранённые до 0.1, можно читать', 'ru'), ['до 0.1'])
  assert.deepEqual(terms('0.1 之前保存的预算', 'zh'), ['0.1 之前'])
  assert.deepEqual(terms('<!-- release -->1.0<!-- /release --> より前に保存された予算', 'ja'), ['<!-- release -->1.0<!-- /release --> より前'])
  assert.deepEqual(terms('Budgets stored before <!-- release -->1.0<!-- /release --> remain'), ['before <!-- release -->1.0<!-- /release -->'])
  // language-data-end
})

test('a package «previously published» is found in every language', () => {
  // language-data-begin: page lines in the documentation languages that the check reads
  assert.deepEqual(terms('On the **previously published Alpine** package'), ['previously published'])
  assert.deepEqual(terms('Zuvor veröffentlichte Alpine-Pakete', 'de'), ['Zuvor veröffentlicht'])
  assert.deepEqual(terms('En el **Alpine publicado anteriormente**', 'es'), ['publicado anteriormente'])
  assert.deepEqual(terms("Sur l'**Alpine publié précédemment**", 'fr'), ['publié précédemment'])
  assert.deepEqual(terms('**以前に公開された Alpine** には', 'ja'), ['以前に公開され'])
  assert.deepEqual(terms('На **ранее опубликованном Alpine**', 'ru'), ['ранее опубликованн'])
  assert.deepEqual(terms('在 **此前发布的 Alpine** 上', 'zh'), ['此前发布的'])
  // language-data-end
})

test('1.0 itself, later versions and other numbers pass', () => {
  assert.deepEqual(terms('The 1.0<!-- release-fixed --> compatibility promise applies'), [])
  assert.deepEqual(terms('the minimum support windows bind from 1.0'), [])
  assert.deepEqual(terms('before 1.0.5 was cut'), [])
  assert.deepEqual(terms('**beta** (packages at 0.x)'), [])
  assert.deepEqual(terms('a preview build, pre-release notes, Python 3.12'), [])
})

test('«сеанс» is refused on a Russian page only', () => {
  // language-data-begin: page lines in the documentation languages that the check reads
  assert.deepEqual(terms('Управлять сеансом провайдера', 'ru'), ['сеанс'])
  assert.deepEqual(terms('Управлять сессией провайдера', 'ru'), [])
  assert.deepEqual(terms('сеанс', 'en'), [])
  // language-data-end
})

test('lines written from the code are not read', () => {
  const page = 'Prose.\n<!-- BEGIN GENERATED olivares-cli-reference -->\n| `--x` | an unsigned pre-1.0 bundle |\n<!-- END GENERATED olivares-cli-reference -->\nThe product is pre-1.0.\n'
  assert.deepEqual(findTerms(page, 'en'), [{ line: 5, rule: 'a release before 1.0 (1.0 is the first release)', text: 'pre-1.0' }])
})

test('the language of a page is its locale folder', () => {
  assert.equal(pageLanguage('ru/how-to/add-a-provider.md'), 'ru')
  assert.equal(pageLanguage('how-to/add-a-provider.md'), 'en')
  assert.equal(pageLanguage('reference/cli.md'), 'en')
})
