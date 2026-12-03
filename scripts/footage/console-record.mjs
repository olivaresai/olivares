#!/usr/bin/env node
// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// Record one console step of a journey as video, check it and add it to the footage manifest.
//
//   node scripts/footage/console-record.mjs --journey J6 --step 2 --edition business --theme light
//        --steps STEPS.mjs --footage DIR [--profile DIR] [--frame kiosk|window] [--fps 60]
//        [--display :99] [--dry-run]
//
// The browser is a real, headed Chromium on its own X display (Xvfb, 3840x2160), at device scale 2,
// so the console lays out at 1920x1080 CSS pixels and every glyph is drawn with four times the pixels
// of a 1080p capture. ffmpeg grabs the display at 60 fps, lossless (x264 RGB, Matroska, which survives
// a cut take). The browser shows no devtools; kiosk hides the browser's own bars, --frame window keeps
// them (the trust and certificate steps, where the address and the warning are the subject).
//
// Playwright's recordVideo is not used: in the pinned Playwright it encodes VP8 at 1 Mb/s and 25 fps
// from JPEG screencast frames (playwright-core lib/server/videoRecorder.js), far below the films'
// 2160p/60 input. Playwright's synthetic input moves no system pointer, so a drawn cursor follows its
// mouse events instead (an element added to every page; the browser's own pages, such as a
// certificate warning, show none).
//
// STEPS.mjs exports `default async (page, h)`. h.goto(url), h.click(target), h.type(target, text),
// h.press(key), h.hold(ms), h.mark(label) and h.secret(label, async () => ...) drive the page at a
// person's pace; h.secret covers the screen while a secret is entered and marks the span for the cut,
// so no value is ever painted into a frame. Marks land in FILE.markers.json, in milliseconds from
// the first frame.
//
// Needs OLV_RC_DEV_SHA, OLV_RC_ENTERPRISE_SHA, FOOTAGE_DENY_PRIVATE and FOOTAGE_VALUES; Xvfb and
// ffmpeg on PATH; Playwright from web/ (or OLIVARES_PLAYWRIGHT, a playwright package directory)
// and its Chromium (or OLIVARES_CHROMIUM).
import { spawn, spawnSync } from 'node:child_process';
import fs from 'node:fs';
import { createRequire } from 'node:module';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { parseArgs } from 'node:util';

const HERE = path.dirname(fileURLToPath(import.meta.url));
const SCREEN = { width: 3840, height: 2160, scale: 2 };
const EDITIONS = ['community', 'engineer', 'business'];

const { values: opt } = parseArgs({
  options: {
    journey: { type: 'string' }, step: { type: 'string' }, edition: { type: 'string' },
    theme: { type: 'string', default: 'light' }, steps: { type: 'string' }, footage: { type: 'string' },
    profile: { type: 'string' }, frame: { type: 'string', default: 'kiosk' }, fps: { type: 'string', default: '60' },
    display: { type: 'string', default: ':99' }, 'dry-run': { type: 'boolean', default: false },
  },
});
for (const k of ['journey', 'step', 'edition', 'steps', 'footage']) {
  if (!opt[k]) fail(2, `--${k} is required`);
}
for (const k of ['journey', 'step']) {  // they become a path: plain names only
  if (!/^[A-Za-z0-9][A-Za-z0-9._-]{0,31}$/.test(opt[k])) fail(2, `--${k} must be a plain name`);
}
if (!EDITIONS.includes(opt.edition)) fail(2, `--edition must be one of ${EDITIONS.join(', ')}`);
if (!['light', 'dark'].includes(opt.theme)) fail(2, '--theme must be light or dark');
if (!['kiosk', 'window'].includes(opt.frame)) fail(2, '--frame must be kiosk or window');

const stamp = new Date().toISOString().replace(/[-:]/g, '').replace(/\.\d+Z$/, 'Z');
const name = `${opt.journey}-s${opt.step}-console-${opt.edition}-${opt.theme}-${stamp}`;
const out = path.join(opt.footage, 'raw', opt.journey, `${name}.mkv`);
const profile = opt.profile ?? path.join(opt.footage, 'tmp', `profile-${name}`);
const plan = {
  output: out,
  profile,
  xvfb: ['Xvfb', opt.display, '-screen', '0', `${SCREEN.width}x${SCREEN.height}x24`, '-nolisten', 'tcp', '-nocursor'],
  ffmpeg: ['ffmpeg', '-hide_banner', '-loglevel', 'error', '-nostdin', '-y', '-f', 'x11grab', '-draw_mouse', '0',
    '-framerate', opt.fps, '-video_size', `${SCREEN.width}x${SCREEN.height}`, '-thread_queue_size', '1024',
    '-i', `${opt.display}.0`, '-c:v', 'libx264rgb', '-preset', 'ultrafast', '-qp', '0',
    '-g', String(Number(opt.fps) * 2), '-progress', `${out}.progress`, out],
  chromium: [`--force-device-scale-factor=${SCREEN.scale}`, '--window-position=0,0',
    `--window-size=${SCREEN.width / SCREEN.scale},${SCREEN.height / SCREEN.scale}`,
    opt.frame === 'kiosk' ? '--kiosk' : '--start-maximized', '--no-first-run', '--no-default-browser-check',
    '--disable-infobars', '--disable-features=Translate,MediaRouter', '--password-store=basic'],
  colorScheme: opt.theme,
  expect: { innerWidth: SCREEN.width / SCREEN.scale, innerHeight: SCREEN.height / SCREEN.scale, devicePixelRatio: SCREEN.scale },
};
if (opt['dry-run']) {
  console.log(JSON.stringify(plan, null, 1));
  process.exit(0);
}
for (const v of ['OLV_RC_DEV_SHA', 'OLV_RC_ENTERPRISE_SHA', 'FOOTAGE_DENY_PRIVATE', 'FOOTAGE_VALUES']) {
  if (!process.env[v]) fail(2, `${v} is not set`);
}

// A visible pointer for synthetic input, and a ring on each press. pointer-events: none, so it never
// takes a click meant for the page.
const CURSOR = `(() => {
  if (window.__footageCursor) return; window.__footageCursor = true;
  const add = () => {
    const c = document.createElement('div');
    c.setAttribute('aria-hidden', 'true');
    c.style.cssText = 'position:fixed;left:0;top:0;width:22px;height:22px;z-index:2147483647;pointer-events:none;transform:translate(-100px,-100px)';
    c.innerHTML = '<svg width="22" height="22" viewBox="0 0 22 22"><path d="M2 1 L2 18 L6.5 13.8 L9.6 20.6 L12.6 19.3 L9.6 12.6 L15.6 12.6 Z" fill="#111" stroke="#fff" stroke-width="1.4" stroke-linejoin="round"/></svg>';
    document.documentElement.appendChild(c);
    addEventListener('mousemove', (e) => { c.style.transform = 'translate(' + e.clientX + 'px,' + e.clientY + 'px)'; }, true);
    addEventListener('mousedown', (e) => {
      const r = document.createElement('div');
      r.style.cssText = 'position:fixed;z-index:2147483646;pointer-events:none;width:28px;height:28px;margin:-14px 0 0 -14px;border-radius:50%;border:2px solid rgba(255,140,0,.9);left:' + e.clientX + 'px;top:' + e.clientY + 'px;transition:transform .35s ease-out,opacity .35s ease-out';
      document.documentElement.appendChild(r);
      requestAnimationFrame(() => { r.style.transform = 'scale(1.8)'; r.style.opacity = '0'; });
      setTimeout(() => r.remove(), 400);
    }, true);
  };
  if (document.documentElement) add(); else addEventListener('DOMContentLoaded', add);
})()`;

fs.mkdirSync(path.dirname(out), { recursive: true });
fs.mkdirSync(profile, { recursive: true });
const env = { ...process.env, DISPLAY: opt.display };
const xvfb = spawn(plan.xvfb[0], plan.xvfb.slice(1), { stdio: 'ignore' });
await sleep(1500);
const { chromium } = loadPlaywright();
const context = await chromium.launchPersistentContext(profile, {
  headless: false, viewport: null, colorScheme: opt.theme, reducedMotion: 'no-preference', env,
  executablePath: process.env.OLIVARES_CHROMIUM || undefined, args: plan.chromium,
});
await context.addInitScript(CURSOR);
const page = context.pages()[0] ?? (await context.newPage());
const measured = await page.evaluate(() => ({ innerWidth, innerHeight, devicePixelRatio }));
if (opt.frame === 'kiosk' && JSON.stringify(measured) !== JSON.stringify(plan.expect)) {
  await context.close(); xvfb.kill();
  fail(1, `the browser lays out at ${JSON.stringify(measured)}, not ${JSON.stringify(plan.expect)}; nothing recorded`);
}

const ffmpeg = spawn(plan.ffmpeg[0], plan.ffmpeg.slice(1), { env, stdio: ['ignore', 'inherit', 'inherit'] });
const ffmpegDone = new Promise((resolve) => ffmpeg.on('exit', (code) => resolve(code)));
const t0 = Date.now();
const startedAt = new Date(t0).toISOString().replace(/\.\d+Z$/, 'Z');
const marks = [];
let pointer = { x: 960, y: 540 };
const pace = (ms) => page.waitForTimeout(ms);
const h = {
  mark: (label) => marks.push({ t_ms: Date.now() - t0, label }),
  hold: (ms) => pace(ms),
  goto: async (url) => { await page.goto(url, { waitUntil: 'networkidle', timeout: 60000 }); await pace(800); },
  async click(target) {
    const loc = typeof target === 'string' ? page.locator(target).first() : target;
    await loc.scrollIntoViewIfNeeded();
    const box = await loc.boundingBox();
    if (!box) throw new Error(`nothing to click for ${target}`);
    const to = { x: box.x + box.width / 2, y: box.y + box.height / 2 };
    const steps = Math.max(12, Math.round(Math.hypot(to.x - pointer.x, to.y - pointer.y) / 14));
    await page.mouse.move(to.x, to.y, { steps });
    pointer = to;
    await pace(180);
    await page.mouse.down(); await pace(70); await page.mouse.up();
    await pace(350);
  },
  async type(target, text) { await h.click(target); await page.keyboard.type(text, { delay: 55 }); await pace(300); },
  async press(key) { await page.keyboard.press(key); await pace(300); },
  async secret(label, enter) {
    await page.evaluate(() => {
      const s = document.createElement('div');
      s.id = '__footage_curtain';
      s.style.cssText = 'position:fixed;inset:0;z-index:2147483647;background:#000';
      document.documentElement.appendChild(s);
    });
    h.mark(`secret-start ${label}`);
    try { await enter(); } finally {
      h.mark(`secret-end ${label}`);
      await page.evaluate(() => document.getElementById('__footage_curtain')?.remove());
    }
  },
};

let stepError = null;
try {
  await pace(1000);
  h.mark('start');
  const steps = await import(pathToFileURL(path.resolve(opt.steps)).href);
  await steps.default(page, h);
  h.mark('end');
  await pace(1500);
} catch (err) {
  stepError = err;
  h.mark(`error ${err.message.split('\n')[0]}`);
}
ffmpeg.kill('SIGINT');
const ffmpegCode = await ffmpegDone;
const endedAt = new Date().toISOString().replace(/\.\d+Z$/, 'Z');
await context.close();
xvfb.kill();
if (!opt.profile) fs.rmSync(profile, { recursive: true, force: true });

const progress = fs.existsSync(`${out}.progress`) ? fs.readFileSync(`${out}.progress`, 'utf8') : '';
const last = (key) => Number([...progress.matchAll(new RegExp(`^${key}=(\\d+)$`, 'gm'))].at(-1)?.[1] ?? NaN);
fs.writeFileSync(`${out}.markers.json`, JSON.stringify(marks, null, 1));
fs.writeFileSync(`${out}.take.json`, JSON.stringify({
  journey: opt.journey, step: opt.step, surface: 'console', edition: opt.edition, theme: opt.theme,
  recorder: 'console-record.mjs (Xvfb + headed Chromium + ffmpeg x11grab)',
  rc: { dev: process.env.OLV_RC_DEV_SHA, enterprise: process.env.OLV_RC_ENTERPRISE_SHA },
  started_at: startedAt, ended_at: endedAt, resolution: `${SCREEN.width}x${SCREEN.height}`, unit: 'px', fps: Number(opt.fps),
  measured: { layout: measured, frame: opt.frame, frames: last('frame'), dropped_frames: last('drop_frames'),
    duplicated_frames: last('dup_frames'), ffmpeg_exit: ffmpegCode, step_error: stepError ? stepError.message.split('\n')[0] : null },
}, null, 1));
fs.rmSync(`${out}.progress`, { force: true });
const finish = spawnSync('bash', [path.join(HERE, 'finish.sh'), out, opt.footage], { stdio: 'inherit' });
console.log(`console-record: ${out} step_error=${stepError ? 'yes' : 'no'} finish_rc=${finish.status}`);
process.exit(stepError || finish.status !== 0 ? 1 : 0);

function loadPlaywright() {
  const require_ = createRequire(import.meta.url);
  if (process.env.OLIVARES_PLAYWRIGHT) return require_(process.env.OLIVARES_PLAYWRIGHT);
  const web = process.env.OLIVARES_WEB_DIR || path.join(HERE, '..', '..', 'web');
  return require_(require_.resolve('@playwright/test', { paths: [web] }));
}
function sleep(ms) { return new Promise((r) => setTimeout(r, ms)); }
function fail(code, message) { console.error(`console-record: ${message}`); process.exit(code); }
