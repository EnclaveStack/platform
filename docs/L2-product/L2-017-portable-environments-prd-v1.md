# L2-017 · Portable Environments PRD

---
| Field | Value |
|---|---|
| Document ID | L2-017-portable-environments-prd-v1 |
| Layer | L2 — Product |
| Status | Draft |
| Version | v2 |
| Created | 2026-12-25 |
| Last Updated | 2026-12-26 |
| Owner | Soupler |
| Reviewers | Soupler |
| Copyright | © 2026 Soupler |
| License | Apache-2.0 |
---

## Purpose

A team has a product that runs on a big cloud, and wants to run the same product on EnclaveStack: as its stage, as its production before it has funding, or on any rented server. Today that takes too many changes to the product, and nothing moves the data.

This PRD makes a product portable. The same app file runs on any EnclaveStack server, each environment turns on or off with one command, and one command copies an environment's data into another.

It is written from a real product: 13 services, Postgres, two Redis instances, private images in Amazon ECR, a migration step before each release, and media in S3. Nothing here is specific to that product.

Builds on `L2-005` (apps, jobs, backups), `L2-008` (caches), `L2-010` (machines, stacks), `L2-011` (bucket access), `L2-014` (public access) and `L2-016` (standby).

Engineering: `L3-002` §19, `L3-003` ADR-061 – ADR-066, `L3-004` DAR-047 – DAR-048. Tests: `L5-001` §2l. User guide: `L5-004` §18.

## What stops a product moving today

| Gap | Effect | Requirement |
|---|---|---|
| Every cache evicts keys when full | A queue, session or lock kept in Redis can vanish silently | RED-* |
| PostgreSQL is 16 or 17 only | A product on 15 can't keep its version, and a copy from 16 can't go back to 15 | DBE-01 in `L2-008` |
| Images are pulled without signing in | Private images can't be deployed | REG-* |
| Nothing runs before a release | Database migrations are run by hand, or by every replica at once | BFD-* |
| The control plane has no backup of its own | With one machine and no standby, a dead disk loses every secret and setting | CPB-* |
| An app can't use a bucket that is outside EnclaveStack as it uses a local one | Media can't stay where it is | EXB-* |
| No file describes a whole product, and nothing copies its data | Every environment is built by hand and drifts | ENV-* |

## Delivery

| Phase | Requirements | State |
|---|---|---|
| 1 | RED, REG, BFD, and PostgreSQL 15 (`L2-008` DBE-01) | Built 2026-12-25. Not tried yet: a pull from a real Amazon ECR |
| 2 | CPB, EXB | Built 2026-12-25. Tried against MinIO; not yet against AWS S3 itself |
| 3 | ENV | Built 2026-12-25. Tried on two servers with the fake engine; on real engines with two projects of one server: a masked copy, a switch, a failed switch and a switch back. Not tried yet: two real machines, and real Route 53 or Cloudflare |

## 1 · Durable caches (RED)

| ID | Requirement | Priority |
|---|---|---|
| RED-01 | A cache has a **mode**: `cache` (default, as today: least recently used keys are evicted at the memory limit) or `durable` (nothing is evicted; writes are refused with Redis's `OOM` error at the limit) | Must |
| RED-02 | Existing caches keep their behaviour without any change | Must |
| RED-03 | The mode can be changed later. The cache restarts and keeps its data and its port | Must |

## 2 · Private images (REG)

| ID | Requirement | Priority |
|---|---|---|
| REG-01 | An app, job or function can name an **image credentials secret** of its project. Its image is pulled with it | Must |
| REG-02 | The secret holds `{"username","password"}` for any registry (GitHub, GitLab, Docker Hub, a private one) | Must |
| REG-03 | For **Amazon ECR** the secret holds `{"accessKey","secretKey"}`. EnclaveStack gets a fresh sign-in for every pull, so nothing expires. The keys go only to AWS, never to a registry | Must |
| REG-04 | A job that runs as an app uses the app's credentials | Must |
| REG-05 | A wrong or missing credential fails with a message that names the secret, and an app's serving revision keeps running | Must |
| REG-06 | Credentials work on every machine, and never appear in responses, events or logs | Must |

## 3 · Before deploy (BFD)

> **Story.** The app `api` has the before-deploy command `node migrate.js`. A deploy pulls the new image, runs the migration once, and starts the new revision only if it succeeded. A broken migration stops the deploy, and the old revision keeps serving.

| ID | Requirement | Priority |
|---|---|---|
| BFD-01 | An app can have a **before-deploy** step: a command, a timeout (1–1800 s, default 600), and optionally an image of its own (default: the app's new image) | Must |
| BFD-02 | It runs once per new revision, whatever the number of replicas, after the image is pulled and before anything serving is stopped. It gets the app's environment, secrets, bucket access, volumes, memory and network | Must |
| BFD-03 | If it exits with anything but 0, or runs out of time, the deploy fails, the old revision keeps serving, and the message has the exit code and the last output | Must |
| BFD-04 | It doesn't run when a revision that already serves is restarted or repaired | Must |
| BFD-05 | A deploy interrupted by a restart of EnclaveStack starts again, so the command must be safe to run twice. The documentation says so | Must |
| BFD-06 | A **preview** never runs it: a preview shares its parent's secrets, so a pull request could change the parent's database | Must |

## 4 · Backup of the control plane (CPB)

| ID | Requirement | Priority |
|---|---|---|
| CPB-01 | A backup's source can be the **control plane**: its database and its master key | Must |
| CPB-02 | It is always encrypted with a passphrase before it leaves the machine, in the open `age` format | Must |
| CPB-03 | Only someone who administers the whole server can make one or read its runs, since it holds every project's secrets | Must |
| CPB-04 | One command restores it into an empty data directory on a new machine, from a file or from S3 | Must |
| CPB-05 | Any other backup can be encrypted the same way | Should |

## 5 · Buckets outside EnclaveStack (EXB)

| ID | Requirement | Priority |
|---|---|---|
| EXB-01 | A bucket can point at an existing S3 bucket, with a credentials secret. Deleting it in EnclaveStack never touches the real bucket or its objects | Must |
| EXB-02 | An app is given access to it with the same bucket access setting and environment variables as a local bucket | Must |

## 6 · Environments (ENV)

| ID | Requirement | Priority |
|---|---|---|
| ENV-01 | An **app file** (`enclave.yaml`, kept in the product's repository) describes a whole product: its resources, their order, and what differs per environment. It never holds a secret's value | Must |
| ENV-02 | The CLI remembers named servers with their tokens. An environment is a server and a project | Must |
| ENV-03 | `enclave up <env>` makes the environment match the file, and shows the changes first. Running it again changes nothing | Must |
| ENV-04 | `enclave stop <env>` and `enclave start <env>` turn a whole environment off and on. Data, names and addresses stay | Must |
| ENV-05 | `enclave copy <from> <to>` copies databases, caches, volumes and buckets. It takes a safety copy of the target first, and compares the result with the source. In buckets, files are added and replaced, never deleted | Must |
| ENV-06 | `enclave switch <from> <to>` moves the live environment: stop writes at the source, copy the last changes, check them, start the target. If a step fails, the source is live again | Must |
| ENV-07 | **One environment is live at a time.** The others hold a verified copy, as recent as the last copy. Two environments that both take writes are not merged | Must |
| ENV-08 | A copy of a PostgreSQL database can leave out or mask chosen tables and columns, for personal data | Must |
| ENV-09 | A value in the app file can name another resource's address, so the same file works whatever the project is called | Must |
| ENV-10 | A variable can contain a secret, such as a database address with its generated password | Must |
| ENV-11 | An environment can need secrets the others don't | Must |
| ENV-12 | The file can say which app goes first, so a migration is done before any other app changes | Must |
| ENV-13 | The file can keep a database, cache, volume or bucket out of copies, such as a queue that holds personal data; a switch still takes it | Must |
| ENV-14 | A database exchanges plain dumps with one that EnclaveStack does not run, such as Amazon RDS, in both directions; a dump that does not load whole changes nothing | Must |
| ENV-15 | An environment changes one variable of an app without repeating the others | Must |
| ENV-16 | The first environment can get its data from elsewhere before it becomes the live one | Must |
| HOM-01 | The server can run as a service: it starts at login, comes back if it stops, and keeps its flags and Docker address | Must |
| HOM-02 | The server can keep its computer from going to sleep while it runs | Must |

"Stage and production hold the same data" therefore means *the same as at the last copy*, and the commands show when that was. Merging writes made in two places at once can't be done safely for an arbitrary product (DAR-047).

**Open decision (owner).** What production on a big cloud is:
- **EnclaveStack on a cloud server** (for example one EC2 server): the same commands work everywhere. The database is EnclaveStack's Postgres.
- **The product's existing cloud setup** (managed database, own deployment): it stays as it is, and `copy` and `switch` treat it as an outside environment, with only the database and buckets moved.

The first is built: an environment is a project on an EnclaveStack server, wherever that server is. The second would be a new kind of environment, and isn't built.

## 7 · Surfaces

| ID | Requirement |
|---|---|
| CON-89 | The cache form and details have the mode, with what each does |
| CON-90 | The app, job and function forms and details have the image credentials secret |
| CON-91 | The app form and details have the before-deploy command, timeout and image |
| CLI-65 | `enclave cache create/update --mode` |
| CLI-66 | `--image-credentials` for app, job and function |
| CLI-67 | `enclave app create/update --before-deploy`, `--before-deploy-timeout`, `--before-deploy-image` |
| TF-59 | `mode` on `enclave_cache` |
| TF-60 | `image_credentials_secret` on `enclave_app`, `enclave_job` and `enclave_function` |
| TF-61 | `before_deploy` on `enclave_app` |
| CON-92 | The backup form offers this control plane as a source to the machine's admins, and has the passphrase secret; details show both, and how to restore |
| CON-93 | The bucket form has "in EnclaveStack" or "outside"; details show where it is |
| CLI-68 | `enclave backup create --control-plane`, `--encryption-secret`; `enclave server restore` |
| CLI-69 | `enclave bucket create --external-endpoint`, `--external-bucket`, `--external-region`, `--external-credentials` |
| TF-62 | `source = { control_plane = true }` and `encryption_secret` on `enclave_backup` |
| TF-63 | `external` on `enclave_bucket` |
| CON-94 | The project page has the state with Start, Pause and Stop, what is still changing, the live mark, and the last copy; a stopped resource says so everywhere |
| CLI-70 | `enclave login --name`, `enclave servers` |
| CLI-71 | `enclave up`, `enclave envs` |
| CLI-72 | `enclave stop`, `enclave start` |
| CLI-73 | `enclave copy` |
| CLI-74 | `enclave switch` |
| CLI-75 | `enclave db dump` |
| CLI-76 | `enclave db load` |
| CLI-77 | `enclave server install`, `enclave server uninstall` |
| CLI-78 | `enclave server --keep-awake` |
| TF-64 | `state` on `enclave_project` |

Copying and switching join two servers, so they are commands only: the console and OpenTofu each talk to one.

## Not in this PRD

- Two live environments with merged writes.
- Point-in-time recovery of Postgres.
- Secrets for image builds, and private base images in builds from Git.
- Importing a Docker Compose file.

## Version history

| Version | Date | Author | Summary of changes |
|---|---|---|---|
| v1 | 2026-12-25 | Soupler | Initial PRD: durable caches, private images, before-deploy, control-plane backup, outside buckets, environments |
| v2 | 2026-12-26 | Soupler | ENV-15, ENV-16 (one variable per environment, data before going live), HOM-01, HOM-02 (the server as a service that keeps the computer awake), CLI-77, CLI-78 |
