// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package grok

import (
	"bufio"
	"errors"
	"io/fs"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

// hooktrust.go measures the ONLY path by which a governed Grok Build hook stops running
// without anyone finding out.
//
// ⛔ WHY IT IS A FINDING AND NOT A DETAIL. Verified on 2026-08-19 in the public source, at the
//    commit already pinned in `session/hook.go`:
//
//      · `xai-grok-hooks/src/trust.rs:127-129` → the file is
//        `<user_grok_home>/disabled-hooks`, that is **`~/.grok/disabled-hooks`**: plain text,
//        in the user's HOME, **one hook name per line** (`#` comments).
//      · `trust.rs:42-57`  → `is_hook_disabled(name)` compares the NAME, and nothing else. It does not look at
//        which layer the hook came from, nor whether an administrator set it.
//      · `dispatcher.rs:27` → `if !spec.enabled || is_hook_disabled(&spec.name) { … }`, at
//        DISPATCH. It is not a fast-path guard: it is the execution.
//      · `trust.rs:60`     → and there is a public API `disable_hook(name)` to write it.
//
//    ⇒ **A user can disable the hook that the administrator set**, and the file that
//    does it lives in their own HOME, outside the reach of `/etc/grok/requirements.toml` and of MDM —
//    which bound CONFIGURATION, and this is not configuration: it is another file, read directly.
//
//    It is the asymmetry that matters to an operator: the sandbox profile CAN be enforced
//    (see `sandbox.go`), and the hook's execution CANNOT. A governance plane that only looked at the
//    sandbox would say «enforced» of a session whose hook is switched off.
//
// The same class of failure that Codex documents in `cmd/olivares/cmd_codexhook.go`: a hook that does not
// run **does not warn**. The difference is where the switch is.

// defaultDisabledHooksPath is the file that `trust.rs:127-129` builds.
const defaultDisabledHooksPath = "~/.grok/disabled-hooks"

// maxDisabledHooksBytes bounds the read. A huge file here is not a legitimate case.
const maxDisabledHooksBytes = 1 << 20

// disabledHooks returns the listed names, in stable order.
//
// The state is kept apart from the names on purpose: «there is no file» and «there is a file and it could not be
// read» are different facts, and collapsing them would give a green over something not looked at.
func (s *Source) disabledHooks() ([]string, configState) {
	resolved, err := expandHome(s.disabledHooksPath)
	if err != nil {
		return nil, configUnreadable
	}
	info, err := os.Stat(resolved)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, configAbsent
	case err != nil:
		return nil, configUnreadable
	case info.Size() > maxDisabledHooksBytes:
		return nil, configUnreadable
	}
	f, err := os.Open(resolved) //nolint:gosec // path declared by the operator
	if err != nil {
		return nil, configUnreadable
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		// The source's filter is replicated: an empty line or one starting with `#` does not count, and the
		// comparison is on the TRIMMED line (`l.trim() == hook_name`).
		l := strings.TrimSpace(sc.Text())
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		out = append(out, l)
	}
	if sc.Err() != nil {
		return nil, configUnreadable
	}
	sort.Strings(out)
	return out, configRead
}

// disabledHooksFinding translates that into the observation an operator can act on.
func (s *Source) disabledHooksFinding(names []string, state configState, at time.Time) model.FindingReport {
	base := model.FindingReport{
		Kind:        findingKindPosture,
		SubjectKind: subjectSandbox,
		SubjectRef:  s.agentRef,
		OccurredAt:  at,
	}
	switch state {
	case configRead:
		if len(names) == 0 {
			base.Severity = model.SeverityInfo
			base.Title = s.disabledHooksPath + " exists and disables no hooks — but it remains " +
				"user-writable, and neither requirements.toml nor MDM constrains it"
			return base
		}
		// ⛔ The LIST, not the count. A row saying «3 hooks disabled» forces another
		//    session to go find out which, and the name is precisely what decides whether it is ours.
		base.Severity = model.SeverityHigh
		base.Title = "Hooks DISABLED in Grok Build by " + s.disabledHooksPath + ": " +
			strings.Join(names, ", ") + " — dispatch skips them BY NAME without checking which " +
			"layer set them, so this also disables administrator hooks"
		return base
	case configUnreadable:
		base.Severity = model.SeverityMedium
		base.Title = s.disabledHooksPath + " exists and could NOT be read: no claim is made about " +
			"which hooks are disabled — this is not \"none\"; it is \"not measured\""
		return base
	default:
		base.Severity = model.SeverityInfo
		base.Title = "There is no " + s.disabledHooksPath + ": no hook is disabled by name " +
			"(the user can create the file at any time; no layer prevents it)"
		return base
	}
}
