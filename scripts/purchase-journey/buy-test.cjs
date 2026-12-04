#!/usr/bin/env node
// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// Step 1c of the TEST purchase journey: pay for Olivares AI Engineer monthly in Dodo's TEST checkout with the TEST
// card, starting from the buy link the website's /engineer page shows (buy-test.sh reads it from the page).
// Refuses any host but the TEST checkout. The field sweep and the outcome rules are the ones that bought
// successfully on 2026-11-13 and 2026-11-14.
//
// usage: JOURNEY_BUYER_EMAIL=<email> JOURNEY_BUY_LINK=<link from the page> node buy-test.cjs <out_dir>
const fs = require("fs");
const path = require("path");
const { chromium } = loadPlaywright();

function loadPlaywright() {
  if (process.env.OLIVARES_PLAYWRIGHT) return require(process.env.OLIVARES_PLAYWRIGHT);
  const web = process.env.OLIVARES_WEB_DIR || path.join(__dirname, "..", "..", "web");
  return require(require.resolve("@playwright/test", { paths: [web] }));
}

const OUT = process.argv[2];
if (!OUT) { console.error("usage: purchase.cjs <out_dir>"); process.exit(2); }
const BUYER = { email: process.env.JOURNEY_BUYER_EMAIL || "", name: "Engineer Test Buyer", country: "US",
  address: "1 Test Street", city: "Austin", state: "TX", zip: "78701" };
const LINK = process.env.JOURNEY_BUY_LINK || "";
if (!/^[^@\s]+@[^@\s]+$/.test(BUYER.email)) { console.error("JOURNEY_BUYER_EMAIL missing"); process.exit(2); }
if (!/^https:\/\/test\.checkout\.dodopayments\.com\/buy\/pdt_[A-Za-z0-9]+$/.test(LINK)) { console.error("JOURNEY_BUY_LINK must be a TEST checkout buy link"); process.exit(2); }
const PRODUCTS = [["eng-monthly", LINK]];
const CARD = "4242424242424242", EXP = "06/32", CVC = "123";
const ts = () => new Date().toISOString();

async function inventory(page) {
  const inv = [];
  for (const f of page.frames()) {
    let fields = [];
    try {
      fields = await f.evaluate(() => Array.from(document.querySelectorAll("input, select, button")).map((e) => ({
        tag: e.tagName.toLowerCase(), type: e.getAttribute("type"), name: e.getAttribute("name"), id: e.id || null,
        placeholder: e.getAttribute("placeholder"), aria: e.getAttribute("aria-label"),
        autocomplete: e.getAttribute("autocomplete"),
        text: e.tagName === "BUTTON" ? (e.textContent || "").trim().slice(0, 60) : undefined,
      })));
    } catch { /* cross-origin frame */ }
    inv.push({ url: f.url().slice(0, 140), fields });
  }
  return inv;
}

async function fillOnce(page, matchers, value) {
  for (const f of page.frames()) {
    for (const m of matchers) {
      const loc = f.locator(m).first();
      try {
        if ((await loc.count()) > 0 && (await loc.isVisible()) && (await loc.isEditable())) {
          const cur = await loc.inputValue().catch(() => "");
          if (cur && cur.replace(/\s/g, "").length > 0) return "already";
          await loc.fill(value, { timeout: 4000 });
          return `filled via ${m}`;
        }
      } catch { /* next */ }
    }
  }
  return null;
}

async function selectOnce(page, matchers, value) {
  for (const f of page.frames()) {
    for (const m of matchers) {
      const loc = f.locator(m).first();
      try {
        if ((await loc.count()) > 0 && (await loc.isVisible())) {
          await loc.selectOption(value, { timeout: 4000 });
          return `selected via ${m}`;
        }
      } catch { /* next */ }
    }
  }
  return null;
}

const FIELDS = [
  ["email", ['input[type="email"]', 'input[name="email"]', 'input[autocomplete="email"]', 'input[placeholder*="mail" i]'], BUYER.email],
  ["full name", ['input[name="fullName"]', 'input[name="full_name"]', 'input[name="name"]', 'input[autocomplete="name"]', 'input[placeholder*="full name" i]'], BUYER.name],
  ["address", ['input[name="addressLine"]', 'input[name="address"]', 'input[name="street"]', 'input[autocomplete="address-line1"]', 'input[placeholder*="address" i]'], BUYER.address],
  ["city", ['input[name="city"]', 'input[autocomplete="address-level2"]', 'input[placeholder*="city" i]'], BUYER.city],
  ["state", ['input[name="state"]', 'input[autocomplete="address-level1"]', 'input[placeholder*="state" i]'], BUYER.state],
  ["zip", ['input[name="zipCode"]', 'input[name="zipcode"]', 'input[name="zip"]', 'input[name="postalCode"]', 'input[autocomplete="postal-code"]', 'input[placeholder*="zip" i]', 'input[placeholder*="postal" i]'], BUYER.zip],
  ["card number", ['input[name="cardNumber"]', 'input[name="number"]', 'input[autocomplete="cc-number"]', 'input[placeholder*="1234"]', 'input[placeholder*="card" i]', 'input[id*="cardnumber" i]'], CARD],
  ["expiry", ['input[name="cardExpiry"]', 'input[name="expiry"]', 'input[autocomplete="cc-exp"]', 'input[placeholder*="MM" i]', 'input[id*="expiry" i]'], EXP],
  ["cvc", ['input[name="cardCvc"]', 'input[name="cvc"]', 'input[autocomplete="cc-csc"]', 'input[placeholder*="CVC" i]', 'input[placeholder*="CVV" i]', 'input[id*="cvc" i]'], CVC],
  ["cardholder", ['input[name="cardholderName"]', 'input[autocomplete="cc-name"]', 'input[placeholder*="name on card" i]', 'input[placeholder*="cardholder" i]'], BUYER.name],
];

async function buy(cadence, base) {
  const pid = base.split("/").pop();
  const dir = path.join(OUT, cadence);
  fs.mkdirSync(dir, { recursive: true });
  const log = [];
  const note = (m) => { log.push(`${ts()} ${m}`); console.log(`[${cadence}] ${m}`); };
  const q = new URLSearchParams({ quantity: "1", email: BUYER.email, fullName: BUYER.name, country: BUYER.country,
    addressLine: BUYER.address, city: BUYER.city, state: BUYER.state, zipCode: BUYER.zip });
  const link = `${base}?${q}`;
  if (!link.startsWith("https://test.checkout.dodopayments.com/")) throw new Error("refusing: not the TEST checkout host");
  const browser = await chromium.launch();
  const page = await browser.newPage({ viewport: { width: 1280, height: 1500 } });
  page.setDefaultTimeout(20000);
  try {
    note(`goto ${link.split("?")[0]}`);
    await page.goto(link, { waitUntil: "domcontentloaded" });
    await page.waitForLoadState("networkidle").catch(() => {});
    await page.screenshot({ path: path.join(dir, "01-loaded.png"), fullPage: true });
    fs.writeFileSync(path.join(dir, "02-fields.json"), JSON.stringify(await inventory(page), null, 2));
    const pageText = await page.evaluate(() => document.body.innerText).catch(() => "");
    fs.writeFileSync(path.join(dir, "02-page-text.txt"), pageText.slice(0, 4000));
    let outcome = "timeout";
    const deadline = Date.now() + 240000;
    let step = 0;
    while (Date.now() < deadline) {
      step += 1;
      for (const [label, m, v] of FIELDS) {
        const r = await fillOnce(page, m, v);
        if (r && r !== "already") note(`${label}: ${r}`);
      }
      const c = await selectOnce(page, ['select[name="country"]', 'select[autocomplete="country"]', 'select[name="billingCountry"]'], BUYER.country);
      if (c) note(`country: ${c}`);
      for (const f of page.frames()) {
        const cb = f.locator('input[type="checkbox"]:visible');
        const n = await cb.count().catch(() => 0);
        for (let i = 0; i < n; i++) {
          const lbl = (await cb.nth(i).evaluate((e) => (e.closest("label") || e.parentElement || e).innerText || "").catch(() => "")).slice(0, 80);
          if (/terms|agree|accept/i.test(lbl) && !(await cb.nth(i).isChecked().catch(() => true))) {
            await cb.nth(i).check().catch(() => {}); note(`checked "${lbl}"`);
          }
        }
      }
      await page.screenshot({ path: path.join(dir, `03-step${step}-filled.png`), fullPage: true });
      // Measured 2026-11-13: the page's first button reading "pay" is the currency menu ("Pay in
      // USD"). The step buttons are "Continue to Payment", then the payment step's own button.
      let clicked = false;
      const exclude = /paypal|apple|google|link|pay in|currency|discount|apply|see more/i;
      // Measured 2026-11-13: the payment step also shows Apple Pay / Google Pay buttons whose text can
      // be just "Pay"; the card button is "Pay now". Only these exact step buttons are clicked.
      const prefer = [/^continue to payment$/i, /^pay now$/i, /^pay \$?\d/i, /^subscribe\b/i, /^complete\b/i];
      for (const want of prefer) {
        for (const f of page.frames()) {
          const btns = f.locator("button:visible");
          const n = await btns.count().catch(() => 0);
          for (let i = 0; i < n; i++) {
            const b = btns.nth(i);
            const t = ((await b.textContent().catch(() => "")) || "").replace(/\s+/g, " ").trim();
            if (want.test(t) && !exclude.test(t) && (await b.isEnabled().catch(() => false))) {
              note(`click "${t.slice(0, 60)}"`); await b.click().catch((e) => note(`click failed: ${e.message}`)); clicked = true; break;
            }
          }
          if (clicked) break;
        }
        if (clicked) break;
      }
      if (!clicked) note("no enabled pay/continue button this step");
      for (let waited = 0; waited < 30000; waited += 3000) {
        await page.waitForTimeout(3000);
        const url = page.url();
        if (!/test\.checkout\.dodopayments\.com/.test(url)) { outcome = "redirected"; break; }
        // The TEST page says "Use these card details to simulate payment success and failures" on
        // the payment step itself: that sentence is not an outcome (it made a false success once).
        const txt = (await page.evaluate(() => document.body.innerText).catch(() => ""))
          .replace(/use these card details to simulate payment success and failures/gi, "");
        if (/thank you|payment successful|payment succeeded|subscription (is )?active|order confirmed/i.test(txt)) { outcome = "success-text"; break; }
        if (/declined|payment failed|expired/i.test(txt)) { outcome = "error-text"; break; }
      }
      if (outcome !== "timeout") break;
    }
    note(`outcome: ${outcome}`);
    await page.waitForLoadState("networkidle").catch(() => {});
    await page.screenshot({ path: path.join(dir, "04-outcome.png"), fullPage: true });
    const body = (await page.evaluate(() => document.body.innerText).catch(() => "")).slice(0, 3000);
    fs.writeFileSync(path.join(dir, "05-outcome.json"), JSON.stringify({ cadence, product: pid, finished_at: ts(),
      final_url: page.url().split("?")[0], outcome, body_excerpt: body, log }, null, 2));
    return outcome;
  } finally {
    await browser.close();
  }
}

(async () => {
  const results = {};
  for (const [cadence, pid] of PRODUCTS) {
    try { results[cadence] = await buy(cadence, pid); } catch (e) { results[cadence] = `error: ${e.message}`; console.error(e); }
  }
  fs.writeFileSync(path.join(OUT, "summary.json"), JSON.stringify(results, null, 2));
  console.log("SUMMARY", JSON.stringify(results));
  process.exit(Object.values(results).every((r) => r === "redirected" || r === "success-text") ? 0 : 1);
})();
