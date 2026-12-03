// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// A browser reaches an IP address or a single-label name: the server could use a name.
export function needsName(host: string): boolean {
  return !host.includes('.') || /^[\d.]+$/.test(host) || host.startsWith('[')
}

// The browser is on the server's own machine: it needs neither a name for the server nor
// the server's authority, since nothing else is asking it to trust anything.
export function isLoopbackHost(host: string): boolean {
  return (
    host === 'localhost' || host === '[::1]' || /^127(\.\d{1,3}){3}$/.test(host)
  )
}

// After the first administrator signs in, /setup stops on the address step only when the
// step has something to offer this browser: the server's own authority to install, or a
// bare address a name could replace. Otherwise the new administrator lands in the
// product (journey 1).
export function addressStepApplies(host: string, hasLocalCA: boolean): boolean {
  return hasLocalCA || (needsName(host) && !isLoopbackHost(host))
}
