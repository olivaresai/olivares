# Optional idle session stops

Session auto-stop is an instance setting in Olivares AI Community, off by default. A system
administrator can change it in **Settings → Session memory** or with:

```sh
olivares config session-idle get
olivares config session-idle set --minutes 6
olivares config session-idle set --minutes 0
```

The value is `0` (off) or `6` to `10080` minutes **after** the existing five-minute
idle window. With `6`, the earliest stop is eleven minutes after the last output
or attempted message, plus up to thirty seconds for the lifecycle sweep. Saving
applies without a restart. The API is `GET`/`PUT /v1/system/session-idle` with
`{"idle_stop_minutes": 6}`; writes require the configured administrator step-up.

Only a finished, resumable session can stop: one that completed a turn and has
been silent for the whole window. An open conversation, attached output stream or
browser preview in use (a request in flight, such as a dev server's live-reload
stream, until the preview URL expires), pending approval, session tool call, running child, background task,
scheduled wakeup, or running linked peer prevents the stop. A newer message,
output or preview request restarts the window. A linked peer protects both endpoints while it is itself
active, including by the same-template rule: a peer in the middle of a turn, or
with an approval or tool call open, is active however long it has been silent,
and two peers that are both finished do not hold each other open. Work-managed
sessions keep their existing fenced lifecycle.

The engine must be able to verify the native activity record. Missing, changing,
partial, unreadable or unsupported activity, a transcript over the read bound, an
unreadable setting, or an incomplete peer read leaves the process running, and a
session that cannot be reclaimed yet is looked at again after five minutes. This
currently permits automatic reclamation of verified Claude Code and Codex
sessions. Codex sessions that spawned a child remain running because their root
record cannot verify child background commands. A resumed session that used a
package registry token also remains running, because its transcript cannot be
proven free of one an earlier launch printed. A session given vault secrets, a
repository credential or a managed credential also remains running, because its
activity is not shown. A session that was resumed and
never used has completed no turn, so it is not reclaimed. Other tools and
remote-control sessions remain running. No credentials or transcript content are
added to the policy audit record.

A policy stop is recorded as a system stop with `stop_cause: idle_policy` in the
audit ledger and `reason: idle_policy` on the session. The console shows the session
as **Asleep** and says **This session is asleep to free memory. The conversation is
kept.** beside **Wake**.

A message starts the session again: write it in the message box and send it. The
session starts with the same folder and conversation and gets the message. **Wake**
starts it without a message. Neither creates a new session or removes history. If the
start needs an approval, the message waits in the session's queue and is sent once the
request is approved.

From the command line, start the session first and then send:

```sh
olivares session resume my-app
olivares session send my-app "Go on with the tests."
```

The API is `POST /v1/m/sessions/runs/{ref}/input` with a message, or
`POST /v1/m/sessions/runs/{ref}/resume` without one.

The policy reason is cleared when the session starts again, so a later stop by a
person is not shown as a stop to free memory.
