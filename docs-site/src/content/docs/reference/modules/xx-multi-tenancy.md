---
title: "Module XX, multi-tenancy & org management"
description: >-
  Who the data of a server belongs to, how the server keeps it apart, and what
  separates teams inside one organization, by edition.
---

Module XX keeps the data of one organization apart from the data of another. This isolation is in
every edition. A server has one organization; several organizations on one server are part of
Olivares AI Enterprise.

## The organization

The setup of the server creates the organization. People, workspaces, folders, sessions, providers
and the signed record belong to it. In the other editions, the server refuses a second organization
and names Olivares AI Enterprise.

## Teams inside the organization

| To separate | Use | From |
|---|---|---|
| What a person can do | The built-in roles: Viewer, Developer, Admin and Owner | Olivares AI Community |
| The files of each project | Workspaces and folders, shared by the people of the server | Olivares AI Community |
| A folder for one person | A folder granted to that person, to read or to work | Olivares AI Engineer |
| A person who needs only their own folders | The Member role: sessions and the file browser in the folders that the person is given, with no terminal, no Git and no data of the whole organization | Olivares AI Business |
| A team or a department | Groups and departments: members, their own administrators, a limit on permissions, and the folders and providers granted to them | Olivares AI Business |

[Identity, permissions & governance](/reference/modules/vi-governance/) describes the roles and the
permissions.

## How the data is kept apart

Each record carries the identifier of its organization, `tenant_id`. The server finds the organization
from the account or the token of a request, and an account reaches only the organizations that it
belongs to. The database checks it again:

- **PostgreSQL** has row-level security on each table with a `tenant_id`, also for the owner of the
  table. A query that names no organization fails; it does not return an empty result.
- **SQLite** has no row-level security. The server adds the organization to each query, and a trigger
  stops a write for another organization.

Each time it starts, the server checks that every one of these tables has its protection. If one does
not have it, the server does not start.

## Limits

- **One database role on PostgreSQL.** If one role does everything, it owns the tables and can remove
  their protection. `olivares db init --owner-role` makes a second role the owner. The
  [PostgreSQL guide](/how-to/configure-postgresql-connection-pooling-and-major-version-upgrades/)
  has the steps.
- **The file on SQLite.** A person who can read the database file can read all of it. Protect the data
  directory with the permissions of the system and an encrypted disk.
