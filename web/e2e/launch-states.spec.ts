// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// launch-states.spec.ts — the captures the launch copy references that did NOT exist.
//
// ⛔ WHY ANOTHER HARNESS IS NEEDED, and it is written in `docs/launch/assets/README.md`:
//    `docs-captures.spec.ts` captures ROUTES —it navigates and fires—, and these are STATES. «The
//    creation dialog with the fields filled in» and «the kill-switch ENGAGED with the session
//    rejected» are not places you navigate to: they are places you ARRIVE at, with steps. Measured on
//    2026-08-17: the copy referenced 12 nonexistent image paths in 18 references.
//
// ⚠ THE RULE IT OBEYS was written by `reddit-pack.md` and is correct: «Images must be real, hosted
//   captures — not placeholders». So here a capture gets in only when it **supports what its alt
//   text claims**. And that is why the obvious shortcut is NOT used: `/agentops` mounts the same
//   component and the same data as `/sessions` —only the `<h1>`, the subtitle and the menu
//   highlight change—, so a photo of `/agentops` is not a photo of «operating a session».
//
// ⛔ ORDER, AND IT IS NOT STYLE: the last three MUTATE the seeded estate (they send a line to a
//    session, they engage the kill-switch). The engine is seeded once per run, so if they went
//    earlier they would change what the others see. They go last and in this order, just as the
//    README left it written.
import { existsSync, mkdirSync, writeFileSync } from 'node:fs'
import path from 'node:path'
import { expect, test } from '@playwright/test'

const demoTenant = process.env.DEMO_TENANT ?? ''
// The root the test REGISTERS and then CHECKS. A single source: if they diverge, the test passes
// green checking a path nobody registered.
const wsRoot = process.env.WS_ROOT ?? '/workspace'
const DEMO_EMAIL = 'demo@olivares.local'
const DEMO_PASSWORD = 'olivares-demo-estate'

/** The captures go to the TREE, not to `playwright-report`: their consumer is the copy in
 *  `docs/launch/`, which references them by relative path.
 *
 *  ⚠ It is resolved from the cwd —Playwright runs from `web/`, like the sibling harness— and NOT
 *  from `__dirname`, which does not exist in ESM: the first attempt blew up there and Playwright
 *  reported it as «No tests found», a message that does NOT say what happened. The check below
 *  prevents a different cwd from writing the captures to a place nobody reads. */
const DESTINATION = path.resolve(
  process.cwd(),
  '..',
  'docs',
  'launch',
  'assets',
)
const EVIDENCE_DIR = path.resolve(
  process.cwd(),
  'playwright-report',
  'launch-states',
)

async function signIn(page: import('@playwright/test').Page) {
  await page.addInitScript(
    ([tenant]) => {
      localStorage.setItem(
        'olivares.tenant',
        JSON.stringify({ state: { activeTenant: tenant }, version: 0 }),
      )
      localStorage.setItem(
        'olivares.lang',
        JSON.stringify({ state: { lang: 'en' }, version: 0 }),
      )
      localStorage.setItem('olivares.theme', 'dark')
    },
    [demoTenant],
  )
  await page.goto('/login')
  await page.locator('#email').fill(DEMO_EMAIL)
  await page.locator('#password').fill(DEMO_PASSWORD)
  await page.getByRole('button', { name: /^sign in$/i }).click()
  // WHAT A FRESH SIGN-IN PAINTS. The console lands on the root, which belongs to no
  // navigation area, and the sidebar hides a closed area's panel — so the entries on
  // screen are the areas and the overview above them, not a leaf like Inventory. The
  // name is exact because neighbouring entries contain it.
  await expect(
    page
      .getByRole('navigation', { name: 'Main navigation', exact: true })
      .getByRole('link', { name: 'Settings', exact: true }),
  ).toBeVisible({
    timeout: 15_000,
  })
}

/** Fires and records WHAT was photographed, not merely that something was photographed.
 *
 * ⛔ The assertion goes BEFORE the shot and on the content the state promises. A harness that only
 *    checks «there is some heading» published a photo of «Page not found» as product — it happened
 *    in this repository on 2026-08-17 and is the reason this function demands a witness. */
async function capture(
  page: import('@playwright/test').Page,
  name: string,
  witness: RegExp,
) {
  if (!existsSync(DESTINATION)) mkdirSync(DESTINATION, { recursive: true })
  const body = (await page.locator('body').innerText()).slice(0, 20_000)
  expect(
    body,
    `${name}: the screen does not show what this capture claims (${witness})`,
  ).toMatch(witness)
  expect(body, `${name}: the ERROR page was photographed`).not.toMatch(
    /page not found|something went wrong/i,
  )
  await page.screenshot({ path: path.join(DESTINATION, `${name}.png`) })
  // The evidence does NOT go next to the captures: `docs/launch/assets/` is published material and its
  // README lists what is there. A `.json` slipped in there would be a file nobody declares.
  if (!existsSync(EVIDENCE_DIR)) mkdirSync(EVIDENCE_DIR, { recursive: true })
  writeFileSync(
    path.join(EVIDENCE_DIR, `${name}.evidence.json`),
    JSON.stringify(
      {
        nombre: name,
        testigo: String(witness),
        viewport: '1440x900',
        destino: DESTINATION,
      },
      null,
      2,
    ) + '\n',
  )
}

test.use({ viewport: { width: 1440, height: 900 } })
test.setTimeout(120_000)
test.describe.configure({ mode: 'serial' })

test.describe('Launch-copy STATES over real seeded data', () => {
  // ── Group that MUTATES the estate. It goes last and in this order, as the README demands: the engine is
  //    seeded once per run, so launching a session or engaging the kill-switch changes what
  //    the earlier captures would see.

  test.skip(
    !demoTenant,
    'DEMO_TENANT not set — run via scripts/launch-state-captures.sh',
  )

  /** ⛔ `agentops-governance.png` AND `agentops-governance-panel.png` WERE HERE, AND WERE WITHDRAWN AFTER
   *  LOOKING AT THEM. The capture came out correct and honest —the card of a DISCOVERED session, with
   *  «Observe only» and the reason written out: «Unavailable: no process: Olivares did not launch this
   *  session»— but **it is not what its copy claims**.
   *
   *  `video-demo-script.md:85` says the image shows the **«Governance posture»** panel and
   *  lists its rows: *Inline PEP (tool-calls)*, *Kill switch = «Clear — no active stop»*,
   *  *Human approval*, *Recording = «On — bridged I/O anchored as signed ledger evidence»*,
   *  *Budget*. What is seen is the **Details** tab with «Engine: Not declared · Posture: Not
   *  declared», and the card only offers two tabs —Overview and Details—: **a discovered
   *  session has no Governance tab**, and it is correct that it has none.
   *
   *  ⇒ The panel belongs to a session that Olivares LAUNCHED. That is: these two captures belong to the
   *  group that MUTATES the estate (create and launch a session), not to the one that only navigates. The README
   *  listed them as «open the panel», and opening is not enough.
   *
   *  Publishing them anyway would have been exactly the placeholder `reddit-pack.md` forbids:
   *  *«Images must be real, hosted captures — not placeholders»*. They are real, and still no good,
   *  because the rule is not «be real» but «support what its text claims».
   */

  test('agentops-create — the creation dialog with the fields filled in', async ({
    page,
  }) => {
    await signIn(page)
    await page.goto('/agentops')
    // ⛔ THERE ARE TWO «New session» BUTTONS NOW, AND THE GUIDE PHOTOGRAPHS THE PAGE'S.
    //    The work surface carries its own as the empty-state action of its context pane
    //    (`sessions-workspace-view.tsx:1394` passes `emptyAction` into `WorkSurface`), so
    //    `getByRole('button', { name: /new session/i })` resolves to two and Playwright
    //    refuses in strict mode — measured 2026-09-18, and it named both: the page
    //    header's, and `getByTestId('work-surface').getByRole(...)`.
    //
    //    `.first()` would make this pass by leaving the ambiguity inside, which is the
    //    same mistake the docs harness records for its own `exact: true` fix: the remedy
    //    NARROWS the question instead of silencing it. This says which button: the one
    //    that is not inside the work surface, i.e. the page's own primary action.
    await page
      .locator(
        'xpath=//button[not(ancestor::*[@data-testid="work-surface"])][normalize-space(.)="New session"]',
      )
      .click()
    // The dialog is awaited by its CONTENT, not by a `waitForTimeout`: a fixed sleep photographs
    // the spinner on a slow box, which is exactly what happened on this harness's first attempt
    // — the witness matched the breadcrumb and the capture came out with the loader spinning.
    await expect(page.getByRole('dialog')).toBeVisible({ timeout: 15_000 })
    await page.waitForTimeout(600)
    await capture(page, 'agentops-create', /effort|model|workspace/i)
  })

  /** The file browser of a GOVERNED workspace — `video-demo-script.md:87`.
   *
   * ⚠ IT REGISTERS A WORKSPACE IF THERE IS NONE, and that is why it goes before the kill-switch and after the
   *   ones that only navigate. The seeded estate brings TENANT workspaces (the ones in the switcher above),
   *   which are something else: these are **host directories** that a session mounts, and the file
   *   browser hangs off them. If the seed already brings one, nothing is touched.
   *
   * ⛔ The root that gets registered is the repository tree itself, in a DISPOSABLE instance
   *   (`mktemp -d` for the data): it gives a realistic file tree without inventing content, and the
   *   product itself says the files API **jails** all access to that root.
   */
  test('agentops-workspace — the file browser of a workspace', async ({
    page,
  }) => {
    await signIn(page)
    await page.goto('/agentops')
    await page.getByTestId('sessions-list-menu').click()
    await page.getByRole('menuitem', { name: /^Workspaces$/i }).click()
    // ⚠ The tab does NOT paint a heading of its own: «Workspaces» only exists as the tab
    //    label, so waiting for a `heading` with that name fails even with the panel in front —
    //    measured, with the failure capture. It waits for the panel's SUBTITLE, which also says what
    //    these workspaces are and is not confused with the ones in the tenant switcher.
    await expect(
      page.getByText(/Host directories a session works in/i),
      'the Workspaces tab did not open its panel',
    ).toBeVisible({ timeout: 15_000 })

    // ⛔ IT REGISTERS ITS OWN ROOT WHENEVER ITS OWN ROOT IS NOT THERE, not only when the
    //    panel is empty. Measured 2026-09-18: the seeded estate now arrives with a host
    //    workspace of its own (a disposable directory), so `No workspaces registered` was
    //    false, this branch never ran, `Browse files` opened THAT workspace and the witness
    //    below — `.github`, an entry of the repository tree — was about a root this test had
    //    not registered. The assertion was right and its subject had changed.
    //
    //    So the condition is the presence of THIS test's workspace, and the browser is opened
    //    from ITS row. That is what the constant above already promised: the root is captured
    //    and checked against, rather than assumed to be the only one.
    const alreadyRegistered = await page
      .getByRole('row')
      .filter({ hasText: 'olivares-repo' })
      .count()
    if (alreadyRegistered === 0) {
      await page.getByRole('button', { name: /Register workspace/i }).click()
      await expect(page.getByRole('dialog')).toBeVisible({ timeout: 10_000 })
      const dlg = page.getByRole('dialog')
      await dlg.getByLabel(/^Name$/i).fill('olivares-repo')
      // ⛔ THE ROOT IS CAPTURED IN A CONSTANT AND CHECKED AGAINST IT. Until 2026-08-18 the
      //    assertion further down had hand-written the session worktree path of whoever
      //    wrote the test, which (1) did not match what THIS test registers —so it checked
      //    something else— and (2) is an internal path with a session token: `lint:export` reported it
      //    as a leak and rejected the push. Deriving it fixes both: it stops lying and stops leaking.
      await dlg.getByLabel(/Root path/i).fill(wsRoot)
      // ⚠ The DIALOG's button is named «Register»; «Register workspace» is the one that OPENS it. With the
      //    long name the `click` waited out the test's 120 s with the filled-in form in front —
      //    seen in the failure capture, which is faster than deducing it from the selector.
      // The notice is read AT THE MOMENT: a toast lasts seconds and by the time a later assertion
      // fails it is gone, so the real reason is lost and only a timeout remains.
      const notices: string[] = []
      page.on('console', (m) => {
        if (m.type() === 'error') notices.push(m.text().slice(0, 200))
      })
      await dlg.getByRole('button', { name: /^Register$/i }).click()
      const toast = await page
        .locator('[data-sonner-toast], [role="status"], [role="alert"]')
        .first()
        .innerText()
        .catch(() => '')
      await expect(page.getByRole('dialog')).toBeHidden({ timeout: 20_000 })
      // ⛔ IT CHECKS THAT IT GOT REGISTERED, and not that the dialog closed. Closing is also what it does
      //    when the call fails, and without this assertion the test burned its 120 s waiting for
      //    a «Browse files» button that was never going to exist — a timeout does not say WHY. The message
      //    carries the screen body so the reason shows up in the failure.
      const afterRegister = await page.locator('body').innerText()
      expect(
        afterRegister,
        `the workspace did not get registered.\n  notice on screen: ${toast || '(none)'}\n` +
          `  console errors: ${notices.slice(0, 3).join(' | ') || '(none)'}`,
      ).toMatch(/olivares-repo/)
    }

    // ⛔ The witness is NOT «the Browse files button exists»: it is that the browser has LOADED. A
    //    visible button only proves there is a row; the capture claims a file tree.
    await page
      .getByRole('row')
      .filter({ hasText: 'olivares-repo' })
      .getByRole('button', { name: /Browse files/i })
      .click()
    // ⚠ The witness is NOT the word «Files»: the panel is titled with the workspace NAME, not with
    //    that label —seen in the failure capture—. What proves the browser loaded is
    //    that it shows the registered ROOT and at least one entry of the tree; a title does not prove it
    //    listed anything.
    await expect(
      page.getByText(wsRoot).first(),
      'the browser does not show the registered root',
    ).toBeVisible({ timeout: 20_000 })
    await expect(
      page.getByText('.github').first(),
      'the browser opened without listing the tree',
    ).toBeVisible({ timeout: 20_000 })
    await page.waitForTimeout(900)
    await capture(page, 'agentops-workspace', /olivares-repo/)
  })

  /** The kill-switch ENGAGED, the only one in the group that mutates and does **not** require launching a session.
   *
   * ⚠ SEPARATED ON PURPOSE from the other three. The note below lumps all four together
   *   —«they require a session that Olivares launched»— and that is true for the governance
   *   panel, the live I/O and the operated session; **not** for this one: the emergency stop is
   *   engaged at estate level and needs nobody to have launched anything.
   *
   * ⛔ And that is why the witness is demanding: `video-demo-script.md:86` claims **«Kill-switch engaged —
   *   session frozen»**, which is TWO things. This capture is kept only if the screen supports the
   *   active stop; whether it also supports the frozen session is judged by looking at it, not here. The
   *   harness cannot decide whether a copy over-claims: it can prevent a photo that
   *   does not show what it says from being published.
   *
   * ⚠ IT MUTATES, and goes last in the file. The engine is seeded once per run (`mktemp -d` in the
   *   launcher, so the estate is disposable), but an active stop changes what the earlier
   *   captures would see if this one went first.
   */
  test('agentops-killswitch — the emergency stop ENGAGED', async ({ page }) => {
    await signIn(page)
    await page.goto('/killswitch')
    await expect(
      page.getByRole('heading', { name: /^Kill switch$/ }),
    ).toBeVisible({
      timeout: 15_000,
    })
    await page.getByRole('button', { name: /^Stop all agents$/ }).click()
    // ⛔ THERE IS A CONFIRMATION DIALOG, and skipping it was this test's first defect: the capture
    //    came out showing «Stop the entire estate?» with Cancel/Engage — the stop NOT engaged, with the
    //    page behind it still saying «No active stops».
    const dialog = page.getByRole('dialog')
    await expect(dialog).toBeVisible({ timeout: 10_000 })
    // The reason is optional, but whoever audits the capture understands it better with one.
    await dialog
      .getByRole('textbox')
      .fill(
        'Launch documentation capture — synthetic demo estate, disposable data dir.',
      )
    await dialog.getByRole('button', { name: /^Stop all agents$/ }).click()
    await expect(page.getByRole('dialog')).toBeHidden({ timeout: 20_000 })

    // ⛔⛔ AND THE WITNESS CANNOT BE THE WORD «engaged», which is how the first version passed: the
    //     dialog contains it while DESCRIBING what is about to happen («Re-enabling requires approval…»).
    //     A witness satisfied by the text that EXPLAINS the state, instead of by the state, is the
    //     same class of defect this harness exists not to commit — and here I committed it.
    //
    //     The evidence goes in BOTH directions: the healthy phrase has to DISAPPEAR and the row
    //     of the persisted stop has to APPEAR. Only one of the two is satisfied by a half-loaded
    //     screen.
    await expect(
      page.getByText(/no active stops/i),
      'the page still says «No active stops»: the stop never got engaged',
    ).toBeHidden({ timeout: 20_000 })
    await expect(
      page.getByText(/estate-wide/i).first(),
      'the row of the persisted stop with its scope does not appear',
    ).toBeVisible({ timeout: 20_000 })
    await page.waitForTimeout(800)
    const ksBody = await page.locator('body').innerText()
    expect(
      ksBody,
      'the body still contains «No active stops» at capture time',
    ).not.toMatch(/no active stops/i)
    await capture(page, 'agentops-killswitch', /estate-wide/i)
  })

  /**
   * The launch journey is not part of this screenshot harness. In the observed
   * run, Create & launch closed the dialog, but the session did not appear and
   * the test timed out. The provider CLI was available on PATH, so the run did
   * not establish whether it started. The launcher stopped the engine on exit.
   * Capturing a running session requires a separate journey that explicitly
   * starts an agent and accounts for provider usage and cleanup.
   */
})
