# L2-019 · Running services and tables PRD

---
| Field | Value |
|---|---|
| Document ID | L2-019-running-services-and-tables-prd-v1 |
| Layer | L2 — Product |
| Status | Draft |
| Version | v1 |
| Created | 2026-12-28 |
| Last Updated | 2026-12-28 |
| Owner | Soupler |
| Reviewers | Soupler |
| Copyright | © 2026 Soupler |
| License | Apache-2.0 |
---

## Purpose

Three gaps the owner found on 2026-12-28 while running a real product:

1. **The overview says things run that don't.** With a whole project stopped it said "21 running" and "Everything is running". It counted every resource that is *ready*, and a secret or a bucket is always ready.
2. **A database's tables can't be seen.** Looking at one row needs a separate database program, the address, the port and the password.
3. **Nobody can say which outside providers are connected.** Files at AWS, DNS at Cloudflare, mail through a relay: each is on a page of its own.

Builds on `L2-004` (resources), `L2-017` (stopping a project), `L2-013` (looking inside a bucket). Engineering: `L3-002` §21, `L3-003` ADR-072, `L3-006` §17, `L2.5-002` §24.

## 1 · The user stories

> Sam stops the project `shop`. The overview says 0 of 16 services run, and that they are off on purpose. Sam clicks the number and sees each service under Compute, Data and so on, with what state it is in.

> Sam wonders whether an order arrived. On the database's page Sam opens **Tables**, clicks `orders`, sorts by date, and there it is. The customer table shows that a password is set, but not what it is.

## 2 · Running services (SVC)

| ID | Requirement | Priority |
|---|---|---|
| SVC-01 | A **service** is a resource with a program of its own that stays on: app, database, cache, search service, email service, CDN, load balancer, VM. Only services are counted as running. Secrets, networks, buckets and other settings are not | Must |
| SVC-02 | A service is **running** when it is ready, **stopped** when it is off with its project (or is a VM that is powered off), **starting or changing** while it is in progress, and **failed** when it failed | Must |
| SVC-03 | The overview's sentence says what is true: everything runs, some are stopped, all are stopped, some need attention, or there is nothing yet | Must |
| SVC-04 | The number opens a page with every service by category, its state, project and machine | Must |
| SVC-05 | What runs only when it is needed (jobs, functions, backups, transcoders) is on that page too, apart, as **on** or **off** | Must |

## 3 · Tables (TBL)

| ID | Requirement | Priority |
|---|---|---|
| TBL-01 | The **tables** and views of a PostgreSQL database are listed with schema, kind, size and about how many rows | Must |
| TBL-02 | A table's **rows** are read a page at a time, 50 by default and 100 at most, sorted by its primary key or by a chosen column, and can be filtered by one column: equals, contains, is empty, is not empty | Must |
| TBL-03 | It **only reads**. PostgreSQL itself refuses a change, and each question ends after 5 seconds, so looking can't change data or hold up the product for long | Must |
| TBL-04 | Columns whose name says they hold a secret (password, token, key and the like) are **hidden**: their value never leaves the database. An editor can show one, by name | Must |
| TBL-05 | Rows need an **editor** or owner of the project, as secrets and files do | Must |
| TBL-06 | Opening a table, and showing a hidden column, is in the audit log with who, which table and which column. Values and filter texts are in no log | Must |
| TBL-07 | A long value is cut and says so. Bytes show as hexadecimal | Must |
| TBL-08 | Another engine, or a database that is stopped or not ready, says so in a sentence | Must |

## 4 · Connections (OUT)

| ID | Requirement | Priority |
|---|---|---|
| OUT-01 | One list shows every provider outside EnclaveStack that something uses: buckets, backups and logs in S3 storage elsewhere, DNS zones, secret stores, mail relays, tunnels, alert channels, private image registries, Git hosts, log services, and the catalogue's connections | Must |
| OUT-02 | Each says the provider, what for, where (a bucket, zone, host or account), the project, the **name** of the secret with its keys, what uses it, and its state | Must |
| OUT-03 | Providers are known by the address (`amazonaws.com` is AWS, `r2.cloudflarestorage.com` Cloudflare); an address that isn't known shows as itself | Must |
| OUT-04 | No key and no path of a webhook or log address is shown: such paths can be keys | Must |
| OUT-05 | The list is read from what is set up. It contacts nobody, so "ready" means that it worked when EnclaveStack last used or checked it | Must |
| OUT-06 | A person sees only connections of projects they can see | Must |

## 5 · On each surface

| ID | Surface | Requirement |
|---|---|---|
| CON-99 | Console | The overview's **Running** tile counts services (SVC-01), its sentence follows SVC-03, and it links to **Running services**: tiles for running, stopped and needing attention, a filter, and a table per category |
| CON-100 | Console | A PostgreSQL database has a **Tables** tab: the tables with a search, then a table's rows with sorting, a filter, paging, and **Show** on a hidden column after a confirmation |
| CON-101 | Console | **Connections** under Operate: a card per provider with its uses, a filter by project as everywhere, and what else can be connected with a link to each form. The overview names the providers |
| CON-102 | Console | A section's tile says **Running** only for services; for settings such as secrets it says **Ready** |
| CON-103 | Console | An empty section says when other projects have some, and shows them with one click |
| CON-104 | Console | The browser tab is named after the page: "orders · EnclaveStack". A link keeps its whole address through signing in, and the breadcrumb names a resource's own project |
| CON-105 | Console | On a phone no page is wider than the screen; the top bar has one line, tiles stand two in a row, and a resource's steps can be read |
| CON-106 | Console | Every page has one main landmark and **Skip to content**. Text is readable in light and dark, the sidebar included. A table that scrolls sideways can be scrolled with the keyboard |
| CON-107 | Console | A resource that is off because its project is stopped or paused says so, with **Start** for machine admins |
| CON-108 | Console | Lists say something useful for every kind: a job's schedule, a queue's messages, a function's triggers. Times are in the reader's own format, and an explanation fits the kind it is on |
| CLI-82 | CLI | `enclave ls --services` lists only services; `--running` only those that run. Both can be combined with `--kind`, `--machine` and `--all-projects` |
| CLI-83 | CLI | `enclave db tables NAME` and `enclave db rows NAME [SCHEMA.]TABLE` with `--limit`, `--offset`, `--sort`, `--desc`, `--where COLUMN=VALUE`, `--contains COLUMN=TEXT`, `--empty COLUMN`, `--not-empty COLUMN` and `--show COLUMN` |
| CLI-84 | CLI | `enclave connections`, with `--all-projects` |
| TF-67 | OpenTofu | Data source `enclave_database_tables`: the names, kinds and sizes. Rows are left out on purpose: they would be kept in the state file |
| TF-68 | OpenTofu | Data source `enclave_connections` |

## 6 · Acceptance

- With a project of 13 apps, a database and two caches stopped, the overview says 0 of 16 services. Started, it says 16 of 16.
- On a real PostgreSQL 15 to 17: tables in two schemas, a view, names with quotes, capitals and spaces, empty values, bytes and a very long text all show correctly.
- A filter text full of quotes, backslashes and SQL finds only rows with that text. A view that tries to write is refused.
- A viewer gets `403`. A hidden column can't be read, sorted by or filtered by until it is shown.

## Not in this PRD

- Changing rows, and typing SQL. EnclaveStack signs in as the database's owner, so both need a role of their own in the database first.
- MySQL, ClickHouse and MongoDB. The first two can follow the same way; MongoDB holds documents and needs another view.

## Version history

| Version | Date | Author | Summary of changes |
|---|---|---|---|
| v1 | 2026-12-28 | Soupler | Initial PRD: services counted apart from settings, the page of running services, reading a PostgreSQL database's tables, and the outside providers that are connected |
