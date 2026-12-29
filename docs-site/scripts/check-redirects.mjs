#!/usr/bin/env node
// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// test:redirects checks that every URL the built site itself offers answers 200, or one 301 to a 200 page.
//
// The language and version pickers and the hreflang alternates of every generated REST page list a
// copy per locale that was never built. Search Console reported those as 404s on 2026-10-20. A
// published URL keeps working, so each one gets a 301 to the page that exists
// (scripts/gen-redirects.mjs writes them into public/_redirects).
//
// The snapshot at /2026-06/ is retired and its pages are gone, but every URL it had keeps
// working: hand-written splat rules in public/_redirects send /2026-06/<slug>/ and
// /<locale>/2026-06/<slug>/ to the same page at the current version. This also proves that, for
// every page the site builds, in every locale.
//
// The nine pages under /explanation/positioning/ are withdrawn. The rules
// send every URL they had, in every language, to the explanation overview in the same language, and
// this proves it for each of them.
//
// This reads dist/, the tree that is deployed. Its model of _redirects is the two forms the file
// uses: an exact path and a `/prefix/*` splat with `:splat` in the target. Anything else is a rule
// this check cannot read, and it says so instead of passing. The order and the limits are the
// platform parser's own (see the comment above the order check): this file once passed 449 rules
// that wrangler dev honored only up to the 100th.
//
//   0  clean · 1  finding · 2  could not look

import { readdir, readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import { PUBLISHED_LOCALES } from '../src/site-locales.mjs'

const DIST = fileURLToPath(new URL('../dist', import.meta.url))
const HOST = 'https://docs.olivares.ai'
// Workers static assets: https://developers.cloudflare.com/workers/static-assets/redirects/
const MAX_STATIC = 2000
const MAX_DYNAMIC = 100
const MAX_RULE_CHARS = 1000
// public/_redirects sends each withdrawn page to
// the explanation overview in the same language.
const WITHDRAWN = {
  dir: 'explanation/positioning',
  slugs: [
    'analyst-vocabulary', 'claude-apps-gateway-co-deployment', 'governing-subscription-authed-agents',
    'higher-education-and-research', 'market-context-and-sources', 'vs-control-towers',
    'vs-llm-observability', 'vs-witnessai', 'where-olivares-fits-vs-your-gateway',
  ],
}
// Short addresses that never were a page: [address, page]. Each answers 301 to that page in the same
// language, with and without the trailing slash.
const SHORT_ADDRESSES = [['editions', 'explanation/open-core-and-licensing']]
// Pages withheld from the public Community export must redirect to their public successors
// when absent from dist/ (and must NOT have redirect rules when present in dist/, checked above).
// Keep in sync with docs-site/scripts/gen-redirects.mjs.
const WITHHELD_FALLBACKS = [
  ['explanation/work-plane', 'explanation/architecture/overview'],
  ['how-to/build-a-workflow', 'reference/modules/overview'],
  ['how-to/claude-code-enterprise-otel', 'how-to/connectors/otel-genai'],
  ['how-to/connectors/sso-scim-identity', 'explanation/architecture/where-it-fits-with-your-idp'],
  ['how-to/cookbook/budgets-and-finops-guardrails', 'how-to/connectors/anthropic-admin-plane'],
  ['how-to/cookbook/drift-triage', 'how-to/govern-and-approve'],
  ['how-to/cookbook/push-to-siem', 'reference/modules/overview'],
  ['how-to/finops-admission', 'how-to/connectors/anthropic-admin-plane'],
  ['how-to/forward-audit-to-splunk', 'reference/modules/overview'],
  ['how-to/govern-postgres-content', 'how-to/connectors/pgaudit'],
  ['how-to/govern-your-file-server', 'reference/modules/overview'],
  ['how-to/governed-data-for-claude', 'how-to/run-claude-code-with-olivares'],
  ['how-to/manage-as-code', 'reference/modules/xix-api-manage-as-code'],
  ['reference/events', 'reference/modules/overview'],
  ['reference/model-gateway-contract', 'reference/providers-and-tools'],
  ['reference/modules/claude-policy', 'how-to/connectors/claude-code-hooks-pep'],
  ['reference/modules/claudeadoption', 'how-to/connect-claude-code'],
  ['reference/modules/eventing', 'reference/modules/overview'],
  ['reference/modules/i-inventory', 'reference/modules/overview'],
  ['reference/modules/iii-access-map', 'reference/modules/overview'],
  ['reference/modules/inferenceproxy', 'reference/modules/overview'],
  ['reference/modules/iv-orchestration', 'reference/modules/overview'],
  ['reference/modules/ix-security', 'explanation/security/security-model'],
  ['reference/modules/observability', 'how-to/monitor-with-prometheus'],
  ['reference/modules/posture-export', 'reference/modules/overview'],
  ['reference/modules/recording', 'reference/modules/ii-sessions'],
  ['reference/modules/reporting', 'reference/modules/overview'],
  ['reference/modules/session-cockpit', 'reference/modules/ii-sessions'],
  ['reference/modules/siemforward', 'reference/modules/overview'],
  ['reference/modules/skills', 'reference/modules/overview'],
  ['reference/modules/sourcescope', 'reference/modules/overview'],
  ['reference/modules/v-capabilities', 'how-to/connectors/mcp-governance'],
  ['reference/modules/vii-deploy', 'reference/modules/overview'],
  ['reference/modules/viii-knowledge', 'reference/modules/overview'],
  ['reference/modules/x-models', 'reference/providers-and-tools'],
  ['reference/modules/xi-finops', 'reference/modules/overview'],
  ['reference/modules/xii-evals', 'reference/modules/overview'],
  ['reference/modules/xiii-compliance', 'explanation/eu-ai-act-evidence'],
  ['reference/modules/xiv-catalog', 'reference/modules/overview'],
  ['reference/modules/xv-notify', 'reference/modules/overview'],
  ['reference/modules/xvi-voice', 'reference/modules/overview'],
  ['reference/modules/xvii-sandbox', 'reference/modules/overview'],
  ['reference/modules/xviii-redteam', 'reference/modules/overview'],
  ['reference/modules/xxi-executive-dashboards', 'reference/modules/overview'],
  ['reference/modules/xxii-health', 'reference/modules/overview'],
  ['reference/modules/xxiii-fine-tuning', 'reference/modules/overview'],
  ['reference/modules/xxiii-model-operations', 'reference/modules/overview'],
  ['reference/siem-telemetry-egress', 'reference/modules/overview'],
]
// Retired or graduated pre-1.0 OpenAPI operation URLs removed from the Community contracts must
// redirect in one hop per locale to their public successors (same language where translated, else
// English) when absent from dist/. Keep in sync with docs-site/scripts/gen-redirects.mjs.
const RETIRED_API_FALLBACKS = [
  ['reference/api-beta/operations/v1maccessmapattack-pathssummary', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1maccessmapdrift', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1mcapabilitiesserversid', 'how-to/connectors/mcp-governance'],
  ['reference/api-beta/operations/v1mclaude-policysurfacedistribution', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1mcompliancedepthccmsnapshots', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1mcompliancedepthccmsnapshotsid', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1mcompliancedepthus-lawid/delete', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1mcompliancenis2incidentsid/delete', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1meventingdead-letters', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1meventingsubscriptionsid/get', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1mfinopsadmissionreconciliation', 'how-to/connectors/anthropic-admin-plane'],
  ['reference/api-beta/operations/v1mfinopsadmissionreserve', 'how-to/connectors/anthropic-admin-plane'],
  ['reference/api-beta/operations/v1mfinopscost-centersid/put', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1mfinopsmodel-rates/post', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1mfinopsmodel-ratesid/delete', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1mgovernanceapprovalsiddecisions/post', 'reference/api/operations/v1mgovernanceapprovalsiddecisions/post'],
  ['reference/api-beta/operations/v1mgovernanceapprovalsreview-quality', 'reference/api/operations/v1mgovernanceapprovalsreview-quality'],
  ['reference/api-beta/operations/v1mgovernancepdpactive/delete', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1mhealthchecks/post', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1mhealthincidents', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1minventoryentitieskindidobservations', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1mknowledgecontext-policies/get', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1mknowledgedlprulesid', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1mknowledgeprompts/post', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1mknowledgepromptsidrevisions/get', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1mmodelsfinetune-jobs/post', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1mmodelsinference-deployments/post', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1mmodelsmodel-groups/get', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1mmodelsmodel-versionsid', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1mmodelsmodels', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1mmodelsrouting-policies/get', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1mnotifymatch-types', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1mnotifyroutesid/put', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1mrecordingsessionsidreplay', 'reference/modules/ii-sessions'],
  ['reference/api-beta/operations/v1mreportingreportstype', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1msecuritycasesid/patch', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1msecuritycasesidexport', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1msecurityfindingsid/get', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1msecuritysafety-posture', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1msessionschannelsidgrantsgrant_idrevoke', 'reference/modules/ii-sessions'],
  ['reference/api-beta/operations/v1msessionsdeliveriesidack', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1msessionsmessagesid', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1msessionsprotocol-bindingsid', 'reference/modules/ii-sessions'],
  ['reference/api-beta/operations/v1msessionsprovider-accounts/post', 'reference/modules/ii-sessions'],
  ['reference/api-beta/operations/v1msessionsprovider-profilesrefhost-tools', 'reference/api/operations/v1msessionsprovider-profilesrefhost-tools'],
  ['reference/api-beta/operations/v1msessionsrunsrefname', 'reference/api/operations/v1msessionsrunsrefname'],
  ['reference/api-beta/operations/v1msessionstemplatesidduplicate', 'reference/modules/ii-sessions'],
  ['reference/api-beta/operations/v1msessionswork-itemsidleaserenew', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1msessionsworkspacesreffilesmove', 'reference/api/operations/v1msessionsworkspacesreffilesmove'],
  ['reference/api-beta/operations/v1msessionsworkspacesrefproject-config', 'reference/api/operations/v1msessionsworkspacesrefproject-config'],
  ['reference/api-beta/operations/v1msourcescopeworkspace-connectorsid/get', 'reference/modules/overview'],
  ['reference/api-beta/operations/v1mvoicesessionsref', 'reference/modules/overview'],
  ['reference/api/operations/getssoidp', 'explanation/architecture/where-it-fits-with-your-idp'],
  ['reference/api/operations/puttenantssoconfig', 'explanation/architecture/where-it-fits-with-your-idp'],
  ['reference/api/operations/testssoconfig', 'explanation/architecture/where-it-fits-with-your-idp'],
  ['reference/api/operations/testssoidp', 'explanation/architecture/where-it-fits-with-your-idp'],
  ['reference/api/operations/testtenantssoidp', 'explanation/architecture/where-it-fits-with-your-idp'],
  ['reference/api/operations/updatemcpgatewayserver', 'how-to/connectors/mcp-governance'],
]

async function* walk(dir) {
  for (const e of await readdir(dir, { withFileTypes: true })) {
    const p = `${dir}/${e.name}`
    if (e.isDirectory()) yield* walk(p)
    else yield p
  }
}

function parseRules(text) {
  const rules = []
  for (const raw of text.split('\n')) {
    const line = raw.trim()
    if (!line || line.startsWith('#')) continue
    const [src, dst, status] = line.split(/\s+/)
    if (!src || !dst || !status || /:(?!splat\b)\w/.test(src + dst) || (src.includes('*') && !src.endsWith('/*'))) {
      throw new Error(`cannot read the _redirects rule: ${line}`)
    }
    rules.push({ src, dst, status: Number(status), splat: src.endsWith('/*'), len: line.length })
  }
  return rules
}

/** The rule's target for this URL, or null when the rule does not match it. */
function applyRule(rule, url) {
  if (!rule.splat) return rule.src === url ? rule.dst : null
  const prefix = rule.src.slice(0, -1)
  return url.startsWith(prefix) ? rule.dst.replace(':splat', url.slice(prefix.length)) : null
}

async function main() {
  const pages = new Set()
  const offered = new Map() // URL a built page offers -> the first page offering it
  const files = []
  for await (const f of walk(DIST)) files.push(f)
  for (const f of files) {
    if (f.endsWith('/index.html')) pages.add(f.slice(DIST.length, -'index.html'.length))
  }
  for (const f of files) {
    if (!f.endsWith('.html') || f.endsWith('/404.html')) continue
    const html = await readFile(f, 'utf8')
    for (const [, v] of html.matchAll(/\b(?:href|value|content)="([^"]*)"/g)) {
      const path = (v.startsWith(`${HOST}/`) ? v.slice(HOST.length) : v).replace(/[?#].*$/, '')
      if (path.startsWith('/') && !path.startsWith('//') && path.endsWith('/') && !offered.has(path)) {
        offered.set(path, f.slice(DIST.length))
      }
    }
  }

  const rules = parseRules(await readFile(`${DIST}/_redirects`, 'utf8'))
  const findings = []
  const lookup = (url) => {
    for (const r of rules) {
      const to = applyRule(r, url)
      if (to !== null) return { r, to }
    }
    return null
  }

  for (const [url, from] of offered) {
    if (pages.has(url)) continue
    const hit = lookup(url)
    if (!hit) findings.push(`${url} answers 404 (offered by ${from})`)
    else if (hit.r.status !== 301) findings.push(`${url} answers ${hit.r.status}, not 301`)
    else if (!pages.has(hit.to)) findings.push(`${url} redirects to ${hit.to}, which is not a page`)
  }
  for (const url of pages) {
    const hit = lookup(url)
    if (hit) findings.push(`the rule ${hit.r.src} would redirect the built page ${url}`)
  }
  // The retired snapshot: each of its URLs must answer 301 and end on the built page of the same slug and language.
  const RETIRED = '2026-06'
  const follow = (url) => {
    let cur = url
    for (let hop = 0; hop < 4 && !pages.has(cur); hop++) {
      const hit = lookup(cur)
      if (!hit || hit.r.status !== 301) return null
      cur = hit.to
    }
    return pages.has(cur) ? cur : null
  }
  const slugsOf = new Set()
  for (const url of pages) {
    const parts = url.split('/').filter(Boolean)
    if (PUBLISHED_LOCALES.includes(parts[0])) parts.shift()
    slugsOf.add(parts.join('/'))
  }
  for (const slug of slugsOf) {
    for (const loc of ['', ...PUBLISHED_LOCALES]) {
      const old = `/${[loc, RETIRED, slug].filter(Boolean).join('/')}/`
      const end = follow(old)
      if (end === null) findings.push(`${old} (retired snapshot) does not end on a built page through 301 rules`)
      else {
        // The same slug in the same language as the old URL, wherever that language's page is built:
        // a rule that drops or changes the language is a wrong redirect. Only a page the language
        // lacks (generated REST pages exist in English alone) may end on its English page.
        const inLang = `/${[loc, slug].filter(Boolean).join('/')}`.replace(/\/?$/, '/')
        const want = pages.has(inLang) ? inLang : `/${slug}`.replace(/\/?$/, '/')
        if (end !== want) findings.push(`${old} (retired snapshot) ends on ${end}, not on ${want}`)
      }
    }
  }
  // Every URL of a withdrawn page, in every language, and the
  // directory itself must answer 301 and end on the explanation overview in the same language.
  for (const loc of ['', ...PUBLISHED_LOCALES]) {
    const want = `/${[loc, 'explanation'].filter(Boolean).join('/')}/`
    for (const slug of ['', ...WITHDRAWN.slugs]) {
      const old = `/${[loc, WITHDRAWN.dir, slug].filter(Boolean).join('/')}/`
      const end = follow(old)
      if (end !== want) findings.push(`${old} (withdrawn) ends on ${end ?? 'no built page'}, not on ${want}`)
    }
    const bare = `/${[loc, WITHDRAWN.dir].filter(Boolean).join('/')}`
    if (lookup(bare)?.to !== want) findings.push(`${bare} without a trailing slash has no 301 rule to ${want}`)
  }
  for (const [short, page] of SHORT_ADDRESSES) {
    for (const loc of ['', ...PUBLISHED_LOCALES]) {
      const want = `/${[loc, page].filter(Boolean).join('/')}/`
      const bare = `/${[loc, short].filter(Boolean).join('/')}`
      for (const url of [bare, `${bare}/`]) {
        const end = follow(url)
        if (end !== want) findings.push(`${url} (short address) ends on ${end ?? 'no built page'}, not on ${want}`)
      }
    }
  }
  if (!lookup(`/${RETIRED}`) || !PUBLISHED_LOCALES.every((l) => lookup(`/${l}/${RETIRED}`))) {
    findings.push(`/${RETIRED} or /<locale>/${RETIRED} without a trailing slash has no rule`)
  }
  for (const l of PUBLISHED_LOCALES) {
    if (!rules.some((r) => !r.splat && r.src === `/${l}` && r.dst === `/${l}/` && r.status === 301)) {
      findings.push(`/${l} has no 301 rule to /${l}/`)
    }
  }
  for (const [oldSlug, targetSlug] of WITHHELD_FALLBACKS) {
    for (const loc of ['', ...PUBLISHED_LOCALES]) {
      const src = `/${[loc, oldSlug].filter(Boolean).join('/')}/`
      if (pages.has(src)) continue
      const inLang = `/${[loc, targetSlug].filter(Boolean).join('/')}/`
      const want = pages.has(inLang) ? inLang : `/${targetSlug}/`
      if (!pages.has(want)) {
        findings.push(`${src} (withheld) targets ${want}, which is not a built page`)
        continue
      }
      const hit = lookup(src)
      if (!hit || hit.r.status !== 301 || hit.to !== want) {
        findings.push(`${src} (withheld) should 301 to ${want}, got ${hit ? `${hit.r.status} -> ${hit.to}` : '404'}`)
      }
    }
  }
  for (const [oldSlug, targetSlug] of RETIRED_API_FALLBACKS) {
    for (const loc of ['', ...PUBLISHED_LOCALES]) {
      const src = `/${[loc, oldSlug].filter(Boolean).join('/')}/`
      if (pages.has(src)) continue
      const inLang = `/${[loc, targetSlug].filter(Boolean).join('/')}/`
      const want = pages.has(inLang) ? inLang : `/${targetSlug}/`
      if (!pages.has(want)) {
        findings.push(`${src} (retired API) targets ${want}, which is not a built page`)
        continue
      }
      const hit = lookup(src)
      if (!hit || hit.r.status !== 301 || hit.to !== want) {
        findings.push(`${src} (retired API) should 301 to ${want}, got ${hit ? `${hit.r.status} -> ${hit.to}` : '404'}`)
      }
    }
  }
  // The platform's parser (workers-shared parseRedirects, which wrangler dev runs too) counts every
  // rule after the FIRST splat as dynamic, wildcard or not, and drops everything past the 100th
  // dynamic rule. Measured with wrangler dev on 2026-11-02: with `/cli/*` on the first line, the
  // 101st rule and every one after it answered 404.
  const firstSplat = rules.findIndex((r) => r.splat)
  const statics = firstSplat === -1 ? rules.length : firstSplat
  const lateStatics = rules.slice(Math.max(firstSplat, 0)).filter((r) => !r.splat)
  if (firstSplat !== -1 && lateStatics.length) {
    findings.push(`${lateStatics.length} exact rules come after the first splat rule (${rules[firstSplat].src}) and count as dynamic; first: ${lateStatics[0].src}`)
  }
  if (statics > MAX_STATIC) findings.push(`${statics} exact rules exceed the limit of ${MAX_STATIC}`)
  if (firstSplat !== -1 && rules.length - firstSplat > MAX_DYNAMIC) {
    findings.push(`${rules.length - firstSplat} rules from the first splat on exceed the limit of ${MAX_DYNAMIC}, the rest are ignored`)
  }
  const seen = new Set()
  for (const r of rules) {
    if (seen.has(r.src)) findings.push(`duplicate rule for ${r.src}, the platform ignores the second`)
    seen.add(r.src)
    if (r.len > MAX_RULE_CHARS) findings.push(`a rule of ${r.len} characters exceeds ${MAX_RULE_CHARS}: ${r.src}`)
  }

  if (findings.length) {
    console.error(`✗ check-redirects: ${findings.length} finding(s), first ${Math.min(10, findings.length)}:`)
    for (const f of findings.slice(0, 10)) console.error(`  ${f}`)
    console.error('  fix: node scripts/gen-redirects.mjs, commit public/_redirects, rebuild')
    process.exit(1)
  }
  console.log(`✓ check-redirects: ${offered.size} URLs offered by ${pages.size} built pages resolve (${rules.length} rules)`)
}

main().catch((e) => {
  console.error(`check-redirects: could not look: ${e.message}`)
  process.exit(2)
})
