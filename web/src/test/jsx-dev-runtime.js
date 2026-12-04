// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Fast JSX dev runtime for Vitest: delegates jsxDEV to React's production JSX factory, as
// jsx-runtime.js does for jsx/jsxs, so React 19 does not capture a 10-frame V8 Error stack and
// console.createTask() for every JSX element. It is a module of its own so that a test that
// mocks react/jsx-runtime and react/jsx-dev-runtime gets two module ids, never one shared one.
import prod from '../../node_modules/react/cjs/react-jsx-runtime.production.js'

export const Fragment = prod.Fragment
export const jsxDEV = prod.jsx

export default {
  Fragment,
  jsxDEV,
}
