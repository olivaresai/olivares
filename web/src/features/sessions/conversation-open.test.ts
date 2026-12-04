// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// @vitest-environment jsdom
import { createElement, type ReactNode } from 'react'
import { act, renderHook } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import {
  ConversationOpenScope,
  OPEN_ROWS_MAX,
  forgetOpenRowsForTests,
  isRowOpen,
  openScope,
  setRowsOpen,
  useRowOpen,
} from './conversation-open'

afterEach(() => {
  window.sessionStorage.clear()
  forgetOpenRowsForTests()
})

const scopeA = openScope('acme', 'run-a')
const scopeB = openScope('acme', 'run-b')
const within =
  (scope: string) =>
  ({ children }: { children: ReactNode }) =>
    createElement(ConversationOpenScope.Provider, { value: scope }, children)

describe('the rows a person opened', () => {
  it('stay open after a reload, in that session only', () => {
    setRowsOpen(scopeA, ['tool-1', 'thought-2'], true)
    forgetOpenRowsForTests() // the reload: the page reads the tab's storage again
    expect(isRowOpen(scopeA, 'tool-1')).toBe(true)
    expect(isRowOpen(scopeA, 'thought-2')).toBe(true)
    expect(isRowOpen(scopeB, 'tool-1')).toBe(false)
    expect(isRowOpen(openScope('other-org', 'run-a'), 'tool-1')).toBe(false)
  })

  it('keeps ids only, and the newest when there are too many', () => {
    const ids = Array.from({ length: OPEN_ROWS_MAX + 3 }, (_, i) => `t${i}`)
    setRowsOpen(scopeA, ids, true)
    forgetOpenRowsForTests()
    expect(isRowOpen(scopeA, 't0')).toBe(false)
    expect(isRowOpen(scopeA, `t${OPEN_ROWS_MAX + 2}`)).toBe(true)
    const stored = JSON.parse(
      window.sessionStorage.getItem(`olivares.open.v1.${scopeA}`) ?? '[]',
    ) as unknown[]
    expect(stored).toHaveLength(OPEN_ROWS_MAX)
    expect(stored.every((id) => typeof id === 'string')).toBe(true)
  })

  it('closes what «Collapse all» names, and forgets a session with none open', () => {
    setRowsOpen(scopeA, ['a', 'b'], true)
    setRowsOpen(scopeA, ['a', 'b'], false)
    expect(window.sessionStorage.getItem(`olivares.open.v1.${scopeA}`)).toBe(
      null,
    )
  })

  it('opens nothing from a value this console did not write', () => {
    window.sessionStorage.setItem(`olivares.open.v1.${scopeA}`, '{"x":1')
    expect(isRowOpen(scopeA, 'x')).toBe(false)
  })

  it('gives each row its state and a setter that re-renders it', () => {
    const { result } = renderHook(() => useRowOpen('tool-9'), {
      wrapper: within(scopeA),
    })
    expect(result.current[0]).toBe(false)
    act(() => result.current[1](true))
    expect(result.current[0]).toBe(true)
    expect(isRowOpen(scopeA, 'tool-9')).toBe(true)
  })

  it('outside a conversation keeps nothing', () => {
    const { result } = renderHook(() => useRowOpen('tool-9'))
    act(() => result.current[1](true))
    expect(result.current[0]).toBe(false)
  })
})
