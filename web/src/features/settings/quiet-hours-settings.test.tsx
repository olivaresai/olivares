// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import {
  onlineManager,
  QueryClient,
  QueryClientProvider,
} from '@tanstack/react-query'
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import i18n, { LANGUAGE_CODES } from '@/lib/i18n'
import { withEveryLanguage } from '@/test/languages'
import { useModulesStore } from '@/stores/modules'
import { QuietHoursSettings } from './quiet-hours-settings'

const fixture = vi.hoisted(() => ({
  tenant: 't1',
  load: vi.fn(),
  save: vi.fn(),
}))
vi.mock('@/features/navigation/personal-navigation', () => ({
  usePersonalNavigation: () => ({
    scope: {
      key:
        'olivares.navigation.favorites:' +
        JSON.stringify(['https://console', 'user', 'alice', fixture.tenant]),
      tenant: fixture.tenant,
      generation: 1,
      pending: false,
      live: () => true,
    },
  }),
}))
vi.mock('@/features/saved-views/api', () => ({
  savedViewsApi: { uiState: fixture.load, saveUiState: fixture.save },
}))

const SAVED = {
  enabled: true,
  start: '22:00',
  end: '07:00',
  time_zone: 'Europe/Madrid',
  days: [1, 2, 3, 4, 5],
}

let client: QueryClient
function tree() {
  return (
    <QueryClientProvider client={client}>
      <QuietHoursSettings />
    </QueryClientProvider>
  )
}

withEveryLanguage()

beforeEach(() => {
  fixture.tenant = 't1'
  useModulesStore.setState({ off: new Set() })
  fixture.load
    .mockReset()
    .mockResolvedValue({ stored: true, quiet_hours: SAVED })
  fixture.save
    .mockReset()
    .mockImplementation(async (state) => ({ stored: true, ...state }))
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
})
afterEach(() => {
  onlineManager.setOnline(true)
  client.clear()
})

/** The quiet hours the n-th save sent, and the tenant it named. */
function saved(n = 0) {
  const [state, options] = fixture.save.mock.calls[n]
  return { quiet: state.quiet_hours, tenant: options.tenant }
}

it('shows the saved quiet hours: on, from and to, the days and the time zone', async () => {
  render(tree())
  const on = await screen.findByRole('switch', { name: 'Quiet hours' })
  await waitFor(() => expect(on).toBeChecked())
  expect(screen.getByLabelText('From')).toHaveValue('22:00')
  expect(screen.getByLabelText('To')).toHaveValue('07:00')
  expect(screen.getByRole('combobox', { name: 'Time zone' })).toHaveValue(
    'Europe/Madrid',
  )
  const days = within(screen.getByRole('group', { name: 'Days' }))
  expect(days.getByRole('button', { name: 'Monday' })).toHaveAttribute(
    'aria-pressed',
    'true',
  )
  expect(days.getByRole('button', { name: 'Sunday' })).toHaveAttribute(
    'aria-pressed',
    'false',
  )
  // Held means not sent: nothing is queued for the end of the window.
  const words = screen.getByText(/browser notifications and email are not sent/)
  expect(words).toHaveTextContent(/in this organization/)
  expect(words).not.toHaveTextContent(/wait/)
})

it('starts off at night on every day in this browser time zone when nothing is saved', async () => {
  fixture.load.mockResolvedValue({ stored: false })
  render(tree())
  const on = await screen.findByRole('switch', { name: 'Quiet hours' })
  await waitFor(() => expect(fixture.load).toHaveBeenCalled())
  expect(on).not.toBeChecked()
  expect(screen.getByLabelText('From')).toHaveValue('22:00')
  expect(screen.getByLabelText('To')).toHaveValue('07:00')
  expect(screen.getByRole('combobox', { name: 'Time zone' })).toHaveValue(
    Intl.DateTimeFormat().resolvedOptions().timeZone,
  )
  for (const day of within(
    screen.getByRole('group', { name: 'Days' }),
  ).getAllByRole('button'))
    expect(day).toHaveAttribute('aria-pressed', 'true')
})

it('is operable by keyboard alone and saves the whole preference for the tenant', async () => {
  const user = userEvent.setup()
  render(tree())
  const on = await screen.findByRole('switch', { name: 'Quiet hours' })
  await waitFor(() => expect(on).toBeChecked())
  on.focus()
  await user.keyboard(' ')
  await waitFor(() => expect(fixture.save).toHaveBeenCalledTimes(1))
  expect(saved(0)).toEqual({
    quiet: { ...SAVED, enabled: false },
    tenant: 't1',
  })
  // Tab reaches the days; Space turns Sunday on.
  const sunday = screen.getByRole('button', { name: 'Sunday' })
  for (let i = 0; i < 20 && document.activeElement !== sunday; i++)
    await user.tab()
  expect(sunday).toHaveFocus()
  await user.keyboard(' ')
  await waitFor(() => expect(fixture.save).toHaveBeenCalledTimes(2))
  expect(saved(1).quiet.days).toEqual([0, 1, 2, 3, 4, 5])
  expect(sunday).toHaveAttribute('aria-pressed', 'true')
})

it('saves a new end time and a new time zone', async () => {
  const user = userEvent.setup()
  render(tree())
  await waitFor(() =>
    expect(screen.getByRole('switch', { name: 'Quiet hours' })).toBeChecked(),
  )
  // A native time field: the browser gives it its keys; the change is what the page hears.
  fireEvent.change(screen.getByLabelText('To'), { target: { value: '08:30' } })
  await waitFor(() =>
    expect(fixture.save).toHaveBeenLastCalledWith(
      { quiet_hours: { ...SAVED, end: '08:30' } },
      expect.objectContaining({ tenant: 't1' }),
    ),
  )
  await user.selectOptions(
    screen.getByRole('combobox', { name: 'Time zone' }),
    'UTC',
  )
  await waitFor(() =>
    expect(fixture.save).toHaveBeenLastCalledWith(
      { quiet_hours: { ...SAVED, end: '08:30', time_zone: 'UTC' } },
      expect.objectContaining({ tenant: 't1' }),
    ),
  )
})

it('never leaves the last day off: a quiet window needs one day', async () => {
  fixture.load.mockResolvedValue({
    stored: true,
    quiet_hours: { ...SAVED, days: [3] },
  })
  const user = userEvent.setup()
  render(tree())
  const wednesday = await screen.findByRole('button', { name: 'Wednesday' })
  await waitFor(() => expect(wednesday).toHaveAttribute('aria-pressed', 'true'))
  expect(wednesday).toBeDisabled()
  await user.click(wednesday)
  expect(fixture.save).not.toHaveBeenCalled()
})

it('keeps the tenant that started a save paused offline', async () => {
  const user = userEvent.setup()
  const view = render(tree())
  const on = await screen.findByRole('switch', { name: 'Quiet hours' })
  await waitFor(() => expect(on).toBeChecked())
  onlineManager.setOnline(false)
  await user.click(on)
  expect(fixture.save).not.toHaveBeenCalled()
  fixture.tenant = 't2'
  view.rerender(tree())
  act(() => onlineManager.setOnline(true))
  await waitFor(() => expect(fixture.save).toHaveBeenCalledTimes(1))
  expect(saved(0)).toEqual({
    quiet: { ...SAVED, enabled: false },
    tenant: 't1',
  })
})

it('sends no save that was paused offline once the interface settings are off', async () => {
  const user = userEvent.setup()
  render(tree())
  const on = await screen.findByRole('switch', { name: 'Quiet hours' })
  await waitFor(() => expect(on).toBeChecked())
  onlineManager.setOnline(false)
  await user.click(on)
  act(() => useModulesStore.setState({ off: new Set(['consoleviews']) }))
  act(() => onlineManager.setOnline(true))
  await waitFor(() =>
    expect(screen.getByRole('switch', { name: 'Quiet hours' })).toBeDisabled(),
  )
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 0))
  })
  expect(fixture.save).not.toHaveBeenCalled()
})

it('shows the saved quiet hours again when a save fails', async () => {
  fixture.save.mockRejectedValue(new Error('offline'))
  const user = userEvent.setup()
  render(tree())
  const on = await screen.findByRole('switch', { name: 'Quiet hours' })
  await waitFor(() => expect(on).toBeChecked())
  await user.click(on)
  await waitFor(() => expect(fixture.save).toHaveBeenCalledTimes(1))
  await waitFor(() => expect(on).toBeChecked())
  fireEvent.change(screen.getByLabelText('To'), { target: { value: '08:30' } })
  await waitFor(() => expect(fixture.save).toHaveBeenCalledTimes(2))
  await waitFor(() => expect(screen.getByLabelText('To')).toHaveValue('07:00'))
  expect(on).toBeChecked()
})

it('says when the server keeps no interface settings, and offers no switch that saves nothing', async () => {
  useModulesStore.setState({ off: new Set(['consoleviews']) })
  render(tree())
  expect(
    await screen.findByRole('switch', { name: 'Quiet hours' }),
  ).toBeDisabled()
  expect(
    screen.getByText(/needs the saved interface settings/),
  ).toBeInTheDocument()
  expect(fixture.load).not.toHaveBeenCalled()
})

it('has its words in every locale', () => {
  const english = i18n.getResource('en', 'settings', 'quietHours') as Record<
    string,
    string
  >
  expect(Object.keys(english).sort()).toEqual([
    'days',
    'description',
    'from',
    'held',
    'saveFailed',
    'timeZone',
    'title',
    'to',
    'unavailable',
  ])
  for (const lng of LANGUAGE_CODES) {
    const words = i18n.getResource(lng, 'settings', 'quietHours') as Record<
      string,
      string
    >
    expect(Object.keys(words ?? {}).sort(), lng).toEqual(
      Object.keys(english).sort(),
    )
    if (lng !== 'en')
      expect(words.description, lng).not.toBe(english.description)
  }
})
