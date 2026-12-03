#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""scripts/check-i18n-dead-keys.py on small scratch trees: what counts as a reference, what does not,
the overlay, the baseline that only falls, and the answer when there is nothing to look at.

  python3 -I scripts/test-i18n-dead-keys.py
"""
import contextlib
import importlib.util
import io
import json
from pathlib import Path
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().parent / 'check-i18n-dead-keys.py'


def load(root):
    """The checker, pointed at a scratch tree."""
    spec = importlib.util.spec_from_file_location('dead_keys_under_test', SCRIPT)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    module.ROOT = root
    module.SRC = root / 'web' / 'src'
    module.FOUNDATION = module.SRC / 'lib' / 'i18n' / 'locales' / 'en'
    module.FEATURES = module.SRC / 'features'
    module.BASELINE = root / 'scripts' / 'i18n-dead-keys-baseline.json'
    return module


def write(root, relative, body):
    path = root / relative
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(body, encoding='utf-8')


def tree(root):
    write(root, 'web/src/lib/i18n/locales/en/common.json', json.dumps({
        'actions': {'close': 'Close', 'orphan': 'Nothing reads this'},
        'items': {'run': {'title': 'Run'}, 'job': {'title': 'Job'}},
        'count_one': '{{count}} thing',
        'count_other': '{{count}} things',
        'lonely_one': 'one lonely',
        'lonely_other': 'many lonely',
    }))
    write(root, 'web/src/features/billing/i18n/index.ts',
          "registerTranslations('billing', { en })\n")
    write(root, 'web/src/features/billing/i18n/en.json', json.dumps({
        'group': {'sub': {'leaf': 'Leaf'}, 'other': 'Other'},
        'overlay': {'only': 'Read by the Business overlay'},
        'dead': 'Dead',
    }))
    write(root, 'web/src/features/billing/billing.tsx',
          "const { t } = useTranslation('billing')\n"
          "t('common:actions.close')\n"
          "t(`common:items.${kind}.title`)\n"
          "t('count')\n"
          "t('group.sub', { returnObjects: true })\n")
    # A test that names a key is not a reference.
    write(root, 'web/src/features/billing/billing.test.tsx', "t('billing:dead')\n")


def run(module, *argv):
    out, err = io.StringIO(), io.StringIO()
    with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
        code = module.main(list(argv))
    return code, out.getvalue(), err.getvalue()


class DeadKeys(unittest.TestCase):
    def setUp(self):
        self._dir = tempfile.TemporaryDirectory()
        self.root = Path(self._dir.name)
        tree(self.root)
        self.module = load(self.root)

    def tearDown(self):
        self._dir.cleanup()

    def dead(self, *overlay):
        keys = self.module.english_keys()
        literals, patterns = self.module.references([self.module.SRC, *overlay])
        return self.module.dead_keys(keys, literals, patterns)

    def test_what_nothing_reads_is_dead_and_what_something_reads_is_not(self):
        dead = self.dead()
        # A literal with its namespace, a template over the key, a plural read by its base, and a
        # parent read as an object are all references.
        self.assertNotIn('actions.close', dead.get('common', []))
        self.assertNotIn('items.run.title', dead.get('common', []))
        self.assertNotIn('items.job.title', dead.get('common', []))
        self.assertNotIn('count_one', dead.get('common', []))
        self.assertNotIn('group.sub.leaf', dead.get('billing', []))
        # Nothing reads these, and a test does not count.
        self.assertEqual(dead['common'], ['actions.orphan', 'lonely_one', 'lonely_other'])
        self.assertEqual(dead['billing'], ['dead', 'group.other', 'overlay.only'])

    def test_the_business_overlay_is_a_reference(self):
        overlay = self.root / 'overlay'
        write(self.root, 'overlay/src/view.tsx', "t('billing:overlay.only')\n")
        self.assertIn('overlay.only', self.dead()['billing'])
        self.assertNotIn('overlay.only', self.dead(overlay).get('billing', []))

    def test_a_prefix_joined_with_plus_is_a_reference(self):
        # t('runState.' + state): the literal ends where the dynamic part begins.
        write(self.root, 'web/src/features/billing/i18n/en.json', json.dumps({
            'runState': {'running': 'Running', 'idle': 'Idle'}, 'dead': 'Dead',
        }))
        write(self.root, 'web/src/features/billing/plus.tsx',
              "t('runState.' + state)\nt('billing:' + name)\n")
        dead = self.dead()
        self.assertNotIn('runState.running', dead.get('billing', []))
        self.assertNotIn('dead', dead.get('billing', []))
        # A short fragment is not a prefix: 'a.' would fit every key.
        write(self.root, 'web/src/features/billing/short.tsx', "t('a.' + x)\n")
        self.assertIn('actions.orphan', self.dead()['common'])

    def test_a_key_read_inside_a_template_expression_is_a_reference(self):
        # `${t('actions.orphan')} ${ref}`: the quotes sit inside the ${} of a template literal.
        write(self.root, 'web/src/features/billing/inner.tsx',
              "const title = `${t('actions.orphan')} ${row.ref}`\n"
              "const nested = `a ${cond ? `b ${t('lonely_one')}` : ''}`\n")
        dead = self.dead()
        self.assertNotIn('actions.orphan', dead.get('common', []))
        self.assertNotIn('lonely_one', dead.get('common', []))

    def test_a_template_nested_in_a_template_expression_is_a_reference(self):
        # `${sent} ${t(`answer.${outcome}`)}`: the inner template sits inside the ${} of the outer
        # one, and its fixed parts name the keys 'answer.timeout' and 'answer.network'.
        write(self.root, 'web/src/features/billing/i18n/en.json', json.dumps({
            'answer': {'timeout': 'Timed out', 'network': 'Unreachable'}, 'dead': 'Dead',
        }))
        write(self.root, 'web/src/features/billing/nested.tsx',
              "return `${sent} ${t(`answer.${outcome}`)}`\n")
        dead = self.dead()
        self.assertNotIn('answer.timeout', dead.get('billing', []))
        self.assertNotIn('answer.network', dead.get('billing', []))
        self.assertIn('dead', dead['billing'])

    def test_a_template_three_deep_is_read_whole(self):
        write(self.root, 'web/src/features/billing/i18n/en.json', json.dumps({
            'answer': {'timeout': 'Timed out'}, 'dead': 'Dead',
        }))
        write(self.root, 'web/src/features/billing/deeper.tsx',
              "const deeper = `a ${cond ? `b ${t(`answer.${other}`)} c` : ''} d`\n")
        dead = self.dead()
        self.assertNotIn('answer.timeout', dead.get('billing', []))
        self.assertIn('dead', dead['billing'])

    def test_a_dynamic_part_may_be_empty(self):
        # `urgency.${level}` reads the key 'urgency.' when the level is the empty string (the
        # default urgency): the key with an empty last segment is a reference too.
        write(self.root, 'web/src/features/billing/i18n/en.json', json.dumps({
            'urgency': {'': 'Default', 'high': 'High'}, 'dead': 'Dead',
        }))
        write(self.root, 'web/src/features/billing/urgency.tsx',
              "t(`urgency.${level}`, { defaultValue: level })\n")
        dead = self.dead()
        self.assertNotIn('urgency.', dead.get('billing', []))
        self.assertNotIn('urgency.high', dead.get('billing', []))
        self.assertIn('dead', dead['billing'])

    def test_a_template_with_almost_nothing_fixed_is_too_broad_to_count(self):
        write(self.root, 'web/src/features/billing/broad.tsx', 't(`${a}.${b}`)\n')
        self.assertIn('actions.orphan', self.dead()['common'])

    def test_the_baseline_only_falls(self):
        code, out, _err = run(self.module, '--write-baseline')
        self.assertEqual(code, 0)
        committed = json.loads(self.module.BASELINE.read_text())['dead']
        self.assertEqual(committed, 6)
        self.assertEqual(run(self.module)[0], 0)
        # A key nobody reads, added: the count rises above the baseline.
        write(self.root, 'web/src/features/billing/i18n/en.json', json.dumps({
            'group': {'sub': {'leaf': 'Leaf'}, 'other': 'Other'},
            'overlay': {'only': 'x'}, 'dead': 'Dead', 'newest': 'New and unread',
        }))
        code, _out, err = run(self.module)
        self.assertEqual(code, 1)
        self.assertIn('7 dead', err)
        # A key removed: the count falls, the run passes and says the baseline can fall.
        write(self.root, 'web/src/features/billing/i18n/en.json', json.dumps({
            'group': {'sub': {'leaf': 'Leaf'}}, 'overlay': {'only': 'x'},
        }))
        code, out, _err = run(self.module)
        self.assertEqual(code, 0)
        self.assertIn('baseline can fall to 4', out)

    def test_no_keys_is_not_a_pass(self):
        with tempfile.TemporaryDirectory() as empty:
            module = load(Path(empty))
            write(Path(empty), 'scripts/i18n-dead-keys-baseline.json', '{"dead": 0}')
            code, _out, err = run(module)
            self.assertEqual(code, 2)
            self.assertIn('COULD NOT LOOK', err)

    def test_a_missing_baseline_or_overlay_is_not_a_pass(self):
        self.assertEqual(run(self.module)[0], 2)
        self.assertEqual(run(self.module, '--overlay', str(self.root / 'nowhere'))[0], 2)

    def test_the_committed_tree_has_a_baseline_it_can_read(self):
        committed = SCRIPT.parent / 'i18n-dead-keys-baseline.json'
        value = json.loads(committed.read_text())['dead']
        self.assertIs(type(value), int)
        self.assertGreaterEqual(value, 0)


if __name__ == '__main__':
    sys.exit(unittest.main(verbosity=2))
