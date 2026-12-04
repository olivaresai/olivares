#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# test-guard-bash.sh — the witness of `.claude/hooks/guard-bash.sh`.
#
# ⛔ WHY IT EXISTS. That hook cuts off commands that measure wrongly in this environment, and until today **nothing
# tested it**: no script in the tree reads `.claude/hooks/`. A guard without a witness is a
# lesson written and defenseless — it can be broken entirely without anything going red, and the symptom would be
# the worst possible: **it stops cutting and nobody finds out**, because a hook that does not block is
# indistinguishable from a hook that was not needed.
#
# WHAT IT CHECKS, and both directions matter equally:
#   · it CUTS what it must cut (rc 2)         — if it stops doing so, the control disappears silently
#   · it LETS PASS what is not that (rc 0)    — a false positive costs real work to every contributor
#   · the `# guard:ok` escape works           — or the documented override would be a lie
#   · it FAILS OPEN without `jq`              — that is its declared stance: a broken guardian that
#                                                blocks everything turns a slip into a dead session
#
# It ALSO qualifies, by the same standard, the `heavy-job` rule of guard-bash.sh (a build, test
# or browser outside the wrapper) and `.claude/hooks/guard-edit.sh` (an applied migration and
# generated output). One witness for the `.claude/hooks` guards: a second script would be a second
# mechanism for the same question.
set -uo pipefail

# Git isolation: this script pairs `mktemp -d` with `git` (although here `git` only appears
# as test DATA, a string passed to the hook) and the gate does not tell use from data, rightly:
# a poisoned GIT_DIR would point at the real repo and the cost of being wrong is destroying something.
# Fail closed: not being able to sanitize is «could not isolate», never «no need to isolate».
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}

cd "$(dirname "$0")/.."
# export-closure: hub-only .claude/hooks/guard-bash.sh — the hook belongs to the WORKING ENVIRONMENT, not
# to the product: it cuts off commands that measure wrongly on this box (zsh, noexec /tmp, shared clone) and it makes no
# sense in the published tree, which has neither those conditions nor runs session hooks.
# That is why the export removes it and this witness calls it GUARDED: if it is not there, it exits 2 —COULD NOT
# LOOK— instead of faking a pass.
if [ -f ".claude/hooks/guard-bash.sh" ]; then
	H=".claude/hooks/guard-bash.sh"
else
	# The hook is hub-only (`.claude/` is TOP_BLOCK). In a stamped public export that
	# absence is the contract, not a missing control: answer SCOPED. In any other tree
	# it remains COULD NOT LOOK (exit 2).
	_cls=""
	if [ -f scripts/hub-leg.sh ]; then
		_cls="$(bash scripts/hub-leg.sh --classify --root . 2>/dev/null || true)"
	fi
	if [ "$_cls" = "public" ]; then
		echo "test-guard-bash: SCOPED — public export; .claude/hooks/guard-bash.sh is hub-only"
		echo "  session tooling and is curated out of the published tree. This witness has no"
		echo "  subject here and never will. In the full source tree it still grades the hook."
		exit 0
	fi
	echo "test-guard-bash: .claude/hooks/guard-bash.sh does not exist (hub-only); cannot test it" >&2
	exit 2
fi
command -v jq >/dev/null 2>&1 || { echo "test-guard-bash: without jq cannot construct input" >&2; exit 2; }

pass=0; fail=0
_err="$(mktemp)"
# A case that expects rc 2 can carry a MARK: a fragment of the message of the rule that must stop it.
# Without one, a case would also pass if ANOTHER rule stopped it.
run_case() { # run_case <name> <expected-rc> <command> [mark-on-stderr]
	local name="$1" want="$2" cmd="$3" mark="${4:-}" rc=0
	# export-closure: hub-only .claude/hooks/guard-bash.sh — the hook belongs to the working environment and the
	# export removes it; the call is GUARDED right here because a declaration excuses a call
	# that is guarded, not a file: without the guard, in the published tree this line would die with exit 127.
	if [ ! -f "$H" ]; then
		printf 'FAIL  %-58s (hook disappeared during the run)\n' "$name"; fail=$((fail + 1)); return
	fi
	printf '%s' "$(jq -nc --arg c "$cmd" '{tool_input:{command:$c}}')" | bash "$H" >/dev/null 2>"$_err" || rc=$?
	if [ "$rc" -eq "$want" ] && { [ -z "$mark" ] || grep -qF -- "$mark" "$_err"; }; then
		printf 'ok    %-58s rc=%s\n' "$name" "$rc"; pass=$((pass + 1))
	else
		printf 'FAIL  %-58s rc=%s, expected %s%s\n' "$name" "$rc" "$want" "${mark:+ with \"$mark\" on stderr}"; fail=$((fail + 1))
	fi
}

# --- CUTS (rc 2) · each with the measurement that put it in the hook ---
run_case "for over an unquoted variable (zsh does not split words)" 2 'for x in $VAR; do echo $x; done'
run_case "/dev/tcp probe (zsh does not implement it: always reports closed)"  2 '(echo > /dev/tcp/localhost/5432) 2>/dev/null'
run_case "kill by pattern on a shared host"                        2 'pkill -f something'
run_case "git add without a path in a shared clone"                        2 'git add -A'
run_case "comm over lists sorted with sort -n"                       2 'comm -23 <(sort -n a) <(sort -n b)'

# --- LETS PASS (rc 0): a false positive costs real work ---
run_case "for over a QUOTED variable"                         0 'for x in "$VAR"; do echo "$x"; done'
run_case "while read, the correct form in zsh"                          0 'while IFS= read -r x; do echo "$x"; done < f'
run_case "git add WITH an explicit path"                                    0 'git add core/something.go'
run_case "comm over lexicographically sorted lists"                      0 'comm -23 a.lex b.lex'
run_case "standalone sort -n, without comm"                                      0 'sort -n input.txt'
# ⛔ KNOWN LIMITATION, PINNED ON PURPOSE WITH rc=2. The hook matches the WORD, not the subject:
#    the forbidden word INSIDE a string fires anyway. Measured twice on 2026-08-31, both
#    with the word in an `echo` of explanatory prose.
#    It is NOT «fixed» without parsing the command — telling code from string in shell requires a lexer,
#    and this hook exists to be cheap and to fail open. It is PINNED here so that whoever changes it
#    sees that the change is deliberate: if it ever stops cutting, this row goes red and forces
#    a decision, instead of the control loosening without anyone noticing.
#    The documented escape (`# guard:ok`) is the way out for the legitimate case.
run_case "LIMITATION: the word in prose ALSO triggers"               2 'echo "do not use pkill here"'
run_case "kill by PID, the approved form"                      0 'kill -TERM 1234'

# --- the documented escape ---
run_case "guard:ok escape on a blocked command"              0 'git add -A # guard:ok'

# --- FAILS OPEN: it is its stance, and it is pinned so that it is not inverted by accident ---
no_jq=0
# ⚠ ONLY `jq` is removed, not the whole PATH: a `PATH=/nonexistent` kills `cat` too and returns
#   127 («command not found»), which is NOT the hook's fail-open but that nothing started.
#   Measured: the first version of this test gave 127 and accused the hook of something it did not do.
_nojq="$(mktemp -d)"; trap 'rm -rf "$_nojq"' EXIT
for _b in cat printf grep sed awk bash; do
	_p="$(command -v "$_b" 2>/dev/null)" && ln -sf "$_p" "$_nojq/$_b"
done
# export-closure: hub-only .claude/hooks/guard-bash.sh — same reason as above; the
# declaration is repeated because this call site is far from the first one and an exemption holds where someone
# looked, not across the whole file.
if [ -f "$H" ]; then
	printf '%s' '{"tool_input":{"command":"git add -A"}}' \
		| PATH="$_nojq" bash "$H" >/dev/null 2>&1 || no_jq=$?
fi
if [ "$no_jq" -eq 0 ]; then
	printf 'ok    %-58s rc=0\n' "without jq FAILS OPEN (declared behavior)"; pass=$((pass + 1))
else
	printf 'FAIL  %-58s rc=%s, expected 0\n' "without jq FAILS OPEN (declared behavior)" "$no_jq"; fail=$((fail + 1))
fi

# --- GUARD 6: `pgrep -f` whose result is KILLED in the same command -----------------------------
# The pattern travels in the command line that `pgrep` inspects, so it matches ITSELF. It is not
# an oversight: it is structural, and `-f` guarantees it. The case that put it here is from 2026-09-01 and is
# my own — a `pgrep -f` of mine matched my shell and the neighboring `kill` sent it SIGTERM (rc 144).
run_case "pgrep -f result killed in the same command"  2 'pgrep -f foo | xargs kill'
run_case "and the loop form that caused the failure"         2 'for p in $(pgrep -f foo); do kill $p; done'
run_case "and --full, the equivalent long option"              2 'pgrep --full foo && kill 123'
# ⚠ THE THREE NEGATIVES MATTER AS MUCH AS THE POSITIVES: without them the guard could be
#    blocking EVERYTHING and these rows would not see it.
run_case "inspection does not kill: pgrep -f alone, without kill, PASSES"         0 'pgrep -f foo'
run_case "kill by PID without pgrep PASSES"                         0 'kill -TERM 1234'
run_case "without -f it does not apply: pgrep -l does not inspect cmdline"  0 'pgrep -l foo | wc -l'

# --- heavy-job RULE: compilation, test or browser OUTSIDE the wrapper ------------------------
# Why the hook has it: on 2026-10-08 five local Go suites drove the server to load 98.
# Calibrated in bash (the hook runs in bash; the interactive shell uses a different `grep`). The rows that cut
# carry the `heavy-job` MARK: without it they would pass anyway if another rule cut them.
HJ='bash /opt/olivares/heavy-job.sh'
# CUTS (rc 2): every way a heavy job reaches the command line without the wrapper.
run_case "heavy: go test of a package"                          2 'go test ./core/api' heavy-job
run_case "heavy: go test with flags and -run"                   2 'go test -p 2 ./core/api -run TestX -count=1' heavy-job
run_case "heavy: go build"                                      2 'go build ./cmd/olivares' heavy-job
run_case "heavy: after cd && (command position after &&)"       2 'cd core && go build ./...' heavy-job
run_case "heavy: after a semicolon"                             2 'echo hi; go test ./x' heavy-job
run_case "heavy: inside a subshell, opening paren"              2 '(go test ./x)' heavy-job
run_case "heavy: inside a subshell, after cd &&"                2 '(cd web && pnpm test)' heavy-job
run_case "heavy: inside a brace group"                          2 '{ go test ./x; }' heavy-job
run_case "heavy: behind a pipe"                                 2 'echo x | go test ./y' heavy-job
run_case "heavy: behind then (if ...; then go test)"            2 'if true; then go test ./x; fi' heavy-job
run_case "heavy: env assignment prefix"                         2 'GOFLAGS=-p=8 go test ./core/api' heavy-job
run_case "heavy: quoted env assignment prefix"                  2 'GOFLAGS="-p 8" go test ./core/api' heavy-job
run_case "heavy: time wrapper"                                  2 'time go test ./core/api' heavy-job
run_case "heavy: nice wrapper with its option"                  2 'nice -n 10 go test ./core/api' heavy-job
run_case "heavy: env wrapper"                                   2 'env FOO=1 go test ./core/api' heavy-job
run_case "heavy: sudo wrapper"                                  2 'sudo go test ./core/api' heavy-job
run_case "heavy: nohup wrapper"                                 2 'nohup go test ./core/api &' heavy-job
run_case "heavy: xargs wrapper"                                 2 'echo ./x | xargs go test' heavy-job
run_case "heavy: timeout wrapper"                               2 'timeout 600 go test ./core/api' heavy-job
run_case "heavy: timeout wrapper with -k"                       2 'timeout -k 5 600 go test ./core/api' heavy-job
run_case "heavy: go -C <dir> test"                              2 'go -C core test ./api' heavy-job
run_case "heavy: task build:bin"                                2 'task build:bin' heavy-job
run_case "heavy: task test"                                     2 'task test' heavy-job
run_case "heavy: task e2e"                                      2 'task e2e' heavy-job
run_case "heavy: pnpm --dir web build"                          2 'pnpm --dir web build' heavy-job
run_case "heavy: pnpm -C web test"                              2 'pnpm -C web test' heavy-job
run_case "heavy: pnpm --filter web test"                        2 'pnpm --filter web test' heavy-job
run_case "heavy: pnpm run build"                                2 'pnpm run build' heavy-job
run_case "heavy: pnpm test"                                     2 'pnpm test' heavy-job
run_case "heavy: pnpm e2e"                                      2 'pnpm e2e' heavy-job
run_case "heavy: bare pnpm vitest"                              2 'pnpm vitest run' heavy-job
run_case "heavy: pnpm exec vitest"                              2 'pnpm --dir web exec vitest run' heavy-job
run_case "heavy: pnpm exec playwright"                          2 'pnpm exec playwright test' heavy-job
run_case "heavy: pnpm dlx playwright"                           2 'pnpm dlx playwright test' heavy-job
run_case "heavy: npx vitest"                                    2 'npx vitest run' heavy-job
run_case "heavy: npx playwright"                                2 'npx playwright test' heavy-job
run_case "heavy: bare playwright test"                          2 'playwright test --workers=1' heavy-job
run_case "heavy: hidden in bash -c after &&"                    2 "bash -c 'cd web && pnpm test'" heavy-job
run_case "heavy: bash -c, single quotes, first word"            2 "bash -c 'go test ./x'" heavy-job
run_case "heavy: sh -c, double quotes, first word"              2 'sh -c "go test ./x"' heavy-job
# LETS PASS (rc 0): the wrapper, what is not heavy, and the word that is not a command.
# The wrapped ones that really TEST the exemption are those carrying the heavy command in command
# position after `-c '`: removing the exemption would put them at rc 2.
run_case "heavy: wrapped sh -c go test passes"                  0 "$HJ W1-x test -- sh -c 'go test ./x'"
run_case "heavy: wrapped bash -c pnpm vitest passes"            0 "$HJ --remote W1-x test -- bash -c 'cd web && pnpm install --frozen-lockfile && pnpm vitest run'"
run_case "heavy: wrapped go test passes"                        0 "$HJ W1-x test -- go test ./core/api"
run_case "heavy: wrapped --remote multi-package passes"         0 "$HJ --remote W1-x test -- go test -p 2 ./..."
run_case "heavy: wrapped git push passes"                       0 "$HJ W1-push build -- git push origin task/1-x"
run_case "heavy: wrapper status passes"                         0 "$HJ --status"
run_case "heavy: go vet passes"                                 0 'go vet ./core/api'
run_case "heavy: gofmt passes"                                  0 'gofmt -l core/api'
run_case "heavy: go list and mod tidy pass"                     0 'go list ./... && go mod tidy'
run_case "heavy: git status passes"                             0 'git status --short'
run_case "heavy: git diff passes"                               0 'git diff origin/main...HEAD -- go.mod'
run_case "heavy: git commit passes"                             0 'git commit -m "fix(api): tidy the handler"'
run_case "heavy: pnpm install passes"                           0 'pnpm install --frozen-lockfile'
run_case "heavy: task lint passes"                              0 'task lint:guard-bash'
run_case "heavy: task --list passes"                            0 'task --list'
run_case "heavy: task testdata is not task test"                0 'task testdata'
run_case "heavy: word quoted in echo passes"                    0 'echo "run go test later"'
run_case "heavy: word quoted in grep passes"                    0 'grep -rn "go test" docs'
# The documented escape is also valid for this rule.
run_case "heavy: guard:ok escape on go test"                    0 'go test ./core/api # guard:ok'
# ⛔ KNOWN LIMITATIONS, PINNED ON PURPOSE (same reason as the `pkill` in prose row): the rule
#    matches the word, not the subject. If someone refines it, these rows go red and force a decision.
run_case "LIMITATION: go test after ; inside a commit message ALSO triggers" 2 'git commit -m "x; go test ./y"' heavy-job
run_case "LIMITATION: a heredoc LINE starting with go test ALSO triggers"    2 $'cat > notes.md <<EOF\nRun:\ngo test ./core/api\nEOF' heavy-job
run_case "LIMITATION: npm test is not covered"                  0 'npm test'
run_case "LIMITATION: task -d <dir> test is not covered"        0 'task -d core test'

# --- guard-edit.sh: applied migrations and generated output ------------------------------------
# export-closure: hub-only .claude/hooks/guard-edit.sh — sibling of guard-bash.sh: a hook of the
# WORKING ENVIRONMENT that the export removes along with `.claude/`; the calls are guarded by -f.
if [ -f ".claude/hooks/guard-edit.sh" ]; then
	E=".claude/hooks/guard-edit.sh"
else
E="" # absent: every guard-edit row goes red ("hook missing") instead of passing silently
fi
_fx="$(mktemp -d)"; _fxnogit="$(mktemp -d)"; _fxnoref="$(mktemp -d)"
_pub=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap 'rm -rf -- "${_pub:-}"; rm -rf "$_nojq" "$_fx" "$_fx.lnk" "$_fxnogit" "$_fxnoref"; rm -f "$_err"' EXIT
# Fixture: a repo whose origin/main ALREADY has applied migrations (with .down, at the root and nested in a
# subdirectory), a .sql and a README that are NOT migrations, and a HEAD AHEAD of origin/main with a
# migration that exists only on the branch.
mkdir -p "$_fx/modules/x/migrations/sqlite" "$_fx/migrations" "$_fx/docs" \
	"$_fxnogit/modules/x/migrations" "$_fxnoref/modules/x/migrations"
: > "$_fx/modules/x/migrations/001_a.up.sql"; : > "$_fx/modules/x/migrations/001_a.down.sql"
: > "$_fx/modules/x/migrations/sqlite/003_s.up.sql"
: > "$_fx/migrations/002_top.sql"; : > "$_fx/migrations/README.md"; : > "$_fx/docs/query.sql"
: > "$_fxnogit/modules/x/migrations/001_a.up.sql"; : > "$_fxnoref/modules/x/migrations/001_a.up.sql"
{ git -C "$_fx" init -q \
	&& git -C "$_fx" add modules migrations docs \
	&& git -C "$_fx" -c user.name=t -c user.email=t@t -c commit.gpgsign=false commit -qm fixture \
	&& git -C "$_fx" update-ref refs/remotes/origin/main HEAD \
	&& : > "$_fx/modules/x/migrations/004_ahead.up.sql" \
	&& git -C "$_fx" add modules \
	&& git -C "$_fx" -c user.name=t -c user.email=t@t -c commit.gpgsign=false commit -qm ahead \
	&& git -C "$_fxnoref" init -q \
	&& ln -sfn "$_fx" "$_fx.lnk" \
	&& ln -sfn core/api/x.gen.go "$_fx/link.go"; } || { echo "test-guard-bash: cannot build the guard-edit fixture" >&2; exit 2; }

run_case_edit() { # run_case_edit <name> <expected-rc> <project> <file-path> [stderr-mark]
	local name="$1" want="$2" proj="$3" path_arg="$4" mark="${5:-}" rc=0
	if [ ! -f "$E" ]; then
		printf 'FAIL  %-58s (hook missing)\n' "$name"; fail=$((fail + 1)); return
	fi
	printf '%s' "$(jq -nc --arg p "$path_arg" '{tool_input:{file_path:$p}}')" \
		| CLAUDE_PROJECT_DIR="$proj" bash "$E" >/dev/null 2>"$_err" || rc=$?
	if [ "$rc" -eq "$want" ] && { [ -z "$mark" ] || grep -qF -- "$mark" "$_err"; }; then
		printf 'ok    %-58s rc=%s\n' "$name" "$rc"; pass=$((pass + 1))
	else
		printf 'FAIL  %-58s rc=%s, expected %s%s\n' "$name" "$rc" "$want" "${mark:+ with \"$mark\" on stderr}"; fail=$((fail + 1))
	fi
}

# settings.json runs the hooks DIRECTLY, not through `bash`: without the execute bit Claude Code gets
# "permission denied", treats it as a non-blocking error, and the guard goes inert without anyone
# noticing. The rest of the witness calls them with `bash "$H"`, so THIS is the only place that sees it.
# Two explicit blocks and not a `for`: `lint:export-closure` only recognizes a presence test if it sees
# the path declared in the test itself, and a loop variable hides it.
if [ -x "$H" ]; then
	printf 'ok    %-58s\n' "guard-bash.sh is executable"; pass=$((pass + 1))
else
	printf 'FAIL  %-58s\n' "guard-bash.sh is NOT executable (settings.json runs it directly)"; fail=$((fail + 1))
fi
if [ -x "$E" ]; then
	printf 'ok    %-58s\n' "guard-edit.sh is executable"; pass=$((pass + 1))
else
	printf 'FAIL  %-58s\n' "guard-edit.sh is NOT executable (settings.json runs it directly)"; fail=$((fail + 1))
fi

# BLOCKS (rc 2)
run_case_edit "edit: generated Go (*.gen.go)"                    2 "$_fx" "$_fx/core/api/openapi_op_descriptions.gen.go" "generated output"
run_case_edit "edit: generated TypeScript (*.gen.ts)"            2 "$_fx" "$_fx/web/src/lib/api/openapi.gen.ts" "generated output"
run_case_edit "edit: embedded console output (webui/dist)"       2 "$_fx" "$_fx/core/internal/webui/dist/index.html" "generated output"
run_case_edit "edit: applied migration (.up.sql on origin/main)" 2 "$_fx" "$_fx/modules/x/migrations/001_a.up.sql" "already applied"
run_case_edit "edit: applied migration (.down.sql)"              2 "$_fx" "$_fx/modules/x/migrations/001_a.down.sql" "already applied"
run_case_edit "edit: applied migration in a nested subdirectory" 2 "$_fx" "$_fx/modules/x/migrations/sqlite/003_s.up.sql" "already applied"
run_case_edit "edit: applied migration in a top-level migrations/" 2 "$_fx" "$_fx/migrations/002_top.sql" "already applied"
run_case_edit "edit: .. segments cannot dodge the dist rule"     2 "$_fx" "$_fx/core/../core/internal/webui/dist/a.js" "generated output"
run_case_edit "edit: a symlinked project dir cannot dodge it"    2 "$_fx.lnk" "$_fx/core/api/x.gen.go" "generated output"
run_case_edit "edit: a symlink INSIDE the path cannot dodge it"  2 "$_fx" "$_fx/link.go" "generated output"
# LETS PASS (rc 0)
run_case_edit "edit: a NEW migration (not on origin/main) passes" 0 "$_fx" "$_fx/modules/x/migrations/002_b.up.sql"
run_case_edit "edit: a migration only on the branch (HEAD ahead of origin/main) passes" 0 "$_fx" "$_fx/modules/x/migrations/004_ahead.up.sql"
run_case_edit "edit: ordinary Go source passes"                  0 "$_fx" "$_fx/core/api/server.go"
run_case_edit "edit: a tracked .sql outside migrations/ passes"  0 "$_fx" "$_fx/docs/query.sql"
run_case_edit "edit: a tracked non-.sql inside migrations/ passes" 0 "$_fx" "$_fx/migrations/README.md"
run_case_edit "edit: a path outside the project passes"          0 "$_fx" "/tmp/elsewhere/x.gen.go"
run_case_edit "edit: a sibling dir sharing the project prefix passes" 0 "$_fx" "$_fx-other/x.gen.go"
run_case_edit "edit: gen-like names that are not generated pass" 0 "$_fx" "$_fx/core/api/generator.go"
run_case_edit "edit: *.generated.go is not *.gen.go"             0 "$_fx" "$_fx/core/api/x.generated.go"
run_case_edit "edit: a docs file under dist-like name passes"    0 "$_fx" "$_fx/docs/dist/notes.md"
# ⛔ KNOWN LIMITATION: Go-coded migrations grow in place and a path-based rule does not guard them.
run_case_edit "LIMITATION: Go-coded migrations (schema.go) pass"  0 "$_fx" "$_fx/core/internal/store/sqlstore/schema.go"
# FAILS OPEN: with no origin/main, outside a repo, with no path and with no jq, the edit is let through.
run_case_edit "edit: no origin/main ref FAILS OPEN"              0 "$_fxnoref" "$_fxnoref/modules/x/migrations/001_a.up.sql"
run_case_edit "edit: not a git repo FAILS OPEN"                  0 "$_fxnogit" "$_fxnogit/modules/x/migrations/001_a.up.sql"
run_case_edit "edit: empty file_path FAILS OPEN"                 0 "$_fx" ""
# If the hook is missing, the initial value 1 turns the row red instead of passing silently.
no_jq_edit=1
if [ -f "$E" ]; then
	no_jq_edit=0
	printf '%s' "{\"tool_input\":{\"file_path\":\"$_fx/core/api/x.gen.go\"}}" \
		| CLAUDE_PROJECT_DIR="$_fx" PATH="$_nojq" bash "$E" >/dev/null 2>&1 || no_jq_edit=$?
fi
if [ "$no_jq_edit" -eq 0 ]; then
	printf 'ok    %-58s rc=0\n' "edit: without jq FAILS OPEN (declared behavior)"; pass=$((pass + 1))
else
	printf 'FAIL  %-58s rc=%s, expected 0\n' "edit: without jq FAILS OPEN (declared behavior)" "$no_jq_edit"; fail=$((fail + 1))
fi

# Public export: the hook is curated out with `.claude/`. Exit 2 there is a CI red
# by construction. The witness must answer SCOPED when hub-leg classifies `public`.
# GUARD_BASH_SKIP_PUBLIC_FIXTURE stops the copy from recursing into this case.
if [ "${GUARD_BASH_SKIP_PUBLIC_FIXTURE:-}" != "1" ]; then
	_pub="$(mktemp -d "${TMPDIR:-/workspace/.olivares-tmptest}/guard-bash-public.XXXXXX")"
	mkdir -p "$_pub/scripts/lib"
	cp scripts/hub-leg.sh "$_pub/scripts/hub-leg.sh"
	cp scripts/lib/git-env.sh "$_pub/scripts/lib/git-env.sh"
	cp scripts/test-guard-bash.sh "$_pub/scripts/test-guard-bash.sh"
	printf '%s\n' \
		'This repository is the public, curated export of Olivares AI Community.' \
		> "$_pub/PUBLIC-EXPORT.md"
	_pub_out=0
	_pub_txt="$(
		cd "$_pub" && env GUARD_BASH_SKIP_PUBLIC_FIXTURE=1 bash scripts/test-guard-bash.sh
	)" || _pub_out=$?
	if [ "$_pub_out" -eq 0 ] && grep -qF 'SCOPED' <<<"$_pub_txt"; then
		printf 'ok    %-58s rc=0 SCOPED\n' "public export without the hook is SCOPED, not exit 2"
		pass=$((pass + 1))
	else
		printf 'FAIL  %-58s rc=%s (want 0+SCOPED)\n' "public export without the hook is SCOPED, not exit 2" "$_pub_out"
		printf '%s\n' "$_pub_txt" | sed 's/^/          /' | head -8
		fail=$((fail + 1))
	fi
	rm -rf "$_pub"
fi

printf '\ntest-guard-bash: %d passed, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ]
