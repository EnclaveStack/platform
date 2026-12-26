# L2-018 · Isolation and Data Protection PRD

---
| Field | Value |
|---|---|
| Document ID | L2-018-isolation-and-data-protection-prd-v1 |
| Layer | L2 — Product |
| Status | Draft |
| Version | v1 |
| Created | 2026-12-26 |
| Last Updated | 2026-12-26 |
| Owner | Soupler |
| Reviewers | Soupler |
| Copyright | © 2026 Soupler |
| License | Apache-2.0 |
---

## Purpose

One computer runs several apps. One app must not reach another's data, or slow it down, and a careless command must not wipe what the apps keep.

Builds on `L2-006` (networks), `L2-009` (projects), `L2-010` (machines) and `L2-017` (project states, the live mark).

Engineering: `L3-002` §20, `L3-003` ADR-068 – ADR-071, `L3-006` §16. Tests: `L5-001` §2m. User guide: `L5-004` §19.

## What was found

Tried on 2026-12-26 with two projects on one server:

| Gap | Effect | Requirement |
|---|---|---|
| Projects share one network unless each resource names another | An app of one project opened another project's web app and reached its database port. Only the password was left | ISO-* |
| Nothing limits processor use or the number of processes | One busy or broken app slows or stops all the others | LIM-* |
| Containers keep every permission Docker gives by default | A taken-over app can forge network packets | LIM-04 |
| Memory promised to apps can exceed the machine's, and nothing says so | Apps are killed without a visible reason | LIM-06 |
| `docker system prune --all` followed by `docker volume prune --all` removes the volumes of a stopped project | Databases are gone | DAT-01 |
| A database whose volume is gone is made again, empty, without a word | The loss is found late, and scheduled backups of the empty database push out the good ones | DAT-02 |
| Deleting a database takes one confirmation, also in the project that holds the real data | One wrong command | DAT-04 |

## 1 · A network per project (ISO)

| ID | Requirement | Priority |
|---|---|---|
| ISO-01 | A project created from this version on has a private network of its own. What is in it and names no other network joins it, on every machine | Must |
| ISO-02 | Nothing in one such project can open a connection to a container of another project, or of `default` | Must |
| ISO-03 | Domains, health checks, buckets, queues, tunnels and backups work in it as before | Must |
| ISO-04 | EnclaveStack chooses the range. It never overlaps another EnclaveStack network, and skips a range the engine already uses | Must |
| ISO-05 | `default` and projects made before keep the shared network. Nothing running is moved | Must |
| ISO-06 | A project says which of the two it has, on every surface | Must |
| ISO-07 | Deleting the project removes its network | Must |

## 2 · Limits (LIM)

| ID | Requirement | Priority |
|---|---|---|
| LIM-01 | An app, job or function can have a **CPU limit**, from 0.1 to 64 processors, per container. Without one it may use what is free | Must |
| LIM-02 | When the processor is full, databases, caches, search and EnclaveStack's own services get twice an app's share | Must |
| LIM-03 | A container can have at most 2,048 processes and threads; a data service 8,192 | Must |
| LIM-04 | Containers can't gain permissions while they run, and don't have Docker's defaults for raw network packets, device files and changing capabilities | Must |
| LIM-05 | An app, job or function that needs them, for example because its image uses `sudo`, can ask for **Docker's default permissions** | Must |
| LIM-06 | When a machine promises more memory than it has, the console and the commands that create or start things say so. Nothing is refused: limits are ceilings, and most apps stay far below | Must |
| LIM-07 | Limits apply to a running container the next time it is deployed. An upgrade restarts nothing | Must |

## 3 · Data that survives mistakes (DAT)

| ID | Requirement | Priority |
|---|---|---|
| DAT-01 | Docker's clean-up commands can't remove EnclaveStack's volumes, also while a project or every container of it is stopped or gone | Must |
| DAT-02 | A database, cache, search service, volume or bucket whose data has disappeared **isn't made again empty**. It fails, says what happened, and names the ways on: restore a backup, or start empty | Must |
| DAT-03 | Starting empty is a command and a button of its own, with a confirmation | Must |
| DAT-04 | In a project marked **live**, a database, cache, search service, volume or bucket, and a stack that has one, can't be deleted. Take the mark away first | Must |
| DAT-05 | A control plane restored on an empty machine still makes its resources again without data, as `L2-017` CPB says | Must |
| DAT-06 | The guide says what no setting on this computer protects from: deleting the volumes by force, deleting Docker's or Colima's disk, a dead disk. Only a backup somewhere else does | Must |

## 4 · Surfaces

| ID | Requirement |
|---|---|
| CLI-79 | `--cpus` and `--docker-permissions` on `app`, `job` and `function` |
| CLI-80 | `enclave start-empty KIND NAME` |
| CLI-81 | Commands that create, change or start something warn when a machine promises more memory than it has |
| TF-65 | `cpus` and `docker_permissions` on `enclave_app`, `enclave_job` and `enclave_function` |
| TF-66 | `isolated` (read) on `enclave_project` |
| CON-95 | The app, job and function forms and details have the CPU limit and Docker's default permissions |
| CON-96 | The overview warns when a machine promises more memory than it has |
| CON-97 | A resource whose data is gone offers "Start empty" with a confirmation |
| CON-98 | A project's page says whether it has a network of its own |

## Not in this PRD

- Running apps of people who don't trust each other. Containers share the computer's kernel, so EnclaveStack is for apps of one owner or team.
- Moving an existing project to a network of its own. Make a new project and use `enclave copy`.
- A disk limit per volume. Docker's usual storage has none.
- Keeping messages of queues whose broker volume was removed by force.

## Version history

| Version | Date | Author | Summary of changes |
|---|---|---|---|
| v1 | 2026-12-26 | Soupler | Initial PRD: a network per project, CPU and process limits, fewer permissions, memory warning, protection of volumes, missing data, deletes in live projects |
