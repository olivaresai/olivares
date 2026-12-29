#!/usr/bin/env node
// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// check-audit-action-labels.mjs: fail when an action that a Community server writes to the audit ledger has
// no label of its own in the console (web/src/features/audit/i18n/en.json, `actions`).
//
// The ledger shows an action through eventLabel (web/src/features/audit/event-label.ts). An action with no
// label falls back to its raw record name ("Governance killswitch reenable"), in every language. This check
// reads the Go sources the way the engine writes an action and holds the label list to them:
//
//   1. `Action: "x.y"` in a record handed to the audit writer;
//   2. a constant or an `action = "x.y"` assignment whose name says action or audit;
//   3. a dotted string passed to an audit helper (HELPERS below; each must still be declared in the source);
//   4. a name built from a prefix and a variable (`"sessions.run." + event`): FAMILIES below names its
//      suffixes, and a prefix that is not declared there fails here, so a new family cannot slip by.
//
// Sources: core/, the modules that core/modulespec/modules.json places in the community edition, and the files
// of cmd/olivares that a Community binary builds (they do not carry the commercial license, and they do not need
// the enterprise build tag). The modules it places in engineer or business are skipped and named in the output.
//
// Exempt, because the console already reads them without a label of their own: `<what>.create|update|delete`
// (verbs.* in the catalog) and `<driver>.approval.allow|ask|deny` (toolApproval.*).
//
// Usage: node scripts/check-audit-action-labels.mjs [--self-test] [--list]
// Pure Node, no dependencies; run from anywhere. rc 0 = every action is labelled, 1 = a label is missing,
// 2 = the check could not look (a tree or a helper is missing).

import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
const LABELS = 'web/src/features/audit/i18n/en.json'

/** A dotted lower-case name: the shape of an audit action. */
const SHAPE = /^[a-z][a-z0-9_-]*(\.[a-z0-9_-]+)+$/
/** Record kinds share the shape; they are not actions. */
const KIND_ROOTS = new Set(['core', 'olivares'])
/** The console reads these without a label of their own (event-label.ts). */
const GENERIC = [/\.(create|update|delete)$/, /^[a-z0-9_]+\.approval\.(allow|ask|deny)$/]

/**
 * Features of a community module or of core/ that are placed in a higher edition. A module cannot
 * be skipped whole when its package also holds a community feature, so these files and action names are
 * skipped by feature, each with its placement. Listed in the output; nothing else is skipped.
 */
export const FILE_EXCLUDES = [
  [/^modules\/sessions\/(communication_|workflow_communication|retirement\.go)/, 'K3 channels, inbox and handoffs (engineer)'],
  [/^modules\/sessions\/(work_|session_work|runtime_work_lease)/, 'K2 work items and leases (engineer)'],
  [/^modules\/sessions\/(collaboration_|connections)/, 'K4 live sharing, X8 connections (business)'],
  [/^modules\/governance\/session_secrets\.go$/, 'X4 secrets that agents use (engineer)'],
  [/^modules\/governance\/claudepolicy/, 'R7 managed policy files (engineer)'],
  [/^modules\/governance\/(scopedadmin|scopedgrant_create|grant_expiry|inheritance_filter|retirement\.go|identitysso|breakglass|approval_changerecord|agentcoreexport)/, 'R20-R23, R30, T9, I4, I8 scoped grants, custom roles, SSO, break-glass (business)'],
  [/^modules\/governance\/(nhilifecycle|ddil|guardian\.go|pdp_|opa\.go|routines\.go)/, 'M5 identities, A12 DDIL, R27 guardian, R20 custom policies, R6 routine policies (engineer, business)'],
]
export const ACTION_EXCLUDES = [
  [/^(sso|caep|scim)\.|^auth\.external\./, 'I4-I7 organization sign-in, CAEP, SCIM (business)'],
  [/^mcp_gateway\./, 'R14 MCP servers managed by administrators (engineer)'],
  [/^(delegation|token)\.exchange$|^delegation\./, 'scoped credentials by token exchange (3.14, contract)'],
  [/^pep_service\.|^(work|orchestration|communication)_session_credential\./, 'K2, K3, R31 service and session credentials (engineer, business)'],
  [/^(group|agent_group)\./, 'I8, I9 groups and departments (business)'],
  [/^source\./, 'P6 source bindings (engineer)'],
  [/^(org|tenant|system)\./, '3.14 several organizations in one deployment (contract)'],
  [/^(access_review|accessgraph)\./, 'R23 access reviews, M1 access map (business, engineer)'],
  [/^(nhi|directory_principal|agent\.binding)\./, 'M5 identity lifecycle (business)'],
  [/^anthropic\./, 'I4 organization identity (business)'],
  [/^recording\./, 'O3 recording of privileged actions (business): core reads the seal record to release frames'],
]

/** Audit helpers: a dotted string among their arguments is an action. `file` limits a generic name to one file. */
export const HELPERS = [
  { name: 'appendAudit' },
  { name: 'appendAuditWithMeta' },
  { name: 'auditAct' },
  { name: 'metaAudit' },
  { name: 'auditAndFinalize' },
  { name: 'externalProvisionAudit' },
  { name: 'auditTOTP' },
  { name: 'auditDR' },
  { name: 'auditDRBackup' },
  { name: 'auditDRRestore' },
  { name: 'auditServerCA' },
  { name: 'auditServerCertificate' },
  { name: 'recordSharedVaultUse' },
  { name: 'appendTenantEvent' },
  { name: 'mintSession' },
  { name: 'auditEvent' },
  { name: 'changeRun' },
  { name: 'applyRunChange' },
  { name: 'auditRunRead' },
  { name: 'appendRunReadAudit' },
  { name: 'auditActivityRead' },
  { name: 'auditPreview' },
  { name: 'audit', file: 'modules/consoleviews/consoleviews.go' },
]

const RUN_EVENTS = [
  'created', 'launched', 'stopping', 'stopped', 'failed', 'resuming', 'resumed', 'resume_aborted',
  'resume_scheduled', 'resume_cancelled', 'resume_rescheduled', 'scheduled_message', 'continuation',
  'continuation_stopped', 'interrupting', 'interrupted', 'declined', 'expired', 'cleaned', 'moved',
  'handed_off', 'limit_reached', 'process_not_found',
]
const WORKSPACE_OPS = [
  'configure', 'configure-setup', 'approve-setup', 'approve-project-config', 'project-config-excluded',
  'register', 'deregister', 'list', 'stat', 'search', 'snapshot', 'mkdir', 'move', 'write', 'delete',
  'delete-recursive', 'read', 'read-denied', 'read-head', 'read-head-denied', 'document-read',
  'document-read-denied', 'document-markdown', 'document-markdown-denied', 'agent', 'agent-denied',
  'archive', 'archive-denied', 'document-convert', 'use-refused', 'source-item', 'git-merge', 'git-rewind',
  'git-ship', 'upgrade-approval-reset',
]
const GITPUBLISH_EFFECTS = ['push', 'pull_request', 'merge', 'issue_comment']
const AGENTTOOLS_ACTS = [
  'detect', 'inventory', 'plan', 'providers', 'job.read', 'install.requested', 'install.replay',
  'remove.requested', 'remove.approved', 'remove.completed', 'signin.start', 'signin.code', 'signin.cancel',
  'model_server.start', 'model_server.stop', 'ollama.start', 'ollama.stop', 'ollama.pull', 'ollama.pull_cancel',
  'ollama.model_remove',
]
const GITPUBLISH_STATES = ['admitted', 'adopted', 'claimed', 'dispatched', 'settled']

/**
 * Names built from a prefix and a variable. `file` is where the prefix is written; the check fails if it is
 * not there any more. `suffixes` is the hand list of what the variable takes: the check cannot read that, so
 * a new suffix of a declared family is the one case it does not catch.
 */
export const FAMILIES = [
  { prefix: 'sessions.run.', file: 'modules/sessions/runtime_ledger.go', suffixes: RUN_EVENTS },
  { prefix: 'sessions.provider_account.', file: 'modules/sessions/provider_account.go', suffixes: ['adopt', 'claim', 'create', 'home_removed', 'metadata_updated', 'renamed', 'retire'] },
  { prefix: 'sessions.provider_record.', file: 'modules/sessions/provider_record.go', suffixes: ['create', 'revoke', 'rotate'] },
  { prefix: 'sessions.terminal.', file: 'modules/sessions/terminal.go', suffixes: ['start', 'command', 'close'] },
  // A session's act on another session or in a channel (AuditAgentAct); the start and the notice are literals.
  { prefix: 'sessions.run.agent_', file: 'modules/sessions/session_delegation.go', suffixes: ['send', 'read', 'interrupt', 'cancel', 'queue', 'channel_list', 'channel_post', 'channel_ack', 'handoff_create', 'handoff_accept', 'handoff_reject', 'handoff_complete'] },
  { prefix: 'sessions.sftp.', file: 'modules/sessions/sftp.go', suffixes: ['issue', 'start', 'end'] },
  { prefix: 'sessions.netfolder.', file: 'modules/sessions/netfolder_api.go', suffixes: ['create', 'delete'] },
  { prefix: 'sessions.workspace.', file: 'modules/sessions/workspace_ledger.go', suffixes: WORKSPACE_OPS },
  { prefix: 'hook.tool.', file: 'modules/sessions/hookpep/claudehookpep.go', suffixes: ['allow', 'ask', 'deny'] },
  { prefix: 'gitpublish.', file: 'modules/gitpublish/audit.go', suffixes: GITPUBLISH_EFFECTS.flatMap((e) => GITPUBLISH_STATES.map((s) => `${e}.${s}`)) },
  // The host tools module (cmd/olivares/internal/agenttoolsapi): each route audits its act by name.
  { prefix: 'agenttools.', file: 'cmd/olivares/internal/agenttoolsapi/module.go', suffixes: AGENTTOOLS_ACTS },
  // The MCP gate's record of a tool call it decided on (GateAuditor.bestEffortAnchor).
  { prefix: 'mcp.tool.', file: 'cmd/olivares/internal/mcpgateway/auditor.go', suffixes: ['allow', 'deny'] },
  // A call to the sessions tools over MCP: one record before it and one with its outcome (appendOrchestrationAudit).
  { prefix: 'mcp.sessions.', file: 'cmd/olivares/agent_orchestration_mcp.go', suffixes: ['session_create', 'session_send', 'session_wait', 'session_read', 'session_list', 'session_interrupt'] },
  // A schedule that the routine policies refused (auditAgentScheduleRefusal).
  { prefix: 'orchestration.session_schedule.', file: 'cmd/olivares/sessionmcp_schedulerules.go', suffixes: ['create', 'update', 'fire'].map((v) => `${v}.routine_policy_denied`) },
  // The outcome of applying the modules the deployment settings turn on (liveActivation.record).
  { prefix: 'deployment.settings.modules.apply.', file: 'cmd/olivares/activation_live.go', suffixes: ['applied', 'refused'] },
  // A session's request to schedule sessions, or a due start, that the rules refused (auditAgentScheduleRefusal).
  { prefix: 'orchestration.session_schedule.', file: 'cmd/olivares/sessionmcp_schedulerules.go', suffixes: ['create', 'update', 'fire'].map((v) => `${v}.routine_policy_denied`) },
]
/**
 * Dynamic expressions the check does not turn into names, each with the reason. The expression is the text
 * after `Action:`, spaces removed. `kind.Name()+".record"` is the engine's evidence record of a kind (read
 * as an internal record by the console); the others pass through the action of a record that was written
 * elsewhere, or belong to the work-item and channel features, whose actions are named by their own constants.
 */
export const DYNAMIC = new Map([
  ['kind.Name()+".record"', 'evidence record of a kind: internal'],
  ['c.Action+".claim"', 'evidence operation of an access-evidence producer: internal'],
  ['op.Action+".settle"', 'evidence operation of an access-evidence producer: internal'],
  ['store.ManagedStopAction+".claim"', 'the managed stop of a session: sessions.run.stop.claim below'],
  ['store.ManagedStopAction+".settle"', 'the managed stop of a session: sessions.run.stop.settle below'],
  ['string(r.desc.Kind.Name())+"."+verb', 'generic create/update/delete of a record kind'],
  ['string(kind)+"."+verb', 'generic create/update/delete of a record kind'],
  ['string(modelAccessKind)+".retire"', 'retirement of a record kind'],
  ['string(l.kind)+"."+change', 'a quick command of a person or of a folder: named in EXTRA below'],
  ['"gitpublish."+s.effect', 'the approval request of a publication, not a ledger record'],
  ['req.Driver+".approval."+string(out.Disposition)', 'a driver\'s tool approval: <driver>.approval.allow|ask|deny, read as toolApproval.*'],
])
/** Names that no source line spells out. */
const EXTRA = [
  'sessions.run.stop.claim', 'sessions.run.stop.settle',
  ...['sessions.quick_command', 'sessions.workspace_command'].flatMap((k) => ['created', 'updated', 'deleted'].map((v) => `${k}.${v}`)),
]
/** Strings of the right shape that the sources hold but the ledger never records as an action. */
export const NOT_ACTIONS = new Map([
  ['sessions.provider.approval', 'the governed action of an approval request, not a ledger record'],
  ['sessions.run.launch', 'the governed action of an approval request, not a ledger record'],
  ['session.start_elsewhere', 'the governed action of an approval request, not a ledger record'],
  ['security.killswitch.reenable', 'the governed action of an approval request; the ledger record is governance.killswitch.reenable'],
  ['claude.tool.use', 'the governed action of an approval request and the target kind of hook.tool.*'],
  ['claude.tool', 'the subject kind of an approval request'],
  ['mcp.tool.call', 'the governed action of an approval request, not a ledger record'],
  ['sourcescope.assignment', 'the governed action of an approval request, not a ledger record'],
  ['olivares.delivery-dispatch', 'a producer name'],
  ['sessions.message_delivery', 'a record kind'],
  ['work.lease.ended', 'a work event type'],
  ['auth.bootstrap', 'a request label'],
  ['auth.session.cookie', 'an authentication method, not a ledger record'],
  ['auth.superadmin.tenant_entry', 'an admission reason, not a ledger record'],
  ['auth.owner_scoped_grant', 'an admission reason, not a ledger record'],
  ['core.action_observation', 'a record kind'],
  ['audit.ledger.recover', 'the governed action of an approval request; the ledger record is audit.recover'],
  ['compliance.content.erase', 'the governed action of an approval request, not a ledger record'],
  ['orchestration.schedule.fire', 'the governed action of an approval request, not a ledger record'],
  ['enterprise-activation.audit.jsonl', 'the file of the activation audit journal'],
  ['enterprise-activation.audit.draining.jsonl', 'the file of the activation audit journal being appended'],
  ['upgrade-audit.log', 'the file of the forced-downgrade audit log'],
])

/** Source text with comments blanked; strings are kept. */
export function stripGo(text) {
  let out = ''
  for (let i = 0; i < text.length; ) {
    const c = text[i]
    const n = text[i + 1]
    if (c === '/' && n === '/') {
      while (i < text.length && text[i] !== '\n') i++
    } else if (c === '/' && n === '*') {
      const end = text.indexOf('*/', i + 2)
      const stop = end < 0 ? text.length : end + 2
      out += text.slice(i, stop).replace(/[^\n]/g, ' ')
      i = stop
    } else if (c === '"' || c === '`' || c === "'") {
      let j = i + 1
      while (j < text.length && text[j] !== c && !(c !== '`' && text[j] === '\n')) j += text[j] === '\\' && c !== '`' ? 2 : 1
      out += text.slice(i, j + 1)
      i = j + 1
    } else {
      out += c
      i++
    }
  }
  return out
}

function isAction(name) {
  return SHAPE.test(name) && !KIND_ROOTS.has(name.split('.')[0])
}

/** The text of a call's arguments, from just after its opening parenthesis. */
function callArgs(text, from) {
  let depth = 1
  let i = from
  while (i < text.length && depth > 0) {
    const c = text[i]
    if (c === '"' || c === '`') {
      i++
      while (i < text.length && text[i] !== c) i += text[i] === '\\' && c === '"' ? 2 : 1
    } else if (c === '(') depth++
    else if (c === ')') depth--
    i++
  }
  return text.slice(from, i - 1)
}

function lineOf(text, index) {
  let line = 1
  for (let i = 0; i < index; i++) if (text.charCodeAt(i) === 10) line++
  return line
}

/**
 * The actions a set of Go sources write, as Map<name, "file:line">, and the dynamic expressions it holds
 * that nothing classifies. `sources` is a Map<repo-relative path, text>.
 */
export function extract(sources) {
  const found = new Map()
  const unclassified = []
  const add = (name, file, text, index) => {
    if (isAction(name) && !found.has(name)) found.set(name, `${file}:${lineOf(text, index)}`)
  }
  const declared = new Set()
  for (const [file, raw] of sources) {
    const text = stripGo(raw)
    for (const m of text.matchAll(/\bAction:\s*"([^"\n]+)"\s*(?=[,}\n])/g)) add(m[1], file, text, m.index)
    for (const m of text.matchAll(/\bAction:\s*((?:[^,}\n"]|"[^"\n]*")+?)\s*[,}\n]/g)) {
      const expr = m[1].replace(/\s+/g, '')
      if (!expr.includes('+') || !expr.includes('"')) continue
      const literal = /^"([^"]*)"\+/.exec(expr)
      if (literal && FAMILIES.some((f) => f.prefix === literal[1])) continue
      if (!DYNAMIC.has(expr)) unclassified.push(`${file}:${lineOf(text, m.index)}: ${expr}`)
    }
    const name = /^\s*(?:const\s+|var\s+)?(\w*(?:[Aa]ction|Audit)\w*)\s+([\w.]+\s+)?=\s*"([^"\n]+)"/gm
    for (const m of text.matchAll(name)) {
      if (/Kind|Table|^col|Cedar/.test(m[1]) || /Kind|Cedar/.test(m[2] ?? '')) continue
      add(m[3], file, text, m.index)
    }
    for (const m of text.matchAll(/\baction\s*:?=\s*"([^"\n]+)"/g)) add(m[1], file, text, m.index)
    for (const h of HELPERS) {
      if (h.file && h.file !== file) continue
      const call = new RegExp(`\\b${h.name}\\(`, 'g')
      for (const m of text.matchAll(call)) {
        if (/func\s*(\([^)]*\)\s*)?$/.test(text.slice(Math.max(0, m.index - 80), m.index))) {
          declared.add(h.name + '@' + (h.file ?? ''))
          continue
        }
        for (const s of callArgs(text, m.index + m[0].length).matchAll(/"([^"\n]+)"/g)) add(s[1], file, text, m.index)
      }
      if (new RegExp(`\\bfunc\\s*(\\([^)]*\\)\\s*)?${h.name}\\(`).test(text)) declared.add(h.name + '@' + (h.file ?? ''))
    }
  }
  return { found, unclassified, declared }
}

/** Every name the declared families produce. */
export function familyNames() {
  return FAMILIES.flatMap((f) => f.suffixes.map((s) => f.prefix + s)).concat(EXTRA)
}

export function keyOf(action) {
  return action.replaceAll('.', '_')
}

/** The names of `names` that have neither a label in `labels` (the `actions` object) nor a generic reading. */
export function unlabelled(names, labels) {
  return [...names].filter(
    (n) => !NOT_ACTIONS.has(n) && !GENERIC.some((g) => g.test(n)) && typeof labels[keyOf(n)] !== 'string',
  )
}

/** The license line of a file placed above Community, in two strings so that this file does not declare it. */
const PAID_LICENSE = '// SPDX-License-Identifier: ' + 'LicenseRef-Olivares-Commercial'

/** Whether a Community binary builds a file: it has no paid license and no build line asks for the enterprise tag. */
export function communityBuilt(text) {
  if (text.split('\n').includes(PAID_LICENSE)) return false
  const build = /^\/\/go:build\s+(.+)$/m.exec(text)
  return !build || !/(^|[^!\w])enterprise\b/.test(build[1])
}

function readTree(dir, into) {
  const abs = path.join(ROOT, dir)
  if (!fs.existsSync(abs)) throw new Error(`missing ${dir}`)
  for (const e of fs.readdirSync(abs, { withFileTypes: true })) {
    const rel = `${dir}/${e.name}`
    if (e.isDirectory()) {
      if (e.name !== 'testdata' && e.name !== 'testsupport') readTree(rel, into)
    } else if (e.name.endsWith('.go') && !e.name.endsWith('_test.go')) {
      into.set(rel, fs.readFileSync(path.join(ROOT, rel), 'utf8'))
    }
  }
}

function selfTest() {
  const bad = []
  const check = (ok, what) => {
    if (!ok) bad.push(what)
  }
  const src = new Map([
    ['core/x.go', 'func f() { _ = model.AuditDraft{Action: "x.thing.happened", TargetKind: "core.x"} }'],
    ['core/y.go', 'const ySomeAction = "y.thing.done"\n// const zActionIgnored = "z.in.comment"\nvar kKindAction model.Kind = "y.kind"'],
    ['core/z.go', 'func auditAct(a string) {}\nfunc g() { auditAct(ctx, as, p, "z.helper.called", "core.user", id) }'],
    ['core/w.go', 'func h() { _ = D{Action: "sessions.run." + ev}; _ = D{Action: other + ".x"} }'],
  ])
  const { found, unclassified } = extract(src)
  check(found.has('x.thing.happened'), 'an Action field is read')
  check(found.has('y.thing.done'), 'a constant named action is read')
  check(!found.has('z.in.comment'), 'a comment is not read')
  check(!found.has('y.kind'), 'a Kind constant is not an action')
  check(found.has('z.helper.called'), 'a helper argument is read')
  check(!found.has('core.user'), 'a record kind is not an action')
  check(unclassified.length === 1 && unclassified[0].includes('other+".x"'), 'an unknown dynamic name is reported')
  const labels = { x_thing_happened: 'Done', governance_policy_create: 'Policy created' }
  check(unlabelled(['x.thing.happened'], labels).length === 0, 'a labelled action passes')
  check(unlabelled(['y.thing.done'], labels).join() === 'y.thing.done', 'an unlabelled action fails')
  check(unlabelled(['q.thing.create', 'codex.approval.ask'], labels).length === 0, 'the generic readings pass')
  check(stripGo('a := "// not a comment" // real').includes('"// not a comment"'), 'a string holding // survives')
  check(communityBuilt('package main'), 'a Community file is read')
  check(!communityBuilt(`${PAID_LICENSE}\n\npackage main`), 'a file with the commercial license is skipped')
  check(!communityBuilt('//go:build enterprise\n\npackage main'), 'a file built only with the enterprise tag is skipped')
  check(communityBuilt('//go:build !enterprise\n\npackage main'), 'a file built without the enterprise tag is read')
  if (bad.length) {
    console.error(`✗ check-audit-action-labels self-test: ${bad.join('; ')}`)
    process.exit(1)
  }
  console.log('✓ check-audit-action-labels self-test: 15 cases, each caught as expected')
}

function main() {
  const args = new Set(process.argv.slice(2))
  if (args.has('--self-test')) return selfTest()
  let spec
  let labels
  try {
    spec = JSON.parse(fs.readFileSync(path.join(ROOT, 'core/modulespec/modules.json'), 'utf8'))
    labels = JSON.parse(fs.readFileSync(path.join(ROOT, LABELS), 'utf8')).actions
  } catch (e) {
    console.error(`⛔ audit action labels: COULD NOT LOOK: ${e.message}`)
    return process.exit(2)
  }
  const community = new Set(spec.filter((m) => m.edition === 'community').map((m) => m.package))
  const skipped = [...new Set(spec.filter((m) => m.edition !== 'community' && !community.has(m.package)).map((m) => m.package))].sort()
  const sources = new Map()
  let skippedCmd = 0
  try {
    readTree('core', sources)
    for (const p of [...community].sort()) readTree(`modules/${p}`, sources)
    // The composition root writes actions of its own (an offline CLI command journals what it did):
    // its files that a Community binary builds (communityBuilt).
    const cmd = new Map()
    readTree('cmd/olivares', cmd)
    for (const [file, text] of cmd) {
      if (communityBuilt(text)) sources.set(file, text)
      else skippedCmd++
    }
  } catch (e) {
    console.error(`⛔ audit action labels: COULD NOT LOOK: ${e.message}`)
    return process.exit(2)
  }
  const skippedFiles = new Map()
  for (const file of [...sources.keys()]) {
    const why = FILE_EXCLUDES.find(([re]) => re.test(file))
    if (why) {
      skippedFiles.set(why[1], (skippedFiles.get(why[1]) ?? 0) + 1)
      sources.delete(file)
    }
  }
  const { found, unclassified, declared } = extract(sources)
  const gone = []
  for (const h of HELPERS) if (!declared.has(h.name + '@' + (h.file ?? ''))) gone.push(`helper ${h.name}`)
  for (const f of FAMILIES) if (!sources.has(f.file) || !sources.get(f.file).includes(`"${f.prefix}"`)) gone.push(`family ${f.prefix} in ${f.file}`)
  if (gone.length || unclassified.length) {
    console.error('✗ audit action labels: the sources no longer match what this check reads:')
    for (const g of gone) console.error(`  ${g} is not in the source: update HELPERS or FAMILIES in scripts/check-audit-action-labels.mjs`)
    for (const u of unclassified) console.error(`  ${u}: a name built at run time that FAMILIES and DYNAMIC do not hold`)
    return process.exit(1)
  }
  const names = new Map()
  const skippedNames = new Map()
  for (const [n, w] of [...found, ...familyNames().map((n) => [n, 'FAMILIES'])]) {
    const why = ACTION_EXCLUDES.find(([re]) => re.test(n))
    if (why) skippedNames.set(why[1], (skippedNames.get(why[1]) ?? 0) + 1)
    else if (!names.has(n)) names.set(n, w)
  }
  if (args.has('--list')) for (const [n, w] of [...names].sort()) console.log(`${n}\t${w}`)
  const missing = unlabelled(names.keys(), labels)
  console.log(`audit action labels: ${names.size} actions from core/ and ${[...community].sort().join(', ')}; skipped (engineer or business): ${skipped.join(', ')}`)
  console.log(`  skipped files: ${skippedCmd} in cmd/olivares with the commercial license or built only with the enterprise tag`)
  for (const [why, n] of skippedFiles) console.log(`  skipped files: ${n} for ${why}`)
  for (const [why, n] of skippedNames) console.log(`  skipped actions: ${n} for ${why}`)
  if (missing.length) {
    console.error(`✗ ${missing.length} actions have no label: add actions.<name with . as _> to ${LABELS} and to every locale:`)
    for (const n of missing.sort()) console.error(`  ${n}  (${names.get(n)})`)
    return process.exit(1)
  }
  console.log('✓ every Community action has a label of its own')
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) main()
