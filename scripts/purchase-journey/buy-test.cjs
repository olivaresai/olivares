#!/usr/bin/env node
// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// Step 1c of the TEST purchase journey: pay for Olivares AI Engineer monthly in Stripe's TEST checkout with the TEST
// card, in the session that the website's buy link opened (buy-test.sh follows the link and gives its address).
// Refuses any address but a TEST session, before the browser starts and again before anything is typed.
// The page is Stripe's and can change: each run keeps its fields, its texts and its pictures.
//
// usage: JOURNEY_BUYER_EMAIL=<email> JOURNEY_CHECKOUT=<address of the session> node buy-test.cjs <out_dir>
const fs = require("fs");
const path = require("path");
const { chromium } = loadPlaywright();

function loadPlaywright() {
  if (process.env.OLIVARES_PLAYWRIGHT) return require(process.env.OLIVARES_PLAYWRIGHT);
  const web = process.env.OLIVARES_WEB_DIR || path.join(__dirname, "..", "..", "web");
  return require(require.resolve("@playwright/test", { paths: [web] }));
}

const OUT = process.argv[2];
if (!OUT) { console.error("usage: buy-test.cjs <out_dir>"); process.exit(2); }
const BUYER = { email: process.env.JOURNEY_BUYER_EMAIL || "", name: "Engineer Test Buyer", country: "US",
  address: "1 Test Street", city: "Austin", state: "TX", zip: "78701" };
// LIVE and TEST sessions are on one host: the id tells them apart.
const TEST_SESSION = /^https:\/\/checkout\.stripe\.com\/(?:[a-z]+\/)+cs_test_[A-Za-z0-9]+(?:[?#]|$)/;
// Where a buyer who paid lands. The way back without a purchase is the page of the prices.
const PAID = /^https?:\/\/[^/?#]+\/(?:[a-z]{2}\/)?purchase\/return\/?(?:[?#]|$)/;
const CHECKOUT = process.env.JOURNEY_CHECKOUT || "";
if (!/^[^@\s]+@[^@\s]+$/.test(BUYER.email)) { console.error("JOURNEY_BUYER_EMAIL missing"); process.exit(2); }
if (!TEST_SESSION.test(CHECKOUT)) { console.error("JOURNEY_CHECKOUT must be a TEST checkout session"); process.exit(2); }
const CADENCE = "eng-monthly";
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
          if ((await loc.inputValue()) === value) return "already"; // choosing it again would empty the fields below it
          await loc.selectOption(value, { timeout: 4000 });
          return `selected via ${m}`;
        }
      } catch { /* next */ }
    }
  }
  return null;
}

/** The first one that the page shows, in whichever frame it is. */
async function shown(page, selector) {
  for (const f of page.frames()) {
    const loc = f.locator(selector).first();
    if (await loc.isVisible().catch(() => false)) return loc;
  }
  return null;
}

async function textOf(page) {
  const texts = await Promise.all(page.frames().map((f) => f.evaluate(() => document.body.innerText).catch(() => "")));
  return texts.filter(Boolean).join("\n");
}

// The names in the page's scripts on 2026-12-23, then the standard autocomplete words, which it uses too.
const CHOICES = [
  ["country", ['select[name="country"]', 'select[autocomplete~="country"]'], BUYER.country],
  ["state", ['select[name="administrativeArea"]', 'select[autocomplete~="address-level1"]'], BUYER.state],
];
const FIELDS = [
  ["email", ['input[name="email"]', 'input[autocomplete~="email"]'], BUYER.email],
  ["card number", ['input[name="number"]', 'input[autocomplete~="cc-number"]'], CARD],
  ["expiry", ['input[name="expiry"]', 'input[autocomplete~="cc-exp"]'], EXP],
  ["cvc", ['input[name="cvc"]', 'input[autocomplete~="cc-csc"]'], CVC],
  ["cardholder", ['input[name="name"]', 'input[autocomplete~="cc-name"]', 'input[autocomplete~="name"]'], BUYER.name],
  ["address", ['input[name="addressLine1"]', 'input[autocomplete~="address-line1"]'], BUYER.address],
  ["city", ['input[name="locality"]', 'input[autocomplete~="address-level2"]'], BUYER.city],
  ["zip", ['input[name="postalCode"]', 'input[autocomplete~="postal-code"]'], BUYER.zip],
];
const CARD_CLOSED = '[data-value="card"][aria-expanded="false"]';
const LINK_BOX = 'input[type="checkbox"][name^="link"]:checked';
const BUTTONS = ['[data-testid="payment-form-submit-button"]', '[data-testid="payment-form-continue-button"]'];
const REFUSAL = "text=/declined|payment failed|expired/i >> visible=true";

async function buy(cadence, checkout) {
  const dir = path.join(OUT, cadence);
  fs.mkdirSync(dir, { recursive: true });
  const log = [];
  const note = (m) => { log.push(`${ts()} ${m}`); console.log(`[${cadence}] ${m}`); };
  const attempt = (what, act) => act.then(() => note(what), (e) => note(`${what} failed: ${e.message}`)); // the next step tries again
  const browser = await chromium.launch();
  try {
    const page = await browser.newPage({ viewport: { width: 1280, height: 1500 } });
    page.setDefaultTimeout(20000);
    note("open the TEST checkout session");
    await page.goto(checkout, { waitUntil: "domcontentloaded" });
    await page.waitForLoadState("networkidle").catch(() => {});
    await page.screenshot({ path: path.join(dir, "01-loaded.png"), fullPage: true });
    fs.writeFileSync(path.join(dir, "02-fields.json"), JSON.stringify(await inventory(page), null, 2));
    fs.writeFileSync(path.join(dir, "02-page-text.txt"), (await textOf(page)).slice(0, 4000));
    let outcome = "timeout";
    const deadline = Date.now() + 240000;
    for (let step = 1; outcome === "timeout" && Date.now() < deadline; step++) {
      if (!TEST_SESSION.test(page.url())) throw new Error(`the browser is at ${page.url().split(/[?#]/)[0]}, not in a TEST checkout session`);
      const card = await shown(page, CARD_CLOSED);
      if (card) await attempt("click on the card", card.click());
      for (const [fill, wanted] of [[selectOnce, CHOICES], [fillOnce, FIELDS]]) {
        for (const [label, m, v] of wanted) {
          const r = await fill(page, m, v);
          if (r && r !== "already") note(`${label}: ${r}`);
        }
      }
      // Ticked, «save my details» asks for a telephone number.
      const box = await shown(page, LINK_BOX);
      if (box) await attempt("click on Link's box", box.uncheck({ force: true }));
      await page.screenshot({ path: path.join(dir, `03-step${step}-filled.png`), fullPage: true });
      let pressed = false;
      for (const selector of BUTTONS) {
        const button = await shown(page, selector);
        if (!button || !(await button.isEnabled().catch(() => false))) continue;
        await attempt(`click on ${selector}`, button.click());
        pressed = true;
        break;
      }
      if (!pressed) note("no enabled pay or continue button this step");
      outcome = await page.waitForURL(PAID, { timeout: pressed ? 30000 : 3000, waitUntil: "commit" }).then(() => "redirected", () => "timeout");
      if (outcome === "timeout" && (await shown(page, REFUSAL))) outcome = "error-text";
    }
    note(`outcome: ${outcome}`);
    await page.waitForLoadState("networkidle").catch(() => {});
    await page.screenshot({ path: path.join(dir, "04-outcome.png"), fullPage: true });
    fs.writeFileSync(path.join(dir, "05-outcome.json"), JSON.stringify({ cadence, session: /cs_test_[A-Za-z0-9]+/.exec(checkout)[0], finished_at: ts(),
      final_url: page.url().split(/[?#]/)[0], outcome, body_excerpt: (await textOf(page)).slice(0, 3000), log }, null, 2));
    return outcome;
  } finally {
    await browser.close();
  }
}

(async () => {
  let outcome;
  try { outcome = await buy(CADENCE, CHECKOUT); } catch (e) { outcome = `error: ${e.message}`; console.error(e); }
  fs.writeFileSync(path.join(OUT, "summary.json"), JSON.stringify({ [CADENCE]: outcome }, null, 2));
  console.log("SUMMARY", JSON.stringify({ [CADENCE]: outcome }));
  process.exit(outcome === "redirected" ? 0 : 1);
})();
