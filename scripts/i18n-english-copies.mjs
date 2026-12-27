// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import fs from 'node:fs'
import path from 'node:path'

// Engineer/Business bundles are excluded from the Community ratchet. Unknown/new
// bundles default to Community, so adding a folder cannot silently bypass it.
export const PAID_FEATURES = new Set(
  `access-map adoption agent-artifacts alerting api-playground ask capabilities catalog claude-policy cockpit communications compliance compliance-packs dictation estate evals eventing executive finops health helpdesk inference-proxy inventory knowledge model-ops models observability platforms protocol-bindings rate-limits reach redteam reporting sandbox security skills usage voice work workspace-templates`.split(
    ' ',
  ),
)

// Engineer/Business folders whose catalogs are translated and held at zero, like
// Community's. The other PAID_FEATURES folders are neither counted nor gated here.
export const TRANSLATED_PAID = new Set([
  'evals',
  'finops',
  'helpdesk',
  'knowledge',
  'model-ops',
  'models',
  'protocol-bindings',
])

// Product names, protocol names, literal CLI values and examples retain their
// spelling. Whole values only: prose containing a product name is still checked.
const KEPT_ENGLISH = new Set(
  `Commit|Rebase|Squash|Pull request|Pull requests|Push|Lint|Webhooks|Wiki|Slug|Passkey|Token|Tokens|PII|Jailbreak|Guardian|Helpdesk|Olivares|Olivares AI|Community|Engineer|Business|Enterprise|Biz|Eng|Ent|GA|Claude Code|Claude remote-control|Claude stream-json|Codex|Codex app-server|Gemini|Google|Cursor|Cloudflare|Regulated Operations|AI Runtime Security|Compliance Packs|Identity & Scale|Antigravity|Mistral Vibe|Muse Code|Qwen Code|Kimi Code|GLM Agent|GitHub Copilot|Antigravity ACP|Gemini CLI|Gemini CLI ACP|Cursor CLI|Cursor CLI ACP|Grok ACP|Grok Build|OpenCode|OpenCode ACP|OpenAI|Anthropic|Ollama|xAI|AI|Git|GitHub|GitLab|Gitea|Forgejo|SSH|API|URL|JSON|OK|Android|Firefox|Linux|Windows|macOS|AGENTS.md|Acme Corp|GPG .prov|OpenSSF Scorecard|Scorecard|Syslog|MCP|ABAC|CEF|CPU|DBG|DEBUG|DLP|ERR|ERROR|ID|INF|INFO|IRF|LEEF|OCSF|PATCH|PEP|PID|PKCE|PKCE S256|REC|RESTORE|SBOM|SHA|SHA-256|WARN|WRN|Tab|Esc|Ctrl+C|OLIVARES_LICENSE|OLIVARES_LICENSE_PATH|PATH, HOME, TERM|ref|src, docs|olst_…|governance:policy:admin|Remote-control|Anthropic External Keys (CMEK)|Anthropic Workload Identity Federation|Authorization Server Metadata (RFC 8414)|OAuth 2.0 Security BCP (RFC 9700)|Protected Resource Metadata|Protected Resource Metadata (RFC 9728)|Resource Indicators (RFC 8707)|PKCE (RFC 7636)|SCIM 2.0 (RFC 7644)|cert-manager (CNCF)|Lobe Icons|Simple Icons|ACP Registry|Whisper|MIT|CC0 1.0|Apache 2.0|SIL OFL 1.1|5 min {{five}} · 15 min {{fifteen}}|Ctrl|Enter|PR #{{number}}|p95 · 24 h|p95|Anthropic API|ACL|SLA|A/B|Top K|Kappa|Flex|DELETE|PURGE|ROLLBACK|bare-key|certificate-pki|sigstore-keyless|AIBOM|CycloneDX (JSON)|SPDX 3.0.1 (JSON)|Markdown (.md)|{ "mediaType": "…", … }`.split(
    '|',
  ),
)

// These are also correctly spelled words in the target language, not fallback
// translations. Keep this locale-specific; e.g. French "Description" is valid,
// Japanese "Description" is not.
const SHARED_WORDS = {
  de: 'Passkeys|Minimal|Terminal {{number}}|Version {{version}}|Branch|Engine|Export|Governance|Passphrase|Repository|Terminals|Budgets|in {{name}}|Agent|Browser|Budget|Client|Code|Container|Detail|Details|Distribution|Edition|Element|Filter|Generator|Host|Index|Isolation|Name|Navigation|Normal|Operator|Optional|Optional.|Orange|Person|Person {{ref}}|Plan|Population|Port|Server|Server {{ref}}|Status|System|Terminal|Text|Transport|Verb|Version|Website|Dimension|Dimension: {{dim}}|Route|Generation|Graph|Limit|Limit (USD)|Global|Team|Gateway|Beta|Chargeback|Dashboards|Person: {{person}}|Median|Port (TCP)|Cockpit|Eval|Evals|Baseline|Gate|Debug|Info|Release|Secrets|Tags|Chunk|Chunks|Prompt|Prompts|Revision|Suite|Label|Regression|Scorecards|Standard|Batch|Routing|Scans|EU|in {{ws}}',
  es: 'Kill switch|Terminal {{number}}|Actor|Base|Color|Control|Editor|Error|Factor|General|No|Normal|Plan|Roles|Selector|Terminal|Total|Global|Beta|Gate|Prompt|Prompts|Suite',
  fr: 'Console|Terminal {{number}}|Minimal|Architectural|Infrastructure|Budgets|Usage|Communications|Version {{version}}|Audit|Anomalies|Surface|Verdict|Action|Actions|Administration|Adoption|Agent|Agents|Arguments|Assistant|Attribution|Base|Budget|Client|Code|Collection|Configuration|Conversation|Conversations|Date|Description|Destination|Direct|Distribution|Document|Documents|Effort|Extensions|Image {{n}}|Index|Instance|Isolation|Justification|Long|Message|Messages|Mode|Module|Module...|Modules|Native|Navigation|Normal|Note|Notes|Notifications|Observations|Orange|Orchestration|Page|Parent|Pause|Permission|Permissions|Phases|Plan|Population|Port|Posture|Provenance|Publications|Question|Secret|Secrets|Session|Session {{ref}}|Sessions|Signature|Source|Surfaces|Terminal|Total|Trace|Transition|Transport|Type|Version|Via|agent {{ref}}|sessions|via|{{count}} agent|{{count}} agents|{{count}} note|{{count}} notes|{{page}} ({{count}} message)|{{page}} ({{count}} messages)|Page {{page}} · {{count}} message|Page {{page}} · {{count}} messages|{{n}} session|{{n}} sessions|Dimension|Direction|source|Global|Cause|Instances|Active|public|secret|agent|session|Traces|Machine (SSH)|Port (TCP)|Cockpit|Gate|Invitations|Activation|Confinement|Intact|Service (API)|Classification|Public|Score|Suite|Standard|{{count}} session|{{count}} sessions|Versions|Absent|Admission',
  it: 'Kill switch|Console|Driver|Governance|Passphrase|Red team|Repository|in {{name}}|Account|Base|Browser|Budget|Client|Container|File|No|Server|Server {{ref}}|Password|Email|{{count}} file|Team|Gateway|Beta|Chargeback|Input|Output|Cockpit|Baseline|Gate|Debug|Info|Release|Database|Provider|Workspace|Chunk|Prompt|Query|Suite|Batch|Routing|Standard|in {{ws}}|Editor',
  pt: 'Kill switch|Terminal {{number}}|Console|Base|Editor|Normal|Terminal|Total|Via|via|Global|Gateway|Beta|Cockpit|Gate|Prompt|Prompts|Suite|Item|{{count}} item',
  ja: 'EU',
  ko: 'EU',
  ru: 'Kill switch',
  uk: 'Kill switch',
}

// The registered edition names are product names: the same words in every language, as a whole
// value only. Prose around them is still checked.
const EDITION_NAMES = new Set([
  'Olivares AI Community',
  'Olivares AI Engineer',
  'Olivares AI Business',
])

export function flattenStrings(value, prefix = '', result = {}) {
  if (typeof value === 'string') result[prefix] = value
  else if (value && typeof value === 'object')
    for (const [key, child] of Object.entries(value))
      flattenStrings(child, prefix ? `${prefix}.${key}` : key, result)
  return result
}

export function keptEnglish(value, lang) {
  // cron keeps its name in every language; the rest is its expression and its time zone.
  if (value === 'Cron {{expr}} ({{tz}})') return true
  if (value === '{{value}} tokens' && ['es', 'pt'].includes(lang)) return true
  // «tok» abbreviates «token», which es, it and pt keep as a loanword (Token is kept English above).
  if (
    (value === '{{value}} tok' || value === 'Σ {{value}} tok') &&
    ['es', 'it', 'pt'].includes(lang)
  )
    return true
  if (
    KEPT_ENGLISH.has(value) ||
    EDITION_NAMES.has(value) ||
    (SHARED_WORDS[lang] ?? '').split('|').includes(value)
  )
    return true
  // An address, a path, an e-mail address, or the shape of an id (osn_…).
  if (/^(?:https?:\/\/\S+|\/[\w./-]+|[\w.+-]+@[\w.-]+|[a-z]+_…)$/.test(value))
    return true
  const text = value
    .replace(/{{.*?}}/g, '')
    .replace(/<\/?[\w]+\s*\/?>/g, '')
    .trim()
  return (
    !/[a-z]/i.test(text) ||
    /^(?:CPU|AAL|Olivares AI|SLSA Build|ms|s|B|KB|MB|GB|TB)$/.test(text) ||
    value ===
      '{{method}} {{endpoint}} · HTTP {{status}}{{codePart}}{{requestPart}}'
  )
}

export function scanEnglishCopies(root) {
  const locales = path.join(root, 'web/src/lib/i18n/locales')
  const langs = fs
    .readdirSync(locales)
    .filter(
      (l) => l !== 'en' && fs.statSync(path.join(locales, l)).isDirectory(),
    )
    .sort()
  const result = Object.fromEntries(
    langs.map((l) => [l, { community: {}, paid: {}, translatedPaid: {}, navigation: {} }]),
  )
  const sources = fs
    .readdirSync(path.join(locales, 'en'))
    .filter((f) => f.endsWith('.json'))
    .map((f) => ({
      en: path.join(locales, 'en', f),
      target: (l) => path.join(locales, l, f),
      group: f === 'nav.json' ? 'navigation' : 'community',
    }))
  function walk(dir) {
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      const file = path.join(dir, entry.name)
      if (entry.isDirectory()) walk(file)
      else if (entry.name === 'en.json') {
        const feature = path
          .relative(path.join(root, 'web/src/features'), file)
          .split(path.sep)[0]
        sources.push({
          en: file,
          target: (l) => path.join(dir, `${l}.json`),
          group: !PAID_FEATURES.has(feature)
            ? 'community'
            : TRANSLATED_PAID.has(feature)
              ? 'translatedPaid'
              : 'paid',
        })
      }
    }
  }
  walk(path.join(root, 'web/src/features'))
  for (const source of sources) {
    const en = flattenStrings(JSON.parse(fs.readFileSync(source.en, 'utf8')))
    for (const lang of langs) {
      const file = source.target(lang)
      // A missing locale file is the parity check's diagnostic, not a crash here.
      if (!fs.existsSync(file)) continue
      const translated = flattenStrings(
        JSON.parse(fs.readFileSync(file, 'utf8')),
      )
      for (const [key, value] of Object.entries(translated)) {
        // The language hint names every language in its own language, so it is the
        // same in every catalog: data, as check-source-language.py treats it.
        if (
          path.basename(file) === 'settings.json' &&
          key === 'general.languageHint'
        )
          continue
        const english =
          en[key] ?? en[key.replace(/_(zero|two|few|many)$/, '_other')]
        if (value === english && !keptEnglish(value, lang))
          result[lang][source.group][`${path.relative(root, file)}:${key}`] =
            value
      }
    }
  }
  return result
}

export function checkEnglishCopies(root) {
  const baseline = JSON.parse(
    fs.readFileSync(
      path.join(root, 'scripts/i18n-english-baseline.json'),
      'utf8',
    ),
  )
  const copies = scanEnglishCopies(root)
  // The Community export ships this baseline but withholds most Engineer and Business
  // catalogs: there, a listed copy whose catalog the tree does not hold is not resolved.
  const exported = fs.existsSync(path.join(root, '.olivares-public-export'))
  const held = (key) =>
    fs.existsSync(path.join(root, key.slice(0, key.indexOf(':'))))
  const problems = []
  for (const [lang, groups] of Object.entries(copies)) {
    for (const group of ['community', 'translatedPaid', 'navigation', 'paid']) {
      const actual = Object.keys(groups[group]).sort()
      // The translated Engineer/Business folders have no debt to record: zero by construction.
      const allowed =
        group === 'translatedPaid' ? [] : baseline[lang]?.[group]
      if (!Array.isArray(allowed)) {
        problems.push(`[${lang}/${group}] missing English-copy baseline`)
        continue
      }
      // Community has reached zero. Navigation and the other Engineer/Business folders
      // (paid) retain their recorded debt; new keys fail, and resolved keys must be
      // removed from the baseline, so it only falls.
      if (group === 'community' && allowed.length)
        problems.push(`[${lang}] Community's zero baseline must not increase`)
      for (const key of actual)
        if (!allowed.includes(key))
          problems.push(`[${lang}/${group}] new English copy: ${key}`)
      for (const key of allowed)
        if (!actual.includes(key) && (!exported || held(key)))
          problems.push(`[${lang}/${group}] remove resolved copy: ${key}`)
    }
  }
  return problems
}
