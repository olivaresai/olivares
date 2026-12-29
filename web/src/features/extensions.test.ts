// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { describe, expect, it } from 'vitest'
import { BUSINESS_BUILD } from './business-build'
import {
  ANONYMOUS_EXTENSION_ROUTES,
  ANONYMOUS_FEATURE_EXTENSIONS,
  CONSOLE_LOOK,
  EXTENSION_ROUTES,
  FEATURE_EXTENSIONS,
  LAUNCH_IDENTITY_EXTENSION,
  PANEL_EXTENSIONS,
} from './extensions'

// The Business console is this same source with its edition views composed in,
// so the empty default holds only where nothing is composed: Community. The
// Business build checks its own composition in its own tests;
// extensions.composition.test.ts covers the registry with a fixture.
describe.skipIf(BUSINESS_BUILD)('default console extensions', () => {
  it('contains no extension view or route', () => {
    expect(FEATURE_EXTENSIONS).toEqual([])
    expect(EXTENSION_ROUTES).toEqual([])
    expect(Object.isFrozen(FEATURE_EXTENSIONS)).toBe(true)
    expect(Object.isFrozen(EXTENSION_ROUTES)).toBe(true)
  })

  it('contains no panel inside a public page', () => {
    expect(LAUNCH_IDENTITY_EXTENSION).toBeUndefined()
    expect(PANEL_EXTENSIONS).toEqual({
      identityTabs: [],
      governanceTabs: [],
      executiveRiskCards: [],
      identityLoginCards: [],
      identityStepUpMethods: [],
      sessionPanels: [],
      capabilitiesTabs: [],
      complianceTabs: [],
      reportingCards: [],
      licenseCards: [],
      scopesCards: [],
    })
    expect(Object.isFrozen(PANEL_EXTENSIONS)).toBe(true)
    for (const panels of Object.values(PANEL_EXTENSIONS)) {
      expect(Object.isFrozen(panels)).toBe(true)
    }
  })

  it("has the product's own look only", () => {
    expect(CONSOLE_LOOK).toBeUndefined()
  })

  it('contains no anonymous route or login choice', () => {
    expect(ANONYMOUS_FEATURE_EXTENSIONS).toEqual([])
    expect(ANONYMOUS_EXTENSION_ROUTES).toEqual([])
    expect(Object.isFrozen(ANONYMOUS_FEATURE_EXTENSIONS)).toBe(true)
    expect(Object.isFrozen(ANONYMOUS_EXTENSION_ROUTES)).toBe(true)
  })
})
