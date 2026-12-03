// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { describe, expect, it } from 'vitest'
import { engineTool, setEngineTools } from '@/lib/api/sessions/engine-tools'
import engineTools from '@/features/agentops/engine-tools.fixture.json'
import { fakeRouter } from './fake-router'

// A *.test.ts file runs in Node: no jsdom is built for it and none of the browser
// setup (jest-dom, Testing Library, the browser stubs, the dictionaries) is loaded.
// It asks for jsdom with a docblock line (environment.dom.test.ts). A file that
// touches the DOM and does not ask fails here as a ReferenceError naming the global.
describe('the Node project (every *.test.ts file)', () => {
  const first = engineTools.tools[0].key

  it('has no browser globals', () => {
    expect(typeof window).toBe('undefined')
    expect(typeof document).toBe('undefined')
    expect(typeof localStorage).toBe('undefined')
  })

  it('leaves the engine tool table and the fake router as the setup starts them', () => {
    expect(engineTool(first)).toBeDefined()
    expect(fakeRouter.url()).toBe('/')
    // The next test must find both back at the start.
    fakeRouter.go('/elsewhere')
    setEngineTools([])
  })

  it('starts the next test from the fixture and the root address again', () => {
    expect(engineTool(first)).toBeDefined()
    expect(fakeRouter.url()).toBe('/')
  })
})
