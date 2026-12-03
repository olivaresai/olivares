// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { readFileSync } from 'node:fs'
import js from '@eslint/js'
import globals from 'globals'
import reactHooks from 'eslint-plugin-react-hooks'
import reactRefresh from 'eslint-plugin-react-refresh'
import jsxA11y from 'eslint-plugin-jsx-a11y'
import tseslint from 'typescript-eslint'
import eslintConfigPrettier from 'eslint-config-prettier'
import { defineConfig, globalIgnores } from 'eslint/config'
import chosenLocale from './eslint-rules/chosen-locale.js'
import { PAID_FEATURES } from '../scripts/i18n-english-copies.mjs'
import noPrimitiveRestyle from './eslint-rules/no-primitive-restyle.js'
import noHardcodedText from './eslint-rules/no-hardcoded-text.js'
import noRawPalette from './eslint-rules/no-raw-palette.js'
import noSmallText from './eslint-rules/no-small-text.js'

// One plugin object: a flat config may not define the same plugin name twice.
const olivares = {
  rules: {
    'no-hardcoded-text': noHardcodedText,
    'no-raw-palette': noRawPalette,
    'no-primitive-restyle': noPrimitiveRestyle,
    'no-small-text': noSmallText,
  },
}

// The JSX texts that stay as written, each with its reason (a product, a protocol, a key cap, a token,
// an example value) and the files that hold it. The rule reads this object as its `allow` option and
// exempts a text only in its files; src/lint/no-hardcoded-text.test.ts holds every row to a reason, to
// its files, and to files that still hold the text.
const hardcodedTextAllowed = JSON.parse(
  readFileSync(
    new URL('./eslint-rules/hardcoded-text-allowed.json', import.meta.url),
    'utf8',
  ),
)

// The sites that restyled a primitive before the rule, per file. The count can only fall: the rule fails on a
// file over its count and on a file under it, and scripts/check-primitive-restyle-ratchet.sh refuses a
// baseline that is higher than the merge base's.
const primitiveRestyleBaseline = JSON.parse(
  readFileSync(
    new URL('./eslint-rules/primitive-restyle-baseline.json', import.meta.url),
    'utf8',
  ),
)

// The files of components/, lib/ and stores/ that imported a feature folder before the boundary rule. The list can
// only fall: a file that still imports up is switched off here, a new one fails the rule, and
// scripts/check-import-boundary-ratchet.py refuses a baseline that gained a row against the merge base.
const importBoundaryBaseline = JSON.parse(
  readFileSync(
    new URL('./eslint-rules/import-boundary-baseline.json', import.meta.url),
    'utf8',
  ),
)

// The files where `autoFocus` may stand, each with its reason (a dialog, an editor a person
// opened, a sign-in page's one form). Paths are relative to src; src/lint/autofocus.test.ts reads
// the same file, so the linter and the test cannot disagree.
const autofocusAllowed = Object.keys(
  JSON.parse(
    readFileSync(
      new URL('./eslint-rules/autofocus-allowed.json', import.meta.url),
      'utf8',
    ),
  ),
).map((file) => `src/${file}`)

export default defineConfig([
  {
    files: ['src/**/*.{ts,tsx}'],
    ignores: [
      'src/**/*.test.{ts,tsx}',
      ...[...PAID_FEATURES].map((name) => `src/features/${name}/**`),
    ],
    plugins: { locale: { rules: { chosen: chosenLocale } } },
    rules: { 'locale/chosen': 'error' },
  },
  // dist (build output) + coverage + generated API types are never linted.
  globalIgnores(['dist', 'coverage', 'src/lib/api/openapi.gen.ts']),
  {
    files: ['**/*.{ts,tsx}'],
    extends: [
      js.configs.recommended,
      tseslint.configs.recommended,
      reactHooks.configs.flat.recommended,
      reactRefresh.configs.vite,
      // Disable ESLint rules that conflict with Prettier; must come last.
      eslintConfigPrettier,
    ],
    languageOptions: {
      globals: globals.browser,
    },
    rules: {
      // Fast-refresh hygiene is a DX hint, not correctness: a provider file that
      // co-locates its hook (the idiomatic React Context pattern) is fine. Keep
      // it as a warning so it never fails CI but still surfaces accidental mixes.
      'react-refresh/only-export-components': 'warn',
      // Allow intentional `_`-prefixed unused (e.g. destructure-to-omit).
      '@typescript-eslint/no-unused-vars': [
        'error',
        {
          argsIgnorePattern: '^_',
          varsIgnorePattern: '^_',
          ignoreRestSiblings: true,
        },
      ],
    },
  },
  // The console colors through the DTCG semantic tokens (ADM-CORE-04): a raw palette
  // class, an arbitrary color value or a bare color string paints the same in Light,
  // Dark and Black and escapes the contrast tests. Every source file; not the
  // tests, the test setup or the dev-only components page. The rule reads .ts and .tsx
  // only: the one literal color in the CSS outside the token files is the print sheet's
  // white paper (src/index.css, @media print), which stays white in every theme by design.
  {
    files: ['src/**/*.{ts,tsx}'],
    ignores: ['src/**/*.test.{ts,tsx}', 'src/test/**', 'src/dev/**'],
    plugins: { olivares },
    rules: {
      'olivares/no-raw-palette': 'error',
      // No text under 12 px written as a pixel size: small text is text-metadata (WCAG 1.4.4).
      'olivares/no-small-text': 'error',
    },
  },
  // No hardcoded sentence in the console's JSX: every word a person reads goes through t(),
  // so it is translated and held by the parity gate. Not the tests, the test setup or the dev page.
  {
    files: ['src/**/*.tsx'],
    ignores: ['src/**/*.test.tsx', 'src/test/**', 'src/dev/**'],
    plugins: { olivares },
    rules: {
      'olivares/no-hardcoded-text': ['error', { allow: hardcodedTextAllowed }],
    },
  },
  // A primitive from components/ui is restyled only through its variants (no-primitive-restyle): not
  // the primitives themselves, and not the tests. The same files the rule's own test measures the
  // baseline on (src/lint/no-primitive-restyle.test.ts).
  {
    files: ['src/**/*.tsx'],
    ignores: ['src/components/ui/**', 'src/**/*.test.tsx'],
    plugins: { olivares },
    rules: {
      'olivares/no-primitive-restyle': [
        'error',
        { baseline: primitiveRestyleBaseline },
      ],
    },
  },
  // The foundations sit below the features: components/, lib/ and stores/ never import a feature folder
  // (`@/features/...` or a relative path through `features/`). A file that does today is a row of the
  // baseline and is switched off below; a new one fails. To share code with a feature, put it in lib/ or
  // features/shared, or move the importing code up into the feature that owns it.
  {
    files: [
      'src/components/**/*.{ts,tsx}',
      'src/lib/**/*.{ts,tsx}',
      'src/stores/**/*.{ts,tsx}',
    ],
    ignores: ['src/**/*.{test,spec}.{ts,tsx}', ...importBoundaryBaseline],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          patterns: [
            {
              group: ['@/features', '**/features/**'],
              message:
                'components/, lib/ and stores/ sit below the features: move the shared code into lib/, or the importing code into its feature (web/eslint-rules/import-boundary-baseline.json lists the files that still import up and only falls).',
            },
          ],
        },
      ],
    },
  },
  // Keyboard and names the walks cannot see (WCAG 2.1.1, 2.4.3, 3.3.2, 4.1.2): a clicked element
  // with no key handler or role, a label with no control, and focus moved on load. The
  // console's own controls count as controls inside a label. A finding that cannot be fixed
  // carries a line-level `eslint-disable-next-line ... -- reason`; src/lint/jsx-a11y.test.ts
  // holds those to a committed count per file, which only falls. Not the tests, the test setup
  // or the dev-only components page.
  {
    files: ['src/**/*.tsx'],
    ignores: ['src/**/*.test.tsx', 'src/test/**', 'src/dev/**'],
    plugins: { 'jsx-a11y': jsxA11y },
    rules: {
      'jsx-a11y/click-events-have-key-events': 'error',
      'jsx-a11y/no-static-element-interactions': 'error',
      'jsx-a11y/label-has-associated-control': [
        'error',
        {
          assert: 'either',
          controlComponents: [
            'Checkbox',
            'Combobox',
            'EffortSelect',
            'Input',
            'Select',
            'Switch',
            'Textarea',
          ],
        },
      ],
      'jsx-a11y/no-autofocus': 'error',
    },
  },
  // autoFocus is for a dialog, a menu, an editor a person opened and a sign-in page's one form;
  // on any other page it skips the page's heading and landmarks (WCAG 2.4.3).
  {
    files: autofocusAllowed,
    rules: { 'jsx-a11y/no-autofocus': 'off' },
  },
  // A tab strip or an open sheet is a place in the address, not component memory: a reload,
  // Back and a pasted link must restore it (useTabParam / useUrlState). Uncontrolled
  // `<Tabs defaultValue>` and a one-time read of `window.location.search` are how ~14 views
  // lost theirs. A genuinely ephemeral strip with nothing to restore into carries an
  // `eslint-disable` with the reason.
  {
    files: ['src/features/**/*.{ts,tsx}'],
    ignores: ['src/features/**/*.test.{ts,tsx}'],
    rules: {
      'no-restricted-syntax': [
        'error',
        {
          selector:
            "JSXOpeningElement[name.name='Tabs'] > JSXAttribute[name.name='defaultValue']",
          message:
            'Tabs must not keep the tab in memory: use useTabParam (lib/hooks/use-tab-param) so reload, Back and a pasted URL restore it.',
        },
        {
          selector:
            "NewExpression[callee.name='URLSearchParams'] > MemberExpression.arguments[property.name='search']",
          message:
            'Do not read window.location.search once: use useUrlState / useTabParam so the view follows the address (Back, a second link) and writes its state back.',
        },
      ],
    },
  },
  // The API playground's request and response panes are the editor of one unsaved request:
  // their sub-tabs (params, headers, body) have no address to restore into.
  {
    files: [
      'src/features/api-playground/request-panel.tsx',
      'src/features/api-playground/response-panel.tsx',
    ],
    rules: { 'no-restricted-syntax': 'off' },
  },
  // The colors that must stay literal, each for its reason.
  {
    files: [
      // The theme previews paint each theme's own colors, whichever theme is active.
      'src/app/pages/settings.tsx',
      // The chart fallback before CSS resolves, pinned to the dark tokens by tokens.test.ts.
      'src/components/charts/chart-theme.ts',
      // WebGL cannot read CSS variables; this fallback mirrors chart-theme's.
      'src/features/shared/graph/sigma-graph-build.ts',
      // The five account hues, the same in every theme by design.
      'src/components/ui/mono-mark.tsx',
    ],
    rules: { 'olivares/no-raw-palette': 'off' },
  },
  // Node-context files (build config, Playwright e2e, scripts) get node globals.
  {
    files: ['*.config.{ts,js}', 'e2e/**/*.{ts,tsx}', 'scripts/**/*.{ts,js}'],
    languageOptions: {
      globals: { ...globals.node },
    },
    rules: {
      'react-refresh/only-export-components': 'off',
    },
  },
])
