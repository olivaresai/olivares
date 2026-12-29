// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { readFileSync, readdirSync } from 'node:fs'
import { join } from 'node:path'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, expect, it, vi } from 'vitest'
import i18n, { LANGUAGE_CODES } from '@/lib/i18n'
import { withEveryLanguage } from '@/test/languages'
import { useClientSettings } from './preferences'
import { NotificationEventSettings } from './notification-event-settings'
import type { SessionEmail } from './session-email'

const email = vi.hoisted(() => ({
  value: { state: 'unavailable' } as SessionEmail,
}))
vi.mock('./session-email', () => ({ useSessionEmail: () => email.value }))

withEveryLanguage()

beforeEach(() => {
  useClientSettings.getState().restore()
  email.value = { state: 'unavailable' }
})

const EVENTS = ['Needs you', 'Finished', 'Failed']

it('is one table: a header for the event and one column per channel', () => {
  render(<NotificationEventSettings />)
  const table = screen.getByRole('table', {
    name: 'Notification choices by event and channel',
  })
  const headers = within(table).getAllByRole('columnheader')
  expect(headers.map((h) => h.textContent)).toEqual([
    'Event',
    'Console',
    'Browser',
    'Email',
  ])
  for (const header of headers) expect(header).toHaveAttribute('scope', 'col')
})

it('has one row per event, named by a row header, and a switch in each channel column', () => {
  render(<NotificationEventSettings />)
  const table = screen.getByRole('table')
  const body = within(table)
    .getAllByRole('row')
    .filter((row) => within(row).queryAllByRole('rowheader').length > 0)
  expect(body).toHaveLength(EVENTS.length)
  body.forEach((row, i) => {
    const header = within(row).getByRole('rowheader')
    expect(header).toHaveAttribute('scope', 'row')
    expect(header).toHaveTextContent(EVENTS[i])
    const cells = within(row).getAllByRole('cell')
    expect(cells).toHaveLength(3)
    expect(
      within(cells[0]).getByRole('switch', {
        name: `${EVENTS[i]} — Console`,
      }),
    ).toBeInTheDocument()
    expect(
      within(cells[1]).getByRole('switch', {
        name: `${EVENTS[i]} — Browser`,
      }),
    ).toBeInTheDocument()
    expect(
      within(cells[2]).getByRole('switch', {
        name: `${EVENTS[i]} — Email`,
      }),
    ).toBeInTheDocument()
  })
})

it('draws each cell from that event and channel own setting', () => {
  useClientSettings.getState().setInAppEvents({ finished: false })
  useClientSettings.getState().setNotificationEvents({ failed: false })
  render(<NotificationEventSettings />)
  const on = (name: string) =>
    expect(screen.getByRole('switch', { name })).toBeChecked()
  const off = (name: string) =>
    expect(screen.getByRole('switch', { name })).not.toBeChecked()
  on('Needs you — Console')
  on('Needs you — Browser')
  off('Finished — Console')
  on('Finished — Browser')
  on('Failed — Console')
  off('Failed — Browser')
})

it('keeps the two channels of one event independent and persists to the same settings', async () => {
  render(<NotificationEventSettings />)
  await userEvent.click(
    screen.getByRole('switch', { name: 'Failed — Console' }),
  )
  expect(useClientSettings.getState().inAppEvents).toEqual({
    needsYou: true,
    finished: true,
    failed: false,
  })
  expect(useClientSettings.getState().notificationEvents).toEqual({
    needsYou: true,
    finished: true,
    failed: true,
  })
  await userEvent.click(
    screen.getByRole('switch', { name: 'Failed — Browser' }),
  )
  expect(useClientSettings.getState().notificationEvents.failed).toBe(false)
  expect(useClientSettings.getState().inAppEvents.failed).toBe(false)
})

it('is operable by keyboard alone: Tab reaches each switch in reading order and Space flips it', async () => {
  const user = userEvent.setup()
  render(<NotificationEventSettings />)
  const order = EVENTS.flatMap((event) => [
    `${event} — Console`,
    `${event} — Browser`,
  ])
  for (const name of order) {
    await user.tab()
    expect(screen.getByRole('switch', { name })).toHaveFocus()
  }
  // Focus is on Failed — Browser: Space turns it off, and only it.
  await user.keyboard(' ')
  expect(useClientSettings.getState().notificationEvents.failed).toBe(false)
  expect(useClientSettings.getState().inAppEvents.failed).toBe(true)
  await user.tab({ shift: true })
  await user.keyboard('{Enter}')
  expect(useClientSettings.getState().inAppEvents.failed).toBe(false)
})

it('offers a reset inside the event row only while that event differs from its default', async () => {
  render(<NotificationEventSettings />)
  expect(screen.queryByRole('button', { name: /^Reset / })).toBeNull()
  await userEvent.click(
    screen.getByRole('switch', { name: 'Finished — Console' }),
  )
  const row = screen
    .getByRole('rowheader', { name: /Finished/ })
    .closest('tr') as HTMLElement
  await userEvent.click(
    within(row).getByRole('button', { name: 'Changed · reset: Finished' }),
  )
  expect(useClientSettings.getState().inAppEvents.finished).toBe(true)
  expect(screen.queryByRole('button', { name: /^Reset / })).toBeNull()
})

it('reads at 390 px: the table fills its container and never forces a sideways scroll', () => {
  render(<NotificationEventSettings />)
  const table = screen.getByRole('table')
  expect(table.className).toMatch(/\bw-full\b/)
  expect(table.className).toMatch(/\btable-fixed\b/)
  expect(table.className).not.toMatch(/min-w-/)
  // No ancestor inside the feature clips or scrolls the table sideways.
  for (
    let el: HTMLElement | null = table.parentElement;
    el && el !== document.body;
    el = el.parentElement
  )
    expect(el.className).not.toMatch(/overflow-x-(auto|scroll)/)
})

it('has the table words in every locale of the settings namespace', () => {
  const root = join(__dirname, '..', '..', 'lib', 'i18n', 'locales')
  const locales = readdirSync(root).filter((d) => !d.startsWith('.'))
  expect(locales.length).toBeGreaterThanOrEqual(11)
  const english = JSON.parse(
    readFileSync(join(root, 'en', 'settings.json'), 'utf8'),
  ).notificationEvents as Record<string, string>
  for (const key of ['table', 'event']) expect(english[key]).toBeTruthy()
  for (const locale of locales) {
    const words = JSON.parse(
      readFileSync(join(root, locale, 'settings.json'), 'utf8'),
    ).notificationEvents as Record<string, string>
    for (const key of ['table', 'event'])
      expect(words[key], `${locale}.notificationEvents.${key}`).toBeTruthy()
    // A translated locale does not carry the English words over.
    if (locale !== 'en')
      for (const key of ['table', 'event'])
        expect(words[key], `${locale}.${key}`).not.toBe(english[key])
  }
})

it('starts with email off for every event', () => {
  email.value = { state: 'ready', address: 'alice@example.org' }
  render(<NotificationEventSettings />)
  for (const event of EVENTS)
    expect(
      screen.getByRole('switch', { name: `${event} — Email` }),
    ).not.toBeChecked()
  expect(useClientSettings.getState().emailEvents).toEqual({
    needsYou: false,
    finished: false,
    failed: false,
  })
})

it('says where email goes and saves the Email column as its own choice', async () => {
  email.value = { state: 'ready', address: 'alice@example.org' }
  render(<NotificationEventSettings />)
  expect(screen.getByText('Email goes to alice@example.org.')).toBeVisible()
  const needsYou = screen.getByRole('switch', { name: 'Needs you — Email' })
  expect(needsYou).toBeEnabled()
  await userEvent.click(needsYou)
  expect(useClientSettings.getState().emailEvents).toEqual({
    needsYou: true,
    finished: false,
    failed: false,
  })
  expect(useClientSettings.getState().notificationEvents.needsYou).toBe(true)
  expect(useClientSettings.getState().inAppEvents.needsYou).toBe(true)
  // A choice that differs from the default (email off) offers the row's reset.
  const row = screen
    .getByRole('rowheader', { name: /Needs you/ })
    .closest('tr') as HTMLElement
  await userEvent.click(
    within(row).getByRole('button', { name: 'Changed · reset: Needs you' }),
  )
  expect(useClientSettings.getState().emailEvents.needsYou).toBe(false)
})

it('shows clearly that email needs the server mail settings, and offers no switch that sends nothing', () => {
  render(<NotificationEventSettings />)
  expect(
    screen.getByText(
      "Email needs this server's mail settings. An administrator sets them.",
    ),
  ).toBeVisible()
  for (const event of EVENTS)
    expect(
      screen.getByRole('switch', { name: `${event} — Email` }),
    ).toBeDisabled()
})

it('says when the account has no address to send to', () => {
  email.value = { state: 'ready', address: '' }
  render(<NotificationEventSettings />)
  expect(
    screen.getByText('Your account has no email address to send to.'),
  ).toBeVisible()
  expect(
    screen.getByRole('switch', { name: 'Needs you — Email' }),
  ).toBeDisabled()
})

it('says when it could not learn whether email is available', () => {
  email.value = { state: 'failed' }
  render(<NotificationEventSettings />)
  expect(
    screen.getByText('Could not check whether this server sends email.'),
  ).toBeVisible()
  expect(
    screen.getByRole('switch', { name: 'Needs you — Email' }),
  ).toBeDisabled()
})

it('reaches the Email switches by keyboard when email is available', async () => {
  email.value = { state: 'ready', address: 'alice@example.org' }
  const user = userEvent.setup()
  render(<NotificationEventSettings />)
  for (const event of EVENTS)
    for (const channel of ['Console', 'Browser', 'Email']) {
      await user.tab()
      expect(
        screen.getByRole('switch', { name: `${event} — ${channel}` }),
      ).toHaveFocus()
    }
  await user.keyboard(' ')
  expect(useClientSettings.getState().emailEvents.failed).toBe(true)
})

it('has the email words in every locale', () => {
  const keys = [
    'email',
    'emailTo',
    'emailUnavailable',
    'emailNoAddress',
    'emailFailed',
  ]
  const english = i18n.getResource(
    'en',
    'settings',
    'notificationEvents',
  ) as Record<string, string>
  for (const key of keys) expect(english[key]).toBeTruthy()
  for (const lng of LANGUAGE_CODES) {
    const words = i18n.getResource(
      lng,
      'settings',
      'notificationEvents',
    ) as Record<string, string>
    for (const key of keys) expect(words[key], `${lng}.${key}`).toBeTruthy()
    if (lng !== 'en')
      expect(words.emailUnavailable, lng).not.toBe(english.emailUnavailable)
  }
})
