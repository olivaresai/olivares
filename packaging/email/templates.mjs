// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// templates.mjs — WHAT each of the four bodies says, as a list of blocks.
// layout.mjs decides how a block looks; this file decides which blocks there are.
//
// The strings arriving in `c` are the locale's copy, already HTML-escaped by
// build.mjs. {{PLACEHOLDER}} markers are literal ASCII and survive escaping
// untouched; the runtime escapes the values it substitutes for them.
//
// ON VARIANTS RATHER THAN CONDITIONALS. The licence email exists in two shapes,
// with and without a download link, and they are emitted as two finished
// templates instead of one template with an `{{#if}}`. A conditional would need a
// template engine, and a template engine would have to be implemented once in
// TypeScript and once in Go — two engines that agree today, which is the exact
// defect this whole directory exists to close. Picking one of two strings is a
// ternary, and a ternary cannot drift.

// Commands are product surface and identical in all seven locales. A command block
// therefore holds COMMANDS AND NOTHING ELSE.
//
// It used to hold this instead:
//   olivares license install olivares-license.key
//   # or: olivares license install -   (paste the key, then Ctrl-D)
// One line doing two jobs — offering a second real form (cmd_license.go:197-199
// reads stdin when the argument is `-`) and explaining it in English prose. That
// line could neither be translated where it stood nor left alone: translating it
// puts prose on a line a reader is meant to use, and leaving it ships English into
// six other languages. Splitting is the only move that is right in both directions.
const CMD_INSTALL = 'olivares license install olivares-license.key'
const CMD_INSTALL_STDIN = 'olivares license install -'
const CMD_VERIFY = 'olivares license verify "$(cat olivares-license.key)"'

// One-command activation (prompts for the key without echo; the key is never passed on argv). One command per
// install kind, each under its translated label, so a command block still holds commands and nothing else.
// The container line is one for Docker Compose and docker run: `olivares` is the container's name in the
// documented Compose file (container_name) and docker run line, and `docker exec` runs from any folder.
const V2_ACTIVATE_KINDS = [
  { note: 'kindPackage', cmd: 'sudo olivares activate' },
  { note: 'kindContainer', cmd: 'docker exec -it olivares olivares activate' },
  { note: 'kindBinary', cmd: 'olivares activate' },
]
const V2_TRANSFER_COMMAND = 'sudo olivares activate --transfer'

// Where a buyer without a running server starts, and the guide for the installs the one command does not cover
// (a 1.0.0 server, Kubernetes, Windows). They are public pages and permanent addresses, each with one page per
// language: the English one at the root, the others under their language.
const inLanguage = (c) => (c.$locale === 'en' ? '' : `${c.$locale}/`)
const downloadPage = (c) => `https://olivares.ai/${inLanguage(c)}download`
const pricingPage = (c) => `https://olivares.ai/${inLanguage(c)}pricing`
const installGuide = (c) => `https://docs.olivares.ai/${inLanguage(c)}how-to/install-a-license/`

// A restart puts a changed plan to work at once; without it the server follows at its next license renewal.
const RESTART_KINDS = [
  { note: 'kindPackage', cmd: 'sudo systemctl restart olivares' },
  { note: 'kindContainer', cmd: 'docker restart olivares' },
]

/** One label and one command block for each install kind. */
function commandKinds(copy, kinds) {
  return kinds.flatMap((k) => [
    { t: 'small', text: copy[k.note] },
    { t: 'pre', text: k.cmd },
  ])
}

// Activation commands for each supported install kind. Identifiers come from the issued credential.
const CONNECT_IDS = '--business-id {{BUSINESS_ID}} --holder-id {{HOLDER_ID}} --license-id {{LICENSE_ID}}'
const ACTIVATE_KINDS = [
  {
    note: 'kindBinary',
    cmd: [
      'olivares license install ./olivares-license.key --data-dir /var/lib/olivares',
      `olivares license connect start --data-dir /var/lib/olivares ${CONNECT_IDS}`,
      'olivares license connect refresh --data-dir /var/lib/olivares',
    ].join('\n'),
  },
  {
    // One uniform "run as" form across email, portal, and guide (N-b): `sudo olivares` hands
    // ownership of written files to the account that owns /var/lib/olivares (cmd_license.go,
    // cmd_license_connect.go) and works on every package install (deb, rpm, Alpine, Arch).
    note: 'kindPackage',
    cmd: [
      'sudo olivares license install ./olivares-license.key --data-dir /var/lib/olivares',
      `sudo olivares license connect start --data-dir /var/lib/olivares ${CONNECT_IDS}`,
      'sudo olivares license connect refresh --data-dir /var/lib/olivares',
    ].join('\n'),
  },
  {
    // Docker Compose and docker run alike: `olivares` is the container's name in the documented Compose file
    // (container_name) and docker run line, and `docker exec` runs from any folder, where `docker compose exec`
    // needs the Compose file in the folder it runs from and fails on a docker run container.
    note: 'kindContainer',
    cmd: [
      'cat olivares-license.key | docker exec -i olivares olivares license install --data-dir /var/lib/olivares -',
      `docker exec olivares olivares license connect start --data-dir /var/lib/olivares ${CONNECT_IDS}`,
      'docker exec olivares olivares license connect refresh --data-dir /var/lib/olivares',
    ].join('\n'),
  },
]

const MAGIC_LINK_MINUTES = '15'

// --- the licence email, and the two things it may or may not carry -----------
//
// TWO INDEPENDENT AXES, FOUR FINISHED TEMPLATES. The licence email can carry a
// download link and can carry a portal link, and neither implies the other:
//
//                          | portal configured | portal not configured
//   download link minted   | license           | licenseNoPortal
//   no download link       | licenseNoDownload | licenseNoDownloadNoPortal
//
// Four templates and not one template with two `{{#if}}`s, for the reason stated
// at the top of this file and not re-derived here: a conditional needs an engine,
// an engine has to exist once in TypeScript and once in Go, and two engines that
// agree today are the exact defect this directory closes. The runtime's whole job
// stays "pick one of four and substitute", which is a pair of ternaries in
// delivery/resend.ts and cannot drift.
//
// The cost was measured before choosing it rather than waved past: the generated
// worker bundle is 13 kB gzipped for 21 (template, locale) renders, so the 14 new
// renders add roughly 9 kB gzipped to a Worker whose ceiling is megabytes.
//
// THE PORTAL LINK IS BACK, AND WHY IT LEFT IS THE REASON IT CAN RETURN. An
// earlier version of the no-download copy named the customer portal as the
// recovery route, and it was retired — correctly — because that sentence was NOT
// TRUE IN EVERY STATE THAT COULD SEND IT: PORTAL_SESSION_SECRET is a separate
// prerequisite, and an absent PUBLIC_BASE_URL yields a magic-link URL this
// Worker's own assertHttpUrl rejects. Nothing about that reasoning was wrong.
// What was missing was a GUARD, and a guard cannot live in a static template —
// so the fix is a fourth template rather than a braver sentence. The Worker
// answers the question once, in delivery/deliver.ts::buildPortalUrl, and picks
// the shape that matches the answer. A deployment with no portal still promises
// nothing; a deployment with one stops hiding it.
//
// WHAT THE NO-DOWNLOAD SHAPES ARE, because it is not a product state:
// buildDownloadUrl returns null only when the Worker's own download configuration
// is incomplete, and its call site is unconditional on every purchase. The buyer
// has paid for the binary and is entitled to it; the email omits it because WE
// are misconfigured. The copy therefore says the licence is attached and active —
// which is what the customer most needs to know and what the old bare sentence
// left them to guess — and names the portal only in the shape where there is one.
// The real fix is still to make incomplete download configuration a RETRYABLE
// FULFILMENT FAILURE instead of an acknowledged delivery; that lives in
// commercial/ and is owned there.
function licenseBlocks(c, { download, portal, activate }) {
  return [
    { t: 'h1', text: activate ? c.license.headingActivate : c.license.heading },
    { t: 'p', text: c.license.greeting },
    { t: 'p', text: c.license.intro },
    { t: 'p', text: '{{EXPIRY_STATUS}}' },
    { t: 'rule' },
    ...(download
      ? [
          { t: 'h2', text: c.license.downloadHeading },
          { t: 'p', text: c.license.downloadNote },
          { t: 'button', label: c.license.downloadCta, href: '{{DOWNLOAD_URL}}' },
          // The upgrade command is GONE, and its absence is the fix.
          //
          // It arrived to answer a first review: the email printed
          // `olivares upgrade --enterprise`, which exits without --token
          // (cmd_upgrade.go:658). Adding the token made the sentence true and the
          // PATH still false at the time. A later fix taught the gate to
          // read `kind`, so the manifest route now works — but the command still
          // needs a token this email would have to print twice, and
          // cmd_upgrade.go:323-327 refuses --enterprise until a licence is already
          // installed, which is AFTER this section.
          //
          // The button above already delivers the binary, and the portal section
          // below is the durable route. An email should not print a command whose
          // end-to-end path nobody has proven.
        ]
      : [{
          t: 'p',
          text: activate
            ? (portal ? c.license.noDownloadActivatePortalNote : c.license.noDownloadActivateNote)
            : (portal ? c.license.noDownloadPortalNote : c.license.noDownloadNote),
        }]),
    ...(portal
      ? [
          { t: 'rule' },
          { t: 'h2', text: c.license.portalHeading },
          { t: 'p', text: c.license.portalNote },
          // Primary when it is the only destination, outlined when the download
          // is. See the `button` case in layout.mjs for why the accent is spent
          // once per message.
          {
            t: 'button',
            label: c.license.portalCta,
            href: '{{PORTAL_URL}}',
            ...(download ? { variant: 'secondary' } : {}),
          },
          // The portal address, printed in full — and the DOWNLOAD link is not,
          // which is a deliberate asymmetry rather than an oversight. A gated
          // download URL is a two-hundred-character signed token that nobody
          // retypes; the portal address is a permanent one a customer will want to
          // keep. Printing the first would be noise, printing the second is the
          // difference between a message and a bookmark.
          { t: 'link', intro: c.common.fallbackIntro, href: '{{PORTAL_URL}}', htmlOnly: true },
        ]
      : []),
    { t: 'rule' },
    ...(activate ? activationBlocks(c) : [
      { t: 'h2', text: c.license.installHeading },
      { t: 'p', text: c.license.installNote },
      { t: 'pre', text: CMD_INSTALL },
      { t: 'small', text: c.license.installStdinNote },
      { t: 'pre', text: CMD_INSTALL_STDIN },
      { t: 'p', text: c.license.verifyNote },
      { t: 'pre', text: CMD_VERIFY },
    ]),
    { t: 'rule' },
    // ⛔ THE KEY IS NOT IN THE BODY. A license is a credential: whoever reads it off a
    // screen, a screenshot, a forwarded message or a recording can install it. The body names the
    // key by its serial and its fingerprint (the same one the portal's Licenses page shows), and
    // the key itself travels only as the attached file. The renewal notice attaches nothing and
    // names no key.
    { t: 'h2', text: c.license.keyHeading },
    { t: 'p', text: c.license.keySerial },
    { t: 'p', text: c.license.keyFingerprint },
    { t: 'small', text: c.license.keyFingerprintNote },
    { t: 'p', text: portal ? c.license.keyPortalNote : c.license.keyFileNote },
    { t: 'small', text: activate ? c.license.attestationActivate : c.license.attestation },
  ]
}

// Install, activate, keep activated: the three steps a self-serve key needs before its paid
// capabilities open and to keep them open, then the same three commands for each install kind.
function activationBlocks(c) {
  return [
    { t: 'h2', text: c.license.activateHeading },
    { t: 'p', text: c.license.stepInstall },
    { t: 'p', text: c.license.stepActivate },
    { t: 'p', text: c.license.stepKeep },
    ...ACTIVATE_KINDS.flatMap((k) => [
      { t: 'small', text: c.license[k.note] },
      { t: 'pre', text: k.cmd },
    ]),
    { t: 'small', text: c.license.keepTimerNote },
  ]
}

/**
 * The four licence shapes, generated from ONE block list.
 *
 * The shapes are data — a name and two booleans — so the matrix in the comment
 * above and the templates that implement it are the same thing. Writing the four
 * out by hand would be four copies of a body that must not diverge, which is the
 * failure this whole directory exists to prevent, reintroduced inside it.
 *
 * `preheaderNoDownload` is deliberately shared by BOTH no-download shapes: it
 * states only that the key is ready and the download link is not in the message,
 * which is true whether or not a portal exists. A portal-specific preview line
 * would be a seventh sentence to keep true for no gain in the one place a reader
 * sees three words of it.
 */
const LICENSE_SHAPES = [
  { id: 'license', download: true, portal: true },
  { id: 'licenseNoPortal', download: true, portal: false },
  { id: 'licenseNoDownload', download: false, portal: true },
  { id: 'licenseNoDownloadNoPortal', download: false, portal: false },
  // A key the licensed build opens only on an activated server: the same four, with the
  // activation steps in place of the bare install. The four above stay byte-identical.
  { id: 'licenseActivate', download: true, portal: true, activate: true },
  { id: 'licenseActivateNoPortal', download: true, portal: false, activate: true },
  { id: 'licenseActivateNoDownload', download: false, portal: true, activate: true },
  { id: 'licenseActivateNoDownloadNoPortal', download: false, portal: false, activate: true },
]

function licenseVariants() {
  const out = {}
  for (const shape of LICENSE_SHAPES) {
    out[shape.id] = {
      runtime: 'worker',
      subject: (c) => c.license.subject,
      build: (c) => ({
        preheader: shape.activate
          ? c.license.preheaderActivate
          : (shape.download ? c.license.preheader : c.license.preheaderNoDownload),
        blocks: licenseBlocks(c, shape),
      }),
    }
  }
  return out
}

// --- the purchase message of a key a server activates with -------------------
//
// ONE PURCHASE IS ONE MESSAGE: the key in the text, the license file attached for a 1.0.0 server, and
// what to do first. The key is stored nowhere, so a second try carries a new key and says that only this one
// works (`replaces`). Two axes, four finished templates, for the reason given above for the license shapes.
const KEY_SHAPES = [
  { id: 'licenseActivateV2', portal: true, replaces: false },
  { id: 'licenseActivateV2NoPortal', portal: false, replaces: false },
  { id: 'licenseActivateV2Again', portal: true, replaces: true },
  { id: 'licenseActivateV2AgainNoPortal', portal: false, replaces: true },
]

function keyBlocks(c, { portal, replaces }) {
  const k = c.licenseV2
  return [
    { t: 'h1', text: k.heading },
    { t: 'p', text: c.license.greeting },
    ...(replaces ? [{ t: 'p', text: k.replaces }] : []),
    { t: 'p', text: k.intro },
    { t: 'pre', text: '{{ACTIVATION_KEY}}' },
    { t: 'p', text: portal ? k.keep : k.keepNoPortal },
    { t: 'rule' },
    { t: 'h2', text: k.runHeading },
    { t: 'link', intro: k.runNote, href: downloadPage(c) },
    { t: 'h2', text: k.activateHeading },
    { t: 'p', text: k.consoleNote },
    { t: 'p', text: k.terminalNote },
    ...commandKinds(k, V2_ACTIVATE_KINDS),
    { t: 'p', text: k.changes },
    { t: 'h2', text: k.checkHeading },
    { t: 'p', text: k.checkNote },
    { t: 'rule' },
    { t: 'h2', text: k.goodHeading },
    { t: 'p', text: '{{EXPIRY_STATUS}}' },
    { t: 'p', text: k.oneServer },
    { t: 'pre', text: V2_TRANSFER_COMMAND },
    { t: 'p', text: k.renews },
    { t: 'link', intro: k.otherInstalls, href: installGuide(c) },
    ...(portal
      ? [
          { t: 'rule' },
          { t: 'h2', text: k.portalHeading },
          { t: 'link', intro: k.portalNote, href: '{{PORTAL_URL}}' },
          { t: 'p', text: k.portalSignin },
        ]
      : []),
  ]
}

function keyVariants() {
  const out = {}
  for (const shape of KEY_SHAPES) {
    out[shape.id] = {
      runtime: 'worker',
      subject: (c) => c.licenseV2.subject,
      build: (c) => ({ preheader: c.licenseV2.preheader, blocks: keyBlocks(c, shape) }),
    }
  }
  return out
}

// --- the session mail: one template per event kind ----------------------------
//
// A subject is never substituted (build.mjs refuses a marker there), so each kind is its
// own finished template: the engine picks one by the event and fills the session's name
// and its console link (cmd/olivares/sessionmail.go). The keys are the engine's event
// kinds (modules/sessions/push.go). «asked» names no session: it fills the name of the
// group whose people are asked to decide an approval, and links to the request.
const SESSION_KINDS = [
  { id: 'sessionApproval', kind: 'approval' },
  { id: 'sessionFinished', kind: 'finished' },
  { id: 'sessionFailed', kind: 'failed' },
  { id: 'sessionAsked', kind: 'asked' },
]

function sessionVariants() {
  const out = {}
  for (const { id, kind } of SESSION_KINDS) {
    out[id] = {
      runtime: 'core',
      subject: (c) => c.session[kind].subject,
      build: (c) => ({
        preheader: c.session[kind].preheader,
        blocks: [
          { t: 'h1', text: c.session[kind].heading },
          { t: 'p', text: c.session[kind].line },
          {
            t: 'button',
            label: c.session[kind].cta ?? c.session.cta,
            href: '{{SESSION_URL}}',
          },
          { t: 'link', intro: c.common.fallbackIntro, href: '{{SESSION_URL}}', htmlOnly: true },
          { t: 'rule' },
          { t: 'small', text: c.session.why },
        ],
      }),
    }
  }
  return out
}

/** One plan-change notice: its copy, then the address of the plan page. */
function planChange(copy, lines) {
  return {
    runtime: 'worker',
    subject: (c) => c[copy].subject,
    build: (c) => ({
      preheader: c[copy].preheader,
      blocks: [
        { t: 'h1', text: c[copy].heading },
        ...lines(c[copy]).map((text) => ({ t: 'p', text })),
        { t: 'link', intro: c.planChange.portal, href: '{{PLAN_URL}}' },
      ],
    }),
  }
}

/**
 * Every template, keyed by id. `runtime` says which bundle it is emitted into:
 * `worker` for the Cloudflare licence worker, `core` for the Go engine. Nothing
 * is emitted into a runtime that has no call site for it — a template shipped to
 * a bundle that never renders it is dead weight in a Worker's size budget.
 */
export const TEMPLATES = {
  signin: {
    runtime: 'worker',
    subject: (c) => c.signin.subject,
    build: (c) => ({
      preheader: c.signin.preheader,
      blocks: [
        { t: 'h1', text: c.signin.heading },
        { t: 'p', text: c.signin.intro, textAlt: c.signin.textIntro },
        { t: 'button', label: c.signin.cta, href: '{{VERIFY_URL}}' },
        { t: 'small', text: c.signin.expiry.replace('{{MINUTES}}', MAGIC_LINK_MINUTES) },
        // The link is bound to a cookie set on the browser that asked for it
        // (auth/magic-link.ts:98-100, checked at portal/handler.ts:325-330), and
        // the rejection redirects to a page that says "invalid or has expired" —
        // so a customer opening it elsewhere reads the wrong cause and requests
        // another link that fails the same way. The behaviour is right; it just
        // was not said anywhere.
        { t: 'small', text: c.signin.sameBrowser },
        { t: 'link', intro: c.common.fallbackIntro, href: '{{VERIFY_URL}}', htmlOnly: true },
        { t: 'rule' },
        { t: 'small', text: c.signin.ignore },
      ],
    }),
  },

  ...licenseVariants(),
  ...keyVariants(),

  // ⛔ A RENEWAL IS NOT A SECOND PURCHASE. A renewing subscription
  // keeps the installed license valid: the activated server picks the new paid-through date up by
  // itself when it renews its activation. So this notice carries no key, no key file (resend.ts
  // attaches none), no download and no install or connect step: sending the purchase mail again
  // told the customer to install and activate a new key every period.
  licenseRenewed: {
    runtime: 'worker',
    subject: (c) => c.licenseRenewed.subject,
    build: (c) => ({
      preheader: c.licenseRenewed.preheader,
      blocks: [
        { t: 'h1', text: c.licenseRenewed.heading },
        { t: 'p', text: c.license.greeting },
        { t: 'p', text: c.licenseRenewed.paidThrough },
        { t: 'p', text: c.licenseRenewed.nothingToDo },
        { t: 'p', text: c.licenseRenewed.howItUpdates },
      ],
    }),
  },

  licenseRefunded: {
    runtime: 'worker',
    subject: (c) => c.licenseRefunded.subject,
    build: (c) => ({
      preheader: c.licenseRefunded.preheader,
      blocks: [
        { t: 'h1', text: c.licenseRefunded.heading },
        { t: 'p', text: c.license.greeting },
        { t: 'p', text: c.licenseRefunded.ended },
        { t: 'p', text: c.licenseRefunded.dataIntact },
      ],
    }),
  },

  // A paid change of plan: a renewal notice («nothing to do») hid that the new edition starts at the
  // next license renewal, or at once after a restart.
  licensePlanChanged: {
    runtime: 'worker',
    subject: (c) => c.licensePlanChanged.subject,
    build: (c) => ({
      preheader: c.licensePlanChanged.preheader,
      blocks: [
        { t: 'h1', text: c.licensePlanChanged.heading },
        { t: 'p', text: c.license.greeting },
        { t: 'p', text: c.licensePlanChanged.paidThrough },
        { t: 'p', text: c.licensePlanChanged.restart },
        ...commandKinds(c.licensePlanChanged, RESTART_KINDS),
        { t: 'p', text: c.licensePlanChanged.nothingElse },
      ],
    }),
  },

  // A refund that leaves an earlier paid license in force: until when it works, that we end the subscription
  // (the refund's operator alert asks for it), and how to continue. «Your license has ended» would be false.
  licenseRestored: {
    runtime: 'worker',
    subject: (c) => c.licenseRestored.subject,
    build: (c) => ({
      preheader: c.licenseRestored.preheader,
      blocks: [
        { t: 'h1', text: c.licenseRestored.heading },
        { t: 'p', text: c.license.greeting },
        { t: 'p', text: c.licenseRestored.recorded },
        { t: 'p', text: c.licenseRestored.now },
        { t: 'p', text: c.licenseRestored.updates },
        { t: 'p', text: c.licenseRestored.after },
        { t: 'link', intro: c.licenseRestored.keep, href: pricingPage(c) },
      ],
    }),
  },

  // The renewal charge failed: how long the server keeps its edition, and that a late payment needs us.
  renewalFailed: {
    runtime: 'worker',
    subject: (c) => c.renewalFailed.subject,
    build: (c) => ({
      preheader: c.renewalFailed.preheader,
      blocks: [
        { t: 'h1', text: c.renewalFailed.heading },
        { t: 'p', text: c.license.greeting },
        { t: 'p', text: c.renewalFailed.failed },
        { t: 'p', text: c.renewalFailed.until },
        { t: 'link', intro: c.renewalFailed.fix, href: '{{PORTAL_URL}}' },
        { t: 'p', text: c.renewalFailed.late },
      ],
    }),
  },

  // The five plan-change notices. A change made in two charges confirms the first one without naming a plan,
  // because the plan it leads to is not in force yet: that is the shape without the plan line.
  changeConfirmed: planChange('changeConfirmed', (c) => [c.took, c.plan, c.update]),
  changeConfirmedNoPlan: planChange('changeConfirmed', (c) => [c.took, c.update]),
  changeScheduled: planChange('changeScheduled', (c) => [c.takes, c.plan, c.cancel]),
  changeScheduledNoPlan: planChange('changeScheduled', (c) => [c.takes, c.cancel]),
  changeCanceled: planChange('changeCanceled', (c) => [c.canceled]),
  changePaymentFailed: planChange('changePaymentFailed', (c) => [c.failed, c.retry]),
  changeWithdrawn: planChange('changeWithdrawn', (c) => [c.cleared, c.again]),

  // Our answer to a support ticket. The answer is preformatted so its lines survive in both bodies.
  ticketReply: {
    runtime: 'worker',
    subject: (c) => c.ticketReply.subject,
    build: (c) => ({
      preheader: c.ticketReply.preheader,
      blocks: [
        { t: 'h1', text: c.ticketReply.heading },
        { t: 'p', text: c.ticketReply.about },
        { t: 'pre', text: '{{REPLY}}', indent: false },
        { t: 'button', label: c.ticketReply.cta, href: '{{TICKET_URL}}' },
        { t: 'small', text: c.ticketReply.howToReply },
      ],
    }),
  },

  v2ActivationAlert: {
    runtime: 'worker',
    subject: (c) => c.v2ActivationAlert.subject,
    build: (c) => ({
      preheader: c.v2ActivationAlert.preheader,
      blocks: [
        { t: 'h1', text: c.v2ActivationAlert.heading },
        { t: 'p', text: c.license.greeting },
        { t: 'p', text: c.v2ActivationAlert.details },
        { t: 'button', label: c.v2ActivationAlert.cta, href: '{{PORTAL_URL}}' },
        { t: 'link', intro: c.common.fallbackIntro, href: '{{PORTAL_URL}}', htmlOnly: true },
        { t: 'rule' },
        { t: 'small', text: c.v2ActivationAlert.notYou },
      ],
    }),
  },

  v2TransferAlert: {
    runtime: 'worker',
    subject: (c) => c.v2TransferAlert.subject,
    build: (c) => ({
      preheader: c.v2TransferAlert.preheader,
      blocks: [
        { t: 'h1', text: c.v2TransferAlert.heading },
        { t: 'p', text: c.license.greeting },
        { t: 'p', text: c.v2TransferAlert.details },
        { t: 'button', label: c.v2TransferAlert.cta, href: '{{PORTAL_URL}}' },
        { t: 'link', intro: c.common.fallbackIntro, href: '{{PORTAL_URL}}', htmlOnly: true },
        { t: 'rule' },
        { t: 'small', text: c.v2TransferAlert.notYou },
      ],
    }),
  },

  // ⛔ THE PORTAL'S INVITATION, AND IT IS NOT `invite` BELOW. That one is the ENGINE's, it promises
  // "you will choose your own password", and the customer portal has no passwords at all — it signs
  // in with a single-use link. Reusing it would have sent every invited colleague looking for a
  // step that does not exist, in seven languages.
  //
  // Nor does this one mention a password to DENY one: telling somebody a thing is absent invites
  // them to look for it. It says what does happen instead.
  //
  // `runtime: 'worker'` because the licence Worker is what sends it; the engine has no call site
  // and a template emitted into a bundle that never renders it is dead weight in a size budget.
  portalInvite: {
    runtime: 'worker',
    subject: (c) => c.portalInvite.subject,
    build: (c) => ({
      preheader: c.portalInvite.preheader,
      blocks: [
        { t: 'h1', text: c.portalInvite.heading },
        { t: 'p', text: c.portalInvite.intro, textAlt: c.portalInvite.textIntro },
        { t: 'button', label: c.portalInvite.cta, href: '{{ACCEPT_URL}}' },
        { t: 'small', text: c.portalInvite.expiry },
        { t: 'small', text: c.portalInvite.howYouSignIn },
        { t: 'link', intro: c.common.fallbackIntro, href: '{{ACCEPT_URL}}', htmlOnly: true },
        { t: 'rule' },
        { t: 'small', text: c.portalInvite.ignore },
      ],
    }),
  },

  // The one that did not exist. core/api declares InviteSender and defines no
  // body, so whoever wires it invents the email — which is not a brand problem
  // but the absence of one.
  invite: {
    runtime: 'core',
    subject: (c) => c.invite.subject,
    build: (c) => ({
      preheader: c.invite.preheader,
      blocks: [
        { t: 'h1', text: c.invite.heading },
        { t: 'p', text: c.invite.intro, textAlt: c.invite.textIntro },
        { t: 'button', label: c.invite.cta, href: '{{ACCEPT_URL}}' },
        { t: 'p', text: c.invite.setPassword },
        { t: 'small', text: c.invite.expiry },
        { t: 'link', intro: c.common.fallbackIntro, href: '{{ACCEPT_URL}}', htmlOnly: true },
        { t: 'rule' },
        { t: 'small', text: c.invite.ignore },
      ],
    }),
  },

  ...sessionVariants(),
}

/**
 * Fragments the runtime picks between and substitutes itself. They are copy, so
 * they are translated; they are not whole templates, so they live here.
 * `statusUntil` keeps its {{DATE}} marker for the runtime to fill.
 */
/**
 * Markers each runtime fragment must carry — exactly, in both directions. Nothing
 * validated these until an independent review pointed out that a typo turning
 * {{DATE}} into {{DAT}} would ship literal braces in a licence email.
 */
export const RUNTIME_FRAGMENT_MARKERS = {
  serialUnknown: [],
  statusPerpetual: [],
  statusUntil: ['DATE'],
  statusPaidThrough: ['DATE'],
  statusPaidThroughKey: ['DATE'],
  unnamedServer: [],
  planMonthly: ['PLAN'],
  planYearly: ['PLAN'],
  planModules: ['PLAN', 'MODULES'],
  planNoModules: ['PLAN'],
}

export const RUNTIME_STRINGS = {
  worker: (c) => ({
    // The {{LICENSE_SERIAL}} value of a key whose signed payload names no serial: unknown, said so.
    serialUnknown: c.license.serialUnknown,
    statusPerpetual: c.license.statusPerpetual,
    statusUntil: c.license.statusUntil,
    // The activate shapes' status: the paid period, and that the capabilities wait for activation.
    // «valid until <paid_through>» is not said of a key whose capabilities are still closed.
    statusPaidThrough: c.license.statusPaidThrough,
    // The key message states only the paid period: its own steps say how to activate.
    statusPaidThroughKey: c.licenseV2.statusPaidThrough,
    // A server that gave no name of its own, in the activation and move notices.
    unnamedServer: c.common.unnamedServer,
    // The {{PLAN}} value of the plan-change notices: the edition, how it is billed, and its modules.
    planMonthly: c.planChange.monthly,
    planYearly: c.planChange.yearly,
    planModules: c.planChange.modules,
    planNoModules: c.planChange.noModules,
  }),
  core: () => ({}),
}

/**
 * Placeholders each rendered template is allowed to contain — the union of the
 * ones the block list writes and the ones a copy string carries (LICENSEE lives
 * inside `license.greeting`, not in a block). The build asserts the rendered
 * output against this set in BOTH directions: an unknown marker would ship
 * `{{FOO}}` to a customer, and a missing one means the runtime is substituting
 * something the template stopped asking for.
 */
/**
 * The licence shapes' placeholder sets are DERIVED from the same two booleans
 * that build their bodies, not listed again. A hand-written second list is how a
 * template grows a marker its contract does not declare — and build.mjs asserts
 * the rendered output against this set in both directions, so the two lists
 * disagreeing would be a red gate rather than a bad email, which is the good
 * outcome and still one nobody has to reach.
 */
function licensePlaceholders() {
  const out = {}
  for (const shape of LICENSE_SHAPES) {
    out[shape.id] = [
      'LICENSEE',
      'EXPIRY_STATUS',
      ...(shape.download ? ['DOWNLOAD_URL'] : []),
      ...(shape.portal ? ['PORTAL_URL'] : []),
      'LICENSE_SERIAL',
      'KEY_FINGERPRINT',
      ...(shape.activate ? ['EDITION', 'BUSINESS_ID', 'HOLDER_ID', 'LICENSE_ID'] : []),
    ]
  }
  for (const shape of KEY_SHAPES) {
    out[shape.id] = ['LICENSEE', 'EDITION', 'ACTIVATION_KEY', 'EXPIRY_STATUS', ...(shape.portal ? ['PORTAL_URL'] : [])]
  }
  return out
}

/**
 * The markers a SUBJECT may carry. Only the Worker's renderer substitutes a subject, and only these: the
 * edition's own name, from a closed set in the signed license, never anything a customer or a request typed.
 */
export const SUBJECT_PLACEHOLDERS = {
  ...Object.fromEntries(KEY_SHAPES.map(({ id }) => [id, ['EDITION']])),
  licensePlanChanged: ['EDITION'],
  licenseRestored: ['EDITION'],
}

export const ALLOWED_PLACEHOLDERS = {
  signin: ['VERIFY_URL'],
  ...licensePlaceholders(),
  licenseRenewed: ['LICENSEE', 'PAID_THROUGH'],
  licenseRefunded: ['LICENSEE', 'REFUND_DATE'],
  licensePlanChanged: ['LICENSEE', 'EDITION', 'PAID_THROUGH'],
  licenseRestored: ['LICENSEE', 'EDITION', 'REFUND_DATE', 'PAID_THROUGH'],
  renewalFailed: ['LICENSEE', 'EDITION', 'PAID_THROUGH', 'WORKS_UNTIL', 'PORTAL_URL'],
  changeConfirmed: ['EFFECTIVE_DATE', 'PLAN', 'PLAN_URL'],
  changeConfirmedNoPlan: ['EFFECTIVE_DATE', 'PLAN_URL'],
  changeScheduled: ['EFFECTIVE_DATE', 'PLAN', 'PLAN_URL'],
  changeScheduledNoPlan: ['EFFECTIVE_DATE', 'PLAN_URL'],
  changeCanceled: ['EFFECTIVE_DATE', 'PLAN_URL'],
  changePaymentFailed: ['EFFECTIVE_DATE', 'PLAN_URL'],
  changeWithdrawn: ['EFFECTIVE_DATE', 'PLAN_URL'],
  ticketReply: ['TICKET_SUBJECT', 'REPLY', 'TICKET_URL'],
  v2ActivationAlert: ['LICENSEE', 'EDITION', 'HOSTNAME', 'ACTIVATED_AT', 'PORTAL_URL'],
  v2TransferAlert: ['LICENSEE', 'EDITION', 'OLD_HOSTNAME', 'NEW_HOSTNAME', 'TRANSFERRED_AT', 'PORTAL_URL'],
  invite: ['ACCEPT_URL', 'EXPIRES_AT'],
  // ⛔ EVERY ONE OF THESE HAS TO APPEAR IN BOTH THE HTML AND THE PLAIN TEXT, which the build checks
  // per medium rather than over their union. That is not pedantry about markers: a plain-text body
  // is not a summary of the email, it IS the email for whoever reads it that way, and an invitation
  // whose text half never says WHICH organization or WHICH role is an invitation to nothing in
  // particular.
  portalInvite: ['ACCEPT_URL', 'EXPIRES_AT', 'ORG_NAME', 'ROLE', 'INVITER'],
  ...Object.fromEntries(SESSION_KINDS.map(({ id }) => [id, ['SESSION_NAME', 'SESSION_URL']])),
}
