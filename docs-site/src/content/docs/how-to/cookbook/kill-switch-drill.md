---
title: "Recipe: the estate kill switch (and how to drill it)"
description: >-
  Stop every agent, or one agent, with one click. To start again you need two other
  administrators and a review. Practice it before you need it.
sidebar:
  order: 5
---

One administrator can stop every AI agent on the server, alone and without an approval. To start
again, two other administrators must approve, and then one person reviews what happened. Every
edition has the kill switch.

<img class="light:sl-hidden" src="/console/killswitch-dark.png" alt="The Kill switch page: the buttons to stop one agent or all agents, what a stop does, and the sessions that run now." />
<img class="dark:sl-hidden" src="/console/killswitch-light.png" alt="The Kill switch page: the buttons to stop one agent or all agents, what a stop does, and the sessions that run now." />

:::caution[You need three administrator accounts]
The person who asks to start again cannot approve it, and there is no other way to start again. With
fewer accounts, stop the session instead (`olivares session stop <name>`), or create the accounts
first. You can also create them after a stop:

```sh
olivares users create --email '<email>' --password-file '<file>' --member-of '<organization-id>' --role admin
```
:::

## What a stop does

- Open sessions end. Their folders stay as they are.
- The server refuses every action of an agent: tool calls, MCP calls, schedules, voice, model calls,
  deployments and event delivery.
- The approval requests of sessions and of agent actions are canceled. A request that a person made
  outside a session stays.
- The signed ledger records who stopped, when and why.

The console continues to work. A stop covers all agents or one agent. Olivares AI Business can also
stop the sessions of one person, group, provider or node.

The server also ends the open sessions when it cannot read whether a stop is active, for example while
PostgreSQL does not answer. When it can read it again and no stop covers them, the sessions go on by
themselves, as after a restart of the server.

## Stop

1. While a session works, the bar at the bottom of the console has **Stop all**. The page
   **Security > Kill switch** always has **Stop all agents** and **Stop one agent…**.
2. Write the reason if you have time, and confirm.

A script can stop the agents with a token that has the role `admin`. In this example,
`olivares-ca.crt` is [the certificate authority of your server](/how-to/install-on-your-network/#3-trust-the-servers-authority-from-the-second-machine),
and the file `admin.header` holds the line `Authorization: Bearer <token>`:

```sh
curl --cacert olivares-ca.crt -H @admin.header -H 'Content-Type: application/json' \
  -d '{"scope_kind":"estate","reason":"An agent deletes files"}' \
  https://<name>:8443/v1/m/governance/killswitch
```

For one agent, send `"scope_kind":"agent"` and the ID of the agent in `"scope_ref"`. The API needs a
reason. It answers `409` if the same stop is already active. To see what is stopped, run
`olivares governance killswitch state`.

## Start again

1. In **Security > Kill switch**, find the stop in **History**, select **Re-enable** and then
   **Request re-enable**.
2. Two other administrators approve the request in **Rules > Approvals**.
3. Select **Check status**. Agents can work again. A session that ended stays ended until somebody
   resumes it.
4. A person who did not stop, ask or complete this selects **Review** and writes what happened. One of
   the two approvers can do it. Until the review is written, you can stop again, but you cannot start
   again.

**Download evidence pack** saves the incident in one file: the stop, the canceled requests, the two
approvals and what the ledger recorded.

## Practice it

Do this on a quiet day, for example once a quarter:

1. Stop one agent that does nothing important. Check that its next tool call is refused.
2. Start it again with two other administrators, and write the review.
3. Save the evidence pack. Then run `olivares audit verify` to check that the ledger is intact.
