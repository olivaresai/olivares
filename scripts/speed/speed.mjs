// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The browser walk of scripts/speed/speed.sh: it measures the speed rows and writes OUT/measures.json, the samples of
// every budgeted number (record('<measure>', value)), what could not be measured and why, and each step's host load.
// Usage (speed.sh runs it in the Playwright image, in the engine's network namespace):
//   SETUP_TOKEN= DOUBLE_URL= PROJECT= FIRST_BOOT_MS= node speed.mjs BASE OUT
// Real: Claude Code installed from the console, the engine, the console in Chromium. Stand-in (labelled): the model only,
// scripts/speed/model-double.py, scripted by the markers SPEED-REPLY, SPEED-APPROVE and SPEED-HOLD.
// Selectors and labels are the console's own (web/src and its en.json). A wait that runs out on the product records its
// limit as a lower bound (the row then fails by at least that); a step that cannot measure records why.
import https from 'node:https'
import fs from 'node:fs'
import { createRequire } from 'node:module'

const { chromium } = createRequire('/web/package.json')('@playwright/test')
const [BASE, OUT] = process.argv.slice(2)
const EMAIL = 'person@speed.invalid', PASS = 'speed-lab-password-1', PROJECT = process.env.PROJECT
const LOG = '/out/model-double.log', CTL = '/out/ctl', SNAPS = '/out/snaps'
fs.mkdirSync(OUT, { recursive: true })

// ---- measures.json: the samples per budgeted measure, the reasons for the ones missing, the steps and their load.
const measures = {}, missing = {}, steps = [], facts = {}
const record = (key, value, lowerBound = false) => {
  if (typeof value !== 'number' || !(value >= 0)) return
  ;(measures[key] ||= []).push(Math.round(value)); if (lowerBound) (facts.lower_bounds ||= []).push(`${key} >= ${Math.round(value)}`)
  save()
}
const save = () => fs.writeFileSync(`${OUT}/measures.json`, JSON.stringify({ measures, missing, steps, facts }, null, 1))
const load1 = () => { try { return +fs.readFileSync('/proc/loadavg', 'utf8').split(' ')[0] } catch { return null } }
const T0 = Date.now(); const sec = () => +((Date.now() - T0) / 1000).toFixed(1)

const browser = await chromium.launch({ headless: true })
const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, ignoreHTTPSErrors: true, locale: 'en-US', colorScheme: 'dark' })
const page = await ctx.newPage()
const wait = (ms) => page.waitForTimeout(ms)
const settle = async (ms = 700) => { try { await page.waitForLoadState('networkidle', { timeout: 5000 }) } catch {} await wait(ms) }
const vis = (l) => l.locator('visible=true').first()
const bodyText = () => page.evaluate(() => document.body.innerText).catch(() => '')
const cap = async (name) => { await page.screenshot({ path: `${OUT}/${name}.png` }).catch(() => {}) }

// One step: its measures are the keys it records; when it ends in an error, each of its keys with no sample is missing.
async function step(id, name, keys, fn, limitMs) {
  const r = { id, name, result: 'OK', observed: '', load1_start: load1() }; const t = sec()
  try { const v = await Promise.race([fn(), new Promise((_, ko) => setTimeout(() => ko(new Error(`step limit ${limitMs / 1000} s`)), limitMs).unref())]); if (typeof v === 'string') r.observed = v }
  catch (e) { r.result = 'ERROR'; r.observed = String(e).split('\n')[0].slice(0, 300); await cap(`${id}-error`); for (const k of keys) if (!measures[k]) missing[k] = `step ${id}: ${r.observed}` }
  Object.assign(r, { took_s: +(sec() - t).toFixed(1), load1_end: load1() }); steps.push(r); save()
  console.log(`${sec()}s ${id} ${r.result} load1=${r.load1_start}->${r.load1_end} ${r.observed}`)
  return r
}

const req = (method, path, body) => new Promise((ok, ko) => { const r = https.request(BASE + path, { method, rejectUnauthorized: false, headers: { 'content-type': 'application/json', ...(token ? { authorization: 'Bearer ' + token } : {}), ...(tenant ? { 'X-Olivares-Tenant': tenant } : {}) } }, (res) => { let d = ''; res.on('data', (c) => d += c); res.on('end', () => { let j = {}; try { j = JSON.parse(d || '{}') } catch {} ok({ status: res.statusCode, j, text: d.slice(0, 300) }) }) }); r.on('error', ko); if (body) r.write(JSON.stringify(body)); r.end() })
let token = '', tenant = ''
const api = (m, p, b) => req(m, '/v1/m/sessions' + p, b)
// The model double's log: one JSON line per model request, with its time.
const entries = []; let off = 0
const dbl = () => { let d = ''; try { const fd = fs.openSync(LOG, 'r'); const size = fs.fstatSync(fd).size; if (size > off) { const b = Buffer.alloc(size - off); fs.readSync(fd, b, 0, b.length, off); off = size; d = b.toString('utf8') } fs.closeSync(fd) } catch { return entries } for (const l of d.split('\n')) { if (!l) continue; try { entries.push(JSON.parse(l)) } catch {} } return entries }
const callsFor = (m) => dbl().filter((e) => e.stream && (e.prompt || '').includes(m))
const until = async (fn, ms, every = 200) => { const end = Date.now() + ms; while (Date.now() < end) { if (await fn()) return true; await wait(every) } return false }
const approveBtn = () => vis(page.getByRole('button', { name: /approve once|^approve$|allow once/i }))
const approveAll = async (ms, stop) => { const end = Date.now() + ms; while (Date.now() < end) { const b = approveBtn(); if (await b.count()) await b.click().catch(() => {}); if (stop && await stop()) return true; await wait(300) } return false }
// speed.sh answers a request in ctl/ (an engine kill, a restart, a process or memory snapshot) with <name>.done.
const ctl = async (name) => { fs.writeFileSync(`${CTL}/${name}`, ''); const done = `${CTL}/${name}.done`; if (!(await until(() => fs.existsSync(done), 240000, 250))) throw new Error('HARNESS ctl timeout ' + name); fs.unlinkSync(done) }
const readSnap = (f) => { try { return fs.readFileSync(`${SNAPS}/${f}`, 'utf8') } catch { return '' } }
const held = (f) => readSnap(f).split('\n').filter((l) => /timeout 600 tail/.test(l) && !/for d in/.test(l))
const sessionUrl = (r) => BASE + `/sessions?session=${encodeURIComponent('run:' + r)}`
const stateOf = async (r) => (await api('GET', `/runs/${r}`)).j.state || ''
const composer = () => vis(page.locator('[data-testid="launcher-input"]'))
const composerSend = async (msg) => { await composer().fill(msg); await page.keyboard.press('Enter') }
const visibleAt = async (re, ms) => { const end = Date.now() + ms; while (Date.now() < end) { if (re.test(await bodyText())) return Date.now(); await wait(40) } return null }
// The heldwatch output: "<uptime> <processes of the held command>" lines; seconds from the first line to the first 0.
const watchZero = (w) => { const ls = w.split('\n').map((l) => l.trim().split(' ')).filter((x) => x.length === 2 && /^[0-9.]+$/.test(x[0])); if (!ls.length) return null; const z = ls.find((x) => x[1] === '0'); return z ? +z[0] - +ls[0][0] : { span: +ls[ls.length - 1][0] - +ls[0][0] } }
const ONLY = (process.env.ONLY || '').split(',').filter(Boolean); const want = (id) => !ONLY.length || ONLY.includes(id)
const made = [] // every run this walk creates, so they can be stopped before the twenty
let seed = null, seedRef = ''
const fresh = async (name) => { const m = await api('POST', '/runs', { workspace_ref: seed.workspace_ref, provider_profile_ref: seed.provider_profile_ref, model: seed.model_ref, permission_mode: 'default', name }); const r = m.j.run_ref; if (!r) throw new Error(`HARNESS create ${m.status} ${m.text}`); made.push(r); await until(async () => /running|idle/.test(await stateOf(r)), 25000, 200); await wait(800); return r }
const send = (r, text) => api('POST', `/runs/${r}/input`, { line: JSON.stringify({ type: 'user', message: { role: 'user', content: text } }) })
const pills = async () => { const top = await page.locator('main textarea').locator('visible=true').first().evaluate((e) => e.getBoundingClientRect().top).catch(() => 0); return page.locator('main button[aria-haspopup], main [role="combobox"]').locator('visible=true').evaluateAll((bs, top) => bs.map((b, i) => ({ i, top: b.getBoundingClientRect().top, label: (b.getAttribute('aria-label') || b.innerText || '').trim() })).filter((q) => q.top > top - 200), top) }
// New session in the project folder: the Folder pill, «Another folder», the path; returns with the message typed.
async function newSessionComposer(msg) {
  await page.goto(BASE + '/sessions'); await settle(700); const nb = vis(page.getByRole('button', { name: /^New session$/ })); if (await nb.count()) { await nb.click(); await settle(600) }
  const fi = (await pills()).find((q) => /^Folder/i.test(q.label))
  if (fi) { await page.locator('main button[aria-haspopup], main [role="combobox"]').locator('visible=true').nth(fi.i).click(); await wait(400); const o = vis(page.locator('[role="menuitemradio"], [role="menuitem"], [role="option"]').filter({ hasText: /^\s*Another folder/ })); if (await o.count()) { await o.click(); await wait(400); const t = vis(page.locator('input[placeholder*="/"], input[type="text"]').last()); if (await t.count()) { await t.fill(PROJECT); await page.keyboard.press('Tab'); await wait(500) } } await page.keyboard.press('Escape') }
  await vis(page.locator('main textarea')).fill(msg)
}
const refOf = () => (new URL(page.url()).searchParams.get('session') || '').replace(/^run:/, '')

record('first_boot_ms', +process.env.FIRST_BOOT_MS)

const setup = await step('A0', 'setup, Claude Code installed from the console, the model double as provider', [], async () => {
  await page.goto(BASE + '/'); await settle()
  await page.fill('#token', process.env.SETUP_TOKEN); await page.fill('#setup-email', EMAIL); await page.fill('#setup-password', PASS)
  const cb = page.locator('#backup-key-saved'); if (await cb.count()) await cb.check().catch(() => {})
  await page.locator('button[type="submit"]').first().click(); await settle(2000)
  if (/\/setup/.test(page.url())) { await page.locator('button[type="submit"]').first().click().catch(() => {}); await settle(2500) }
  if (/\/login/.test(page.url())) { await page.fill('input[type="email"]', EMAIL); await page.fill('input[type="password"]', PASS); await page.keyboard.press('Enter'); await settle(1500) }
  await page.goto(BASE + '/sessions'); await settle(1000)
  const nb = vis(page.getByRole('button', { name: /^New session$/ })); if (await nb.count()) { await nb.click(); await settle(600) }
  await until(async () => (await vis(page.getByRole('button', { name: /^Install$/ })).count()) > 0 || /\bInstalled\b/.test(await bodyText()), 15000, 300)
  const ib = vis(page.getByRole('button', { name: /^Install$/ })); let s = 'already installed'
  if (await ib.count()) { const t0 = Date.now(); await ib.click(); await wait(1500); while (Date.now() - t0 < 180000 && /Not installed|Installing/i.test(await bodyText())) await wait(1500); await wait(3000); s = `installed in ${((Date.now() - t0) / 1000).toFixed(0)} s` }
  else if (!/\bInstalled\b/.test(await bodyText())) throw new Error('HARNESS Claude Code Install button not shown: ' + (await bodyText()).replace(/\s+/g, ' ').slice(-240))
  if (/Not installed|Installing/i.test(await bodyText())) throw new Error('HARNESS Claude Code did not finish installing: ' + (await bodyText()).replace(/\s+/g, ' ').slice(-240))
  const lg = await req('POST', '/v1/auth/login', { email: EMAIL, password: PASS }); token = lg.j.token || lg.j.session_id; const who = await req('GET', '/v1/auth/whoami'); tenant = JSON.stringify(who.j).match(/"(?:active_)?tenant(?:_id)?":"([^"]+)"/)?.[1] || ''
  const key = ['sk', 'ant', 'speed', 'fake', '0'.repeat(24)].join('-'); const pr = await req('POST', '/v1/m/sessions/providers', { kind: 'anthropic', display_name: 'Anthropic (model double)', base_url: process.env.DOUBLE_URL, api_key: key })
  if (!(pr.status < 300 && token)) throw new Error(`HARNESS provider ${pr.status} ${pr.text}`)
  await page.reload(); await settle(1500); return `${s}; provider ${pr.status}`
}, 300000)

// 7a. The engine alone: Claude Code installed, no session.
if (setup.result === 'OK' && want('M0')) await step('M0', 'the engine alone, resident memory', ['engine_rss_mb'], async () => {
  await wait(5000); const m = await mem('0'); record('engine_rss_mb', m.engine_rss_mb); return JSON.stringify(m)
}, 60000)

// 2. First paint: a new browser context each time (empty cache), signed out (/login) and signed in (/sessions).
if (setup.result === 'OK' && want('F')) await step('F', 'first paint (8 cold contexts each, signed out and signed in)', ['login_fcp_ms', 'sessions_control_ms'], async () => {
  const state = await ctx.storageState()
  for (let i = 0; i < 8; i++) for (const kind of ['login', 'sessions']) {
    const c = await browser.newContext({ viewport: { width: 1440, height: 900 }, ignoreHTTPSErrors: true, locale: 'en-US', ...(kind === 'sessions' ? { storageState: state } : {}) }); const p = await c.newPage()
    const t0 = Date.now(); await p.goto(BASE + (kind === 'login' ? '/login' : '/sessions'), { waitUntil: 'commit' })
    const target = kind === 'login' ? p.locator('input[type="email"]') : p.locator('main textarea, main button').locator('visible=true')
    let ready = null; try { await target.first().waitFor({ state: 'visible', timeout: 30000 }); ready = Date.now() - t0 } catch {}
    const fcp = await p.evaluate(() => Math.round(performance.getEntriesByName('first-contentful-paint')[0]?.startTime || -1))
    if (kind === 'login') record('login_fcp_ms', fcp)
    else if (ready === null) record('sessions_control_ms', 30000, true)
    else record('sessions_control_ms', ready)
    await c.close()
  }
}, 300000)

await step('S0', 'first session from the console in the project folder', [], async () => {
  await newSessionComposer('SPEED-REPLY 1'); await page.keyboard.press('Enter'); for (let i = 0; i < 40 && !/session=/.test(page.url()); i++) await wait(400)
  seedRef = refOf(); await approveAll(30000, () => callsFor('SPEED-REPLY 1').length > 0); await settle(800)
  if (!seedRef || !callsFor('SPEED-REPLY 1').length) throw new Error('HARNESS no first session: ' + (await bodyText()).replace(/\s+/g, ' ').slice(-300))
  seed = (await api('GET', `/runs/${seedRef}`)).j; made.push(seedRef); return `${seedRef} ${seed.state}`
}, 120000)
const haveSeed = !!seed

// 3. «start» to the first token. (a) A next turn in a running session: Enter in the composer to the double's log of the
// model request. (b) A new session: Enter to the reply's first words visible (Claude Code's start included).
if (haveSeed && want('T')) await step('T', 'first token: next turn (6) and new session (6)', ['next_turn_model_request_ms', 'new_session_first_words_ms'], async () => {
  await page.goto(sessionUrl(seedRef)); await settle(1000)
  for (let i = 0; i < 6; i++) {
    const n = 20 + i, msg = `SPEED-REPLY ${n}`; await composer().fill(msg); const t0 = Date.now(); await page.keyboard.press('Enter')
    if (await until(() => callsFor(msg).length > 0, 30000, 20)) record('next_turn_model_request_ms', callsFor(msg)[0].t * 1000 - t0); else record('next_turn_model_request_ms', 30000, true)
    await visibleAt(new RegExp(`Reply to turn ${n}\\b`), 30000); await until(async () => (await stateOf(seedRef)) === 'idle', 20000, 300); await wait(1200)
  }
  for (let i = 0; i < 6; i++) {
    const n = 30 + i; await newSessionComposer(`SPEED-REPLY ${n}`); const t0 = Date.now(); await page.keyboard.press('Enter')
    const shown = await visibleAt(new RegExp(`Reply to turn ${n}\\b`), 60000); if (shown) record('new_session_first_words_ms', shown - t0); else record('new_session_first_words_ms', 60000, true)
    const r = refOf(); if (r) made.push(r); await wait(1500)
  }
}, 600000)

// 4. An approval reaching the person: the double's tool_use reply to «Approve once» visible, ten samples at different
// moments of the console's refresh.
if (haveSeed && want('A')) await step('A', 'approval reaches the person (10 samples)', ['approval_shown_ms'], async () => {
  for (let i = 0; i < 10; i++) {
    const m = `SPEED-APPROVE b${i}`; const r = await fresh('approve-' + i); await page.goto(sessionUrl(r)); await settle(900); await wait((i % 5) * 1100)
    const s = await send(r, m); if (s.status >= 300) throw new Error(`HARNESS send ${s.status}`)
    if (!(await until(() => callsFor(m).some((e) => (e.blocks || []).includes('Bash')), 40000, 60))) throw new Error('HARNESS the double was not asked for the tool turn')
    const tReq = callsFor(m)[0].t * 1000
    const shown = await until(async () => (await approveBtn().count()) > 0, 30000, 40)
    record('approval_shown_ms', shown ? Date.now() - tReq : 30000, !shown)
    if (shown) await approveBtn().click().catch(() => {})
    await until(() => callsFor(m).length >= 2, 25000, 60); await wait(800)
  }
}, 600000)

// 5. A keystroke echoed in the terminal drawer (opened by its address, ?panel=terminal), keystrokes 1.5 s apart, from
// keydown (a capture listener) to the first frame that draws the echo: with xterm's WebGL renderer every draw call is
// wrapped and the cursor cell read back (readPixels) until it leaves every look it had in the 1.3 s before the key; with
// the DOM renderer, the character in .xterm-rows.
if (haveSeed && want('K')) await step('K', 'keystroke echoed in the session terminal (20 keystrokes, 1.5 s apart)', ['keystroke_echo_ms'], async () => {
  await ctx.addInitScript(() => {
    for (const P of [window.WebGL2RenderingContext?.prototype, window.WebGLRenderingContext?.prototype].filter(Boolean)) for (const m of ['drawArrays', 'drawElements', 'drawArraysInstanced', 'drawElementsInstanced']) {
      const f = P[m]; if (!f) continue
      P[m] = function (...a) { const r = f.apply(this, a); const h = window.__glHook; if (h) try { h(this) } catch {} return r }
    }
  })
  await page.goto(sessionUrl(seedRef) + '&panel=terminal'); await settle(1200)
  try { await page.locator('.xterm-helper-textarea').first().waitFor({ state: 'attached', timeout: 20000 }) } catch { throw new Error('no terminal opened by ?panel=terminal: ' + JSON.stringify(await page.getByRole('button').locator('visible=true').allInnerTexts()).slice(0, 300)) }
  await wait(3000); await page.locator('.xterm-helper-textarea').first().focus()
  const samples = []
  for (let i = 0; i < 20; i++) {
    await page.evaluate(async () => {
      const s = document.querySelector('[data-testid="terminal-screen"]') || document.querySelector('.xterm'); const rows = s.querySelector('.xterm-rows')
      const cnt = (e) => (e ? (e.textContent.match(/x/g) || []).length : -1); const base = cnt(rows); const r = {}; window.__r = r; let t0 = 0
      const kd = () => { t0 = performance.now(); document.removeEventListener('keydown', kd, true) }; document.addEventListener('keydown', kd, true)
      if (rows && rows.children.length) { const o = new MutationObserver(() => { if (t0 && r.ms === undefined && cnt(rows) > base) { r.ms = Math.round(performance.now() - t0); r.layer = 'dom'; o.disconnect() } }); o.observe(rows, { subtree: true, childList: true, characterData: true }); setTimeout(() => o.disconnect(), 6000); return }
      const gl = [...s.querySelectorAll('canvas')].filter((c) => !c.classList.contains('xterm-link-layer')).sort((a, b) => b.width * b.height - a.width * a.height)[0]
      if (!gl) return
      const ta = s.querySelector('.xterm-helper-textarea').getBoundingClientRect(); const cr = gl.getBoundingClientRect(); const k = gl.width / cr.width
      const sx = Math.max(0, Math.round((ta.left - cr.left) * k)), sw = Math.max(4, Math.round(ta.width * k)), sh = Math.max(4, Math.round(ta.height * k)), sy = Math.max(0, gl.height - Math.round((ta.top - cr.top) * k) - sh)
      const px = new Uint8Array(sw * sh * 4); const looks = new Set(); let mode = 'before'
      const hook = (c) => {
        if (c.canvas !== gl) return; c.readPixels(sx, sy, sw, sh, c.RGBA, c.UNSIGNED_BYTE, px); let h = 0; for (let j = 0; j < px.length; j += 4) h = (h * 31 + px[j] + px[j + 1] * 3 + px[j + 2] * 7) >>> 0
        if (mode === 'before') looks.add(h); else if (t0 && r.ms === undefined && !looks.has(h)) { r.ms = Math.round(performance.now() - t0); r.layer = 'webgl'; window.__glHook = null }
      }
      window.__glHook = hook
      await new Promise((ok) => setTimeout(ok, 1300)); mode = 'after'
      setTimeout(() => { if (window.__glHook === hook) window.__glHook = null }, 5000) // only this keystroke's hook
    })
    await page.keyboard.press('x'); await wait(1500); const r = await page.evaluate(() => window.__r); samples.push(r)
    if (r && typeof r.ms === 'number') record('keystroke_echo_ms', r.ms)
  }
  await cap('k-terminal'); await page.keyboard.press('Control+U')
  facts.keystroke_samples = samples
  if (!measures.keystroke_echo_ms) throw new Error('no echo seen in any of 20 keystrokes')
  return `${measures.keystroke_echo_ms.length} of 20 echoes seen (${samples.find((x) => x?.layer)?.layer} layer)`
}, 240000)

// A session with a command held running (SPEED-HOLD), approved; true once the command's process is seen.
async function heldSession(name, tag) {
  const r = await fresh(name); await page.goto(sessionUrl(r)); await settle(900); await composerSend(`SPEED-HOLD ${tag}`)
  for (let i = 0; i < 10; i++) { await approveAll(2500); await ctl(`snap-${tag}-${i}`); if (held(`snap-${tag}-${i}.snap`).length) return r }
  throw new Error(`HARNESS the held command of ${tag} never ran`)
}

// 6a/6b. «Interrupt turn» on a held command: to the turn ended (the run's state idle) and to no process of the command.
if (haveSeed && want('S')) await step('S', 'interrupt a turn on a held command (4 samples)', ['interrupt_turn_ended_ms', 'interrupt_no_process_ms'], async () => {
  for (let k = 0; k < 4; k++) {
    const r = await heldSession('stop-' + k, `st${k}`)
    let stop = page.locator('[data-testid="composer-stop"]').locator('visible=true').first(); if (!(await stop.count())) stop = page.getByRole('button', { name: 'Interrupt turn', exact: true }).locator('visible=true').first()
    if (!(await stop.count())) throw new Error('no «Interrupt turn» control')
    fs.writeFileSync(`${CTL}/heldwatch-st${k}`, ''); await wait(300); const t0 = Date.now(); await stop.click()
    const idle = await until(async () => (await stateOf(r)) === 'idle', 30000, 100); record('interrupt_turn_ended_ms', idle ? Date.now() - t0 : 30000, !idle)
    await until(() => fs.existsSync(`${CTL}/heldwatch-st${k}.done`), 40000, 200); try { fs.unlinkSync(`${CTL}/heldwatch-st${k}.done`) } catch {}
    const w = readSnap(`heldwatch-st${k}.txt`); const start = +((w.match(/start=(\S+)/) || [])[1] || 0) * 1000; const z = watchZero(w)
    if (typeof z === 'number' && start) record('interrupt_no_process_ms', start + z * 1000 - t0)
    else if (z && start) record('interrupt_no_process_ms', start + z.span * 1000 - t0, true)
  }
}, 900000)

// 8 and 7b. Twenty sessions at once, every earlier run stopped first: twenty POST /runs together, each until running or
// idle; then one turn to all twenty, until every run is idle again. Memory before, with twenty idle, and after the turn.
if (haveSeed && want('W')) await step('W', 'twenty sessions at once (start, then one turn each)', ['twenty_running_ms', 'twenty_turns_done_ms', 'idle_session_rss_mb', 'idle_session_pss_mb', 'turned_session_rss_mb', 'turned_session_pss_mb'], async () => {
  for (const r of made) await api('POST', `/runs/${r}/stop`); await wait(6000)
  const before = await mem('w-before')
  const t0 = Date.now(); const res = await Promise.all(Array.from({ length: 20 }, (_, i) => api('POST', '/runs', { workspace_ref: seed.workspace_ref, provider_profile_ref: seed.provider_profile_ref, model: seed.model_ref, permission_mode: 'default', name: 'twenty-' + i }).then((x) => ({ i, status: x.status, ref: x.j.run_ref, text: x.j.run_ref ? '' : x.text }))))
  const bad = res.filter((x) => !x.ref); if (bad.length) throw new Error(`${bad.length} of 20 not created: ${bad[0].status} ${bad[0].text}`)
  const ready = await Promise.all(res.map(async (x) => (await until(async () => /running|idle/.test(await stateOf(x.ref)), 90000, 150)) ? Date.now() - t0 : null))
  made.push(...res.map((x) => x.ref))
  record('twenty_running_ms', ready.includes(null) ? 90000 : Math.max(...ready), ready.includes(null))
  await wait(3000); const idle20 = await mem('w-20idle')
  // Pss is null when a process's smaps_rollup could not be read: then no proportional sample, not a zero.
  const perSession = (a, b, k) => (a[k] === null || b[k] === null ? null : (a[k] - b[k]) / 20)
  record('idle_session_rss_mb', perSession(idle20, before, 'total_rss_mb')); record('idle_session_pss_mb', perSession(idle20, before, 'total_pss_mb'))
  const t1 = Date.now(); await Promise.all(res.map((x) => send(x.ref, `SPEED-REPLY ${100 + x.i}`)))
  await until(() => res.every((x) => callsFor(`SPEED-REPLY ${100 + x.i}`).length > 0), 120000, 300)
  const done = await until(async () => { for (const x of res) if ((await stateOf(x.ref)) !== 'idle') return false; return true }, 60000, 250)
  record('twenty_turns_done_ms', Date.now() - t1, !done)
  await wait(3000); const after = await mem('w-20after')
  record('turned_session_rss_mb', perSession(after, before, 'total_rss_mb')); record('turned_session_pss_mb', perSession(after, before, 'total_pss_mb'))
  facts.twenty_memory = { before, idle20, after }
}, 600000)

// 6c. kill -9 of the engine with a held command: no process of the command left, and the engine healthy again.
if (haveSeed && want('KILL')) await step('KILL', 'kill -9 of the engine with a held command (3 samples)', ['kill_no_process_ms', 'kill_healthy_ms'], async () => {
  for (let k = 0; k < 3; k++) {
    const r = await heldSession('kill-' + k, `kl${k}`)
    await ctl(`kill2-${k}`); const w = readSnap(`kill2-${k}.txt`); const z = watchZero(w)
    if (typeof z === 'number') record('kill_no_process_ms', z * 1000); else if (z) record('kill_no_process_ms', z.span * 1000, true)
    const h = (w.match(/healthy_after_kill_s=(\S+)/) || [])[1]; if (h === 'fail') record('kill_healthy_ms', 120000, true); else if (h) record('kill_healthy_ms', +h * 1000)
    await until(async () => /running|idle|stopped|ended|failed/.test(await stateOf(r).catch(() => '')), 30000, 500); await wait(1500)
  }
}, 900000)

// 1a/1c. Engine restart: SIGTERM and wait for the exit (1c), then release the start loop's hold and time /healthz 200 (1a).
if (setup.result === 'OK' && want('E')) await step('E', 'engine restart and SIGTERM to exit (6 samples, the server\'s own data)', ['engine_restart_ms', 'sigterm_exit_ms'], async () => {
  for (let k = 0; k < 6; k++) {
    await ctl(`estart-${k}`); const l = readSnap(`estart-${k}.txt`); const g = (n) => (l.match(new RegExp(n + '=(\\S+)')) || [])[1]
    record('sigterm_exit_ms', +g('sigterm_to_exit_s') * 1000)
    if (g('healthy_s') === 'fail') record('engine_restart_ms', 120000, true); else record('engine_restart_ms', +g('healthy_s') * 1000)
  }
}, 600000)

async function mem(label) {
  await ctl('mem-' + label)
  const rows = readSnap(`mem-${label}.txt`).split('\n').filter((l) => / :: /.test(l)).map((l) => { const [a, cmd] = l.split(' :: '); const [pid, comm, rss, pss] = a.split(' '); return { pid: +pid, comm, rss: +rss, pss: pss === 'NA' ? null : +pss, cmd } }).filter((r) => !/^(sh|sleep|cat|awk|tr|cut)$/.test(r.comm))
  const sum = (xs, k) => Math.round(xs.reduce((s, r) => s + (r[k] || 0), 0) / 1024)
  return { label, total_rss_mb: sum(rows, 'rss'), total_pss_mb: rows.every((r) => r.pss !== null) ? sum(rows, 'pss') : null, engine_rss_mb: sum(rows.filter((r) => r.comm === 'olivares'), 'rss'), processes: rows.length }
}

if (setup.result !== 'OK') missing['*'] = `setup failed: ${setup.observed}`
else if (!haveSeed) for (const k of ['next_turn_model_request_ms', 'new_session_first_words_ms', 'approval_shown_ms', 'keystroke_echo_ms', 'interrupt_turn_ended_ms', 'interrupt_no_process_ms', 'twenty_running_ms', 'twenty_turns_done_ms', 'idle_session_rss_mb', 'idle_session_pss_mb', 'turned_session_rss_mb', 'turned_session_pss_mb', 'kill_no_process_ms', 'kill_healthy_ms']) missing[k] ||= 'no first session (step S0)'
save(); await ctx.close(); await browser.close()
