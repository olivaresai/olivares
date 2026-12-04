// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A key written twice in one object of a locale file is invisible to JSON.parse: the later
// value silently replaces the earlier one, so a translation can be lost with every check
// that reads the parsed object still green. duplicateKeys reads the text itself and names
// each such key by its dotted path and the line of its second appearance.

/**
 * @param {string} text the JSON text of a locale file
 * @returns {{ path: string, line: number }[]} every key that repeats within its object
 */
export function duplicateKeys(text) {
  const found = []
  // One frame per open container: an object keeps the keys it has seen and the key being
  // read; an array keeps nothing.
  const stack = []
  let line = 1
  let expectKey = false
  for (let i = 0; i < text.length; i++) {
    const c = text[i]
    if (c === '\n') {
      line++
      continue
    }
    if (c === '"') {
      let j = i + 1
      let s = ''
      while (j < text.length && text[j] !== '"') {
        if (text[j] === '\\') {
          s += text[j] + (text[j + 1] ?? '')
          j += 2
          continue
        }
        if (text[j] === '\n') line++
        s += text[j]
        j++
      }
      i = j
      const top = stack[stack.length - 1]
      if (top && top.object && expectKey) {
        let key
        try {
          key = JSON.parse(`"${s}"`)
        } catch {
          key = s
        }
        if (top.keys.has(key)) {
          // The path is the keys of the enclosing objects (an array adds none), then this key.
          const parents = stack
            .slice(0, -1)
            .map((f) => f.key)
            .filter((k) => k !== undefined)
          found.push({ path: [...parents, key].join('.'), line })
        }
        top.keys.add(key)
        top.key = key
        expectKey = false
      }
      continue
    }
    if (c === '{') {
      stack.push({ object: true, keys: new Set(), key: undefined })
      expectKey = true
    } else if (c === '[') {
      stack.push({ object: false })
    } else if (c === '}' || c === ']') {
      stack.pop()
    } else if (c === ',') {
      const top = stack[stack.length - 1]
      expectKey = !!(top && top.object)
    }
  }
  return found
}
