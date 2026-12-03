#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""Fixtures of check-mktemp-cleanup.py: each shape of a kept, a removed and a sometimes-removed mktemp result, offline."""
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

CHECK = Path(__file__).with_name('check-mktemp-cleanup.py')


class MktempCleanup(unittest.TestCase):
    def run_on(self, body):
        with tempfile.TemporaryDirectory() as tmp:
            script = Path(tmp) / 'fixture.sh'
            script.write_text('#!/usr/bin/env bash\n' + body)
            result = subprocess.run([sys.executable, '-I', str(CHECK), str(script)], capture_output=True, text=True)
            return result.returncode, result.stdout + result.stderr

    def test_a_directory_nothing_removes_fails(self):
        rc, out = self.run_on('work=$(mktemp -d)\ncp a "$work/"\n')
        self.assertEqual(rc, 1, out)
        self.assertIn('fixture.sh:2: work=$(mktemp ...) is never removed', out)

    def test_an_exit_trap_removing_it_passes(self):
        self.assertEqual(self.run_on('work="$(mktemp -d)"\ntrap \'rm -rf -- "$work"\' EXIT\n')[0], 0)

    def test_a_cleanup_function_removing_it_passes(self):
        self.assertEqual(self.run_on('cleanup() { rm -rf "${out}"; }\nout=\ntrap cleanup EXIT\nout=$(mktemp)\n')[0], 0)

    def test_a_trap_armed_before_the_variable_is_assigned_fails(self):
        # An exit between the trap and the assignment removes whatever the caller exported under that name.
        rc, out = self.run_on('trap \'rm -rf "$MCBIN"\' EXIT\nbuild || exit 1\nMCBIN=$(mktemp -d)\n')
        self.assertEqual(rc, 1, out)
        self.assertIn('fixture.sh:2: the trap removes MCBIN before the script assigns it', out)
        rc, out = self.run_on('cleanup() { rm -rf "$W"; }\ntrap cleanup EXIT\nW=$(mktemp -d)\n')
        self.assertEqual(rc, 1, out)
        self.assertIn('fixture.sh:3: the trap removes W before the script assigns it', out)

    def test_a_variable_cleared_before_the_trap_or_assigned_before_it_passes(self):
        self.assertEqual(self.run_on('MCBIN=\ntrap \'rm -rf "$MCBIN"\' EXIT\nMCBIN=$(mktemp -d)\n')[0], 0)
        self.assertEqual(self.run_on('MCBIN=$(mktemp -d)\ntrap \'rm -rf "$MCBIN"\' EXIT\n')[0], 0)
        self.assertEqual(self.run_on('W=$(mktemp -d) || exit 2; trap \'rm -rf -- "$W"\' EXIT\n')[0], 0)

    def test_a_local_cleared_in_a_function_that_returns_fails(self):
        # The EXIT trap runs at the top level after f returns, where t is the caller's: `local t` cleared nothing there.
        rc, out = self.run_on('f() {\n  local t\n  trap \'rm -f "$t"\' EXIT\n  t=$(mktemp)\n}\n')
        self.assertEqual(rc, 1, out)
        self.assertIn('fixture.sh:4: the trap removes t, local to f(), which returns with the trap still armed', out)

    def test_an_assignment_in_another_function_is_not_the_clear(self):
        rc, out = self.run_on('prep() { W=$(mktemp -d); }\ntrap \'rm -rf "$W"\' EXIT\nprep\n')
        self.assertEqual(rc, 1, out)
        self.assertIn('fixture.sh:3: the trap removes W before the script assigns it at the top level', out)
        rc, out = self.run_on('W=\nf() {\n  trap \'rm -rf "$W"\' EXIT\n  W=$(mktemp -d)\n}\n')
        self.assertEqual(rc, 1, out)
        self.assertIn('fixture.sh:4: the trap removes W before the script assigns it in f()', out)

    def test_local_quoted_and_with_options_are_read(self):
        rc, out = self.run_on('f() {\n  local scratch="$(mktemp -d "${TMPDIR:-/tmp}/x.XXXXXX")"\n}\n')
        self.assertEqual(rc, 1, out)
        self.assertIn('scratch=$(mktemp ...)', out)

    def test_removing_another_variable_does_not_count(self):
        rc, out = self.run_on('a=$(mktemp)\nb=$(mktemp)\ntrap \'rm -f "$a"\' EXIT\n')
        self.assertEqual(rc, 1, out)
        self.assertIn('b=$(mktemp ...)', out)
        self.assertNotIn('a=$(mktemp ...)', out)

    def test_a_prefix_name_is_not_the_variable(self):
        self.assertEqual(self.run_on('tmp=$(mktemp)\nrm -f "$tmpfile"\n')[0], 1)

    def test_a_removal_in_a_comment_does_not_count(self):
        self.assertEqual(self.run_on('t=$(mktemp)\n# rm -rf "$t"\n')[0], 1)

    def test_a_removal_only_on_the_success_path_fails(self):
        # set -e, a failed step or an `exit 1` between the two lines leaves the file: only an EXIT trap runs on every exit.
        rc, out = self.run_on('set -e\nt=$(mktemp)\nmake-report > "$t"\nrm "$t"\n')
        self.assertEqual(rc, 1, out)
        self.assertIn('fixture.sh:3: t=$(mktemp ...) is removed only on some paths', out)

    def test_rmdir_and_rm_dash_dash_in_the_trap_pass(self):
        self.assertEqual(self.run_on('d=$(mktemp -d)\ntrap \'rmdir "$d"\' EXIT\n')[0], 0)
        self.assertEqual(self.run_on('f=$(mktemp)\ntrap -- \'rm -f -- "$f"\' EXIT\n')[0], 0)

    def test_a_trap_on_several_signals_with_exit_passes_and_without_exit_fails(self):
        self.assertEqual(self.run_on('f=$(mktemp)\ntrap "rm -f \\"$f\\"" EXIT INT TERM\n')[0], 0)
        self.assertEqual(self.run_on('f=$(mktemp)\ntrap \'rm -f "$f"\' 0\n')[0], 0)
        self.assertEqual(self.run_on('f=$(mktemp)\ntrap \'rm -f "$f"\' INT TERM\n')[0], 1)

    def test_a_double_quoted_trap_that_quotes_the_value_once_passes(self):
        self.assertEqual(self.run_on('w=$(mktemp -d)\ntrap "rm -rf -- $(printf \'%q\' "$w")" EXIT\n')[0], 0)
        self.assertEqual(self.run_on('w=$(mktemp -d)\ntrap "rm -rf -- \'$w\'" EXIT\n')[0], 0)

    def test_a_function_the_exit_trap_calls_through_another_passes(self):
        body = 'inner() { rm -rf "$w"; }\ncleanup() { inner; }\nw=\ntrap cleanup EXIT\nw=$(mktemp -d)\n'
        self.assertEqual(self.run_on(body)[0], 0)

    def test_a_function_no_trap_calls_does_not_count(self):
        rc, out = self.run_on('tidy() { rm -rf "$w"; }\nw=$(mktemp -d)\ntidy\n')
        self.assertEqual(rc, 1, out)
        self.assertIn('removed only on some paths', out)

    def test_a_return_trap_alone_is_not_every_exit(self):
        # An exit inside the function (set -e, a failed step) ends the shell without running RETURN.
        rc, out = self.run_on('f() {\n  local t; t=$(mktemp)\n  trap \'rm -f "$t"\' RETURN\n}\n')
        self.assertEqual(rc, 1, out)
        self.assertIn('removed only on some paths', out)

    def test_a_file_made_inside_a_directory_the_trap_removes_passes(self):
        body = 'w=$(mktemp -d)\ntrap \'rm -rf -- "$w"\' EXIT\nlog=$(mktemp "$w/log.XXXXXX")\nx=$(mktemp -p "$w")\n'
        self.assertEqual(self.run_on(body)[0], 0)

    def test_a_declared_keep_with_a_reason_passes_and_needs_the_reason(self):
        self.assertEqual(self.run_on('out=$(mktemp -d)  # mktemp-keep: out the caller reads the report here\n')[0], 0)
        self.assertEqual(self.run_on('out=$(mktemp -d)  # mktemp-keep: out\n')[0], 1)

    def test_an_unreadable_file_cannot_look(self):
        result = subprocess.run([sys.executable, '-I', str(CHECK), '/nonexistent/x.sh'], capture_output=True, text=True)
        self.assertEqual(result.returncode, 2)


# Each shape run for real with the caller's `work` exported to a directory, once straight through and once with an exit
# (EARLY=1) where the shape has its window: the gate passes exactly the shapes after which that directory still exists and
# TMPDIR is empty.
EXPORTED = [
    ('trap at the top level, then the assignment', 1,
     'trap \'rm -rf -- "$work"\' EXIT\n[ -z "${EARLY:-}" ] || exit 3\nwork=$(mktemp -d)\n'),
    ('cleared at the top level before the trap', 0,
     'work=\ntrap \'rm -rf -- "$work"\' EXIT\n[ -z "${EARLY:-}" ] || exit 3\nwork=$(mktemp -d)\n'),
    ('assigned in another function', 1,
     'prep() { work=$(mktemp -d); }\ntrap \'rm -rf -- "$work"\' EXIT\n[ -z "${EARLY:-}" ] || exit 3\nprep\n'),
    ('local, assigned, then the trap, in a function that returns (check-network-observation-wiring --selftest)', 1,
     'selftest() {\n  local work\n  work=$(mktemp -d)\n  trap \'rm -rf -- "${work:-}"\' EXIT\n}\nselftest\n'),
    ('local cleared, the trap, then the assignment, in a function that returns', 1,
     'f() {\n  local work\n  trap \'rm -rf -- "$work"\' EXIT\n  work=$(mktemp -d)\n}\nf\n'),
    ('local, and the function disarms the trap before it returns', 0,
     'f() {\n  local work\n  work=$(mktemp -d)\n  trap \'rm -rf -- "$work"\' EXIT\n  [ -z "${EARLY:-}" ] || exit 3\n'
     '  rm -rf -- "$work"\n  trap - EXIT\n}\nf\n'),
    ('local, in a function that ends in exit', 0,
     'main() {\n  local work\n  work=$(mktemp -d)\n  trap \'rm -rf -- "$work"\' EXIT\n  [ -z "${EARLY:-}" ] || exit 3\n  exit 0\n}\nmain\n'),
    ('local, in a function whose body is a subshell', 0,
     'f() (\n  local work\n  work=$(mktemp -d)\n  trap \'rm -rf -- "$work"\' EXIT\n  [ -z "${EARLY:-}" ] || exit 3\n)\nf\n'),
    ('local, with a RETURN trap, which an exit inside the function skips', 1,
     'f() {\n  local work\n  work=$(mktemp -d)\n  trap \'rm -rf -- "$work"\' RETURN\n  [ -z "${EARLY:-}" ] || exit 3\n}\nf\n'),
    ('local, removed by a top-level cleanup while the function runs, and cleared there', 0,
     'cleanup() { rm -rf -- "${work:-}"; }\nwork=\ntrap cleanup EXIT\nf() {\n  local work\n  work=$(mktemp -d)\n'
     '  [ -z "${EARLY:-}" ] || exit 3\n  rm -rf -- "$work"\n}\nf\n'),
    ('the same, not cleared at the top level', 1,
     'cleanup() { rm -rf -- "${work:-}"; }\ntrap cleanup EXIT\nf() {\n  local work\n  work=$(mktemp -d)\n'
     '  [ -z "${EARLY:-}" ] || exit 3\n  rm -rf -- "$work"\n}\nf\n'),
    ('local, expanded when the trap is armed', 0,
     'f() {\n  local work\n  work=$(mktemp -d)\n  trap "rm -rf -- $(printf \'%q\' "$work")" EXIT\n}\nf\n'),
    ('expanded when armed, before the assignment', 1,
     'trap "rm -rf -- \'$work\'" EXIT\nwork=$(mktemp -d)\n'),
]


LIB = ('lib_open() {\n  _state=$(mktemp)  # mktemp-keep: _state library state, removed by lib_close: '
       'every caller arms lib_cleanup in an EXIT trap before it calls lib_open\n}\n'
       'lib_cleanup() { rm -f -- "$_state"; }\n')


class CallerContract(unittest.TestCase):
    """A keep comment that leaves the removal to the caller's trap is checked at every caller (seven callers of
    scripts/lib/overlay-measurement.sh ran its close inline, so an exit between open and finish kept the state)."""

    def run_files(self, files):
        with tempfile.TemporaryDirectory() as tmp:
            paths = []
            for name, body in files.items():
                path = Path(tmp) / name
                path.write_text('#!/usr/bin/env bash\n' + body.replace('@TMP@', tmp))
                paths.append(str(path))
            result = subprocess.run([sys.executable, '-I', str(CHECK), *paths], capture_output=True, text=True)
            return result.returncode, result.stdout + result.stderr

    def test_a_caller_that_runs_the_close_inline_fails(self):
        rc, out = self.run_files({'lib.sh': LIB, 'caller.sh': '. ./lib.sh\nlib_open\nlib_close\n'})
        self.assertEqual(rc, 1, out)
        self.assertIn('caller.sh:3: calls lib_open with no EXIT trap set before it that runs lib_cleanup', out)

    def test_a_caller_whose_trap_reaches_the_cleanup_passes(self):
        self.assertEqual(self.run_files({'lib.sh': LIB, 'a.sh': '. ./lib.sh\ntrap lib_cleanup EXIT\nlib_open\n',
                                         'b.sh': 'bye() { rm -f x; lib_cleanup; }\ntrap bye EXIT\n. ./lib.sh\nlib_open\n'})[0], 0)

    def test_a_trap_armed_after_the_call_does_not_count(self):
        rc, out = self.run_files({'lib.sh': LIB, 'caller.sh': '. ./lib.sh\nlib_open\ntrap lib_cleanup EXIT\n'})
        self.assertEqual(rc, 1, out)
        self.assertIn('caller.sh:3: calls lib_open with no EXIT trap', out)

    def test_a_later_trap_that_drops_the_cleanup_fails(self):
        rc, out = self.run_files({'lib.sh': LIB, 'caller.sh': '. ./lib.sh\ntrap lib_cleanup EXIT\nlib_open\ntrap \'rm -f x\' EXIT\n'})
        self.assertEqual(rc, 1, out)
        self.assertIn('caller.sh:5: this EXIT trap replaces, after the call of lib_open on line 4, a trap that ran lib_cleanup', out)

    def test_the_opener_named_inside_an_argument_is_not_a_call(self):
        self.assertEqual(self.run_files({'lib.sh': LIB, 'caller.sh': "mutate a b 'lib_open \"$X\"' ': \"$X\"'\n"})[0], 0)

    def test_a_child_shell_arms_its_own_trap(self):
        bad = "out=$(bash -c '\n. ./lib.sh\nlib_open x')\n"
        good = "out=$(bash -c '\n. ./lib.sh\ntrap lib_cleanup EXIT\nlib_open x')\n"
        self.assertEqual(self.run_files({'lib.sh': LIB, 'caller.sh': bad})[0], 1)
        self.assertEqual(self.run_files({'lib.sh': LIB, 'caller.sh': good})[0], 0)

    def test_a_keep_that_names_the_callers_trap_in_free_words_fails(self):
        rc, out = self.run_files({'lib.sh': 'f() {\n  s=$(mktemp)  # mktemp-keep: s a library: the caller removes it from its trap\n}\n'})
        self.assertEqual(rc, 1, out)
        self.assertIn("the keep comment of s leaves its removal to the caller's trap in words the gate cannot check", out)
        self.assertEqual(self.run_files({'lib.sh': 'f() {\n  s=$(mktemp) || return  # mktemp-keep: s a library sets no EXIT trap '
                                                   'of its caller; removed below\n  rm -f "$s"\n}\n'})[0], 0)

    def test_what_a_helper_prints_is_judged_like_a_mktemp_result(self):
        helper = 'pick() {\n  d=$(mktemp -d)  # mktemp-keep: d handed out: every caller removes what pick prints in an EXIT trap\n  echo "$d"\n}\n'
        rc, out = self.run_files({'s.sh': helper + 'W=$(pick)\n'})
        self.assertEqual(rc, 1, out)
        self.assertIn('W=$(pick ...) is not removed on every exit', out)
        self.assertEqual(self.run_files({'s.sh': helper + 'W=\ntrap \'rm -rf -- "$W"\' EXIT\nW=$(pick)\n'})[0], 0)

    def test_it_lives_under_a_directory_another_files_trap_removes(self):
        battery = 'TMP=$(mktemp -d)\ntrap \'rm -rf "$TMP"\' EXIT\n'
        keep = 'f=$(mktemp "$TMP/x.XXXXXX")  # mktemp-keep: f sourced: it lives under TMP, which the EXIT trap of @TMP@/battery.sh removes\n'
        self.assertEqual(self.run_files({'battery.sh': battery, 'user.sh': keep})[0], 0)
        rc, out = self.run_files({'battery.sh': 'TMP=$(mktemp -d)  # mktemp-keep: TMP left on purpose\n', 'user.sh': keep})
        self.assertEqual(rc, 1, out)
        self.assertIn("that file's EXIT trap does not remove TMP", out)


class ExportedVariable(unittest.TestCase):
    def test_the_gate_passes_exactly_the_shapes_that_keep_the_callers_directory(self):
        for label, want, body in EXPORTED:
            with self.subTest(label), tempfile.TemporaryDirectory() as tmp:
                script, scratch = Path(tmp) / 'fixture.sh', Path(tmp) / 'scratch'
                script.write_text('#!/usr/bin/env bash\n' + body)
                gate = subprocess.run([sys.executable, '-I', str(CHECK), str(script)], capture_output=True, text=True)
                self.assertEqual(gate.returncode, want, gate.stdout)
                kept = clean = True
                for early in ('', '1'):
                    caller = Path(tmp) / f'callers-work{early}'
                    caller.mkdir()
                    scratch.mkdir(exist_ok=True)
                    env = {'PATH': '/usr/bin:/bin', 'work': str(caller), 'TMPDIR': str(scratch), 'EARLY': early}
                    subprocess.run(['bash', str(script)], env=env, capture_output=True, timeout=30)
                    kept = kept and caller.is_dir()
                    clean = clean and not list(scratch.iterdir())
                self.assertEqual(kept and clean, want == 0,
                                 f'{label}: the caller\'s directory {"survived" if kept else "was removed"}, '
                                 f'the mktemp result {"was removed" if clean else "was left"} on every exit')


if __name__ == '__main__':
    unittest.main()
