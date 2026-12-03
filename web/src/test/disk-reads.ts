// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
/**
 * Measures which test files read the repository from disk.
 *
 * vitest --changed follows imports, so a test that reads a file with node:fs, or through a process it
 * launches, is not selected by a change to that file. The fast tier runs every such test on any non-test
 * change, from the committed list scripts/ci-vitest-disk-readers.txt. This setup file is how that list is
 * MEASURED instead of guessed: with OLIVARES_VITEST_DISK_READS naming a file, it wraps the read entry
 * points of node:fs and fs/promises and every process launch of node:child_process, and after each test
 * file appends one JSON line: the file, and every repository path it read. A directory it listed ends in
 * a slash; a launched process counts as a read (`<process> cat`), and so does each repository file its
 * command line names (`<run> scripts/x.sh`, the script it runs). `scripts/ci-vitest-disk-readers.py
 * measured <that file>` then fails when a test file read the tree and is not listed, is listed, ran and
 * read nothing, or read a path that scripts/ci-vitest-disk-reads.txt does not hold.
 *
 * Without the variable it does nothing. Reads under node_modules, .git, .vite, coverage and a test's own
 * __snapshots__ are not counted: they are not the repository's sources.
 */
import fs from 'node:fs'
import childProcess from 'node:child_process'
import { syncBuiltinESMExports } from 'node:module'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { afterAll, expect } from 'vitest'

type Call = (...args: unknown[]) => unknown

interface DiskReadsController {
  reads: Set<string>
  append: typeof fs.appendFileSync
}

const CONTROLLER_KEY = Symbol.for('olivares.vitest.diskReads')

const output = process.env.OLIVARES_VITEST_DISK_READS

if (output) {
  const root = path.resolve(__dirname, '../../..')
  const fsHost = fs as unknown as Record<
    symbol,
    DiskReadsController | undefined
  >
  let controller = fsHost[CONTROLLER_KEY]

  if (!controller) {
    const append = fs.appendFileSync.bind(fs)
    const statSync = fs.statSync.bind(fs)
    const active: DiskReadsController = { reads: new Set<string>(), append }
    const skipped =
      /(^|\/)(node_modules|\.git|\.vite|coverage)(\/|$)|(^|\/)__snapshots__\//

    // The repository path a call names, relative to the root; undefined outside the tree or skipped.
    const repository = (
      target: unknown,
      cwd: string = process.cwd(),
    ): string | undefined => {
      let name: string | undefined
      if (typeof target === 'string') name = target
      else if (Buffer.isBuffer(target)) name = target.toString()
      else if (
        typeof target === 'object' &&
        target !== null &&
        'href' in target
      ) {
        const href = String((target as { href: unknown }).href)
        if (href.startsWith('file:')) name = fileURLToPath(href)
      }
      if (name === undefined) return undefined
      const relative = path
        .relative(root, path.resolve(cwd, name))
        .split(path.sep)
        .join('/')
      if (
        relative === '' ||
        relative.startsWith('..') ||
        path.isAbsolute(relative)
      )
        return undefined
      return skipped.test(relative) ? undefined : relative
    }
    const note = (target: unknown): void => {
      const relative = repository(target)
      if (relative !== undefined) active.reads.add(relative)
    }
    // A listed directory ends in a slash: a file added to it later is one the listing sees.
    const noteDirectory = (target: unknown): void => {
      const relative = repository(target)
      if (relative !== undefined) active.reads.add(`${relative}/`)
    }
    // A launch reads what its process reads, which this file cannot see: the launch itself counts, and so
    // does every repository file its command line names (bash scripts/x.sh, node ../scripts/y.mjs).
    const noteLaunch = (args: unknown[]): void => {
      active.reads.add(`<process> ${String(args[0])}`)
      const options = args.find(
        (arg, index) =>
          index > 0 &&
          typeof arg === 'object' &&
          arg !== null &&
          !Array.isArray(arg),
      ) as { cwd?: unknown } | undefined
      const cwd =
        typeof options?.cwd === 'string'
          ? path.resolve(process.cwd(), options.cwd)
          : process.cwd()
      const words = [
        args[0],
        ...(Array.isArray(args[1]) ? args[1] : []),
      ].flatMap((word) => (typeof word === 'string' ? word.split(/\s+/) : []))
      for (const word of words) {
        const relative = repository(word.replace(/^['"]|['"]$/g, ''), cwd)
        if (relative === undefined) continue
        try {
          if (statSync(path.join(root, relative)).isFile())
            active.reads.add(`<run> ${relative}`)
        } catch {
          // not a file of the tree: an argument, not a script
        }
      }
    }

    const wrap = (
      host: object,
      names: readonly string[],
      record: (args: unknown[]) => void,
    ): void => {
      const methods = host as Record<string, unknown>
      for (const name of names) {
        const original = methods[name]
        if (typeof original !== 'function') continue
        const call = original as Call
        methods[name] = function (this: unknown, ...args: unknown[]) {
          record(args)
          return call.apply(this, args)
        }
      }
    }

    wrap(
      fs,
      ['readFileSync', 'readFile', 'createReadStream', 'openSync', 'open'],
      (args) => note(args[0]),
    )
    wrap(fs, ['readdirSync', 'readdir', 'opendirSync', 'opendir'], (args) =>
      noteDirectory(args[0]),
    )
    wrap(fs.promises, ['readFile', 'open'], (args) => note(args[0]))
    wrap(fs.promises, ['readdir', 'opendir'], (args) => noteDirectory(args[0]))
    wrap(
      childProcess,
      [
        'exec',
        'execSync',
        'execFile',
        'execFileSync',
        'spawn',
        'spawnSync',
        'fork',
      ],
      noteLaunch,
    )
    // ESM named imports of the builtins (import { readFileSync } from 'node:fs') see the wrappers too.
    syncBuiltinESMExports()
    fsHost[CONTROLLER_KEY] = active
    controller = active
  }

  // Each test file gets its own set; in worker-thread pools that share Node builtins across
  // isolated test files, the wrappers above stay installed once per worker and route into
  // the active file's set.
  const reads = new Set<string>()
  controller.reads = reads

  afterAll(() => {
    const testPath = expect.getState().testPath ?? ''
    const file = path
      .relative(path.resolve(root, 'web'), testPath)
      .split(path.sep)
      .join('/')
    const listed = [...reads].sort()
    controller.append(
      output,
      `${JSON.stringify({ file, count: listed.length, reads: listed })}\n`,
    )
  })
}
