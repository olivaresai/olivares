// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

import { readFile, writeFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import path from 'node:path'

const quote = (s) => '`' + s + '`'
function strings(s) {
  const pattern = /"(?:\\.|[^"\\])*"/g
  if (s.replace(pattern, '').replace(/[\s,]/g, '')) throw new Error('Expected a list of literal strings')
  return [...s.matchAll(pattern)].map(([v]) => JSON.parse(v))
}
// Scan Go braces without counting braces inside comments or string literals.
function body(source, start) {
  const tokens = /\/\/[^\n]*|\/\*[\s\S]*?\*\/|"(?:\\.|[^"\\])*"|`[^`]*`|[{}]/g
  tokens.lastIndex = source.indexOf('{', start)
  const begin = tokens.lastIndex
  if (begin < 0) throw new Error('Expected a Go literal')
  let depth = 0
  for (let token; (token = tokens.exec(source));) {
    if (token[0] === '{') depth++
    if (token[0] === '}' && --depth === 0) return source.slice(begin + 1, token.index)
  }
  throw new Error('Unclosed Go literal')
}
function literal(source, name) {
  const start = source.search(new RegExp(`\\b(?:var|const) ${name}\\s*=`))
  if (start < 0) throw new Error(`Missing source table ${name}`)
  return body(source, start)
}
function field(row, name) {
  return row.match(new RegExp(`\\b${name}:\\s*"([^"\\n]*)"`))?.[1] ?? ''
}
const clean = (text) => text.replace(/\/\/[^\n]*/g, '')
function toolsFrom(source) {
  const table = literal(source, 'rows')
  const tools = []
  // Facts rows start at this indentation; reject a source layout we cannot read.
  for (const match of table.matchAll(/^\t\{/gm)) {
    const row = body(table, match.index)
    if (!/\bSession:\s*true\b/.test(clean(row))) continue
    const signIn = /\bSignIn:\s*\w+/.test(clean(row))
    const hosts = row.match(/LoginHosts:\s*\[\]string\{([^}]+)\}/)
    if (signIn && !hosts) throw new Error(`Missing LoginHosts in ${field(row, 'Key')}`)
    const bindingStart = row.search(/\bBindings:\s*\[\]Binding/)
    const bindingTable = bindingStart < 0 ? '' : body(row, bindingStart)
    const bindingEntry = /\{"([^"]+)",\s*\w+\}/g
    if (bindingTable.replace(bindingEntry, '').replace(/[\s,]/g, '')) throw new Error('Cannot read every provider binding')
    const bindings = [...bindingTable.matchAll(bindingEntry)].map((m) => m[1])
    tools.push({ bindings, key: field(row, 'Key'), name: field(row, 'Name'), signIn, hosts: hosts ? strings(hosts[1]) : [],
      loginVersion: hosts ? (row.slice(0, row.indexOf('LoginHosts:')).match(/\bv?(\d+\.\d+\.\d+(?:-[a-z0-9]+)?)\b/)?.[1] ?? 'not known') : 'not known',
      methods: [...row.matchAll(/\bID:\s*"([^"]+)"/g)].map((m) => m[1]),
      bound: bindings.length > 0, measured: /EgressMeasured:\s*true/.test(row),
      sessionHosts: strings(row.match(/SessionHosts:\s*\[\]string\{([^}]+)\}/)?.[1] ?? '') })
  }
  if (tools.length !== [...clean(table).matchAll(/\bSession:\s*true\b/g)].length || !tools.length) throw new Error('Cannot read every session tool')
  return tools
}

export async function generate(root) {
  const read = (file) => readFile(path.join(root, file), 'utf8')
  const facts = await read('core/driverfacts/facts.go')
  const ownLogin = await read('modules/sessions/own_login_hosts.go')
  const openCode = await read('modules/sessions/driver_opencode.go')
  const policy = await read('modules/sessions/child_launch.go')
  const registries = await read('modules/sessions/provider_profile_packages.go')
  const endpoint = policy.match(/Providers:\s*\[\]string\{(bound\.\w+)\}/)?.[1]
  const registryURL = registries.match(/append\(spec.NetworkPolicy.Providers,\s*(r\.\w+)\)/)?.[1]
  if (!endpoint || !registryURL) throw new Error('Provider or registry source changed; review the destination expressions')
  const records = await read('modules/sessions/provider_record.go')
  const vendorEndpoints = new Map()
  const vendorTable = literal(records, 'providerVendorEndpoints')
  const vendorEntry = /(\w+):\s*"([^"]+)"/g
  if (vendorTable.replace(vendorEntry, '').replace(/[\s,]/g, '')) throw new Error('Cannot read every vendor endpoint')
  for (const match of vendorTable.matchAll(vendorEntry)) {
    const kind = records.match(new RegExp(`\\b${match[1]}\\s*=\\s*"([^"]+)"`))?.[1]
    if (!kind) throw new Error(`Cannot resolve provider kind ${match[1]}`)
    vendorEndpoints.set(kind, match[2])
  }
  const tools = toolsFrom(facts)
  const own = new Map()
  const ownTable = literal(ownLogin, 'openCodeOwnLoginHosts')
  const entry = /("[^"]+"|\w+):\s*\{([^}]+)\}/g
  if (ownTable.replace(entry, '').replace(/[\s,]/g, '')) throw new Error('Cannot read every OpenCode host table entry')
  for (const match of ownTable.matchAll(entry)) {
    const key = match[1].startsWith('"') ? JSON.parse(match[1]) : (ownLogin + '\n' + openCode).match(new RegExp(`\\bconst ${match[1]} = "([^"]+)"`))?.[1]
    if (!key) throw new Error(`Cannot resolve host table key ${match[1]}`)
    own.set(key, strings(match[2]))
  }
  if (!own.size) throw new Error('Empty OpenCode host table')
  const cursorHosts = strings(literal(ownLogin, 'cursorOwnLoginHosts'))
  const openVersion = ownLogin.match(/\bconst openCodeOwnLoginSource = "[Mm]easured on OpenCode ([\d.]+) behind a refusing proxy/)?.[1]
  const cursorVersion = ownLogin.match(/\bconst cursorOwnLoginSource = "[^"]*service-urls\.ts \(([^)]+)\)/)?.[1]
  if (!openVersion || !cursorVersion || !cursorHosts.length) throw new Error('Missing host table measurement provenance')
  const source = (table, version = 'not known') => `generated: ${quote(table)}; tool version: ${version}`
  const namedVersion = (tool, version) => version === 'not known' ? version : `${tool.key === 'claude' ? quote(tool.key) : tool.name} ${version}`
  const rows = []
  const row = (key, method, place, purpose, destinations, evidence) => {
    const cells = [quote(key), quote(method), place, purpose, destinations, evidence]
    if (cells.some((cell) => /[|\n]/.test(cell))) throw new Error('Invalid table cell')
    rows.push('| ' + cells.join(' | ') + ' |')
  }
  const hosts = (values) => values.map(quote).join(', ')
  for (const tool of tools) {
    row(tool.key, 'organization-key', 'Server', 'Provider API', tool.bound ? `The selected provider record's ${quote(endpoint)}; installation-specific` : 'No provider binding is declared for this tool', source('core/driverfacts.rows.Bindings; modules/sessions/child_launch.go: sessionNetworkPolicy'))
    if (!tool.signIn) {
      row(tool.key, 'all methods', 'Server', "Destinations of a session on the tool's own login; it is held to no host: the organization's network from a namespace of its own", 'not known', 'not known')
      continue
    }
    for (const kind of tool.bindings) {
      if (vendorEndpoints.has(kind)) row(tool.key, 'organization-key', 'Server', `Default API for ${quote(kind)} when base_url is empty`, quote(vendorEndpoints.get(kind)), source('modules/sessions/provider_record.go: providerVendorEndpoints and recordEndpoint'))
    }
    if (tool.bound) row(tool.key, 'organization-key', 'Server', 'Other sign-in, refresh and catalog destinations', 'not known', 'not known')
    for (const method of ['vendor-login', ...tool.methods]) {
      row(tool.key, method, 'Browser', 'Recognized sign-in link hosts (tool-wide); redirects and identity-provider hosts are not known', hosts(tool.hosts), source('core/driverfacts.rows.LoginHosts and LoginMethods', namedVersion(tool, tool.loginVersion) + (tool.key === 'claude' ? ' (claude.com); older claude.ai version not known' : tool.key === 'opencode' ? ' (key methods); headless host version not known' : '')))
      let destinations = []
      let evidence = 'not known'
      if (tool.key === 'opencode') {
        const provider = method === 'chatgpt-headless' ? 'openai' : method
        destinations = method === 'vendor-login' ? [...new Set([...own.values()].flat())] : own.get(provider)
        if (!destinations) throw new Error(`OpenCode login method ${method} has no host table mapping`)
        evidence = source('modules/sessions/own_login_hosts.go: openCodeOwnLoginHosts', namedVersion(tool, openVersion))
      } else if (tool.key === 'cursor') {
        destinations = cursorHosts
        evidence = source('modules/sessions/own_login_hosts.go: cursorOwnLoginHosts', `${namedVersion(tool, cursorVersion)}; vendor package, no signed-in proxy measurement`)
      } else if (method === 'vendor-login' && tool.sessionHosts.length) {
        destinations = tool.sessionHosts
        evidence = source('core/driverfacts.rows.SessionHosts', "not known; the vendor's documented destinations, no signed-in proxy measurement")
      }
      const purpose = tool.key === 'opencode' ? 'Session API and model catalog, by model provider; ChatGPT also uses token refresh'
        : tool.key === 'cursor' ? 'Production API, metrics and website; token refresh and model catalog not known'
        : method === 'vendor-login' && tool.sessionHosts.length ? 'API, account sign-in and token refresh: the hosts a session on this login calls'
        : 'API, token refresh and model catalog'
      row(tool.key, method, 'Server', purpose, destinations.length ? hosts(destinations) : 'not known', evidence)
    }
    row(tool.key, 'all methods', 'Server', 'Package registries', `URLs (${quote(registryURL)}) in this profile's session_registries; no default list. Package redirects and transitive download hosts: not known`, source('modules/sessions/provider_profile_packages.go: decodeProfilePackages and applyProfileRegistries'))
  }
  const vendor = "from the vendor's documentation; not measured by Olivares AI; [Claude Code network requirements](https://code.claude.com/docs/en/network-config), read 2026-11-13"
  row('claude', 'vendor-login', 'Server', 'API and account authentication', hosts(['api.anthropic.com', 'claude.ai', 'platform.claude.com']) + '; platform.claude.com also handles OAuth exchange, refresh and revocation', vendor)
  row('claude', 'all methods', 'Server', 'Optional plugin packages and dependencies', hosts(['registry.npmjs.org', 'github.com', 'downloads.claude.ai']) + '; npm packages, GitHub-hosted plugins and plugin executables respectively; applicability depends on the plugin', vendor)
  row('claude', 'vendor-login', 'Browser', 'Additional SSO sign-in host', quote('sso.claude.com') + ' when the organization uses SSO', vendor)
  row('codex', 'vendor-login', 'Server', 'Model sampling and streaming', quote('wss://chatgpt.com/') + '; WebSocket upgrades over TCP 443', "from the vendor's documentation; not measured by Olivares AI; [OpenAI network recommendations](https://help.openai.com/en/articles/9247338-network-recommendations-for-chatgpt-errors-on-web-and-apps), read 2026-11-13")
  // Fixed proxy prose below describes modules/sessions/child_launch.go: sessionNetworkPolicy, launchNetworkPolicy, openNetworkPolicy, childNetworkPolicy, openCodeUnknownHosts and launchChild; terminal_network.go: terminalNetwork; container_runner.go: Launch, engineLoopbackPolicy and runArgs. Recheck it when those functions change.
  return `---
title: Network destinations per tool
description: Server and browser destinations, their sources, and missing measurements for session tools.
---

Your organization's router, firewall, DNS and Linux decide which addresses this server and its sessions reach. Olivares AI keeps a session from one place only, the server itself: a session's tool and its terminal reach your organization's network and the internet, never the server's own loopback or its own addresses, the networks of the containers it runs on (a Compose or bridge network) or the cloud metadata service and any other link-local address; a refusal says which of these it was. Over TCP and UDP when the engine has ${quote('/dev/net/tun')} and ${quote('pasta')} or ${quote('slirp4netns')} (foreground binary, Alpine OpenRC, or Docker with ${quote('--device /dev/net/tun')}); on <!-- release -->${quote('1.0.1')}<!-- /release --> packaged systemd installs (${quote('.deb')}, ${quote('.rpm')}, Arch and Olivares AI Server), ${quote('PrivateDevices=true')} hides ${quote('/dev/net/tun')}, so native sessions and folder terminals reach HTTP and HTTPS through the session proxy only (scoped TUN access follows in a later patch release). The organization's provider key never enters a session: the session holds a token of its own, which only the server's session proxy turns into the key, on the provider's own address. This page lists the destinations each tool calls and their sources, for your firewall; it changes no engine behavior.

A terminal opened from a session has that session's network. A terminal opened in a folder runs in a network namespace of its own behind the session proxy, like a session held to no host: it reaches your organization's network, never the server's own loopback, its own addresses or the cloud metadata service (${quote('169.254.169.254')}), and it opens no Unix socket.

## Read the rows

${tools.map((t) => `${quote(t.key)} means ${t.name}`).join('; ')}.

An organization key is the key in a provider record. Vendor login is the tool's own account login. OpenCode also lists each login method separately. A generated browser row is the set of link hosts the engine recognizes, not a complete inventory of browser redirects. A version marked not known has no measurement version recorded for that destination in the source.

Provider endpoints and profile registries depend on your installation. For a provider record with no base_url, use the vendor default in the table. For a custom or local record, read its base_url; recordEndpoint appends /v1 for Ollama. Read the profile's session_registries for registry URLs. The code supplies no default profile registry list. A tool or package can need additional destinations: not known means this page has no sourced list for that purpose. It does not mean that no destination is needed.

## Destinations

| Tool | Way of signing in | Where | Purpose | Destinations | Source |
| --- | --- | --- | --- | --- | --- |
${rows.join('\n')}

The cited vendor rows supplement the generated rows. The Claude Code vendor page also lists destinations for optional features and installation methods. Consult that page for those features. A measured server destination list for Claude Code, Codex and Gemini CLI on their own login (the listed hosts are the vendors' documented ones), any list for Grok Build, Antigravity or Mistral Vibe on their own login, and browser redirect chains for all tools, remain not known here.

## Existing session proxy path

Every native session runs in a network namespace of its own behind the session proxy, with a socket filter: it never reaches the server's own loopback, its own addresses, the networks of the containers it runs on or the cloud metadata service (${quote('169.254.169.254')}) and any other link-local address, and it opens no Unix socket. A server that cannot give a session this boundary does not start it. The policy names the destinations the proxy handles itself. A bound provider on ${new Intl.ListFormat('en', { type: 'conjunction' }).format(tools.filter((t) => t.bound && t.measured).map((t) => t.name))} is the record's endpoint. OpenCode's own login uses its model provider's host table; a missing or unknown provider refuses launch. Cursor's own login uses its fixed host table. Claude Code, Codex and Gemini CLI on their own login use the hosts listed for their vendor login (${quote('SessionHosts')} in ${quote('core/driverfacts/facts.go')}), beside the folder's approved remotes. Every other launch is held to no host: a Claude Code Remote Control child, a Claude Code session whose inference goes through this server's gateway, and Grok Build, Antigravity, Mistral Vibe and the other tools whose hosts are not measured reach your organization's network as the server would, and declare only the engine's own endpoints they call: this server's inference gateway (an ${quote('https')} one as a tunnel the proxy does not decrypt), the record's endpoint of a tool not measured behind the proxy, and the hook and session MCP endpoints. A terminal opened in a folder is held to no host the same way.

Container launches use the same provider policies. A container launch held to no host keeps its container runtime's own network, which never maps the server's loopback, and reaches the engine's loopback endpoints through a relay; the SELinux path keeps host networking when it needs engine loopback endpoints. This is the existing path in ${quote('modules/sessions/container_runner.go')}, functions ${quote('Launch')}, ${quote('engineLoopbackPolicy')} and ${quote('runArgs')}.

The source is ${quote('modules/sessions/child_launch.go')}, functions ${quote('sessionNetworkPolicy')}, ${quote('launchNetworkPolicy')}, ${quote('openNetworkPolicy')}, ${quote('childNetworkPolicy')}, ${quote('openCodeUnknownHosts')} and ${quote('launchChild')}, and ${quote('terminalNetwork')} in ${quote('modules/sessions/terminal_network.go')} for terminals. Declared profile registries are added by ${quote('applyProfileRegistries')} in ${quote('modules/sessions/provider_profile_packages.go')}. The table is an inventory, not a statement that every listed destination passes through that proxy.

## Update this page

Run ${quote('npm --prefix docs-site run generate:network-destinations')} from the repository root after a source table changes. ${quote('npm --prefix docs-site run check-network-destinations')} fails if the generated page differs. Record vendor citations and missing facts in the generator. After the first real sign-ins, add any missing destination the same day, with its source and measurement version. No vendor-account sign-in was measured for this page.
`
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const root = fileURLToPath(new URL('../../', import.meta.url))
  await writeFile(path.join(root, 'docs-site/src/content/docs/reference/network-destinations.md'), await generate(root))
}
