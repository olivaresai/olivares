// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// @vitest-environment jsdom
import { act, renderHook } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { copyPendingText, copyText, useBriefFlag } from './use-copy'

function clipboard(value: Partial<Clipboard> | undefined) {
  Object.defineProperty(navigator, 'clipboard', {
    value,
    configurable: true,
  })
}

afterEach(() => {
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

describe('copyText', () => {
  it('writes the text and says it did', async () => {
    const writeText = vi.fn(async () => {})
    clipboard({ writeText })
    expect(await copyText('ref-1')).toBe(true)
    expect(writeText).toHaveBeenCalledWith('ref-1')
  })

  it('says false when the browser refuses the write', async () => {
    clipboard({
      writeText: vi.fn(async () => {
        throw new Error('NotAllowedError')
      }),
    })
    expect(await copyText('ref-2')).toBe(false)
  })

  it('says false when the page has no clipboard (an insecure context)', async () => {
    clipboard(undefined)
    expect(await copyText('ref-3')).toBe(false)
  })
})

describe('copyPendingText', () => {
  it('writes a ClipboardItem inside the click and fills it when the text arrives', async () => {
    const write = vi.fn(async (items: ClipboardItem[]) => {
      const blob = await items[0].getType('text/plain')
      expect(await blob.text()).toBe('page one\npage two')
    })
    clipboard({ write, writeText: vi.fn() })
    vi.stubGlobal(
      'ClipboardItem',
      class {
        parts: Record<string, Promise<Blob>>
        constructor(parts: Record<string, Promise<Blob>>) {
          this.parts = parts
        }
        getType(type: string) {
          return this.parts[type]
        }
      },
    )
    let resolve!: (text: string) => void
    const pending = new Promise<string>((r) => (resolve = r))
    const done = copyPendingText(pending)
    expect(write).toHaveBeenCalledTimes(1)
    resolve('page one\npage two')
    await done
  })

  it('falls back to writing the text once it arrives', async () => {
    const writeText = vi.fn(async () => {})
    clipboard({ writeText })
    vi.stubGlobal('ClipboardItem', undefined)
    await copyPendingText(Promise.resolve('all of it'))
    expect(writeText).toHaveBeenCalledWith('all of it')
  })

  it('rejects when the browser refuses, so the caller can say why', async () => {
    clipboard({
      writeText: vi.fn(async () => {
        throw new Error('NotAllowedError')
      }),
    })
    vi.stubGlobal('ClipboardItem', undefined)
    await expect(copyPendingText(Promise.resolve('x'))).rejects.toThrow(
      'NotAllowedError',
    )
  })
})

describe('useBriefFlag', () => {
  it('turns on when marked and off after its time; a second mark restarts the time', () => {
    vi.useFakeTimers()
    const { result } = renderHook(() => useBriefFlag(1200))
    expect(result.current[0]).toBe(false)
    act(() => result.current[1]())
    expect(result.current[0]).toBe(true)
    act(() => vi.advanceTimersByTime(1000))
    act(() => result.current[1]())
    act(() => vi.advanceTimersByTime(1000))
    expect(result.current[0]).toBe(true)
    act(() => vi.advanceTimersByTime(200))
    expect(result.current[0]).toBe(false)
  })

  // The flake this closes: the timer of a copy outlived its component and fired into React after the test
  // file's document was gone («window is not defined», main-suite run 43883289034).
  it('leaves no timer behind when its component unmounts before the time is up', () => {
    vi.useFakeTimers()
    const { result, unmount } = renderHook(() => useBriefFlag(1200))
    act(() => result.current[1]())
    expect(vi.getTimerCount()).toBe(1)
    unmount()
    expect(vi.getTimerCount()).toBe(0)
  })
})
