// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { render } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { FileTypeIcon, fileTypeKind, type FileKind } from './file-type-icon'

describe('FileTypeIcon (V2)', () => {
  it.each<[string, FileKind]>([
    ['src/App.tsx', 'react'],
    ['src/Card.jsx', 'react'],
    ['src/index.ts', 'typescript'],
    ['vite.config.mts', 'typescript'],
    ['scripts/check.mjs', 'javascript'],
    ['src/util.js', 'javascript'],
    ['cmd/olivares/main.go', 'go'],
    ['tools/dispatch.py', 'python'],
    ['crates/engine/src/lib.rs', 'rust'],
    ['README.md', 'markdown'],
    ['docs/guide.mdx', 'markdown'],
    ['fixes/dev-visual-craft.patch', 'diff'],
    ['changes.diff', 'diff'],
    ['metrics/report.csv', 'table'],
    ['ci/edition-paths.tsv', 'table'],
    ['package.json', 'json'],
    ['audit.jsonl', 'json'],
    ['config.yaml', 'config'],
    ['Cargo.toml', 'rust'],
    ['.env.local', 'config'],
    ['scripts/install.sh', 'shell'],
    ['migrations/001.sql', 'sql'],
    ['web/src/styles/tokens.css', 'css'],
    ['web/index.html', 'html'],
    ['Makefile', 'shell'],
    ['src/main.c', 'code'],
    ['go.mod', 'go'],
    ['assets/logo.png', 'image'],
    ['release.tar.gz', 'archive'],
    ['notes.txt', 'text'],
    ['LICENSE', 'text'],
    ['unknown.bin', 'file'],
  ])('classifies %s as %s and renders an accessible icon', (path, kind) => {
    expect(fileTypeKind(path)).toBe(kind)
    const { container } = render(<FileTypeIcon path={path} />)
    const svg = container.querySelector('svg')
    expect(svg).not.toBeNull()
    expect(svg).toHaveAttribute('data-file-kind', kind)
    expect(svg).toHaveAttribute('aria-hidden', 'true')
  })

  it('distinguishes React, TypeScript, Go, Python, Rust, Markdown, Diff, CSV, JSON, YAML, and Shell', () => {
    const kinds = new Set(
      [
        'a.tsx',
        'a.ts',
        'a.js',
        'a.go',
        'a.py',
        'a.rs',
        'a.md',
        'a.patch',
        'a.csv',
        'a.json',
        'a.yaml',
        'a.sh',
      ].map((p) => fileTypeKind(p)),
    )
    expect(kinds.size).toBe(12)
  })

  it('supports xs, sm, and md size variants', () => {
    for (const [size, expected] of [
      ['xs', 'size-3'],
      ['sm', 'size-3.5'],
      ['md', 'size-4'],
    ] as const) {
      const { container } = render(<FileTypeIcon path="main.go" size={size} />)
      expect(container.querySelector('svg')).toHaveClass(expected)
    }
  })
})
