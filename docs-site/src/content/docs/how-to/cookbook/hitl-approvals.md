---
title: "Recipe: human-in-the-loop approvals"
description: >-
  Answer what a session asks, make an action wait for a person, and see who can approve what.
sidebar:
  order: 3
---

An approval makes an action wait until a person answers. Until then, the server does not run the
action. The signed ledger records every answer. Every edition has approvals.

## Answer a request

The request appears in the session, with the command or the file. Choose an answer:

| Answer | What it does |
|---|---|
| **Approve once** | This action runs. The next one asks again. |
| **Allow for this session** | The same command, or the same tool on the same file, does not ask again in this session. For an edit, the new content must also be the same. |
| **Deny** | The action does not run. You can also write what the agent must do instead. |

A session waits 15 minutes for an answer. After that, the server refuses the action.

**Allow for this session** is not offered for every tool, and it is not offered when an approval policy
covers the action. It ends when the session stops. An administrator can end it earlier: open the
**Details** pane of the session and select **Revoke** under **Session allowances**.

**Rules > Approvals** lists the requests that you can read. You can also answer in a terminal:

```sh
olivares session approve '<session>' '<request>'
olivares session deny '<session>' '<request>' --note "Use the test database"

olivares governance approvals ls --status pending
olivares governance approvals approve '<request>' --note "I read the command"
```

## Who can answer

An administrator is a person with the role Admin or Owner.

| What waits | Who can approve it |
|---|---|
| A tool call, a push or a pull request of a session | The person who started the session. In a shared folder, also an administrator |
| The same in a shared folder, when an approval policy covers it | An administrator |
| A critical action | Two different administrators |

- Nobody can approve a request that they made. A session asks in its own name, so the person who
  started it can approve.
- One person counts once.
- Critical actions include starting the agents again after a
  [kill switch](/how-to/cookbook/kill-switch-drill/) and repairing the signed ledger. If your server
  asks for an extra check before administrative actions, it asks for it here too.

## Make an action wait

The permission of a session decides what it asks. **Supervised** asks before every action that is not a
read. See [Session permissions](/reference/permission-modes/).

An approval policy makes an action wait in every session, whatever permission the session has:

1. Open **Rules > Permissions > Policies** and select **New rule**. In **Kind**, select **Approval**.
2. Write a name. Fill **Match action** and **Only for requests that act on** from this table, and leave
   **Required approvals** empty.
3. Select **Create policy**. It applies at once, also to the sessions that are open.

| What waits | Match action | Only for requests that act on |
|---|---|---|
| Every tool call of Claude Code, reads included | `claude.tool.use` | `claude.tool` |
| Every action that another AI tool asks the server about | `sessions.provider.approval` | `session_run` |

In Olivares AI Business, **New rule** opens the editor of every rule. In **What**, select **Use a tool
inside a session** and then the AI tool. Select **Only with approval** and **Save the approval rule**.
A rule for one department or group is saved switched off: another administrator approves whom it is for,
and then you switch it on in the list of rules.

An administrator approves what a policy covers. Start the sessions that need this approval in a shared
folder.

In a terminal:

```sh
cat > policy.json <<'EOF'
{
  "name": "Review Claude Code",
  "kind": "approval",
  "enabled": true,
  "spec": { "match": { "action": "claude.tool.use", "subject_kind": "claude.tool" } }
}
EOF
olivares policy create --data @policy.json
```

`olivares policy ls` shows the policies and `olivares policy rm` removes one.

## Ask from a script

A script can also wait for a person, for example before it publishes a release. Create a token with
`olivares tokens issue --name ci --role editor`. The file `ci.header` holds the line
`Authorization: Bearer <token>`, and `olivares-ca.crt` is
[the certificate authority of your server](/how-to/install-on-your-network/#3-trust-the-servers-authority-from-the-second-machine).

```sh
curl --cacert olivares-ca.crt -H @ci.header -H 'Content-Type: application/json' \
  -d '{"action":"release.publish","subject_kind":"release","subject_ref":"payments 2.4.1","reason":"Publish version 2.4.1","expires_in_seconds":3600}' \
  https://<name>:8443/v1/m/governance/approvals
```

The answer holds the `id` of the request. Read `/v1/m/governance/approvals/<id>` until `status` is no
longer `pending`, and continue only if it is `approved`. The request counts as a request of the person
who created the token, so another administrator must approve it.

## What Olivares AI Business adds

- Approval policies that ask for more people, change which actions are critical, depend on the files
  that a change touches, or exclude the person who started the session.
- A time limit for an approval.
- Another group that receives a request that nobody answers.
- Emergency access: one person acts without the approval, with a written reason and for a limited time,
  and a different person reviews it afterwards.

If you return to Olivares AI Community, the policies that ask for more continue to apply. The policies
that ask for less do not.
