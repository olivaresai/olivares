---
title: "Live ingest"
description: >-
  The part of the server that passes facts about running sessions to other modules. It never passes the
  content of a prompt, an answer or a file.
---

**Edition:** every edition, from Olivares AI Community up.

Live ingest passes facts about running sessions to other modules. It has no page and no API of its own,
and sessions do not need it. An administrator turns it on or off in **Settings > Modules**.

| What it passes on | Who uses it | When |
|---|---|---|
| The names of what a session uses: a file path, a web address without its query, the name of a program, an MCP tool | The guardrails of Olivares AI Engineer, which look for secrets and personal data in those names | Only when you turn it on |
| The cost of the model calls that the server makes itself | The cost figures in the console | Always |

It passes names and numbers only. The content of prompts, answers, files and commands stays where it is.

## Check the names for secrets

With Olivares AI Engineer installed from a package, set the variable on the server and restart it:

```bash
echo 'OLIVARES_LIVEINGEST_INSPECT_OBSERVED_REFS=1' | sudo tee -a /etc/olivares/olivares.env
sudo systemctl restart olivares
```

The guardrails can then find a secret in a file path. They do not find a secret inside a file, a prompt
or an answer, because live ingest does not pass that content.

## Related

- [All modules](/reference/modules/overview/)
- [Environment variables](/reference/configuration/)
