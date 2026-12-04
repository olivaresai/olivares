// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

/**
 * A CANONICAL communication id: UUID version 7, lowercase. The engine accepts any
 * UUID on `POST /messages/send` but the Ack normaliser requires the canonical form
 * (`validCanonicalCommunicationID`: version 7, RFC 4122 variant), and answers 400
 * "idempotency key is invalid" to a v4 — measured on the live engine. One generator
 * serves both routes so a key is canonical wherever it travels: 48 bits of
 * millisecond time, the version nibble, 74 random bits from the platform CSPRNG.
 */
export function newCanonicalId(): string {
  const bytes = new Uint8Array(16)
  crypto.getRandomValues(bytes)
  const ms = BigInt(Date.now())
  for (let i = 0; i < 6; i++) {
    bytes[i] = Number((ms >> BigInt(8 * (5 - i))) & 0xffn)
  }
  bytes[6] = (bytes[6] & 0x0f) | 0x70
  bytes[8] = (bytes[8] & 0x3f) | 0x80
  const hex = Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`
}
