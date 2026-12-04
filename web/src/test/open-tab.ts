// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Opens a tab of a page by its name, where the page shows at most seven tabs (area A2, row
// 2.3): in the strip when it is there, else through the strip's More menu, as a person does.
import { screen } from '@testing-library/react'
import type userEvent from '@testing-library/user-event'

export async function openTab(
  user: ReturnType<typeof userEvent.setup>,
  name: string | RegExp,
): Promise<void> {
  const inStrip = await screen.findAllByRole('tab')
  const tab = inStrip.find((t) =>
    typeof name === 'string'
      ? t.textContent === name
      : name.test(t.textContent ?? ''),
  )
  if (tab) {
    await user.click(tab)
    return
  }
  await user.click(screen.getByRole('button', { name: 'More' }))
  await user.click(await screen.findByRole('menuitem', { name }))
}
