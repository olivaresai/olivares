# Wave A capture kit

The console screens of Olivares AI 0.10, wave A, taken through `e2e/console-review-captures.spec.ts`. Each
screen is taken at 1440x900 and 390x844, in the light and the dark theme.

## Adding the screens of an issue

1. Add `web/e2e/wave-a/<issue>.ts` exporting `SCREENS_<issue>: Screen[]` (types and helpers in
   `web/e2e/review-kit.ts`).
2. In `index.ts`, add one import and one spread to `WAVE_A`. Change nothing else of the kit.
3. Each screen has `id: 'A<issue>-<nn>'`, `sizes: 'WXMN'` and `tag: '@wave-a-<issue>'`. A wait names
   the state the picture must show on the binary under review, never a state a later pull request
   brings.
4. Call `settled(c)` (`review-kit.ts`) before every picture of an estate screen. The status bar fills in
   from background reads after the page's heading, so a picture taken at the heading shows a different
   bar from one screen to the next. While a menu or a dialog is open, call it before opening it: an
   open menu hides the rest of the page from role queries.

## Taking the pictures

From the repository root, on a binary built from the head:

```
OLIVARES_BIN=<binary built from the head> REVIEW_CAPTURE_DIR=playwright-report/wave-a \
  bash scripts/docs-captures.sh e2e/console-review-captures.spec.ts --grep @wave-a-<issue>
```

The output goes to `web/playwright-report/wave-a/`: one
`A<issue>-<nn>-<slug>[-<part>]-<width>-<theme>.png` per picture, plus `captures.txt`, which has one line
per picture with the sha256 of the binary. The harness empties the folder at the start of each run, and
refuses a `REVIEW_CAPTURE_DIR` outside `web/playwright-report`.

The capture host needs a Japanese, a Korean and a Chinese font (Settings > Language names the languages
in their own script). `docs-captures.sh` refuses a host without them, before any engine starts.

## What a picture pins, and what it does not

- **Pinned:** the window (1440x900 or 390x844 at scale 2), the theme, the language (`en`, locale
  `en-US`) and the time zone (`UTC`), whatever the host's own are.
- **Not pinned: the wall clock.** The estate is seeded at run time, so the greeting («Good evening»),
  the relative times («53 seconds ago», «3 minutes ago») and the elapsed counters («Working 1m 22s»)
  differ in every run. A reviewer compares those across runs as different, not as a defect. A text
  beside them can change too: in the Overview rows an account label is whole or cut («Anthropic team
  ...») depending on the width of the time next to it.

As heavy jobs (`heavy-job.sh --remote <LANE>-<step> <kind> -- …`, from the clone's root):

| Step     | Kind                                                   | Command                                                                                                                                                                                                                                                                  |
| -------- | ------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| binary   | `build`, with `--fetch bin/olivares`                   | `bash -c 'pnpm --dir web install --frozen-lockfile && (cd web && node node_modules/vite/bin/vite.js build) && cp web/public/PLACEHOLDER core/internal/webui/dist/ && bash scripts/build-connectors.sh && . scripts/lib/build-bin.sh && build_olivares_bin bin/olivares'` |
| captures | `browser`, with `--fetch web/playwright-report/wave-a` | `bash -c 'rm -rf web/playwright-report/wave-a; OLIVARES_BIN=$PWD/bin/olivares REVIEW_CAPTURE_DIR=playwright-report/wave-a bash scripts/docs-captures.sh e2e/console-review-captures.spec.ts --grep @wave-a-<issue>'`                                                     |

`scripts/build-web.sh` runs `tsc -b` before vite and goes over the 4 GiB limit of a heavy job (rc 137).
The binary line skips only that type check, which runs as its own job, project by project (`tsc --noEmit` at
`web/` checks nothing: its `tsconfig.json` lists no files):

```
cd web && export NODE_OPTIONS=--max-old-space-size=3072 && pnpm exec tsc -p tsconfig.app.json \
  && pnpm exec tsc -p tsconfig.node.json && pnpm exec tsc -p tsconfig.e2e.json
```

## The estate the pictures show

The harness seeds the invented customer Larkspur Freight (`scripts/seed-demo-dataset.py`) and signs in as its
demo administrator. Under `--grep @wave-a-<issue>` a screen has the estate, signed in as the
administrator, and the setup engine; nothing else.

- **The estate is the edition it runs on.** On a Community binary, a capability placed above Community
  answers 403 `edition_required`. The seeders skip that part, in one line each, and continue: the skills
  pack, the MCP servers, the DLP rules, the budget, the evals, the catalog, the managed settings, the
  volume seeder's Engineer surfaces and adoption. They skip only on a build that says it is Community,
  and the dataset seeder only in the steps an edition may refuse (`scripts/lib/demo_edition.py`
  `EDITION_STEPS`); the same refusal anywhere else is an error. No seeder expects a 501. Wave A's areas are Community screens, so the kit runs on a Community estate.
  Estates for Engineer and Business (a licensed build that serves those parts) are not built yet.
- **A session is its launcher's.** Each person signs in as themselves, makes their own login of a tool
  and launches their own sessions on it. The administrator launches the sessions on the organization's
  team keys and on its own Claude login, so the administrator's Sessions screen shows the
  administrator's own sessions. Nobody launches or reads a session for somebody else.

## What each later area adds

The kit gives a later area only the estate signed in as the administrator, and the setup engine. The
capture tables of the wave A briefs need more, and each area's pull request adds the scenario its own
screens need: in its own file where it can, and in `scripts/docs-captures.sh` (boot or seeding) where it
cannot, named in that pull request.

| Scenario the kit does not give                                                               | Where the harness has it today                                                             | Screens that need it                                                                                                                                 |
| -------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------ | ---------------------------------------------------------------------------------------------------------------------------------------------------- |
| A fresh install: `fresh` (no tool signed in), `ready` (tools signed in, nothing run), `idle` | booted only for `--grep @review` (`docs-captures.sh`)                                      | 4935: A4935-03 login, A4935-07 first-screen, A4935-08 settings-setup; 4937: A4937-04 sessions-list-empty; 4938: A4938-02 start-composer (`one-tool`) |
| A signed-out page                                                                            | not in the kit: `go` signs in first                                                        | 4935: A4935-03 login, A4935-05 trust (clear the cookies before `goto`)                                                                               |
| A member of the estate signed in as themselves                                               | not in the kit: `go` signs in only as the administrator                                    | 4935: A4935-06 choose-password (a member made with «must change password»); 4937: A4937-07 overview-member; 4939: A4939-06 thread-member             |
| An invitation link, a pairing code                                                           | not in the kit                                                                             | 4935: A4935-04 accept-invite, A4935-09 pair                                                                                                          |
| A session waiting for a person (a held turn that asks for approval)                          | started only for `--grep @review` (the fixture «Open the dependency upgrade pull request») | 4939: A4939-03 thread-approval                                                                                                                       |
| A session with two edited files                                                              | made only for `--grep @review` (the checkout refactor's two edits in storefront-web)       | 4939: A4939-01 thread, A4939-02 thread-pane                                                                                                          |
| A session with no turn yet                                                                   | not in the kit                                                                             | 4939: A4939-04 thread-first                                                                                                                          |
| An engine restart under an open terminal                                                     | not in the kit                                                                             | 4932: A4932-04 terminal-ended                                                                                                                        |

The estate already gives the rest of those tables: the administrator's own sessions, three of them
working and two done (4937, 4938's `working` part, 4939's `working` part, 4932's session in a Git
folder), and the New session start on the estate.
