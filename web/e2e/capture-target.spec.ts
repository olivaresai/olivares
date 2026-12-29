// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Permanent controls for the capture oracle. They drive the SAME functions the
// capture cells use — nothing is reimplemented here — over synthetic DOM, so each
// invariant is pinned without booting an engine or seeding an estate.
//
// Synthetic DOM is for these controls only. The real captures keep their engine,
// seed, login and API, with no mocked responses.
import fs from 'node:fs'
import { expect, test } from '@playwright/test'

import {
  activeAgentStopBanner,
  servesPaidCapture,
  encabezadoDeDialogo,
  encabezadoDelDialogoAbierto,
  encabezadoDePagina,
  esperarEncabezado,
  exigirInstanteLimpio,
  exigirMarcadores,
  exigirPantallaTerminada,
  HARNESS_ADMIN_EMAIL,
  limpiarBordeInferior,
  ocultarFechas,
  ocultarYExigirInstante,
  restaurarBordeInferior,
  ocultarMarcasDeRelease,
  VISTAS_DE_SESION,
  restaurarFechas,
} from './capture-target'

// Short enough that a negative control does not spend the real 60 s proving an
// absence. The capture cells never pass it.
const PLAZO_CONTROL = 1_500

const VERSION = '0.1'

const monta = (page: import('@playwright/test').Page, cuerpo: string) =>
  page.setContent(
    `<!DOCTYPE html><html lang="en"><body>${cuerpo}</body></html>`,
  )

// The shell, which is what an oracle looking for "some heading" would find first.
const SHELL = `
  <header data-slot="topbar">
    <h2>Favorites</h2>
    <h2>Recent</h2>
  </header>`

test.describe('capture target — pages', () => {
  test('waits for the H1 of the cell even if the shell already has its own', async ({
    page,
  }) => {
    await monta(
      page,
      `${SHELL}
      <main id="vista"><div role="progressbar">cargando</div></main>
      <script>
        setTimeout(() => {
          document.getElementById('vista').innerHTML = '<h1>Identity &amp; NHI</h1>'
        }, 400)
      </script>`,
    )

    // The reproduction: at this instant the first heading of the document is the shell's, which is
    // exactly what made the previous oracle fail.
    expect(await page.getByRole('heading').first().textContent()).toBe(
      'Favorites',
    )

    expect(
      await esperarEncabezado(page, {
        id: 'identity',
        ruta: '/identity',
        objetivo: encabezadoDePagina(page, /^Identity & NHI$/),
      }),
    ).toBe('Identity & NHI')
  })

  test('acredita una superficie sin landmark main', async ({ page }) => {
    // The target is global, it is not bounded to `main`. It is the compatibility limit of the
    // resolver, not a claim about any specific view of the product.
    await monta(page, '<h1>Sign in</h1>')
    expect(
      await esperarEncabezado(page, {
        id: 'login',
        ruta: '/login',
        objetivo: encabezadoDePagina(page, /^Sign in$/),
      }),
    ).toBe('Sign in')
  })

  test('rechaza la vista equivocada', async ({ page }) => {
    await monta(page, `${SHELL}<main><h1>MCP &amp; skills</h1></main>`)
    await expect(
      esperarEncabezado(page, {
        id: 'identity',
        ruta: '/identity',
        objetivo: encabezadoDePagina(page, /^Identity & NHI$/),
        plazo: PLAZO_CONTROL,
      }),
    ).rejects.toThrow(/the declared heading did not appear/)
  })

  test('rechaza un objetivo ambiguo en vez de elegir el primero', async ({
    page,
  }) => {
    await monta(
      page,
      '<main><h1>Identity &amp; NHI</h1><h1>Identity &amp; NHI</h1></main>',
    )
    await expect(
      esperarEncabezado(page, {
        id: 'identity',
        ruta: '/identity',
        objetivo: encabezadoDePagina(page, /^Identity & NHI$/),
        plazo: PLAZO_CONTROL,
      }),
    ).rejects.toThrow(/strict mode violation/)
  })
})

test.describe('capture target — error page', () => {
  test('la nombra en vez de agotar el plazo', async ({ page }) => {
    await monta(page, `${SHELL}<main><h1>Page not found</h1></main>`)
    await expect(
      esperarEncabezado(page, {
        id: 'identity',
        ruta: '/identity',
        objetivo: encabezadoDePagina(page, /^Identity & NHI$/),
        plazo: PLAZO_CONTROL,
      }),
    ).rejects.toThrow(/served the ERROR page/)
  })

  test('con objetivo y error a la vez falla, no elige', async ({ page }) => {
    await monta(
      page,
      '<main><h1>Identity &amp; NHI</h1><h1>Page not found</h1></main>',
    )
    await expect(
      esperarEncabezado(page, {
        id: 'identity',
        ruta: '/identity',
        objetivo: encabezadoDePagina(page, /^Identity & NHI$/),
        plazo: PLAZO_CONTROL,
      }),
    ).rejects.toThrow(/strict mode violation/)
  })
})

test.describe('capture target — dialogs', () => {
  // The h2 that does NOT label the dialog goes first on purpose: that way the control tells the
  // declared resolver from one that took the first heading of the dialog.
  const MODAL = `
    <h1 aria-hidden="true">Control console</h1>
    <div role="dialog" aria-labelledby="titulo-dialogo">
      <h2>Step-up authentication required</h2>
      <h2 id="titulo-dialogo">This action needs an elevated session</h2>
    </div>`

  test('picks the title that names the dialog, not the first h2', async ({
    page,
  }) => {
    await monta(page, MODAL)

    // The background is left out of the accessibility tree, which is the reason a modal cannot
    // be vouched for by the H1 of the view.
    expect(await page.getByRole('heading', { level: 1 }).count()).toBe(0)
    // The reproduction: the first heading of the dialog is the panel's, not the dialog's.
    expect(
      await page.getByRole('dialog').getByRole('heading').first().textContent(),
    ).toBe('Step-up authentication required')

    expect(
      await esperarEncabezado(page, {
        id: 'guias-config-step-up',
        ruta: '/console?tab=connectors',
        objetivo: encabezadoDeDialogo(
          page,
          'This action needs an elevated session',
        ),
      }),
    ).toBe('This action needs an elevated session')
  })

  test('resolves a dynamic title by aria-labelledby', async ({ page }) => {
    await monta(
      page,
      `<div role="dialog" aria-labelledby="t-sheet">
         <h2>Session details</h2>
         <h2 id="t-sheet">acme-platform governed session</h2>
         <div role="tablist">
           <button role="tab" aria-selected="true">Live</button>
           <button role="tab" aria-selected="false">Governance</button>
         </div>
       </div>`,
    )
    const objetivo = await encabezadoDelDialogoAbierto(page)
    expect(
      await esperarEncabezado(page, {
        id: 'video-07-live',
        ruta: '/agentops (sheet)',
        objetivo,
      }),
    ).toBe('acme-platform governed session')

    // The marker vouches for the tab that the title does not tell apart.
    await exigirMarcadores('video-07-live', [
      page
        .getByRole('dialog')
        .getByRole('tab', { name: 'Live', selected: true }),
    ])
  })

  test('rejects two open dialogs instead of picking one', async ({ page }) => {
    await monta(
      page,
      `<div role="dialog" aria-labelledby="a"><h2 id="a">Uno</h2></div>
       <div role="dialog" aria-labelledby="b"><h2 id="b">Dos</h2></div>`,
    )
    await expect(encabezadoDelDialogoAbierto(page)).rejects.toThrow(
      /strict mode violation/,
    )
  })
})

test.describe('capture target — the instant of the photo', () => {
  test('acepta una pantalla quieta', async ({ page }) => {
    await monta(page, '<main><h1>Identity &amp; NHI</h1><table></table></main>')
    await exigirInstanteLimpio(page, 'identity', { version: VERSION })
  })

  test('rechaza el error boundary posterior a la carga', async ({ page }) => {
    await monta(
      page,
      '<main><h1>Identity &amp; NHI</h1><p>This view crashed</p></main>',
    )
    await expect(
      exigirInstanteLimpio(page, 'identity', { version: VERSION }),
    ).rejects.toThrow(/error boundary/)
  })

  test('accepts a neutral server path such as a folder the product suggests', async ({
    page,
  }) => {
    await monta(page, '<main><h1>Workspace</h1><p>/srv/reference</p></main>')
    await exigirInstanteLimpio(page, 'workspace', { version: VERSION })
  })

  test("accepts the product's own backup mountpoint", async ({ page }) => {
    for (const texto of [
      'Mount it at /mnt/olivares-backups/&lt;filesystem UUID&gt;.',
      'Mounted at /mnt/olivares-backups/0b6f6d2e-7c1a-4f3e-9d55-2f1c8e0a9b13',
      'The mountpoint is /mnt/olivares-backups',
    ]) {
      await monta(page, `<main><h1>Backups</h1><p>${texto}</p></main>`)
      await exigirInstanteLimpio(page, 'backups', { version: VERSION })
    }
  })

  test('refuses a mount that only resembles the backup mountpoint or leaves it', async ({
    page,
  }) => {
    for (const ruta of [
      '/media/olivares-backups',
      '/media/olivares-backups/x',
      '/mnt/olivares-backups.old/x',
      '/mnt/olivares-backups-2/x',
      '/mnt/olivares-backupsx',
      '/mnt/olivares-backups/../data/x',
      '/mnt/olivares-backups/..',
    ]) {
      await monta(
        page,
        `<main><h1>Backups</h1><p>Mounted at ${ruta}</p></main>`,
      )
      await expect(
        exigirInstanteLimpio(page, 'backups', { version: VERSION }),
      ).rejects.toThrow(/path of the capture host/)
    }
  })

  test('refuses the name of a disk of the capture host however it is spelled', async ({
    page,
  }) => {
    // Built at run time, so this exported file does not spell the name either.
    const disk = ['external', 'disk'].join('')
    for (const ruta of [
      `/srv/${disk}/x`,
      `/var/lib/${disk}/x`,
      `${disk}/x`,
      `~/${disk}/x`,
      `%2Fmnt%2F${disk}%2Fx`,
      `C:\\${disk}\\x`,
      `/mnt/olivares-backups/../${disk}/x`,
      `/srv/${disk.toUpperCase()}/x`,
    ]) {
      await monta(page, `<main><h1>Workspace</h1><p>Folder: ${ruta}</p></main>`)
      await expect(
        exigirInstanteLimpio(page, 'workspace', { version: VERSION }),
      ).rejects.toThrow(
        /path of the capture host|names a disk of the capture host/,
      )
    }
    // Its parts apart, or in another order, are not the name.
    await monta(
      page,
      '<main><h1>Workspace</h1><p>/srv/external/disk and /srv/disk-external</p></main>',
    )
    await exigirInstanteLimpio(page, 'workspace', { version: VERSION })
  })

  test('rejects a path of the capture host, in the page or in a dialog', async ({
    page,
  }) => {
    for (const ruta of [
      '/mnt/data/tmp.X',
      '/media/usb/tmp.X',
      '/workspace/scratch/tmp.X',
      '/home/someone/.config',
      '/Users/someone/Library',
      '/root/.config',
    ]) {
      await monta(
        page,
        `<main><h1>Workspace</h1></main><div role="dialog"><p>${ruta}</p></div>`,
      )
      await expect(
        exigirInstanteLimpio(page, 'workspace', { version: VERSION }),
      ).rejects.toThrow(/path of the capture host/)
    }
  })

  test('rejects a host path that sits in a field value or is split across elements', async ({
    page,
  }) => {
    await monta(
      page,
      '<main><h1>Workspace</h1><input value="/workspace/x" /></main>',
    )
    await expect(
      exigirInstanteLimpio(page, 'workspace', { version: VERSION }),
    ).rejects.toThrow(/path of the capture host/)
    await monta(
      page,
      '<main><h1>Workspace</h1><div style="display:flex"><span>/home</span><span>/someone</span></div></main>',
    )
    await expect(
      exigirInstanteLimpio(page, 'workspace', { version: VERSION }),
    ).rejects.toThrow(/path of the capture host/)
  })

  test('rejects a visible loading indicator', async ({ page }) => {
    await monta(
      page,
      '<main><h1>Identity &amp; NHI</h1>' +
        '<div role="progressbar" style="width:40px;height:8px"></div></main>',
    )
    await expect(
      exigirInstanteLimpio(page, 'identity', { version: VERSION }),
    ).rejects.toThrow(/loading indicator/)
  })

  test('a bar that states its value is content', async ({ page }) => {
    await monta(
      page,
      '<main><h1>Budgets</h1><div role="progressbar" aria-valuenow="42" aria-valuemin="0" ' +
        'aria-valuemax="100" style="width:40px;height:8px"></div></main>',
    )
    await exigirInstanteLimpio(page, 'budgets', { version: VERSION })
  })
})

// A published capture outlives the release that took it, and it must not read as a defect of the
// product: no build number, no live counts, no date, no name that only the harness knows, no page
// that is nothing but an empty state.
test.describe('capture target — a capture that outlives its release', () => {
  const TOPBAR = `
    <header><span class="font-mono">${VERSION}</span>
      <a href="/sessions">Sessions <span data-slot="count-badge">56</span></a></header>`

  test('hides the version mark and the shell counts, and keeps the counts a page owns', async ({
    page,
  }) => {
    await monta(
      page,
      `${TOPBAR}<main><h1>Work</h1><span data-slot="count-badge">3</span>
        <p class="font-mono">${VERSION}%</p></main>`,
    )
    await ocultarMarcasDeRelease(page, VERSION)
    const visible = await page.evaluate(() => document.body.innerText)
    expect(visible).not.toMatch(/\b56\b/)
    expect(visible).not.toMatch(/^0\.1$/m)
    expect(visible).toContain('3')
    expect(visible).toContain('0.1%')
    await exigirInstanteLimpio(page, 'work', { version: VERSION })
  })

  test('hides the separator that stood before the version, so no dangling dot is left', async ({
    page,
  }) => {
    await monta(
      page,
      `<main><h1>Sign in</h1></main>
       <p><span class="font-mono">localhost:8466</span><span aria-hidden="true"> · </span><span class="font-mono">${VERSION}</span></p>`,
    )
    await ocultarMarcasDeRelease(page, VERSION)
    const visible = await page.evaluate(() => document.body.innerText)
    expect(visible).toContain('localhost:8466')
    expect(visible).not.toContain('·')
    expect(visible).not.toContain(VERSION)
  })

  test('rejects a build number that is still on screen', async ({ page }) => {
    await monta(page, `${TOPBAR}<main><h1>Work</h1></main>`)
    await expect(
      exigirInstanteLimpio(page, 'work', { version: VERSION }),
    ).rejects.toThrow(/release number/)
  })

  test('rejects a date that dates the image, in text or in a chart label', async ({
    page,
  }) => {
    for (const fecha of [
      'Oct 12, 2026, 10:17',
      'Aug 20',
      '2026-10-12',
      '10/12/2026',
      'decided 2026-10-12T11:54:25.153000000Z',
      '12 Oct 2026',
      '12th October',
      'October 2026',
      '2026/10/12',
      '12.10.2026',
      'Oct\u00a012',
    ]) {
      await monta(page, `<main><h1>Security</h1><p>${fecha}</p></main>`)
      await expect(
        exigirInstanteLimpio(page, 'security', { version: VERSION }),
      ).rejects.toThrow(/dates the image/)
    }
    await monta(
      page,
      '<main><h1>Spend</h1><svg width="80" height="20"><text x="0" y="12">Sep 19</text></svg></main>',
    )
    await expect(
      exigirInstanteLimpio(page, 'spend', { version: VERSION }),
    ).rejects.toThrow(/dates the image/)
  })

  test('accepts relative times, percentages and prose that only looks like a date', async ({
    page,
  }) => {
    await monta(
      page,
      '<main><h1>Health</h1><p>2 minutes ago · 99.9% · 40 ms · you may 5 times retry · 127.0.0.1:8466 · 2.4.0 · 1.11.0 · 3/4/10 · $0.1 · 10.1 · demo-estate</p></main>',
    )
    await exigirInstanteLimpio(page, 'health', { version: VERSION })
  })

  test('rejects a name that only the harness or the seeder knows', async ({
    page,
  }) => {
    for (const nombre of [
      'docs-capture-k3-editor-826f57b35c3a@olivares.local',
      'demo-vol-guardian-rules-00',
      'demo-capture-decision-001',
      'Claude Code · tmp.gp5WaB9x',
    ]) {
      await monta(page, `<main><h1>Identity</h1><p>${nombre}</p></main>`)
      await expect(
        exigirInstanteLimpio(page, 'identity', { version: VERSION }),
      ).rejects.toThrow(/only the capture harness knows/)
    }
  })

  test('rejects a page that is only an empty state and accepts one beside data', async ({
    page,
  }) => {
    await monta(
      page,
      '<main><h1>Budgets</h1><div data-slot="empty-state">No budgets yet</div></main>',
    )
    await expect(
      exigirInstanteLimpio(page, 'stored-budgets', { version: VERSION }),
    ).rejects.toThrow(/empty state/)
    await monta(
      page,
      `<main><h1>Kill switch</h1>
        <table><tbody><tr><td>rule</td></tr></tbody></table>
        <div data-slot="empty-state">No stops recorded</div></main>`,
    )
    await exigirInstanteLimpio(page, 'killswitch', { version: VERSION })
  })

  test('refuses an uppercase date, which text-transform shows but the DOM does not spell', async ({
    page,
  }) => {
    await monta(
      page,
      '<main><h1>Audit</h1><p style="text-transform:uppercase">oct 12</p></main>',
    )
    await expect(
      exigirInstanteLimpio(page, 'audit', { version: VERSION }),
    ).rejects.toThrow(/dates the image/)
  })

  test('refuses a date, a harness name or a version that sits in a field value', async ({
    page,
  }) => {
    for (const valor of [
      'Oct 12, 2026',
      'docs-capture-k3-editor-1@olivares.local',
      'V0.1',
    ]) {
      await monta(
        page,
        `<main><h1>Settings</h1><input value="${valor}" /></main>`,
      )
      await expect(
        exigirInstanteLimpio(page, 'settings', { version: VERSION }),
      ).rejects.toThrow(
        /dates the image|only the capture harness knows|release number/,
      )
    }
  })

  test('refuses the release number however it is written', async ({ page }) => {
    for (const texto of ['Released in 0.1.', 'V0.1', 'olivares v0.1 (linux)']) {
      await monta(page, `<main><h1>About</h1><p>${texto}</p></main>`)
      await expect(
        exigirInstanteLimpio(page, 'about', { version: VERSION }),
      ).rejects.toThrow(/release number/)
    }
  })

  test('refuses a harness name written in capitals or in plural, and the random demo folder', async ({
    page,
  }) => {
    for (const nombre of [
      'docs-captures-k3-editor',
      'DOCS-CAPTURE-K3-EDITOR',
      '/tmp/demo-aB3dE9/acme-platform',
    ]) {
      await monta(page, `<main><h1>Identity</h1><p>${nombre}</p></main>`)
      await expect(
        exigirInstanteLimpio(page, 'identity', { version: VERSION }),
      ).rejects.toThrow(/only the capture harness knows/)
    }
  })

  test('does not count the rows of a hidden table as data', async ({
    page,
  }) => {
    await monta(
      page,
      `<main><h1>Budgets</h1><div data-slot="empty-state">No budgets yet</div>
        <table style="display:none"><tbody><tr><td>hidden row</td></tr></tbody></table></main>`,
    )
    await expect(
      exigirInstanteLimpio(page, 'stored-budgets', { version: VERSION }),
    ).rejects.toThrow(/empty state/)
  })
})

// What the 0.1 console got wrong on the surfaces that show sessions: an assistant reply left as
// raw markdown, bookkeeping rows in the conversation, and a Now page that lists more sessions as Working than
// its own tile counts as working. Other views keep the checks they had.
test.describe('capture target — session surfaces', () => {
  const VISTAS = [...VISTAS_DE_SESION]
  // The tile counts the live sessions (working, idle, gone silent) and captions the idle and silent ones.
  // Overview's strip: the sessions running, then today's cost; absent when nothing is said.
  const STRIP = (running: number) =>
    `<nav>${running} working · $6.84 today</nav>`
  const FILA = (estado: string) =>
    `<li data-testid="home-recent-row"><span>${estado}</span> <span>dependency upgrade scan</span></li>`

  test('accepts a conversation with a rendered reply, a glob, a masked value and relative times', async ({
    page,
  }) => {
    await monta(
      page,
      '<main><h1>Session</h1><p>Identify the clients first.</p><p>src/**/test/**</p><p>key **** ****</p><p>Decision 3 of 5</p><p>4 minutes ago</p></main>',
    )
    await exigirInstanteLimpio(page, 'sessions', { version: VERSION })
  })

  test('rejects an assistant reply that shows raw markdown, on every session view', async ({
    page,
  }) => {
    for (const id of VISTAS) {
      for (const crudo of [
        '- **Identify clients:** list them',
        '- **Identify',
        'Use **bold** carefully',
        '```go\nfunc main() {}\n```',
      ]) {
        await monta(
          page,
          `<main><h1>Session</h1><pre style="white-space:pre-wrap">${crudo}</pre></main>`,
        )
        await expect(
          exigirInstanteLimpio(page, id, { version: VERSION }),
          `${id} accepted raw markdown: ${crudo}`,
        ).rejects.toThrow(/raw markdown/)
      }
    }
  })

  test('rejects the rows the console never paints: thinking tokens and a raw rate-limit report', async ({
    page,
  }) => {
    for (const fila of [
      'thinking tokens',
      'Thinking tokens',
      'allowed · five hour',
      'allowed · seven day',
      'allowed · seven day opus · 42%',
      'allowed warning · seven day · 93%',
      'allowed · five hour · 95%',
      'rejected · seven day',
      'allowed · overage',
    ]) {
      await monta(page, `<main><h1>Session</h1><p>${fila}</p></main>`)
      await expect(
        exigirInstanteLimpio(page, 'sessions', { version: VERSION }),
        `accepted the internal row: ${fila}`,
      ).rejects.toThrow(/internal row/)
    }
  })

  test('accepts the sentence of a limit that stopped the turn', async ({
    page,
  }) => {
    for (const fila of [
      'Claude Code reached its weekly limit (93% used); it resets Mon 03:00',
      'Claude Code reached its 5-hour limit',
    ]) {
      await monta(page, `<main><h1>Session</h1><p>${fila}</p></main>`)
      await exigirInstanteLimpio(page, 'sessions', { version: VERSION })
    }
  })

  test('rejects a session row that names no session', async ({ page }) => {
    await monta(
      page,
      '<main><h1>Sessions</h1><ul><li>Working · Untitled session</li></ul></main>',
    )
    await expect(
      exigirInstanteLimpio(page, 'agentops', { version: VERSION }),
    ).rejects.toThrow(/untitled session/)
  })

  test('does not apply the conversation rules to the recording replay or the workspace sheet', async ({
    page,
  }) => {
    for (const id of ['session-viewer', 'video-10-workspace-browser']) {
      await monta(
        page,
        '<main><h1>Replay</h1><pre>```\n- **ls**\n```</pre></main>',
      )
      await exigirInstanteLimpio(page, id, { version: VERSION })
    }
  })

  test('rejects an Overview page that lists more rows Working than sessions running', async ({
    page,
  }) => {
    // Three running; five Working rows is the page.
    await monta(
      page,
      `<main><h1>Overview</h1>${STRIP(3)}<ul>${FILA('Working').repeat(5)}</ul></main>`,
    )
    await expect(
      exigirInstanteLimpio(page, 'home', { version: VERSION }),
    ).rejects.toThrow(
      /5 rows read Working beside a strip that counts 3 sessions running/,
    )
  })

  test('accepts an Overview page whose rows agree with its strip', async ({
    page,
  }) => {
    await monta(
      page,
      `<main><h1>Overview</h1>${STRIP(5)}<ul>${FILA('Working').repeat(3)}${FILA('Idle').repeat(2)}</ul></main>`,
    )
    await exigirInstanteLimpio(page, 'home', { version: VERSION })
    // More sessions run than the list can hold.
    await monta(
      page,
      `<main><h1>Overview</h1>${STRIP(8)}<ul>${FILA('Working').repeat(5)}</ul></main>`,
    )
    await exigirInstanteLimpio(page, 'home', { version: VERSION })
    // A quiet installation has no strip and no row.
    await monta(page, '<main><h1>Overview</h1><ul></ul></main>')
    await exigirInstanteLimpio(page, 'home', { version: VERSION })
  })

  test('refuses an Overview page whose strip counts sessions running but lists none', async ({
    page,
  }) => {
    await monta(page, `<main><h1>Overview</h1>${STRIP(3)}<ul></ul></main>`)
    await expect(
      exigirInstanteLimpio(page, 'home', { version: VERSION }),
    ).rejects.toThrow(/no row is on the page/)
  })

  test('names only cells that exist in the capture spec', async () => {
    const spec = fs.readFileSync('e2e/docs-captures.spec.ts', 'utf8')
    for (const id of VISTAS) {
      expect(spec, `no capture cell has the id ${id}`).toMatch(
        new RegExp(`(^|[^_A-Za-z])id: '${id}',`),
      )
    }
  })

  test('leaves every other view alone: the same text is fine outside the session surfaces', async ({
    page,
  }) => {
    await monta(
      page,
      '<main><h1>Cost breakdown</h1><div data-slot="empty-state"></div><table><tbody><tr><td>Thinking tokens</td></tr></tbody></table></main>',
    )
    await exigirInstanteLimpio(page, 'stored-budgets', { version: VERSION })
  })
})

test.describe('capture target — a screen that looks broken or unfinished', () => {
  const clean = (page: import('@playwright/test').Page, id: string) =>
    exigirPantallaTerminada(page, id)

  test('rejects an error banner and a feature the build does not serve', async ({
    page,
  }) => {
    const cases: [string, RegExp][] = [
      ['<div role="alert">Could not load the sessions</div>', /error/],
      ['<div data-slot="module-not-enabled">Module off</div>', /not serve/],
      ['<div data-slot="not-in-edition">Business feature</div>', /not serve/],
      [
        '<div data-slot="capability-unavailable">Unavailable</div>',
        /not serve/,
      ],
      ['<div role="status">Something went wrong</div>', /error/],
      // V5: a refused page names the page and the role.
      [
        '<div role="status"><p>Sessions is not in your role</p><p>Your current role is Editor. Your access does not allow you to open Sessions.</p></div>',
        /error/,
      ],
    ]
    for (const [html, message] of cases) {
      await monta(
        page,
        `<main><h1>Sessions</h1><table><tbody><tr><td>row</td></tr></tbody></table>${html}</main>`,
      )
      await expect(clean(page, 'sessions')).rejects.toThrow(message)
    }
  })

  test('the emergency-stop capture requires its live banner and rejects a separate error', async ({
    page,
  }) => {
    const banner =
      '<div role="alert"><h2>6 agent stops active</h2><p>The stopped agents cannot act: their tool calls, MCP calls and other actions are refused.</p></div>'
    const check = () =>
      exigirPantallaTerminada(page, 'killswitch', {
        aviso: activeAgentStopBanner,
      })
    await monta(page, `<main>${banner}</main>`)
    await check()
    // Security names the switch before the count.
    await monta(
      page,
      `<main>${banner.replace('<h2>6 agent', '<span>Kill switch</span><h2>1 agent')}</main>`,
    )
    await check()
    await monta(
      page,
      `<main>${banner}<div role="alert">Could not read the stops</div></main>`,
    )
    await expect(check()).rejects.toThrow(/Could not read the stops/)
    await monta(page, '<main><h2>Nothing is stopped</h2></main>')
    await expect(check()).rejects.toThrow(/not on the page/)
  })

  test('accepts the alert a view declares it exists to show, requires it, and refuses any other', async ({
    page,
  }) => {
    const aviso = /Someone else changed this item/
    await monta(
      page,
      '<main><h1>Work</h1><div role="alert">Someone else changed this item</div></main>',
    )
    await expect(exigirPantallaTerminada(page, 'work')).rejects.toThrow(
      /shows an error/,
    )
    await exigirPantallaTerminada(page, 'work-apply-refused', { aviso })
    await monta(page, '<main><h1>Work</h1><p>Plan: clean</p></main>')
    await expect(
      exigirPantallaTerminada(page, 'work-apply-refused', { aviso }),
    ).rejects.toThrow(/state its id names was not reached/)
    await monta(
      page,
      '<main><h1>Work</h1><div role="alert">Someone else changed this item</div><div role="alert">Upstream unavailable</div></main>',
    )
    await expect(
      exigirPantallaTerminada(page, 'work-apply-refused', { aviso }),
    ).rejects.toThrow(/Upstream unavailable/)
  })

  test('accepts an empty or hidden live region and an ordinary status line', async ({
    page,
  }) => {
    await monta(
      page,
      `<main><h1>Sessions</h1><div role="alert"></div><div role="alert" hidden>Hidden failure</div>
        <div role="status">3 sessions running</div>
        <div data-slot="module-not-enabled" style="display:none">Module off</div></main>`,
    )
    await clean(page, 'sessions')
  })

  test('rejects raw markdown, in the page or in a field', async ({ page }) => {
    const raw = [
      '<p>This is **bold** text</p>',
      '<p>Run ```npm test``` first</p>',
      '<p>## Heading</p>',
      '<p>See [the guide](https://example.com/guide)</p>',
      '<p>Set the `model` option</p>',
      '<p>- first item<br>- second item</p>',
      '<input value="**bold**">',
    ]
    for (const html of raw) {
      await monta(page, `<main><h1>Template</h1>${html}</main>`)
      await expect(clean(page, 'templates')).rejects.toThrow(/markdown/)
    }
  })

  test('accepts a glob and a masked value, which the session checks accept too', async ({
    page,
  }) => {
    await monta(
      page,
      `<main><h1>Session</h1><p>src/**/test/**</p><p>**/node_modules and **/dist</p>
        <p>key **** ****</p></main>`,
    )
    await clean(page, 'sessions')
    // The guards are not a blanket pass: a real bold span on the same page is still refused.
    await monta(
      page,
      `<main><h1>Session</h1><p>src/**/test/**</p><p>a **bold** reply</p></main>`,
    )
    await expect(clean(page, 'sessions')).rejects.toThrow(/markdown/)
  })

  test('rejects a placeholder that leaked into the text', async ({ page }) => {
    const leaked = [
      '<p>Cost: undefined</p>',
      '<p>Tokens: NaN</p>',
      '<p>Owner: [object Object]</p>',
      '<p>Hello {{name}}</p>',
      '<p>TODO write the description</p>',
      '<p>Lorem ipsum dolor sit amet</p>',
    ]
    for (const html of leaked) {
      await monta(page, `<main><h1>Models</h1>${html}</main>`)
      await expect(clean(page, 'models')).rejects.toThrow(/placeholder/)
    }
  })

  test('accepts prose, arithmetic, a Todo column and a heading number', async ({
    page,
  }) => {
    await monta(
      page,
      `<main><h1>Work</h1>
        <p>2 * 3 requests per second, about 12 tokens</p>
        <p>Issue #12 is fixed. Review the plan at 3 p.m.</p>
        <ul><li>Todo</li></ul>
        <p>A policy applies to every folder it names - none is skipped.</p>
        <p>Export it first: <code>export TOKEN=\${TOKEN}</code></p></main>`,
    )
    await clean(page, 'work')
  })
})

test.describe('capture target — a font for every character the page prints', () => {
  const FUENTE = '<style>body{font-family:system-ui,sans-serif}</style>'
  const ACCENTS = 'Español · Français · Русский · “quotes” — …' // language-data: glyph coverage

  test('rejects a character that no installed font draws, and accepts accents and Cyrillic', async ({
    page,
  }) => {
    await monta(
      page,
      `${FUENTE}<main><h1>Settings</h1><p>${ACCENTS}</p></main>`,
    )
    await exigirInstanteLimpio(page, 'settings', { version: VERSION })
    // U+10FFFD is in no font: the same box stands in for every character a host cannot draw.
    await monta(
      page,
      `${FUENTE}<main><h1>Settings</h1><p>Language: \u{10FFFD}\u{10FFFD}</p></main>`,
    )
    await expect(
      exigirInstanteLimpio(page, 'settings', { version: VERSION }),
    ).rejects.toThrow(/no installed font/)
  })
})

test.describe('capture target — the dates a capture would carry', () => {
  const clean = (page: import('@playwright/test').Page, id: string) =>
    exigirInstanteLimpio(page, id, { version: VERSION })

  test('masks a date in a cell, with its year and time, and the shot passes', async ({
    page,
  }) => {
    await monta(
      page,
      `<main><h1>Profiles</h1><table><tbody><tr><td>claude-platform</td>
        <td>Oct 12, 2026, 3:15 PM</td><td>2026-10-12T11:54:25Z</td><td>12 Oct 2026</td></tr></tbody></table></main>`,
    )
    await expect(clean(page, 'profiles')).rejects.toThrow(/date/)
    expect(await ocultarFechas(page)).toBe(3)
    await clean(page, 'profiles')
    const text = await page.locator('main').innerText()
    expect(text).toContain('claude-platform')
    expect(text).not.toMatch(/Oct|2026|PM|T11/)
  })

  test('masks the clock time of a read ("Last updated: 3:15:42 PM") and leaves durations and times in prose', async ({
    page,
  }) => {
    await monta(
      page,
      `<main><h1>Status</h1><p>Last updated: 3:15:42\u202fPM</p>
        <p>Took 1:30:00, ran at 12:05 a.m. and again at 9:07 AM.</p></main>`,
    )
    await expect(clean(page, 'status-page')).rejects.toThrow(/clock time/)
    expect(await ocultarFechas(page)).toBe(3)
    await clean(page, 'status-page')
    const text = await page.locator('main').innerText()
    expect(text).toContain('Last updated:')
    expect(text).toContain('Took 1:30:00')
    expect(text).not.toMatch(/3:15|a\.m\.|9:07|PM|AM/)
  })

  test('masks the release number inside a sentence and keeps "$0.1" and "10.1"', async ({
    page,
  }) => {
    await monta(
      page,
      `<main><h1>Supply chain</h1><p>release-stamped ${VERSION} (self-declared); V${VERSION} and v${VERSION}.</p>
        <p>$${VERSION} and 1${VERSION} and ${VERSION}.2</p></main>`,
    )
    await expect(clean(page, 'attestation')).rejects.toThrow(/release number/)
    expect(await ocultarFechas(page, { version: VERSION })).toBe(3)
    await clean(page, 'attestation')
    const text = await page.locator('main').innerText()
    expect(text).toContain('release-stamped')
    expect(text).toContain(`$${VERSION} and 1${VERSION} and ${VERSION}.2`)
  })

  test('keeps the width of what it masks and draws it as a bar, not as a hole', async ({
    page,
  }) => {
    await monta(
      page,
      '<main><h1>Audit</h1><p><span id="d">Oct 12, 2026</span></p></main>',
    )
    const before = (await page.locator('#d').boundingBox())!.width
    await ocultarFechas(page)
    const after = (await page.locator('#d').boundingBox())!.width
    expect(Math.abs(after - before)).toBeLessThan(1)
    const bar = await page
      .locator('[data-capture-mask]')
      .first()
      .evaluate((el) => getComputedStyle(el).backgroundColor)
    expect(bar).not.toBe('rgba(0, 0, 0, 0)')
  })

  test('masks a date of a chart label and leaves prose that only looks like one', async ({
    page,
  }) => {
    await monta(
      page,
      `<main><h1>Spend</h1><svg width="200" height="40"><text x="0" y="20">Oct 12</text></svg>
        <p>It may 5 times fail; 3/4/10 of the runs, version 2.4.0, 127.0.0.1, 2 minutes ago.</p></main>`,
    )
    expect(await ocultarFechas(page)).toBe(1)
    await clean(page, 'spend')
    expect(await page.locator('main').innerText()).toContain(
      'It may 5 times fail',
    )
  })

  test('takes the words that only introduce a date with it, and hides a chart label whole', async ({
    page,
  }) => {
    await monta(
      page,
      `<main><h1>Audit</h1><p id="s">Attested through entry 793 by the checkpoint of Oct 12, 2026, 3:15 PM</p>
        <figure><div><span id="axis">Oct 11, 4 PM</span><span>Now</span></div></figure></main>`,
    )
    expect(await ocultarFechas(page)).toBe(2)
    await clean(page, 'audit')
    expect((await page.locator('#s').innerText()).trim()).toBe(
      'Attested through entry 793',
    )
    await expect(page.locator('#axis')).toBeHidden()
    await restaurarFechas(page)
    await expect(page.locator('#s')).toContainText('checkpoint of Oct 12, 2026')
    await expect(page.locator('#axis')).toBeVisible()
  })

  test('keeps the days of a chart axis, and takes the date of the last day with its comma', async ({
    page,
  }) => {
    await monta(
      page,
      `<style>*{transition-duration:.01ms!important}</style>
        <main><h1>Spend</h1><p id="last">Last day, Dec 28</p>
        <svg width="300" height="40"><text x="0" y="20"><tspan>Dec 3</tspan></text><text x="90" y="20"><tspan>Dec 5</tspan></text>
        <text x="180" y="20"><tspan>Dec 7</tspan></text></svg></main>`,
    )
    expect(await ocultarFechas(page)).toBe(1)
    await clean(page, 'spend')
    expect((await page.locator('#last').innerText()).trim()).toBe('Last day')
    for (const day of ['Dec 3', 'Dec 5', 'Dec 7'])
      await expect(page.getByText(day)).toBeVisible()
  })

  test('takes the date of the next refresh with the words before it', async ({
    page,
  }) => {
    await monta(
      page,
      '<main><p id="next">Renews automatically; next refresh 12/29/2026.</p></main>',
    )
    expect(await ocultarFechas(page)).toBe(1)
    expect((await page.locator('#next').innerText()).trim()).toBe(
      'Renews automatically.',
    )
  })

  test('refuses a chart axis that names the year', async ({ page }) => {
    await monta(
      page,
      `<main><h1>Spend</h1><svg width="300" height="40"><text y="20">Dec 3</text><text x="90" y="20">Dec 5</text>
        <text x="180" y="20">Dec 7</text><title>Dec 7, 2026</title></svg><input value="Dec 7, 2026"></main>`,
    )
    await ocultarFechas(page)
    await expect(clean(page, 'spend')).rejects.toThrow(/date/)
  })

  test('is idempotent and reports nothing to mask on a clean page', async ({
    page,
  }) => {
    await monta(page, '<main><h1>Work</h1><p>Updated Oct 12</p></main>')
    expect(await ocultarFechas(page)).toBe(1)
    expect(await ocultarFechas(page)).toBe(0)
    await monta(page, '<main><h1>Work</h1><p>Nothing dated here</p></main>')
    expect(await ocultarFechas(page)).toBe(0)
  })

  test('cannot reach a value in a field, so the shot is still refused', async ({
    page,
  }) => {
    await monta(
      page,
      '<main><h1>Settings</h1><input value="Oct 12, 2026"></main>',
    )
    await ocultarFechas(page)
    await expect(clean(page, 'settings')).rejects.toThrow(/date/)
  })

  test('refuses markdown whose payload is a date, because the content check runs before the mask', async ({
    page,
  }) => {
    await monta(page, '<main><h1>Audit</h1><p>`2026-10-12`</p></main>')
    await expect(exigirPantallaTerminada(page, 'audit')).rejects.toThrow(
      /markdown/,
    )
  })

  test('gives the page its own text nodes back after the shot', async ({
    page,
  }) => {
    await monta(
      page,
      '<main><h1>Audit</h1><p id="p">Created <b>Oct 12, 2026</b> by Morgan</p><svg><text id="t">Oct 12</text></svg></main>',
    )
    await page.evaluate(() => {
      ;(window as unknown as { __keep: Node | null }).__keep =
        document.querySelector('#p b')!.firstChild
    })
    expect(await ocultarFechas(page)).toBe(2)
    expect(
      await page
        .locator('#t')
        .evaluate((el) => (el as unknown as SVGElement).style.visibility),
    ).toBe('hidden')
    await restaurarFechas(page)
    const restored = await page.evaluate(
      () =>
        document.querySelector('#p b')!.firstChild ===
        (window as unknown as { __keep: Node | null }).__keep,
    )
    expect(restored).toBe(true)
    expect(await page.locator('#p').innerText()).toBe(
      'Created Oct 12, 2026 by Morgan',
    )
    expect(await page.locator('[data-capture-mask]').count()).toBe(0)
    expect(
      await page
        .locator('#t')
        .evaluate((el) => (el as unknown as SVGElement).style.visibility),
    ).toBe('')
    // and a second masking after the restore works again
    expect(await ocultarFechas(page)).toBe(2)
  })

  test('counts only what appeared since the last mask', async ({ page }) => {
    await monta(
      page,
      '<main><h1>Audit</h1><p>Created Oct 12, 2026</p><svg><text>Oct 12</text></svg></main>',
    )
    expect(await ocultarFechas(page)).toBe(2)
    expect(await ocultarFechas(page)).toBe(0)
    await page.evaluate(() =>
      document.querySelector('main')!.append('Updated Oct 13, 2026'),
    )
    expect(await ocultarFechas(page)).toBe(1)
  })

  test('masks again a chart label the page draws again after the mask', async ({
    page,
  }) => {
    // The page answers the first mask with a new label, the way a chart does when its read lands.
    const redraws = `<main><h1>Audit</h1><svg><text id="t">Oct 12</text></svg></main>
      <script>
        const label = document.querySelector('#t')
        const fresh = label.cloneNode(true)
        new MutationObserver((_, observer) => {
          observer.disconnect()
          label.replaceWith(fresh)
        }).observe(label, { attributes: true })
      </script>`
    await monta(page, redraws)
    await ocultarFechas(page, { version: VERSION })
    await expect(
      exigirInstanteLimpio(page, 'audit', { version: VERSION }),
    ).rejects.toThrow(/dates the image/)

    await monta(page, redraws)
    await ocultarYExigirInstante(page, 'audit', { version: VERSION })
    await expect(page.locator('#t')).toHaveCSS('visibility', 'hidden')
  })

  test('keeps the days of a chart axis the page draws again after the mask', async ({
    page,
  }) => {
    await monta(
      page,
      `<main><h1>Spend</h1><svg><text id="t">Nov 29</text><text>Dec 1</text><text>Dec 3</text></svg></main>
      <script>
        const label = document.querySelector('#t')
        const fresh = label.cloneNode(true)
        new MutationObserver((_, observer) => {
          observer.disconnect()
          label.replaceWith(fresh)
        }).observe(label, { attributes: true })
      </script>`,
    )
    await ocultarYExigirInstante(page, 'finops', { version: VERSION })
    await expect(page.locator('#t')).toHaveCSS('visibility', 'visible')
  })

  test('still refuses a date the mask does not reach', async ({ page }) => {
    await monta(page, '<main><h1>Audit</h1><input value="Oct 12, 2026"></main>')
    await expect(
      ocultarYExigirInstante(page, 'audit', { version: VERSION }),
    ).rejects.toThrow(/dates the image/)
  })
})

test.describe('capture target — the lower edge', () => {
  test('leaves out the line and the control the edge cuts, and puts them back', async ({
    page,
  }) => {
    await monta(
      page,
      `<main><h1>Tools</h1><div style="height:90px;overflow:auto;font:16px/20px sans-serif">
        <p id="whole" style="margin:0">One<br>Two<br>Three<br>Four<br>Five</p>
        </div><div style="height:50px;overflow:auto"><p style="margin:0;height:30px">Row</p><button id="b" style="height:36px">Test</button></div></main>`,
    )
    const clip = (id: string) =>
      page.locator(id).evaluate((el) => getComputedStyle(el).clipPath)
    // Four lines of 20 px fit in 90 px; the fifth is cut at its middle, and the button too.
    expect(await limpiarBordeInferior(page)).toBe(2)
    // From the fifth line's top, which the font's own height moves by a pixel.
    expect(await clip('#whole')).toMatch(/^inset\(0px 0px (19|20)px\)$/)
    expect(await clip('#b')).toBe('inset(100%)')
    await restaurarBordeInferior(page)
    expect(await clip('#whole')).toBe('none')
    expect(await clip('#b')).toBe('none')
  })

  test('leaves out the whole line of a row when the edge cuts its larger text or its link', async ({
    page,
  }) => {
    const row = (id: string) =>
      `<li style="display:flex;align-items:center;gap:8px;height:40px"><b id="${id}-who" style="font:20px/24px sans-serif">Noah</b>
        <a id="${id}-what" href="#" style="display:block;font:10px/24px sans-serif">Started</a>
        <span id="${id}-when" style="font:10px/12px sans-serif">2 minutes ago</span></li>`
    const linked = row('link').replace('20px/24px', '10px/12px')
    await monta(
      page,
      `<main><h1>Audit</h1><div style="height:68px;overflow:hidden"><ul style="margin:0;padding:0">${row('whole')}${row('cut')}</ul></div>
        <div style="height:88px;overflow:hidden"><ul style="margin:60px 0 0;padding:0">${linked}</ul></div></main>`,
    )
    const clip = (id: string) =>
      page.locator(id).evaluate((el) => getComputedStyle(el).clipPath)
    // The edge is at 68. In the second row, 40 to 80, the name and the link end below it and the smaller time above it.
    // In the row of its own, 60 to 100 with the edge at 88, only the link ends below.
    expect(await limpiarBordeInferior(page)).toBe(6)
    expect(await clip('#cut-who')).not.toBe('none')
    for (const id of [
      '#cut-what',
      '#cut-when',
      '#link-who',
      '#link-what',
      '#link-when',
    ])
      expect(await clip(id)).toBe('inset(100%)')
    expect(await clip('#whole-who')).toBe('none')
    expect(await clip('#whole-when')).toBe('none')
    await restaurarBordeInferior(page)
    expect(await clip('#cut-when')).toBe('none')
  })

  test('keeps the icon of a control whose name is only for a screen reader', async ({
    page,
  }) => {
    await monta(
      page,
      `<main><h1>Work</h1><div style="display:flex;align-items:center;height:32px"><button id="tab" style="display:flex;align-items:center;height:24px">
        <svg id="icon" width="16" height="16"></svg>
        <span style="position:absolute;width:1px;height:1px;margin:-1px;overflow:hidden;white-space:nowrap;font:12px/10px sans-serif">Changes</span>
        <b id="count" style="font:12px/16px sans-serif">2</b></button></div></main>`,
    )
    expect(await limpiarBordeInferior(page)).toBe(0)
  })

  test('leaves out a badge whose text is under the edge', async ({ page }) => {
    await monta(
      page,
      `<main><h1>Tools</h1><div style="height:60px;overflow:hidden;font:12px/16px sans-serif"><p style="margin:0;height:55px">Row</p>
        <span id="badge" style="display:inline-block;padding:8px;background:#dfd">Working</span></div></main>`,
    )
    expect(await limpiarBordeInferior(page)).toBe(1)
    expect(
      await page
        .locator('#badge')
        .evaluate((el) => getComputedStyle(el).clipPath),
    ).toBe('inset(100%)')
  })

  test('leaves out a card of which only the upper edge is left, and keeps one that shows its first line', async ({
    page,
  }) => {
    const card = (id: string, lines: number) =>
      `<section id="${id}" style="border:1px solid #ccc;border-radius:8px;padding:8px;box-sizing:border-box;height:200px">
        ${'<p style="margin:0">Line</p>'.repeat(lines)}</section>`
    await monta(
      page,
      `<main><h1>Work</h1><div style="height:50px;overflow:hidden;font:16px/20px sans-serif">${card('shown', 5)}</div>
        <div style="height:70px;overflow:hidden;font:16px/20px sans-serif"><p style="margin:0;height:50px">Row</p>${card('empty', 5)}</div></main>`,
    )
    const clip = (id: string) =>
      page.locator(id).evaluate((el) => getComputedStyle(el).clipPath)
    await limpiarBordeInferior(page)
    expect(await clip('#shown')).toBe('none')
    expect(await clip('#empty')).toBe('inset(100%)')
    await restaurarBordeInferior(page)
    expect(await clip('#empty')).toBe('none')
  })

  test('changes nothing where the page fits', async ({ page }) => {
    await monta(page, '<main><h1>Work</h1><p>All of it</p></main>')
    expect(await limpiarBordeInferior(page)).toBe(0)
  })
})

test('paid capture requires both a carrying binary and the effective license', () => {
  expect(servesPaidCapture('engineer', 'community', 'engineer')).toBe(false)
  expect(servesPaidCapture('engineer', 'enterprise', 'community')).toBe(false)
  expect(servesPaidCapture('engineer', 'enterprise')).toBe(false)
  expect(servesPaidCapture('engineer', 'enterprise', 'engineer')).toBe(true)
  expect(servesPaidCapture('business', 'enterprise', 'engineer')).toBe(false)
  expect(servesPaidCapture('business', 'enterprise', 'business')).toBe(true)
  expect(servesPaidCapture('engineer', 'enterprise', 'enterprise')).toBe(true)
})

test.describe('capture target — what a published image may show of people and forms', () => {
  const clean = (page: import('@playwright/test').Page, id: string) =>
    exigirInstanteLimpio(page, id, { version: VERSION })

  // Radix keeps a native select beside its listbox for forms, hidden from everyone. innerText still reads its
  // options, and an option holds the item's whole text: an account's usage line with when each window resets.
  test('a date inside the hidden native select of a listbox is not on screen, and the shot passes', async ({
    page,
  }) => {
    await monta(
      page,
      `<main><h1>Setup</h1><button role="combobox">Administrator's Claude account</button>
        <select aria-hidden="true" tabindex="-1" style="position:absolute;width:1px;height:1px;overflow:hidden;clip:rect(0,0,0,0)">
          <option value="a">Administrator's Claude account. Weekly resets Dec 4, 2026, 21:48</option>
        </select></main>`,
    )
    await clean(page, 'onboarding')
    // Read and put back: the select is still in the page, as the form needs it.
    expect(
      await page
        .locator('select')
        .evaluate((el) => (el as HTMLElement).style.display),
    ).toBe('')
  })

  test('a date in a select a person sees is still refused', async ({
    page,
  }) => {
    await monta(
      page,
      `<main><h1>Setup</h1><select><option>Resets Dec 4, 2026</option></select></main>`,
    )
    await expect(clean(page, 'onboarding')).rejects.toThrow(/date/)
  })

  test("masks the harness administrator's address and keeps the row; a Larkspur address stays", async ({
    page,
  }) => {
    await monta(
      page,
      `<main><h1>People</h1><table><tbody>
        <tr><td>Administrator<div>${HARNESS_ADMIN_EMAIL}</div></td><td>Owner</td></tr>
        <tr><td>Emma Carter<div>emma.carter@larkspur.example</div></td><td>Admin</td></tr>
      </tbody></table></main>`,
    )
    await expect(clean(page, 'identity')).rejects.toThrow(
      /outside the Larkspur cast/,
    )
    expect(await ocultarFechas(page)).toBe(1)
    await clean(page, 'identity')
    const text = await page.locator('main').innerText()
    expect(text).toContain('Administrator')
    expect(text).toContain('emma.carter@larkspur.example')
    expect(text).not.toContain(HARNESS_ADMIN_EMAIL)
  })

  test('refuses any other address, in the text or in a field, as the footage deny list does', async ({
    page,
  }) => {
    // The same rule as email-not-demo in scripts/footage/deny-list.txt, and its cases there (test_footage.py).
    const deny = fs.readFileSync('../scripts/footage/deny-list.txt', 'utf8')
    const rule = /^email-not-demo\s+(.+)$/m.exec(deny)?.[1]
    expect(rule, 'deny-list.txt has no email-not-demo rule').toBeTruthy()
    const footage = new RegExp(rule!, 'i')
    for (const other of [
      'someone@example.com',
      'seat@other.example',
      'x@larkspur.example.com',
      'x@notlarkspur.example',
      'you@example.com',
    ]) {
      expect(footage.test(other), other).toBe(true)
      for (const where of [`<p>${other}</p>`, `<input value="${other}" />`]) {
        await monta(page, `<main><h1>People</h1>${where}</main>`)
        await expect(clean(page, 'identity'), other).rejects.toThrow(
          /outside the Larkspur cast/,
        )
      }
    }
    for (const fine of [
      'emma.carter@larkspur.example',
      'daniel.brooks@mail.larkspur.example',
    ]) {
      expect(footage.test(fine), fine).toBe(false)
      await monta(page, `<main><h1>People</h1><p>${fine}</p></main>`)
      await clean(page, 'identity')
    }
  })
})
