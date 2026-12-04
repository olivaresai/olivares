// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Fast JSX runtime for Vitest: delegates jsx/jsxs to React's production JSX factory so
// React 19 does not capture a 10-frame V8 Error stack and console.createTask() for every JSX
// element in isolated test files, while keeping react and react-dom in development mode so
// React.act() and error-boundary component stacks stay intact. react/jsx-dev-runtime has its
// own module, jsx-dev-runtime.js, so a test can mock each specifier apart.
import prod from '../../node_modules/react/cjs/react-jsx-runtime.production.js'

export const Fragment = prod.Fragment
export const jsx = prod.jsx
export const jsxs = prod.jsxs

export default {
  Fragment,
  jsx,
  jsxs,
}
