// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// cli-walk.mjs — walks ALL the commands of the binary and reports what an operator would
// find. The sibling of `console-walk.mjs`, for the other half of the product.
//
// ⛔ WHY IT EXISTS. `console:walk` opens a browser against a live engine and therefore sees what
//    no unit test sees: a typed client calling an endpoint that the engine NEVER
//    REGISTERS — the console asks, the engine answers 404, and all the tests stay green
//    because the mock answered. **For the CLI nothing equivalent existed**: measured on 2026-08-19,
//    185 commands on three levels and no tool walked them against an engine.
//
// ⛔⛔ AND THE LESSON THIS SCRIPT CARRIES INSIDE IS A MISTAKE OF MINE, from the same day. The first pass
//     by hand ran the read-only commands against the engine and gave «0 findings in 33». False:
//     **25 of the 33 exited with a usage error for lack of arguments and NEVER TOUCHED THE ENGINE**.
//     Reporting that as coverage is exactly the vacuous test that this repository has spent the day
//     hunting. That is why here **the SCOPE is part of the verdict**: it says how many commands
//     really reached the engine, and a walk that reaches none **is not clean, it is
//     blind** (rc=2).
//
// ⛔ AND THE SECOND LESSON, from the same day and worse: I crossed the CLI's `/v1/…` literals against the
//    engine's `/openapi.json` and came up with «21 unregistered routes». I asked the engine and
//    four of the ones I looked at answered **401** — registered and guarded. The core publishes 53
//    stable routes and **zero module ones**; the 522 module routes live in `/openapi.beta.json`, which the
//    engine ALSO serves. ⇒ **The truth is held by the engine, not by a document.** This script classifies
//    by the CODE the route RETURNS: 404 is a finding, 401/403 is a door working.
//
// THREE ANSWERS: 0 clean · 1 findings · 2 could not look.
//
// USAGE
//   OLIVARES_CLI_BIN=/path/to/olivares [OLIVARES_CLI_BASE=https://127.0.0.1:8443] \
//   [OLIVARES_CLI_PIN=<pin_sha256>] node scripts/cli-walk.mjs
//
//   Without OLIVARES_CLI_BASE it only walks the local contract (help + exit codes) and SAYS so.
import { execFileSync } from 'node:child_process'
import { existsSync } from 'node:fs'

const BIN = process.env.OLIVARES_CLI_BIN || ''
const BASE = process.env.OLIVARES_CLI_BASE || ''
const PIN = process.env.OLIVARES_CLI_PIN || ''
const DEPTH = Number(process.env.OLIVARES_CLI_DEPTH || '3')

function die(msg) {
  console.error(`cli-walk: COULD NOT LOOK — ${msg}`)
  process.exit(2)
}
if (!BIN) die('missing OLIVARES_CLI_BIN. Without a binary, there is nothing to exercise; this cannot pass.')
if (!existsSync(BIN)) die(`OLIVARES_CLI_BIN=${BIN} does not exist.`)

function run(args, timeout = 90_000) {
  try {
    const out = execFileSync(BIN, args, { encoding: 'utf8', timeout, stdio: ['ignore', 'pipe', 'pipe'] })
    return { rc: 0, out, err: '' }
  } catch (e) {
    if (e.code === 'ETIMEDOUT' || e.signal) return { rc: -1, out: '', err: `timed out after ${timeout} ms` }
    return { rc: typeof e.status === 'number' ? e.status : -1, out: e.stdout || '', err: e.stderr || '' }
  }
}

// ── discovery: from the binary itself, NEVER from a hand-written list ───────────────────────
// A hand-written list ages the day someone adds a command, and the walk stays green without
// having seen it. It is the same reason console-walk derives its routes from the navigation.
// Keeps each command's help: it is requested ONCE and used to discover children, to check
// the contract and to know whether the command talks over the NETWORK. Requesting it three times would be three times the
// cost and, worse, three chances for the three passes not to agree.
const helpOf = new Map()
function helpFor(path) {
  const k = path.join(' ')
  if (!helpOf.has(k)) helpOf.set(k, run([...path, '--help'], 60_000))
  return helpOf.get(k)
}

function children(path) {
  const { rc, out } = helpFor(path)
  if (rc !== 0) return []
  const cmds = []
  let inside = false
  for (const line of out.split('\n')) {
    if (/^[A-Z][^\n]*:\s*$/.test(line) && !/^(Usage|Flags|Global Flags|Examples)/.test(line)) { inside = true; continue }
    if (/^(Flags|Global Flags|Usage|Examples|Additional help)/.test(line)) { inside = false; continue }
    if (!inside) continue
    const m = /^ {2}([a-z][a-z0-9-]*) {2,}/.exec(line)
    if (m && m[1] !== 'help' && m[1] !== 'completion') cmds.push(m[1])
  }
  return [...new Set(cmds)].sort()
}

const commands = []
const stack = [[]]
while (stack.length) {
  const r = stack.pop()
  for (const c of children(r)) {
    const n = [...r, c]
    commands.push(n)
    if (n.length < DEPTH) stack.push(n)
  }
}
if (commands.length === 0) die('no commands discovered. An empty walkthrough does not demonstrate a clean result.')
console.log(`cli-walk: ${commands.length} command(s) discovered from the binary itself (depth ${DEPTH}).`)

// ── 1. the contract that the binary PUBLISHES in its own help ─────────────────────────────────
// «2 usage error (unknown flag or bad arguments)» — it is a written contract, so it is checked.
const findings = []
let helpOK = 0
let usageOK = 0
for (const r of commands) {
  const h = helpFor(r)
  if (h.rc !== 0 || !h.out.includes('Usage:')) {
    findings.push({ kind: 'help', cmd: r.join(' '), detail: `--help rc=${h.rc}${h.out.includes('Usage:') ? '' : ', missing Usage: line'}` })
  } else helpOK++
  const f = run([...r, '--esta-bandera-no-existe-jamas'], 60_000)
  if (f.rc !== 2) {
    findings.push({ kind: 'usage', cmd: r.join(' '), detail: `unknown flag returned ${f.rc}; the binary promises 2` })
  } else usageOK++
}
console.log(`cli-walk: local contract — help ${helpOK}/${commands.length}, unknown flag ⇒ 2 ${usageOK}/${commands.length}.`)

// ── 2. against a live engine: 404 is a finding, 401/403 is a door working ─────────────────────
let reached = 0
let notReached = 0
if (!BASE) {
  console.log('cli-walk: NO OLIVARES_CLI_BASE — no commands were exercised against an engine. The local')
  console.log('          contract does NOT cover the CLI calling a route the engine does not register, which is')
  console.log('          what this tool exists to detect.')
} else {
  // ⛔ NOT EVERY COMMAND TALKS OVER THE NETWORK, and assuming so was a mistake measured on 2026-08-19: the first
  //    version passed `--server` to all the read ones, and `audit ls`, `connector ls`, `keys ls` and
  //    `migrate status` answered «unknown flag: --server» — they are LOCAL commands, over the
  //    data directory or the database, not over the control plane. The walk counted them as
  //    «missing arguments», which is an INVENTED cause: the argument was extra, not missing.
  //    ⇒ Each command's help is asked whether it declares `--server`. Whoever does not declare it is not
  //      a candidate to talk to the engine and is NOT counted either as reached or as a failure.
  const READ_VERBS = new Set(['ls', 'list', 'get', 'status', 'show', 'inspect', 'check', 'versions', 'stat'])
  const isNetwork = (r) => /^\s+--server\s/m.test(helpFor(r).out)
  const reads = commands.filter((r) => READ_VERBS.has(r[r.length - 1]))
  const locals = reads.filter((r) => !isNetwork(r))
  const candidates = reads.filter(isNetwork)
  for (const r of candidates) {
    const args = [...r, '--server', BASE]
    if (PIN) args.push('--pin-sha256', PIN)
    const p = run(args, 90_000)
    const text = `${p.out}\n${p.err}`
    // 2 = usage with the network flags set: OTHER arguments are missing, so it did not reach.
    if (p.rc === 2) { notReached++; continue }
    reached++
    if (/\b(404|501)\b/.test(text) || /not found|no such route|unknown endpoint/i.test(text)) {
      findings.push({ kind: 'route', cmd: r.join(' '), detail: text.trim().replace(/\s+/g, ' ').slice(0, 200) })
    }
  }
  console.log(`cli-walk: against the engine — ${reached} of ${candidates.length} NETWORK command(s) reached it;`)
  console.log(`          ${notReached} stopped with usage errors for arguments this walkthrough cannot`)
  console.log(`          supply (these do NOT count as coverage).`)
  console.log(`cli-walk: ${locals.length} read command(s) are LOCAL (no --server flag): outside the`)
  console.log(`          live-engine scope, and count as neither passes nor failures.`)
  if (reached === 0) {
    console.error('cli-walk: COULD NOT LOOK — an engine is configured, but NO command reached it.')
    console.error('          A walkthrough that never reaches its subject is unverified.')
    process.exit(2)
  }
}

if (findings.length > 0) {
  console.error(`cli-walk: ⛔ ${findings.length} finding(s):`)
  for (const h of findings) console.error(`    [${h.kind}] ${h.cmd} — ${h.detail}`)
  process.exit(1)
}
console.log(`cli-walk: CLEAN — ${commands.length} command(s), ${reached} against the engine${BASE ? '' : ' (0: no engine)'}.`)
process.exit(0)
