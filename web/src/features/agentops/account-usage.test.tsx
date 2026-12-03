// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// What an account's usage says where the console shows the account: its share of the week
// and of five hours, nothing at all (never 0 %) when the tool reported none, and a window at
// 100 % marked with when it resets. Every window by name lives in the Usage detail.
import { render, renderHook, screen, within } from '@testing-library/react'
import axe from 'axe-core'
import { describe, expect, it } from 'vitest'
import { findRawI18nKeys } from '@/test/i18n-keys'
import {
  AccountUsage,
  AtLimit,
  limitReached,
  UsageMeter,
  UsageMeters,
  UsagePace,
  UsageWindows,
  useWindowName,
  windowPace,
} from './account-usage'
import type { ProviderAccountUsage } from '@/lib/api/sessions/types'

const win = (
  window: string,
  utilization: number,
  over: Partial<ProviderAccountUsage> = {},
): ProviderAccountUsage => ({
  window,
  label: window,
  utilization,
  observed_at: '2026-10-29T10:00:00Z',
  ...over,
})

describe('AccountUsage', () => {
  it('says the share of the week, then of five hours, rounded', () => {
    const { container } = render(
      <AccountUsage usage={[win('five_hour', 41.6), win('seven_day', 17.4)]} />,
    )
    // The week comes first whatever order the engine sent.
    expect(container.textContent).toBe('17% of the week · 42% of 5 hours')
    expect(findRawI18nKeys(container)).toEqual([])
  })

  // V11, U7: where an account is named, when each window shown resets: the line's title,
  // and read aloud after the figures, which stay as they are.
  it('says when each window resets, in its title and read after the figures', () => {
    const { container } = render(
      <AccountUsage
        usage={[
          win('five_hour', 42, {
            label: '5-hour',
            resets_at: '2030-01-01T16:41:00Z',
          }),
          win('seven_day', 17, {
            label: 'Weekly',
            resets_at: '2030-01-04T18:28:00Z',
          }),
        ]}
      />,
    )
    const line = screen.getByTestId('account-usage')
    expect(line.getAttribute('title')).toMatch(
      /^Weekly resets .+ · 5-hour resets .+$/,
    )
    expect(container.textContent).toMatch(
      /^17% of the week · 42% of 5 hours\. Weekly resets .+ · 5-hour resets .+$/,
    )
    // Without a reset time the line has no title and nothing more to read.
    const { container: bare } = render(
      <AccountUsage usage={[win('seven_day', 17)]} />,
    )
    expect(bare.textContent).toBe('17% of the week')
  })

  it('leaves out a window the tool did not report; it is unknown, not 0 %', () => {
    const { container } = render(<AccountUsage usage={[win('five_hour', 9)]} />)
    expect(container.textContent).toBe('9% of 5 hours')
    expect(container.textContent).not.toContain('week')
  })

  it('says nothing for an account that reported nothing, unless the row asks for the word', () => {
    const { container, rerender } = render(<AccountUsage usage={undefined} />)
    expect(container).toBeEmptyDOMElement()
    rerender(<AccountUsage usage={[]} />)
    expect(container).toBeEmptyDOMElement()
    rerender(<AccountUsage usage={undefined} showUnknown />)
    expect(screen.getByText('Usage unknown')).toBeInTheDocument()
    expect(container.textContent).not.toContain('0%')
  })

  it('says 100% only for a window at its limit, never for one just under it', () => {
    const { container } = render(
      <AccountUsage usage={[win('five_hour', 99.6), win('seven_day', 100)]} />,
    )
    expect(container.textContent).toBe('100% of the week · 99% of 5 hours')
  })

  it("leaves a model's weekly cap out of the share line; the Usage detail names it", () => {
    const usage = [
      win('seven_day', 75, { resets_at: '2030-01-03T10:00:00Z' }),
      win('seven_day:fable', 0, { label: 'Weekly (Fable)' }),
    ]
    // The share line names the week alone (then when it resets, read aloud), never the cap.
    const line = render(<AccountUsage usage={usage} />).container
    expect(line.textContent).toMatch(/^75% of the week\. Weekly resets /)
    expect(line).not.toHaveTextContent(/Fable/)
    const detail = render(<UsageWindows usage={usage} />).container
    const [week, fable] = within(detail).getAllByRole('listitem')
    expect(week).toHaveTextContent('Weekly 75%')
    expect(within(week!).getByText(/^Resets /)).toBeInTheDocument()
    // In the console's words, never the engine's English label.
    expect(fable).toHaveTextContent('Fable only 0%')
    expect(detail).not.toHaveTextContent('Weekly (Fable)')
    expect(findRawI18nKeys(detail)).toEqual([])
    // The provider snapshot carries the engine's label alone: the same words.
    const name = renderHook(() => useWindowName()).result.current
    expect(name({ label: '5-hour' })).toBe('5-hour')
    expect(name({ label: 'Weekly' })).toBe('Weekly')
    expect(name({ label: 'Weekly (Fable)' })).toBe('Fable only')
    expect(name({ label: 'Monthly spend' })).toBe('Monthly spend')
  })

  it('details a monthly cap and credit balance without inventing a percent', () => {
    const { container } = render(
      <UsageWindows
        usage={[
          win('monthly_extra_usage', 85, { label: 'Monthly extra usage' }),
          {
            window: 'credits',
            label: 'Credits',
            credit: { balance: '12.50', unlimited: false },
            observed_at: '2026-10-29T10:00:00Z',
          },
        ]}
      />,
    )
    expect(
      within(container)
        .getAllByRole('listitem')
        .map((li) => li.textContent),
    ).toEqual(['Monthly extra usage 85%', 'Credits 12.50'])
  })
  it('keeps zero, unlimited and unknown credits distinct', () => {
    const row = {
      window: 'credits',
      label: 'Credits',
      observed_at: '2026-10-29T10:00:00Z',
    }
    const { container, rerender } = render(
      <UsageWindows
        usage={[{ ...row, credit: { balance: '0', unlimited: false } }]}
      />,
    )
    expect(container.textContent).toBe('Credits 0')
    expect(
      limitReached([{ ...row, credit: { balance: '0', unlimited: false } }]),
    ).toBeUndefined()
    rerender(<UsageWindows usage={[{ ...row, credit: { unlimited: true } }]} />)
    expect(container.textContent).toBe('Credits ∞')
    rerender(
      <AccountUsage
        usage={[{ ...row, credit: { unlimited: false } }]}
        showUnknown
      />,
    )
    expect(container.textContent).toBe('Usage unknown')
  })
  it('warns at eighty percent without marking a limit reached', () => {
    const { container } = render(
      <AccountUsage usage={[win('five_hour', 80)]} />,
    )
    expect(container.querySelector('.text-warning')).toHaveTextContent(
      '80% of 5 hours',
    )
    expect(limitReached([win('five_hour', 80)])).toBeUndefined()
  })
})

// S3: the account's bar is over the limit once one of its shares is at 100 %.
describe('UsageMeter', () => {
  it('draws the bar over the limit when a window is at 100 %, amber near it', () => {
    const fill = () =>
      document.querySelector('[data-slot="meter"]')!.firstElementChild!
    const { rerender } = render(
      <UsageMeter usage={[win('five_hour', 100), win('seven_day', 40)]} />,
    )
    expect(fill()).toHaveClass('bg-bad')
    rerender(
      <UsageMeter usage={[win('five_hour', 85), win('seven_day', 40)]} />,
    )
    expect(fill()).toHaveClass('bg-warn')
    expect(fill()).not.toHaveClass('bg-bad')
  })
})

// The Limits list draws one meter per window an account is judged by: five hours, then the
// week, each named for a screen reader and saying its figure in words.
describe('UsageMeters', () => {
  const meters = () => screen.queryAllByRole('meter')
  const fillOf = (meter: HTMLElement) => meter.firstElementChild!

  it('draws one named meter for 5 hours and one for the week, in that order', () => {
    render(
      <UsageMeters usage={[win('seven_day', 84), win('five_hour', 41.6)]} />,
    )
    expect(meters().map((m) => m.getAttribute('aria-label'))).toEqual([
      '5-hour',
      'Weekly',
    ])
    expect(meters().map((m) => m.getAttribute('aria-valuenow'))).toEqual([
      '42',
      '84',
    ])
    expect(meters()[1]).toHaveAttribute('aria-valuetext', 'Weekly 84%')
  })

  it('draws only the windows the tool reported, never a 0 % bar for the rest', () => {
    render(<UsageMeters usage={[win('five_hour', 9)]} />)
    expect(meters()).toHaveLength(1)
    expect(meters()[0]).toHaveAttribute('aria-label', '5-hour')
  })

  it('is amber from 80 %, over the limit at 100 %, and each bar by its own figure', () => {
    render(
      <UsageMeters usage={[win('five_hour', 100), win('seven_day', 85)]} />,
    )
    expect(fillOf(meters()[0])).toHaveClass('bg-bad')
    expect(fillOf(meters()[1])).toHaveClass('bg-warn')
    expect(fillOf(meters()[1])).not.toHaveClass('bg-bad')
  })

  it('draws nothing for an account with no figure, or whose window has reset', () => {
    const { container, rerender } = render(<UsageMeters usage={undefined} />)
    expect(container).toBeEmptyDOMElement()
    rerender(
      <UsageMeters
        usage={[win('five_hour', 40, { resets_at: '2020-01-01T10:00:00Z' })]}
      />,
    )
    expect(container).toBeEmptyDOMElement()
  })
})

describe('a window whose reset time has passed', () => {
  const stale = win('five_hour', 100, { resets_at: '2020-01-01T10:00:00Z' })

  it("is the tool's reading from before the reset: no figure, no limit", () => {
    expect(limitReached([stale])).toBeUndefined()
    const { container } = render(
      <AccountUsage usage={[stale, win('seven_day', 20)]} />,
    )
    expect(container.textContent).toBe('20% of the week')
    expect(render(<AtLimit usage={[stale]} />).container).toBeEmptyDOMElement()
  })
})

describe('limitReached', () => {
  it('is the first window at 100 % or more, whichever window it is', () => {
    expect(limitReached([win('five_hour', 99.9)])).toBeUndefined()
    expect(limitReached(undefined)).toBeUndefined()
    expect(limitReached([win('five_hour', 20), win('seven_day', 100)])).toEqual(
      win('seven_day', 100),
    )
    expect(limitReached([win('seven_day:opus', 130)])?.window).toBe(
      'seven_day:opus',
    )
  })
})

describe('AtLimit', () => {
  it('names the window and when it resets', () => {
    render(
      <AtLimit
        usage={[win('five_hour', 100, { resets_at: '2030-01-01T10:00:00Z' })]}
      />,
    )
    expect(screen.getByRole('status')).toHaveTextContent(
      /5-hour limit reached, resets /,
    )
  })

  it('states the limit without a time when the tool gave no reset', () => {
    render(<AtLimit usage={[win('seven_day', 100)]} />)
    expect(screen.getByRole('status')).toHaveTextContent('Weekly limit reached')
    expect(screen.getByRole('status')).not.toHaveTextContent('resets')
  })

  it("says another window's limit is reached without the provider's window name", () => {
    render(
      <AtLimit
        usage={[win('seven_day:opus', 100, { label: 'Weekly (Opus)' })]}
      />,
    )
    expect(screen.getByRole('status')).toHaveTextContent(/^Limit reached$/)
  })

  it('renders nothing below the limit', () => {
    const { container } = render(<AtLimit usage={[win('five_hour', 99)]} />)
    expect(container).toBeEmptyDOMElement()
  })
})

describe('accessibility', () => {
  it('has no axe violation in a row that shows the figures and the limit mark', async () => {
    const { container } = render(
      <ul>
        <li>
          claude-b
          <AccountUsage
            usage={[
              win('five_hour', 100, { resets_at: '2030-01-01T10:00:00Z' }),
              win('seven_day', 62),
            ]}
          />
          <AtLimit
            usage={[
              win('five_hour', 100, { resets_at: '2030-01-01T10:00:00Z' }),
            ]}
          />
        </li>
        <li>
          claude-c
          <AccountUsage usage={undefined} showUnknown />
        </li>
      </ul>,
    )
    // jsdom has no layout: color contrast is judged on the captures, not here.
    const results = await axe.run(container, {
      rules: { 'color-contrast': { enabled: false } },
    })
    expect(results.violations.map((v) => v.id)).toEqual([])
  })
})

describe('windowPace and UsagePace (U7 / G6)', () => {
  it('classifies burn rate against elapsed fraction of active 5-hour and weekly windows', () => {
    const now = Date.now()
    const halfFiveHour = new Date(now + 2.5 * 3600_000).toISOString()
    const halfWeek = new Date(now + 3.5 * 24 * 3600_000).toISOString()

    expect(
      windowPace(win('five_hour', 52, { resets_at: halfFiveHour }), now)
        ?.status,
    ).toBe('on_track')
    expect(
      windowPace(win('five_hour', 75, { resets_at: halfFiveHour }), now)
        ?.status,
    ).toBe('ahead_of_pace')
    expect(
      windowPace(win('seven_day', 20, { resets_at: halfWeek }), now)?.status,
    ).toBe('under_pace')
    expect(
      windowPace(win('seven_day', 100, { resets_at: halfWeek }), now)?.status,
    ).toBe('at_limit')
    expect(windowPace(win('five_hour', 40), now)).toBeUndefined()
  })

  it('renders pace badges in UsageWindows, markers in UsageMeters, and optional showPace in AccountUsage with zero raw i18n keys', async () => {
    const now = Date.now()
    const reset5h = new Date(now + 2.5 * 3600_000).toISOString()
    const reset7d = new Date(now + 3.5 * 24 * 3600_000).toISOString()
    const antigravityUsage = [
      win('five_hour', 78, { label: '5-hour', resets_at: reset5h }),
      win('seven_day', 48, { label: 'Weekly', resets_at: reset7d }),
    ]

    const { container } = render(
      <div>
        <AccountUsage usage={antigravityUsage} showPace />
        <UsageWindows usage={antigravityUsage} />
        <UsageMeters usage={antigravityUsage} />
        <UsagePace
          usage={win('five_hour', 15, { label: '5-hour', resets_at: reset5h })}
          nowMs={now}
        />
      </div>,
    )
    expect(findRawI18nKeys(container)).toEqual([])
    const paces = screen.getAllByTestId('usage-pace')
    expect(paces.map((el) => el.getAttribute('data-pace'))).toEqual([
      'on_track',
      'ahead_of_pace',
      'ahead_of_pace',
      'on_track',
      'under_pace',
    ])
    expect(screen.getAllByTestId('pace-marker')).toHaveLength(2)

    const axeRes = await axe.run(container, {
      rules: { 'color-contrast': { enabled: false } },
    })
    expect(axeRes.violations.map((v) => v.id)).toEqual([])
  })
})
