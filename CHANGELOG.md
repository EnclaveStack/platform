# Changelog

All notable changes to `platform` are recorded here. Every change — code, docs, infra — gets a dated entry (L0-006 §4). `## [Unreleased]` accumulates across promotions.

## [Unreleased]

## [0.12.0] — 2026-12-28

See what you have (`L2-019`): a page of every running service by category, the tables and rows of a PostgreSQL database without a database program, and one page of the outside providers you use. Each is in the console, the CLI and OpenTofu. The console says why something is off, and works better on phones and with a keyboard. Install with `brew install enclavestack/tap/enclave` or `curl -fsSL https://enclavestack.soupler.com/install.sh | sh`, or run `ghcr.io/enclavestack/enclave:0.12.0`.

**Upgrading from 0.11.0:** stop the server, install, start it. The database's format is the same, and nothing about how your resources run changes. Upgrade your other machines and relays too: until then they keep what they run, but take no new resources, and a database there can't show its tables.

### Added
- **Running services (2026-12-28, `L2-019` SVC-*).** The overview's **Running** number opens a page with every service by category and its state. CON-99; `enclave ls --services` and `--running` (CLI-82).
- **Look into a PostgreSQL database (2026-12-28, `L2-019` TBL-*, ADR-072).** A **Tables** tab with a table's rows: paging, sorting, one filter. It only reads, enforced by PostgreSQL. Columns that hold secrets by their name stay hidden until an editor shows them, and the audit log has who opened what. CON-100; `enclave db tables` and `enclave db rows` (CLI-83); the data source `enclave_database_tables`, names only (TF-67). API: `GET /resources/{id}/tables`, `POST /resources/{id}/tables/rows`. Other machines need the same version for it.
- **Connections (2026-12-28, `L2-019` OUT-*).** One page with every outside provider something uses: what for, where, what uses it and which secret has its keys. The overview names them. CON-101; `enclave connections` (CLI-84); the data source `enclave_connections` (TF-68); `GET /connections`.

### Fixed
- **The overview said "Everything is running" with a whole project stopped (2026-12-28).** It counted every resource that is ready, also secrets and buckets. It now counts services only, and its sentence says how many are stopped.
- Sections of settings, such as Secrets, said how many are "Running"; they now say Ready (CON-102).
- An empty section didn't say that another project has some of that kind (CON-103).
- The last column of every table was out of line with its heading.
- A database's or cache's page listed its engine twice.
- On phones, several pages were wider than the screen, the breadcrumb took four lines and a resource's steps read "P…" (CON-105).
- "Online" in the sidebar was hard to read in the light theme. Pages had no main landmark, and wide tables couldn't be scrolled with the keyboard (CON-106).
- Every browser tab was called "EnclaveStack Console" (CON-104).
- An app of a stopped project showed steps waiting to run, and not why it is off (CON-107).
- A backup's source was explained as a Git repository, a DNS zone's secret as S3 keys, and a secret's time was in machine format. Lists had no details for jobs, functions, queues, topics and transcoders. "Failed resources" could say 0.50 (CON-108).
- Signing in dropped the part of an address after `?`, such as the project a link was for. The breadcrumb of a resource named the chosen project, not its own.
- `/stacks?new=1` opened a form that couldn't make a stack; the names suggested for a VM and a CDN weren't allowed.

## [0.11.0] — 2026-12-26

Bring a product from another cloud (`L2-017`): one file describes it, and `enclave up`, `stop`, `start`, `copy` and `switch` bring it up anywhere, turn it off, copy its data with personal columns masked, and move production. With it: durable caches, private images, a command before each deploy, buckets that stay at another provider, encrypted backups with one of EnclaveStack itself, dumps to and from other databases, a server that runs as a service and keeps its computer awake, and Colima without any setting. Several products on one computer are kept apart (`L2-018`): a private network per project, CPU and process limits, and data that survives `docker system prune --all --volumes`. Install with `brew install enclavestack/tap/enclave` or `curl -fsSL https://enclavestack.soupler.com/install.sh | sh`, or run `ghcr.io/enclavestack/enclave:0.11.0`.

**Upgrading from 0.10.0:** stop the server, install, start it. The database upgrades itself at the first start, so copy `~/.enclave` first: to go back to 0.10.0, use that copy. 0.10.0 does start on an upgraded folder, but it doesn't know what 0.11.0 added. The network between machines and any relay are replaced once, which interrupts them for a moment. Other machines need the same version.

Existing projects keep their shared network; only new ones get their own. An existing app gets the process limit and fewer container permissions at its next deploy: if its image uses `sudo`, set `--docker-permissions` first. Data in a live project can't be deleted until the live mark is taken off.

### Added
- **Apps kept apart, and data that survives mistakes (2026-12-26, `L2-018`, ADR-068 – ADR-071).**
  - **A network per project** (ISO-*). A project made from now on has a private network of its own, on every machine; nothing in another project can connect to it. `default` and existing projects keep the shared one. CLI: `enclave project get`; CON-98, TF-66 (`isolated`).
  - **Limits** (LIM-*). `cpus` on apps, jobs and functions; at most 2,048 processes per container; databases go first when the processor is full; fewer container permissions, with `dockerPermissions` for images that use `sudo`. A warning when a machine promises more memory than it has. CON-95, CON-96, CLI-79, CLI-81, TF-65. Running containers get these at their next deploy.
  - **Docker's clean-up commands can't remove data** (DAT-01). A small idle container holds every volume, so `docker system prune --all` and `docker volume prune --all` leave them alone, also while a project is stopped. The images such a clean-up removes come back when the project starts: EnclaveStack's own helpers and apps built from Git are built again, the apps from the commit they served.
  - **Lost data isn't replaced by an empty database** (DAT-02, DAT-03). The resource fails and says what happened. `enclave start-empty` or **Start empty** goes on without the data. CON-97, CLI-80.
  - **Nothing that holds data can be deleted in a live project** (DAT-04) until the mark is taken away: `enclave project update NAME --live=false`, a new flag. This also stops `enclave up --prune` there.

- **Bring a product from another cloud, part 1 (2026-12-25, `L2-017`).** The first part of portable environments, each from the console, the CLI and OpenTofu.
  - **Durable caches** (RED-*, ADR-061). A cache's `mode` is `cache` (the default, as before) or `durable`: nothing is evicted, and writes are refused when it's full. For queues, sessions and locks. CON-89, CLI-65, TF-59.
  - **Private images** (REG-*, ADR-062). An app, job or function names a secret with `imageCredentialsSecret`: a user name and password for any registry, or AWS keys for Amazon ECR, which get a fresh sign-in for every pull. CON-90, CLI-66, TF-60.
  - **Before deploy** (BFD-*, ADR-063). An app's `beforeDeploy` command, such as a migration, runs once for each new revision before anything that serves is touched. If it fails, the old revision keeps serving. Previews never run it. CON-91, CLI-67, TF-61.
  - **PostgreSQL 15** (DBE-01), next to 16 and 17. 16 stays the default.
  - **Tested:** unit, integration, CLI, console and OpenTofu acceptance tests; Redis, a registry with a password and before-deploy on real Docker; and a run of the built program with a real migration. Pulling from a real Amazon ECR is not tested yet: only against a stand-in for its API.

- **Bring a product from another cloud, part 2 (2026-12-25, `L2-017`).**
  - **Control-plane backup** (CPB-*, ADR-064). A backup's source can be EnclaveStack itself: its database and master key, always encrypted with a passphrase from a secret, for machine admins only. `enclave server restore` brings it back into an empty folder on a new machine. CON-92, CLI-68, TF-62.
  - **Encrypted backups.** Any backup can name an `encryptionSecret`; its files are then encrypted with [age](https://age-encryption.org).
  - **Buckets outside EnclaveStack** (EXB-*, ADR-065). A bucket's `external` names one at AWS S3 or another S3 service. Apps, functions, the file browser and backups use it like any other, and EnclaveStack never creates, changes or deletes it. CON-93, CLI-69, TF-63.
  - **Tested:** unit, integration, CLI, console and OpenTofu acceptance tests, and an end-to-end run on real Docker that deletes a machine's data and brings its app, secrets, files and database back from S3. The S3 service in it is MinIO; AWS itself is not tested yet.

- **Bring a product from another cloud, part 3: environments (2026-12-25, `L2-017`).** One file describes a product, and one command each brings it up, turns it off, copies its data or moves production (ENV-*, ADR-066).
  - **The app file and its commands.** `enclave.yaml` holds the resources and what differs per environment, never a secret. `enclave up`, `stop`, `start`, `copy`, `switch` and `envs`; `enclave login --name` and `enclave servers`. CLI-70 – CLI-76. An example is in `examples/environments`.
  - **Variables can contain a secret** (ENV-10, ADR-067): `$(DB_PASSWORD)` in an app's, job's or function's `env` is filled from its `secretEnv` when it starts, so `DATABASE_URL` needs no secret of its own. In the app file, `${host:database/main}` is another resource's address (ENV-09), and an environment can list `secrets` of its own (ENV-11). `first` names the app that must be ready before the others change, such as the one that migrates the database (ENV-12). `skip` under `copy` keeps a cache or bucket with personal data out of a copy (ENV-13).
  - **Dumps to and from other databases** (ENV-14): `enclave db dump` and `enclave db load` exchange the engine's own dumps with a database EnclaveStack doesn't run, such as Amazon RDS. A dump that can't be loaded whole changes nothing. Both work while the project is stopped. CLI-75, CLI-76.
  - **One variable per environment** (ENV-15). An environment's `env` and `secretEnv` go over the common ones variable by variable, and `null` leaves one out; before, naming one meant repeating all.
  - **Data before going live** (ENV-16). `enclave up ENV --not-live` holds back the live mark, so a new installation can load its old database first.
  - **A server that stays on** (HOM-01, HOM-02), for serving from a computer at home. `enclave server install` runs it as a service that starts at login, `enclave server uninstall` removes it, and `--keep-awake` keeps the computer from sleeping. CLI-77, CLI-78. On a Mac, checked by hand: after a restart of the computer the server was back about 40 s after the boot and found Colima, which started later; after a crash, in about 1 s. Not tried on Linux yet.
  - `enclave up` waits for what an earlier, interrupted run was still changing before it says it is done. `--server` takes a name from `enclave login --name`.
  - **A project can be paused or stopped**, and marked **live**. Resources that are off have the new phase `stopped`; their data, addresses and settings stay, and alerts are quiet about them. Console: **Settings › Projects** (CON-94). OpenTofu: `state` on `enclave_project` (TF-64).
  - **Checked copies.** `POST /resources/{id}/export`, `PUT /resources/{id}/import` and `POST /resources/{id}/undo-copy` for databases, caches and volumes. Every copy is compared with its source, the earlier data is kept, and PostgreSQL can leave out tables and mask columns. A live project is never copied into (`PROJECT_LIVE`).
  - **DNS names follow the live environment.** A record that another environment wrote is left alone until this project is live. Route 53 records now carry their owner in a TXT record beside them. Two projects of one server can manage the same zone.
  - **Data:** migration `0017_environments`.
  - **Tested:** unit and integration tests, the commands against two servers on the fake engine, copies of PostgreSQL, MySQL, MongoDB, ClickHouse, a cache and a volume on real Docker, an end-to-end run there of `up`, `copy`, `switch`, a failed switch and a switch back, console and OpenTofu acceptance tests. Not tested yet: two real machines, and real Route 53 or Cloudflare.

### Documentation

- **Docs for v0.11 (2026-12-26).** The README's status, roadmap (`L1-002`), architecture (`L3-001`), reliability (`L3-007`), setup (`L4-001`), CI (`L4-002`) and test strategy (`L5-002`) now cover portable environments. `L4-001` named a `make machine2 EDGE=1` that never existed.
- **Neutral examples everywhere (2026-12-26).** The docs use `example.com` and an invented product, Acme, instead of a real product and its owner.

### Security
- **Libraries and Go updated for known vulnerabilities (2026-12-27).** Releases were built with Go 1.26.0, and now with 1.26.12 (`toolchain` in `go.mod`), with every fix to Go's own HTTP, TLS and certificate code since then. Also `go-jose` 4.1.6, `compress` 1.20.2, `containerd` 2.2.10 and `golang.org/x/net` 0.64.0; in the console, React Router 7.18.5; and for development only, Vite 8.3.7, ESLint 10.17.0 and what they bring in. `govulncheck` found 51 vulnerabilities within reach of EnclaveStack's code before, most of them in Go itself, and none now. The alerts that stay open are about the Docker engine, not the client EnclaveStack uses (`L4-002` §6).

### Fixed
- **The memory warning no longer goes missing on a busy server (2026-12-27, LIM-06).** `enclave app create` looked at the machines' memory right after creating the app. If the server hadn't placed the app on a machine yet, the app's memory counted nowhere and nothing was said. The command now waits for the placement first, usually a fraction of a second and at most 3 seconds. The same goes for jobs, functions and everything else that is placed.
- **The first certificate through a new relay comes at once (2026-12-27).** A relay was called ready before the main machine knew its address, or before its listener was up. A domain added in those seconds failed its first check, and got its certificate a minute later. The main machine now learns the address at once, and a relay is ready when both its ports reach home. Found by `TestEdgeMachine`, whose own containers could also take an address of the edge machine; they no longer do.
- **Containers sometimes couldn't reach a resource on another machine.** On every network but the default one, the mesh container didn't have the hardware address that stand-ins send to: Docker accepts one when a container joins another network, but ignores it. A container that learned the stand-in's address first got no answer. The mesh now sets the address itself, also after a restart, and a stand-in that is made again keeps its own. Found by `TestTwoMachines`.
- **A job couldn't reach another machine in its first seconds.** With several machines, a job's run was announced to the others only at the next pass, up to 5 seconds later, so a short command failed. Now its container is made, the other machines learn its address, and then it starts. The same goes for functions. Found by `TestTwoMachines`.

- **A relay serves again about 0.5 s after the home side is back, instead of up to 2 s.** While its health check calls a port down it closes every visitor's connection, and it looked only every 2 s. It now looks every 500 ms while down (ADR-052). Existing relays are replaced once, after the upgrade.
- **Colima works without setting anything (2026-12-26).** EnclaveStack looked only for Docker Desktop, once, at start. It now uses the first engine that answers, Colima included, and finds one that starts later, which matters for the server as a service. `DOCKER_HOST` still wins.
- **The sign-in gate starts with Colima on a Mac (2026-12-26).** It took Colima for Docker on Linux and tried to listen on an address the Mac doesn't have, so apps behind the gate couldn't be reached (ADR-053).
- **Networks across machines work when Docker runs inside a container on Ubuntu 26.04 (2026-12-26).** Its AppArmor rules let `wg` read its settings only from `/etc/wireguard`, and the mesh kept them elsewhere. Every pull request had failed on it since CI moved to that version. The mesh container is replaced once after the upgrade.
- **The edge machine test** (`make e2e-machines EDGE=1`) failed about one run in three: it didn't allow port 80 to come back after 443, and read the page and the headers from one mixed stream. On failure it now shows the edge proxy's and the relay's logs, and CI runs it on every pull request.
- **An app that keeps crashing is no longer called ready (2026-12-25).** Between two restarts Docker lists it as running, and a later attempt that looked at that moment skipped the health check. A switch could then move production to an app that didn't work.
- **MongoDB and ClickHouse backups restore into a new database (2026-12-25).** A database with another name than the backup's came up empty (MongoDB) or failed (ClickHouse). Restoring over the same database always worked.
- **Volume backups are now cleaned up (2026-12-25).** `keep` and `keepDays` never removed a volume's backups, because their file names weren't recognised, so they piled up.
- **Restoring a volume's backup from the console works (2026-12-25).** The form treated it as a database.
- **A TLS database can run on another machine (2026-12-25).** Its certificate was never sent to the other machine's agent, so it always failed there. `TestEnsureInputCrossesWhole` now fails when any part of a deploy isn't sent.
- **A taken port 80 or 443 is reported with Colima too (2026-12-25).** Docker in Colima can't see what listens on the Mac, so the edge proxy started, reported no problem, and domains never answered. EnclaveStack now checks the ports on the computer itself, for the edge proxy and for a relay on an edge machine.
- **Containers no longer leave unnamed volumes behind (2026-12-25).** Images that declare a volume, such as `postgres`, left one on the disk for every finished job run and replaced container. They now go with the container. Named volumes, where every resource keeps its data, aren't touched.
- **The README no longer says pre-release (2026-10-27).** Its *Status: pre-release* badge was fixed text; it is now the latest release, read from GitHub, so it follows every release. The FAQ and `SECURITY.md` say 0.x, before 1.0, instead of pre-release.

## [0.10.0] — 2026-10-27

Closes the roadmap (`L2-016`): functions, deploy on push and previews of pull requests, a standby control plane that takes over, database TLS, other computers and setup scripts, volume backups, event alerts, and connections for Neon, Firebase, Auth0, Clerk and Sentry, each from the console, the CLI and OpenTofu. Also: long-range graphs on a new install, security upgrades for go-git, BuildKit and containerd, and monthly Dependabot updates. Install with `brew install enclavestack/tap/enclave` or `curl -fsSL https://enclavestack.soupler.com/install.sh | sh`, or run `ghcr.io/enclavestack/enclave:0.10.0`.

### Changed
- **Version 0.10.0 (2026-10-27).** The Unreleased entries moved under this version, so the Release workflow has its notes (`L4-002` §3). The version a source build reports without a tag is now `0.11.0-dev`. The README's status and the user guide's OpenTofu example name 0.10.0.
- **Monthly dependency updates (2026-10-27, `L4-002` v10 §6).** `.github/dependabot.yml` has Dependabot open one grouped PR a month each for Go modules, the pnpm workspace, GitHub Actions and the `Dockerfile` base image, into `develop`. Security updates were already on. Every update PR runs the full suite before it can merge.
- **The README lists v0.9 and v0.10 (2026-10-27).** *What you get* gains Functions, Previews and deploy on push, Public access, the database options, volume backups, event alerts and all six connections. *Many machines* covers the standby. *Status* adds v0.9 (released as 0.9.0) and v0.10 (built, not released), drops "none is published yet", and lists what is still untried by hand. *Documentation* links the user guide. Every console screenshot is retaken from `make demo` in light and dark (the redesigned sidebar with Functions, a standby on Machines), and a new one shows a function.
- **`make demo` adds a function**, `thumbs`, that runs for each file put in `uploads/photos/`.

### Fixed
- **Security upgrades for go-git, BuildKit and containerd (2026-10-27, `L4-002` v11 §6).** go-git 5.18.0 → 5.19.2 (and go-billy 5.9.0), BuildKit 0.25.2 → 0.31.1, containerd 2.1.4 → 2.2.9, clearing their Dependabot alerts (path traversal, symlink following and crafted-object issues in Git checkouts; frontend sandbox escapes in builds). These were Dependabot's PRs #10 – #12, which targeted `main` and were closed. `github.com/docker/docker` still has alerts with no fixed release in that module.
- **Graphs over 24 hours, 7 days or 30 days no longer say "No data yet" on a new install (2026-10-27, ADR-037).** Those ranges read the 15-minute rollups, which exist only for finished buckets: a new install has none for its first quarter hour, and the newest quarter hour was always missing. The console's Overview opens on 24h, a moment longer than points are kept, so it showed no graphs at first. The time after the newest rollup is now read from points. `TestLongRangesShowPointsNotYetRolledUp` covers it.

### Added
- **v0.10: close the roadmap (2026-10-26, `L2-016`).** Everything left on the roadmap, in one release. Each part works from the console, the CLI and OpenTofu.
  - **Functions** (FN-*, ADR-055). A new `function` kind: a container image started once per event, which reads the event from `/enclave/event.json`. Runs start from **Invoke** (`POST /resources/{id}/invoke`, `enclave function invoke`), a schedule, a queue's messages, new files in a bucket folder, or a topic that subscribes the function (`subscriptions: [{function}]`). At most `concurrency` runs go at once; past it, calls get `429 FUNCTION_BUSY` with `Retry-After`. Each run keeps its event. Console: **Compute › Functions** with triggers, Invoke and runs (CON-82, CON-83). CLI: `enclave function …` and `enclave topic create --function` (CLI-59, CLI-64). OpenTofu: `enclave_function` and topic `function` (TF-54, TF-57).
  - **Deploy on push and previews** (PRV-*, ADR-056). An app from Git can name a webhook secret. GitHub and GitLab webhooks arrive at `/api/v1/hooks/git/{id}`, and at `/.enclave/hooks/git/{id}` on every public address, so a machine behind NAT gets them through its tunnel. They are checked with the secret. A push to the app's branch redeploys it (`deployOnPush`). Each pull request gets a preview app (`<app>-pr-<n>`) that follows the pull request and is deleted when it closes or goes stale. Previews are limited by `maxActive` (`409 PREVIEW_LIMIT`) and can have a domain each. `enclave app preview create/ls/rm` makes them by hand or from CI. Git checkouts now take full refs such as `refs/pull/7/head`. Console: the app's **Previews** tab and webhook fields (CON-84). CLI-60, TF-55.
  - **A standby control plane** (SBY-*, ADR-057). `enclave machine add NAME --role standby` and `enclave agent join … --standby` add one standby. The main machine pushes it a copy of the control plane every 15 s over the agent channel. `enclave standby promote` makes it the main machine from its newest copy. A cluster epoch then fences the old main machine: agents refuse it, and its API answers every call with `503 CONTROL_PLANE_REPLACED`. `--auto-promote-after` turns on automatic takeover (off by default). **Last copy** is when the database was copied, and a change made while a copy is in flight is copied again on the next tick. Console: **Add a standby**, **Last copy**, and a warning when the copy is over 2 minutes old (CON-85). CLI-61.
  - **Database options** (DBX-*, ADR-058). `tls` (PostgreSQL, MySQL) serves TLS only, with a certificate from EnclaveStack's own database CA. `exposed` (needs `tls`) listens on the machine's addresses for other computers. `initScript` (≤ 64 KiB, immutable) runs once at first start. Outputs add `caCertificate`, `exposedAddresses` and `certificateExpiresAt`. Console CON-86, CLI-62, TF-56.
  - **Volume backups** (VBK-*, ADR-059). A backup's source can be a filesystem volume. Each run stores its files as a `.tar.gz`, and restore puts them back. Console CON-87, CLI-63, TF-57.
  - **Event alerts** (EVN-*, ADR-060). An alert condition `event` sends each chosen event (`ready`, `redeployed`, `build_failed`, `preview_created`, …) on its resources to its channels once, as it happens. It reads the event log from a cursor, so a restart neither drops nor repeats events. Console CON-88, CLI-64, TF-57.
  - **Five more connections** (CNX-08 – CNX-12). The catalogue's Connections group adds **Neon**, **Firebase**, **Auth0**, **Clerk** and **Sentry**: their keys are kept as secrets, ready for an app's secret environment. TF-58.
  - **Data:** migration `0016_v0_10`: the `function` kind; runs keep their event and queue receipt; the `standby` machine role (one at a time); `cluster` (the epoch), `database_ca`, `database_certs`, `alert_cursors` and `standby_copies`; the `event` notification.
  - **Docs:** `L2-016` (new); `L1-002` v13 (v0.3 – v0.9 marked released, function moved to v0.10); `L3-002` §18; `L3-003` ADR-055 – ADR-060; `L3-004`; `L3-005` §12; `L2.5-002` §23; `L5-001` §2k; `L5-004` §17 and §14.
  - **Fixed:**
    - The console's mock let a database's setup script change; it now refuses it, as the server does.
    - The console accepted `events` on an alert condition other than `event`; it now refuses them, as the server does.
    - The OpenAPI notification event enum was missing `event`.
  - **Tested:**
    - **Automated:** `pkg/api` validation; reconciler integration tests on real Docker for functions, previews, database TLS and volume backups; the standby copy, promotion and fencing over HTTP; event alerts; the store; the gate's public webhook path; the CLI; and the OpenTofu acceptance test `TestAccV010Stack` with `tofu`. Console: mock, validator, codegen and flow tests. All of `go test ./...`, `go test -race` on the changed packages, `pnpm lint`, `pnpm test` and SIVE pass.
    - **By hand, on Docker:** `enclave function create hello --image alpine:3 -- cat /enclave/event.json` and `invoke --wait` printed the event; a queue message and a topic publish each started a run of one function. A `--tls --exposed --init-script-file` PostgreSQL answered over TLS at its LAN address with the seed row, and passed `sslmode=verify-full` with the printed CA. It refused a connection without TLS.
  - **Still to do by hand:** a real GitHub or GitLab webhook making a preview (`L5-001` §2k). Volume backups against a working bucket. Promoting a standby on two physical machines. The five connections with real accounts. The website needs a `/services/functions/` page; that is updated separately in `marketing`.
  - **CI:** network tests now pick a `/24` that no network on the engine already uses. Before, a random range could clash on a shared runner (`TestRandomCIDRAvoidsUsedRanges`). `TestMeshBetweenTwoEngines` waits up to a minute for a name to resolve on a busy runner.

## [0.9.0] — 2026-10-25

The first published release: install it with `brew install enclavestack/tap/enclave` or `curl -fsSL https://enclavestack.soupler.com/install.sh | sh` (ADR-054). It holds everything built so far, v0.2 – v0.9: apps, databases, caches, buckets and secrets; domains, deploys, backups, jobs and builds; networking; VMs and volumes; queues, topics, search, transcoders, CDN and email; projects, metrics, alerts, log export and secret stores; many machines and the catalogue; public access; connections. Each entry below gives its date.

### Changed
- **Version 0.9.0 (2026-10-25).** The Unreleased entries moved under this version, so the Release workflow has its notes (`L4-002` §3). The version a source build reports without a tag is now `0.10.0-dev`.

### Added
- **Install without building (2026-10-25, ADR-054, `L4-002` §3, issue #3).** Pushing a `vX.Y.Z` tag on `main` now publishes a release, so EnclaveStack installs without Go, Node or the source:
  - `brew install enclavestack/tap/enclave`.
  - `curl -fsSL https://enclavestack.soupler.com/install.sh | sh`. It works out the system and CPU and refuses an archive that doesn't match the release's `SHA256SUMS`. It also checks the signature when `cosign` is installed.
  - `ghcr.io/enclavestack/enclave`, a server image for Linux servers.

  - **Built:** `make release VERSION=vX.Y.Z` (`cmd/release`, `internal/release`) builds `enclave` (console embedded) and `terraform-provider-enclave` for macOS and Linux on Intel and ARM. Its output is archives, the provider in the registry's layout, `SHA256SUMS`, the Homebrew formula and `install.sh` (`scripts/install.sh`). The build is static and reproducible. The new **Release** workflow checks that the tag is on `main` and has its `CHANGELOG.md` section. It then builds, signs `SHA256SUMS` keyless with cosign, creates the GitHub release, pushes the image for both Linux architectures and commits the formula to `EnclaveStack/homebrew-tap`.
  - **Fixed:** `enclave agent join --install` from a Homebrew install wrote the versioned `Cellar` path into its service, which the next `brew upgrade` deletes. It now writes Homebrew's stable `opt` path.
  - **Docs:** ADR-054; `L4-002` §3 (release steps, one-time set-up, checking a download, a bad release); `L5-001` §2j; `L5-004` §1a (install), §8.9 (the OpenTofu plug-in from a release) and §10.3 (updating); `L3-001` §2; the README's Quick start; `CONTRIBUTING.md`'s Releases.
  - **Tested:** `internal/release` covers the names, checksums, archive contents, the provider layout, reproducibility and the formula. It also runs the install script against a fake release: the latest or a chosen version, a changed archive, an unsupported system, and a missing or malformed version. `internal/agent` covers the stable path. By hand: `make release VERSION=v0.0.0-test` built all four platforms, and the install script installed it from a local web server. The installed `enclave server` served its embedded console. The server image ran against Docker Desktop and created a ready Redis cache. The formula installed from a local tap, with `brew test`, `brew style` and `brew audit` clean. `tofu init` took the provider from the release zip.
  - **Still to do by hand:** create `EnclaveStack/homebrew-tap` and the `HOMEBREW_TAP_TOKEN` secret, push the first tag, make the GHCR package public, and walk `L5-001` §2j on a clean Mac and Linux machine. Publishing the provider on the OpenTofu registry still needs its mirror repository (ADR-009). The website's copy of `install.sh` and its getting-started guide change separately in `marketing`.
- **Connections: use a hosted Supabase project from your apps (2026-10-25, `L2-015`).** The catalogue has a new **Connections** category for services that run elsewhere. Its first entry, **Supabase**, asks for the project's address, the `anon` key and, if wanted, the `service_role` key and the database connection string, and keeps them as secrets of one stack (`<stack>-url`, `-anonkey`, `-servicekey`, `-dburl`). It runs nothing. The stack's outputs say which secret holds each variable (`SUPABASE_URL`, `SUPABASE_ANON_KEY`, `SUPABASE_SERVICE_ROLE_KEY`, `DATABASE_URL`), ready for an app's `--secret-env`. It works from the console (CON-81), the CLI (`enclave stack create --template supabase`) and OpenTofu (`enclave_stack`).
  - **Docs:** `L2-015` (CNX-01 – CNX-07), `L2-001` CON-81, `L3-002` §17, `L2.5-002` §22, `L5-001` §2i, `L5-004` §16.
  - **Every template:** an output that uses a `secret` parameter left empty is now left out, so outputs never name a secret that doesn't exist (CNX-05).
  - **Fixed:** the console's mock dropped a stack's outputs once the stack was ready, so a stack's **Outputs** card never showed in the demo.
  - **Tested:** catalogue unit tests, a control-plane integration test (install, add a key, an app using the secrets blocks the delete, delete), and console mock and flow tests. Not yet walked against a real Supabase project (`L5-001` §2i).
- **Public access (2026-10-24, `L2-014`).** Apps on an EnclaveStack machine at home can be reached from the internet, so dev and stage environments open from any device while the machine runs, with nothing opened on the router and the computer not exposed. Specified first, then built across all three surfaces:
  - **Product:** `L2-014` (tunnels TUN-01 – TUN-16, public domains PUB-01 – PUB-10, the gate GATE-01 – GATE-09, edge machines EDG-01 – EDG-06); console CON-76 – CON-80, CLI-56 – CLI-58, OpenTofu TF-51 – TF-53. `L1-002` adds the row "v0.9: reach it from anywhere".
  - **Engineering:** `L3-004` DAR-040 – DAR-043 (the way in, where a relay's TLS ends, how the gate checks visitors, how ways in plug in) and `L3-003` ADR-051 – ADR-053 (a connector container per tunnel into its own edge listener; edge machines joined from the main machine, the mesh behind NAT and TCP passthrough relays; the gate as `forward_auth` to a gate listener). Also `L3-002` §16 API, `L3-005` §11 data model (migration `0015`), `L3-006` §14 threats and `L3-007` §14 behaviour, and `L3-001` components.
  - **Design and operations:** `L2.5-002` §21 console patterns; `L4-001` prerequisites; `L5-001` §2h walk-throughs; `L5-002` §11 suites; `L5-004` §15, a plain-language guide to DNS, NAT and CGNAT, tunnels, edges, the three ways in, safety, and an example setup: stage on EnclaveStack beside production on AWS.

  - **Built:** the `tunnel` kind (migration `0015`: machine roles, tunnel listener ports, gate sessions) with six ways in: `quick`, `tailscale`, `ngrok`, `custom`, `cloudflare` and `relay`. Each connector runs as a hardened container (no capabilities, read-only root, 128 MiB) into a listener of its own on the edge proxy, which routes only that tunnel's hostnames and believes visitor addresses only from that connector. Public domains (`domain --tunnel`) get their DNS record, routing rule and optional Cloudflare Access application, and EnclaveStack deletes only records it made. The gate (`internal/gate`) offers sign-in with EnclaveStack accounts, a shared password, or open to everyone after a confirmation. It strips visitors' `X-Enclave-*` headers and fails closed within about 2 s. Edge machines join from the main machine (`enclave machine add --edge`, `enclave agent join --edge`) and run an HAProxy relay that passes TLS through with PROXY protocol, so TLS ends at home. A dropped connector shows **Reconnecting** and is restarted after 30 s, and drift at Cloudflare is put back every 10 minutes. The catalogue has a **Public access** category; the console adds **Make public**, tunnel and public-domain cards, and **Add an edge machine**; the CLI adds `tunnel`, the domain gate flags and `machine add --edge`; OpenTofu adds `enclave_tunnel` and new domain and machine attributes. `--driver fake` uses an in-memory Cloudflare, so `make demo` shows all of it.
  - **Tested:** unit and integration suites for the gate, providers, reconciler, CLI and console flows; Playwright makes an app public. On real Docker, the hardened connector, the gate, open paths, header stripping, the fail-closed gate and a PROXY-protocol relay are tested, along with an end-to-end edge machine (`make e2e-machines EDGE=1`): a Docker-in-Docker server joined from the main side, a relay, a Pebble certificate issued through it, and the visitor's own address at the app. A real `trycloudflare.com` quick link was walked by hand behind the gate. Found and fixed on the way: connector files can't be copied onto a read-only root, so they go to a volume; a fresh edge proxy had no address for its listeners; a relay's listener was rendered before the relay's address was known, which the proxy refused; and the edge now waits only 2 s for the gate. The end-to-end test also found that an edge machine joined the mesh like any worker, which gave the rented server a route to every container at home. It now peers only with the main machine and learns only the edge proxy's address, and nftables on the main machine lets its relays open connections only to their own listeners.
  - **CI:** a waiting edge agent now flushes its last reply before it closes, so the control plane always gets the answer to its fifth wrong proof or its join. Cloudflare's error classes read "the token was refused" and "the request was refused" (staticcheck). A transcoder test now waits for both of its transcoders before it runs them. The VM power test waits for a restart to finish before it changes the VM, which a slow machine had folded into the restart.
  - **Examples:** the CLI's help, the provider's descriptions (which the website shows) and the tests use `example.com`; the user guide's walk-through keeps the owner's own setup.
  - **Still to do by hand:** the live checks that need real accounts or a rented server (`L5-001` §2h: Cloudflare with a real zone, Tailscale, ngrok, a VPS from a phone on mobile data). The marketing site's `/services/tunnels/` guide is updated separately in `marketing`.

  The choices were made with the owner. There is no hosted EnclaveStack edge and no DNS server of our own. The way in is the user's choice, installed from the catalogue's new **Public access** category. Quick link, Tailscale (private to your own devices, or public with Funnel), ngrok, Cloudflare and a relay on your own server are built in, and **custom** runs any other provider's connector. **Make public** on an app picks one. Every public app has EnclaveStack's own gate (sign-in by default, or a shared password), with Cloudflare Access as an option. A quick `trycloudflare.com` link serves people without a domain. Every zone belongs to one project and nothing is shared. Several environments on one domain each use a subdomain zone (Route 53 on any plan, Cloudflare Enterprise). EnclaveStack never touches records it didn't make, so prod's records in the same zone are safe.

- **Each guide links to its full guide on the website (2026-10-24, `L2-001` CON-67, `L2.5-002` §16 v27).** A guide in the console now ends with **Want more detail?** and a button that opens that service's page on enclavestack.soupler.com in a new tab, which covers every setting, the API and OpenTofu. The website's address is one constant (`WEBSITE` in `console/src/lib/guides.ts`); the in-console guide stays as it was, so it still works offline.

- **Files in buckets** (`L2-013`). A bucket's page has an **Objects** tab to browse folders, upload files (with tags), download and delete them; the same through the API (`/api/v1/resources/{id}/objects`, streamed, up to 5 GiB, editors only), the CLI (`enclave bucket objects`, `upload`, `download`, `delete-object`) and OpenTofu (`enclave_bucket_object`).
- **Readable details on every page** (`L2-013` DET-*). The tiles that cut labels and addresses short are replaced by a **Details** list (`DetailList` in `@enclavestack/ui`): labels at their natural width, each with a one-line explanation, values that wrap only at `/ : . -`, copy buttons for addresses and names, and links to secrets. The user guide's new §14 lists every detail with the same words, and a test keeps the two in step.

- **Transcoders: renditions, HLS ladders and a "done" message** (`L2-012`, ADR-050). A transcoder can now write renditions of your own size and bitrate (MP4 or WebM) and an adaptive HLS ladder (rungs with aligned keyframes and a `master.m3u8` listing each rung's bandwidth and real resolution), as well as the presets, which become optional. The output folder can use `{name}` and `{meta:<tag>}`; the uploader's tags (`x-amz-meta-*`) are copied onto every output. When each file finishes, fails or times out, a JSON message goes to a webhook (signed with a secret, tried 3 times) and/or a topic. On every surface: API, console (form fields, cards, files written per run), CLI (`--rendition`, `--hls-rung`, `--hls-*`, `--no-hls`, `--notify-*`) and OpenTofu (`renditions`, `hls`, `notify`). Outputs are stored with media types so CDNs serve HLS and MP4 correctly.
- **Per-app bucket access (2026-10-24, `L2-011`, ADR-049, `L3-002` §12).** An app or a job names the buckets it needs and whether it reads them or also writes them (`bucketAccess`), and gets an object store user of its own that reaches exactly that: no other bucket, no bucket creation or deletion, no admin. Its keys are a managed secret (`<name>-bucket-credentials`) and reach its containers as `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_REGION`, `AWS_ENDPOINT_URL_S3` and `AWS_ENDPOINT_URL`, so S3 code works unchanged. Changing the access keeps the keys; removing it, or deleting the app, revokes them at once. A bucket an app can access can't be deleted. A job that runs as an app uses the app's access. On every surface: the API, the console (form rows and a card, CON-70, CON-71), the CLI (`--bucket NAME:read|readwrite`, CLI-53) and OpenTofu (`bucket_access`, `bucket_credentials_secret`, TF-48). Proven on the real object store and end to end with the official AWS CLI reading only those variables.
- **The complete user guide, `L5-004` (2026-10-23).** One document for a person who has never seen EnclaveStack: what it is and what runs where, every tool to install on macOS and Linux with a check for each, getting the code, `make demo` and `make start` step by step with what you will see, first-run setup, the console, the `enclave` command in full (sign-in, the shape of every command, making, inspecting, changing and removing every common kind, projects, tokens, scripting), OpenTofu in full (what it is for, what `make tofu` does line by line, a worked example, writing your own files, the plan/apply/destroy lifecycle, state files, CI), connecting your own code to a database, cache, bucket or secret, stopping, updating and backing up, removing everything, a troubleshooting table and a glossary. The README links to it.

### Changed
- **The README's quick start explains what each command does (2026-10-23).** It opens with what you are doing (build one program from source and run it), says what `pnpm install` is for, uses `make start` for build-and-run, shows the three ways to use it (console, terminal with `make install`, OpenTofu with `make tofu`) and ends with a "What each command does" table naming the script behind each.
- **`make install` puts `enclave` on your PATH (2026-10-23, `L4-001` v18).** It builds, then copies the program to `/opt/homebrew/bin` or `/usr/local/bin` (whichever is writable), or to `BINDIR=…`, so any terminal runs `enclave` without `./build/`. If neither folder is writable it says what to do.
- **`make tofu` runs OpenTofu against your EnclaveStack in one command (2026-10-23, `L4-001` v17).** It builds the provider, points OpenTofu at it, signs you in once, keeps an API token in `~/.enclave-opentofu-token` and runs `tofu` (`CMD=plan|apply|destroy`, `DIR=` for your own folder, `ARGS=-auto-approve`). A destroy that finishes and leaves nothing behind also removes the empty local state files (and the backup, which holds the old passwords); a failed or partial one keeps them. It replaces six commands; `examples/opentofu/run.sh` is the script.
- **`make start` builds and runs the real server in one command (2026-10-23, `L4-001` v16).** It replaces typing `make build` and then `./build/enclave server`; `ARGS='--listen 127.0.0.1:7171'` passes flags. `make demo` stays for sample data.
- **A machine's page is easier to read (2026-10-23, `L2.5-002` §15 v23).** The header is the display name, the state and one plain line. The name used in commands, the ID (each with a copy button), how long it has been in its state and when it was last heard are cards, in relative time with the full time on hover. The button that stops new placements is "Pause placing" / "Allow placing"; the "Not schedulable" chip still shows the state.
- **The main machine is no longer called `main` (2026-10-23, `L2-010` MCH-01, `L3-005` §10, migration `0014`).** It gets an ID like every other machine (`mch_…`, made once at first start and stored with its data) and a name made from the computer's own (`sunnys-macbook-air`; `-2`, `-3` if another machine already has it). There is no `main` alias and no reserved name: `main` is an ordinary name now. An existing database is upgraded on its first start, in one transaction: the old row `main` gets the new ID and name, and the placements, address pools, events and pinned `machine` names that pointed at it follow. `GET /machine` returns `id` and `handle`; `RULES.mainMachine` is gone from the contract; the console, the mock adapter and the tests read the main machine from the API.
- **A machine's display name defaults to the computer's name and can be renamed (2026-10-23, `L2-010` MCH-01 / MCH-10, `L3-002` §11.2).** First-run setup starts the machine name as the computer's own name (`GET /setup` returns `suggestedMachineName`). A machine admin renames the main machine from its page (**Rename**), the CLI (`enclave machine update <name> --title …`) or `PATCH /machines/{name}` with `title`; the ID and the name used in commands don't change, and a machine that has no display name of its own refuses it. The machine's page shows its ID in small grey text beside the state. 
- **Console: the project picker is a styled menu, and the machine opens its page (2026-10-23, `L2.5-002` §16 v22).** The sidebar's project picker is the design system's new `MenuSelect` (a dark list under the button, current project ticked, keyboard and click-outside support) instead of the browser's own list. The machine card and the first breadcrumb step open that machine's page (they went to the Machines list or nowhere). The main machine's page is titled with its name ("demo") and says it is called `main` in commands, so the sidebar, the breadcrumb and the page agree.
- **README**: new screenshots of the redesigned console, each in light and dark (the overview, an app, the catalogue and machines); the logo and a new **Website · Docs · Services** line link to [enclavestack.soupler.com](https://enclavestack.soupler.com); Contributing points to `CONTRIBUTING.md`. **Quick start** is now two options (try it with sample data, run it for real) instead of one mixed list: the one-command demo comes first, QEMU is no longer listed as required, and each step says what you will see. The "pre-release, nothing is published yet" note under the introduction is gone; the status badge and the Status section remain.
- **The copyright holder is Soupler** (was "Soupler Labs") in `NOTICE`, the governance manifest and every document's header and registry row.
- **Console v4, step (a): finding your way (2026-10-22, `L2-001` CON-61, CON-63, CON-64; `L2.5-002` §16; `L2.5-001` §7).** The sidebar is a floating dark panel that groups the sections by what they're for (Compute, Data, Networking, Messaging and media, Security, Install, Operate, Settings). Groups open and close, and the sidebar folds to a rail of icons; both are remembered in the browser. Every step of the breadcrumb but the last is now a link. A section is a full-width table, and a resource or a machine opens on a page of its own with a Back link, instead of beside the list. The flow tests share one `renderConsole` helper instead of six copies. 
- **Console v4, steps (b) – (d): the overview, guides and a calmer screen (2026-10-23, `L2-001` CON-62, CON-65 – CON-69).**
  - **Overview** at `/`, where you now land after signing in: a greeting and one line on health ("Everything is running." or how many things need attention), headline numbers that count up, this machine's charts for the last 24 hours, **Needs attention** with Retry, **Recently changed** and what runs in each group. It follows the project picker.
  - **Guides** for every service at `/guide/<section>`, linked from each section: what it is, when to use it, how (with the same as one `enclave` command), an example and what's good to know, in colour-coded parts. They explain EnclaveStack on its own terms, without comparing it with other companies' products; every command was run as written.
  - **Find** (⌘K or Ctrl+K, or the box in the top bar) jumps to any page, guide or resource.
  - Each section opens with its numbers by state and a Guide button; an empty section links its guide.
  - **Calmer screen**: nothing pulses on its own any more (a busy dot and the active deploy step are still), cards have a soft shadow instead of a hard border, tabs are text with an underline, tables sit on a card, pages fade in, chart lines draw in, and every animation stops when the system asks for reduced motion. CSS only, no animation library.
  - Every field of the forms that create or change a resource has a hint saying what it does.
- **README rewritten as a product page (2026-10-22).** It has a hero with the logo and tagline, console screenshots in light and dark (`.github/assets/`, taken from the console's demo mode), a quick start, a table of services with their cloud equivalents, the three surfaces side by side, many machines, a diagram of how it works, the status per release, an FAQ, documentation links, contributing and licence. Before, it read like a note about the repository.
- Console: the Machines list card shows the total memory and the resource count, so its state isn't cut to "Onlin"; a resource's overview labels its machine **Machine**.
- **Licence MIT → Apache License 2.0 (2026-10-22, `L1-001` v4).** It adds a patent grant from every contributor, says the licence doesn't cover the EnclaveStack name or logo, and takes contributions in under the same terms. The repo now has `LICENSE` and `NOTICE` (it had no licence file at all). The `license` field of the three `package.json` files, the OpenAPI `info.license`, every doc header (`L0-008` v2, whose copyright line also drops "All rights reserved", which contradicted the licence) and the DAR-023 criterion (`L3-004` v7) say Apache-2.0. Nothing was released under MIT.
- **Renamed Homecloud → EnclaveStack (2026-10-22, `L1-001` v3).** The Homecloud name wasn't available.
  - GitHub: `EnclaveStack/platform` (this repo, was `homecloud-platform`), `EnclaveStack/marketing` (the website, was `homecloud-website`), `EnclaveStack/assets` (was `homecloud-assets`). Go module `github.com/enclavestack/platform`.
  - What people type and configure: the `enclave` CLI (was `homecloud`), `ENCLAVE_*` environment variables, `enclave_*` OpenTofu resources from `enclavestack/enclave`, the `X-Enclave-CSRF` and `X-Enclave-Signature` headers, `enclave_*` Prometheus metrics, data in `~/.enclave`.
  - What EnclaveStack creates: containers, networks and volumes named `es-…` (was `hc-…`), API tokens `es_pat_…`, broker subjects `es.q.*` / `es.t.*`, the console package `@enclavestack/ui`.
  - Nothing was released under the old names, so there is no migration.

### Fixed
- **A folded sidebar can be opened again (2026-10-24, `L2-001` CON-61, `L2.5-002` §16 v27).** Folded to the rail, the sidebar kept the brand, its wordmark and the expand button on one row, so the wordmark was cut off ("Enc") and the expand button was pushed outside the rail where it couldn't be seen or clicked; the sidebar stayed folded, remembered across reloads. In the rail the wordmark now hides and the button sits under the logo (`SidebarHead` in `@enclavestack/ui`). A console e2e test folds the sidebar, checks every button and link sits inside the rail, and opens it again.
- **A stack is ready only once members it removes are gone (2026-10-23, `L2-010` CAT-05 v4).** When an update dropped a member (for example clearing a stack's `domain` parameter), the stack counted as ready while that member was still being deleted, so `enclave stack update … --wait` (and the console and OpenTofu, which wait the same way) returned before it was gone. The stack now stays in progress until removed members are gone. Found by a local full-suite run under load (`TestCatalogueAndStacksFromTheCLI`, once in three); the test now slows the edge reload so it fails without the fix.
- **`enclave machine drain --wait` waits until the moves are done (2026-10-23, `L2-002` CLI-46 v17).** It said "Drained." as soon as each resource left the machine's list, which happens when its new machine is chosen and before it runs there; now it waits for each resource's own "moved" (printing it) or reports the one that failed, as `enclave move --wait` does. This was the intermittent `TestMoveAndDrainFromTheCLI` failure on CI ("sessions never ran on rack-2"); the test now slows the old copy's removal so it fails without the fix.
- Go tests: the scheduled-jobs test no longer depends on when it starts. Its job ran every minute and each phase counted runs, so starting in a minute's first second (the previous minute became a catch-up) or crossing into the next minute (one more run) failed it. Waiting for a safe second made it worse: the job's own minute fired during the wait. The job now runs every minute of one hour twelve hours away, and the test sets its due times inside that hour on a past day, so no run of its own can happen during the test. Checked 12 times in a row, at seconds 59 and 00 (which failed before), and 24 times under CPU contention.
- Go tests: the mesh test waits for rack-1's link to show connected instead of checking once. The link connects one mesh pass after the stand-ins appear, because the first pass learns the main machine's tunnel key and only the next hands it to the other machine; a loaded CI runner had not run that pass yet.
- **A restore's safety backup no longer overwrites itself (2026-10-23).** The scheduler adopted the safety backup's run while the restore was still executing it, so under load a second dump, taken after the restore, replaced the safety object with the restored data. The restore now claims its run first. The fake database driver also read a running flag outside its lock (a data race). This was the intermittent `TestBackupsStreamToABucketRetainAndRestore` failure on CI; it reproduced 12 times in 120 runs under CPU contention and 0 in 120 after the fix.
- Engine E2E: the drift step of the rolling-deploy test turns off Docker's restart policy before stopping the container and waits (up to 10 s) for the stop to show, because Docker finishes it a moment after the call returns; its failure message reports restart count and exit details.
- Go tests: the queue, topic and broker tests wait up to 30 s (was 10 s) for a resource to become ready, which a loaded CI runner needs.
- **Engine E2E could run out of time with every test passing (2026-10-23, `L4-002` v8).** `make engine-docker` had no timeout, so `go test`'s default of 10 minutes applied to a package that takes about that long; a local run was killed at 10 m (`panic: test timed out`) and left a probe container behind. It now has `-timeout 30m`, as `make engine-qemu` already did.
- **The rolling-deploy test says why it fails.** On CI it stops at `health of stopped serving revision = 0` (0 is Healthy), which passes on every machine tried (Docker 28.5 and 29.7). The message now adds the serving revision and what Docker reports for each container, so the next CI run shows whether the daemon still said "running" after the stop, or the driver looked at the wrong revision.
- **Console tests wait up to 5 s, not 1 s, for something to appear.** Two machines tests failed on CI at about 1.5 s (`Unable to find role="link"…`) and passed locally; Testing Library's default is 1 s, too little on a busy runner. A real failure still fails, just later.
- **Load Test failed or passed by chance (2026-10-22, `L5-003` v3, `L4-002` v7).** Its 60 users send requests back to back, so p95 measures how fast the runner is: on the same commit a GitHub runner gave a read p95 of 96 ms one run and 124 ms the next, against a 100 ms target (17.7 ms on a developer machine). CI now runs the same thresholds at 10 read and 2 write users (`READ_VUS`, `WRITE_VUS`); the full-load numbers stay a developer-machine baseline.
- Console E2E timed out on a fresh runner: Playwright gives its web server 120 s, and `go run` downloaded and compiled the whole server inside them. CI compiles it in its own step first (`L4-002` v7).
- **Networks across machines failed on Docker before 29.** The mesh takes fixed addresses on the default network, which older Docker allows only on a network created with its subnet; the main machine let Docker pick one. It now takes the range Docker picks and creates the network with it, as other machines already did.
- **A second machine that already used the main machine's range failed with Docker's own words** ("Pool overlaps with other one on this address space"). It now says which range it needs and that a network on that machine uses it, and keeps trying until it is free (ADR-045, NET-01). The Docker-in-Docker second machine in the mesh and two-machine tests had that clash on every fresh runner (its own bridge took 172.18/16, the range the main machine's default network gets first); it now has a bridge of its own range.
- **Moving a database or cache to another machine failed with "Address already in use".** A move keeps the resource's private address (ADR-047), but on the machine it moved to, a stand-in for the old copy still held it until the next mesh sync. The stand-in now goes first.
- **A job on the main machine couldn't reach names on other machines on its first run.** The mesh waited for the main machine's default network, which only appeared when something started there, and a job run doesn't sync the mesh. The main machine now makes its default network as soon as there is a second machine. (The fake engine always had one, so only the two-machine e2e saw it.)
- `enclave move --wait` could finish without printing anything: the resource is ready on its new machine before the old copy is removed and the move recorded. It now waits for the move itself, prints the time, downtime and bytes copied (CLI-49), and exits non-zero when the move fails.
- After an app's port changed, its domains kept routing to the old port for a moment after the app reported ready. The edge is now updated before the app is marked ready.
- The CI workflows had names that didn't say what they check: `ci.yml` is now **Console Checks** (was `CI`) and `go.yml` is **Go and End-to-End Tests** (was `Go and end-to-end`). Job names, and so the required checks, are unchanged (`L4-002`).
- CI ran twice on every merge, once on the PR and again on the push to `develop`/`main`. All workflows now run on pull requests only (plus a manual **Run workflow**); the nightly run is gone too. Engine E2E (real Docker and QEMU) and Load Test, which used to skip PRs, now run on every PR and are required checks (`L5-002` §5, `L4-002`).
- CI ran the race-enabled Go suite twice per push: the `Tests` and `Quality Checks` jobs called the root `pnpm` scripts, which include Go, while `go.yml` runs Go too. They now run the JS workspace only (`pnpm -r`); `Go Quality`, `Go Tests`, `Provider Acceptance` and `Console E2E` join the required checks in the rulesets (`L4-002`).
- `.gitignore` ignored the source package `internal/build/` through an unanchored `build/` rule, so the first CI run couldn't compile; the rule is now `/build/` only (lesson recorded in CLAUDE.md).

### Added
- **Ready to be public (2026-10-23, `L0-002` v2).**
  - **`CONTRIBUTING.md`**: ways to help, where questions go, how to write an issue and what happens after triage, the project board (Status, Priority, Area), setup, docs-first changes, testing, commit and pull request format, the checks every PR must pass, review and merge, releases, and the licence of contributions.
  - **`SECURITY.md`** (private vulnerability reports, response times, scope) and **`CODE_OF_CONDUCT.md`** (Contributor Covenant 2.0).
  - **Issue forms for outside contributors**: Bug report (version, OS, engine, where it happened, steps, logs, and a check that secrets are removed), Feature request (problem first, which surfaces need it), a new **Documentation** form, Task and Governance support. New issues get `needs-triage`; questions go to Discussions and vulnerabilities to private reports instead.
  - The **pull request template** asks which surfaces a change touches, for screenshots, and whether the feature was run in `make demo`. The lines CI parses are unchanged.
  - **Only the maintainer merges.** `.github/CODEOWNERS` owns every path, and both branch rulesets now require a code owner's approval, dismiss stale approvals, require the last push to be approved and every conversation resolved; the organisation admin is the only bypass. A new `release-tags` ruleset lets only the maintainer create, move or delete `v*` tags. `.github/PROTECTION_GUIDE.md` lists the repository settings that go with them. Applied to the public repository on 2026-10-23, together with Discussions, private vulnerability reporting, secret scanning with push protection, Dependabot, approval before a first-time contributor's workflows run, a read-only workflow token and automatic branch deletion after merge.
- **`make demo` (2026-10-22, `L4-001` v15).** One command builds EnclaveStack, starts it on the fake engine, signs up `admin@enclave.local` / `enclave-demo` (the console demo mode's sign-in) and adds sample data: a secret, a database, a cache, a bucket, an app, a job, a WordPress stack and a second project. It prints the console address and a CLI `export` line. `DRIVER=docker` uses real containers and keeps the data in `~/.enclave-demo`; `PORT` and `DATA` change the port and keep the data. Before, trying it took a dozen commands and a setup code typed into the console.
- **v0.8 "Many machines" — built on every surface (2026-10-22, `L2-010`, ADR-042 – ADR-048).**
  - **Machines**: `enclave machine add` gives a one-time join code; `enclave agent join` on the other computer joins it over mutual TLS from EnclaveStack's own CA. The main machine is `main`. Health checks mark a machine offline after 30 s. Labels and **Not schedulable** apply to every machine, the main one included. Remove is refused while anything runs there; `force` removes an offline machine. Each machine has its own metrics (`GET /machines/{name}/metrics`; disk is the main machine's only). Migration `0013_machines` puts every existing resource on `main`.
  - **Placement**: placed kinds (app, database, cache, job, load balancer, VM, volume, search, email) run on the machine with the most free memory, on a named one (`machine`), or on one with the labels asked for (`machineLabels`). An app job runs where its app runs.
  - **Networks across machines**: one WireGuard mesh container per machine, stand-ins for remote names and addresses, and per-machine address pools. Names, addresses and firewalls work across machines.
  - **Offline machines and moving**: apps and image jobs without data restart elsewhere after 60 s; data waits for its machine, and a returning machine is swept first. `machine` on a resource moves it: data is copied first, then the switch, keeping its address; volumes take their apps and VMs with them. Drain moves everything not pinned.
  - **Catalogue and stacks**: six built-ins (WordPress, Ghost, n8n, Uptime Kuma, Gitea, Plausible) and the machine's own YAML or JSON templates, with versions. A `stack` creates its members in one transaction, re-renders them when its parameters or version change, and deletes them together. Members refuse changes on their own (`409 PART_OF_STACK`).
  - **Surfaces**:
    - API: `L3-002` §11 and `api/openapi.yaml`;
    - CLI: `machine add|ls|get|update|join-code|drain|remove|events`, `agent join|run|status|leave`, `--machine` / `--machine-label` on placed kinds, `ls --machine`, `move KIND/NAME --to`, `catalogue ls|show|add|remove`, `stack create|get|ls|update|delete`, `alert create --machine-offline`, and the server flags `--tunnel-address`, `--tunnel-port`, `--machine-check-interval`, `--machine-offline-after` and `--reschedule-after`;
    - OpenTofu: `enclave_machine`, data source `enclave_machines`, `machine` and `machine_labels` on placed resources (a change moves in place), `enclave_stack`, `enclave_catalogue_template` and data source `enclave_catalogue`; importing a stack's member is refused with the stack's name;
    - console: Machines and a machine's page, a Machine field in create forms, the machine on resources with an offline banner, Move, the machine picker on the machine dashboard, the **machine offline** alert, Catalogue with Install and Add template, Stacks with members, Edit parameters and Upgrade.
  - **Version** `0.8.0-dev`. Agents of another minor version take no placements.
  - **Tested**:
    - the Go suite with the race detector;
    - the real-Docker driver suite (`make engine-docker`), with the two-engine mesh test;
    - OpenTofu acceptance (`TestAccMachinesPlacementAndMoves`, `TestAccStacksAndTemplates`);
    - console Vitest (251), UI package (26) and Playwright (18);
    - the single-machine e2e (`make e2e`);
    - `make e2e-machines`, the server in a container and a Docker-in-Docker agent: the join, a cache on the second machine reached by name through a private network, the cache moved back with its data, and an app restarted on the main machine when the agent was stopped.
  - **Not yet walked**: two physical computers, WireGuard throughput, moving a VM, and built-in stacks on a real engine (`L2-010` §5).
  - **Dev and CI**: `make linux-binary`, `server-in-docker`, `machine2`, `machine2-down` and `e2e-machines`; a **Machines E2E** job, required in the rulesets (`L4-001`, `L4-002`).
  - **Found while building and fixed**:
    - `PATCH /machines/{name}` couldn't clear labels (`{}` was dropped); it now clears them.
    - A network labelled as EnclaveStack's but outside the mesh (a leftover of another install on the same engine) had no address pool, so the health-check helper couldn't join it, and a rescheduled app failed. Such networks now use the engine's own addresses (`TestANetworkOutsideTheMeshIsLeftToTheEngine`).
    - A failure to start the health-check helper was reported as the new revision failing its health check, which is permanent. It now keeps its own class, so a wait is retried.
    - API tokens still began `hc_pat_` after the rename; they are now `es_pat_…`, as the rename entry says. Tokens saved by a local dev server before this stop working: sign in again.
    - `catalogue ls` sorted the built-ins by title, case-sensitively, so `n8n` came last; they are now by name.
    - The two-engine mesh test took an empty answer from the test server as final; it now tries until the server answers.
- **v0.8 "Many machines" — specified (2026-10-22, `L2-010`, ADR-042 – ADR-048, DAR-034 – DAR-039).** More computers join one EnclaveStack through an agent over mutual TLS. Resources are placed on a machine, chosen by free memory or pinned. Private networks span machines through a WireGuard mesh, with stand-ins for remote names and per-machine address pools; this was spiked on Docker Desktop with a Docker-in-Docker second engine. Apps without data restart elsewhere when a machine goes offline. Resources move with their data, copied before the switch. A catalogue of built-in and own templates installs as one `stack`. The surface requirements are CON-54 – CON-60, CLI-46 – CLI-52 and TF-42 – TF-47; the contract is `L3-002` §11, data `L3-005` §10, security `L3-006` §10, reliability `L3-007` §13, tests `L5-001` §2f and `L5-002` §10, and setup `L4-001` (v0.8) and `L4-002` §5.
- **v0.7 "Operate" — built on every surface (2026-10-22, `L2-009`, ADR-035 – ADR-041).**
  - **Projects** are namespaces. Names are unique per project; containers, networks, private DNS (`<name>.<kind>.<project>.internal`) and broker users carry the project; each project gets its own object-store user limited to its buckets. Everything from v0.6 is in `default` and keeps its names and addresses. Migration `0012_operate`.
  - **People and roles**: viewer, editor and admin, on the whole machine or per project. Invites and password resets are one-time links; an audit log records sign-ins, invites, roles, tokens and projects. A project you can't see answers 404; a role too weak answers 403.
  - **Scoped tokens**: a role and a list of projects. v0.6 `read` tokens become viewer and `write` tokens admin; a new token without a role gets its owner's strongest role.
  - **Metrics**, sampled by EnclaveStack itself every 30 s (no Prometheus to run): CPU, memory, network, disk, restarts, requests, 5xx and response time from the edge, queue depth, deliveries, volume use, CDN cache, and the machine's own disk and memory. Rolled up for 30 days; exposed as `enclave_resource_value` too.
  - **Dashboards** (`dashboard` kind), **alerts** (`alert`: metric thresholds, crash loops, failures, failed runs; fire once, remind if asked, resolve) and **channels** (`channel`: email, webhook signed with HMAC-SHA256, Slack, Discord, Telegram), with a persisted outbox and retries.
  - **Log export** (`logexport` kind) to a bucket, any S3, HTTP, OpenTelemetry (OTLP/HTTP) or Grafana Loki, with per-container checkpoints so each line goes once.
  - **Secret stores** (`secretstore` kind): Vault / OpenBao, 1Password Connect, AWS Secrets Manager, Doppler and Infisical. A secret can read its value from one (`source`) and is kept in sync; "Refresh now" reads it at once.
  - **Surfaces**:
    - API: `L3-002` §10 and `api/openapi.yaml` (projects, users, invites, audit, metrics, `test` and `refresh` actions, incidents, notifications);
    - CLI: `--project` / `ENCLAVE_PROJECT`, `project`, `user`, `audit`, `metrics`, `dashboard`, `alert`, `channel`, `logexport`, `secretstore`, `secret create --from-store`, `token create --role --project`, `ls --all-projects`;
    - OpenTofu: `project` on every resource and on the provider, `<project>/<name>` imports, `enclave_project`, `enclave_user`, `enclave_dashboard`, `enclave_alert`, `enclave_channel`, `enclave_log_export`, `enclave_secret_store`, `enclave_secret.source`, data source `enclave_metrics`;
    - console: a project switcher, People, Projects, Audit and Your account pages, roles in the interface ("View only"), a Metrics tab on every resource that runs, Monitoring with the machine's dashboard and yours, Alerts with incidents, Channels with deliveries and "Send a test", Log exports, Secret stores with "Test connection", and "From a secret store" on secrets.
  - **Design system**: `LineChart` and eight chart series tokens, validated for colour-blind readers in light and dark (`L2.5-001` §6); icons for the new sections.
  - **Tested**: Go suite with the race detector; real-Docker driver tests (stats, logs, per-project object-store users); OpenTofu acceptance (`TestAccOperateStack`); console Vitest (235) and Playwright (18); UI package (26); a built-binary e2e on real Docker and OpenTofu (`TestOperateStackForRealWithOpenTofu`: the same app name in two projects, Docker metrics, an alert firing to a webhook, a log export, a secret read from a Vault).
  - **Found while building and fixed**: a stopped leftover edge container made network health fail (now ignored); a stopped edge still joined to a deleted network could never start again (a stopped edge is now made anew; `TestAStoppedEdgeOnADeletedNetworkComesBack`); the sidebar's project list didn't show a new project until the next page; an alert sentence showed a machine metric without its title or unit; whole numbers printed as `90.0`.
  - **Gaps closed the same day** (`L2-009` §5):
    - invites and password resets are emailed when the machine names an email service and a sender (`inviteEmail` in `PATCH /machine`; `enclave machine set --invite-email [PROJECT/]NAME --invite-from ADDRESS`; `invite_email` on `enclave_machine_settings`; the console's Email invites card). The link is still shown, and a failed send says why without failing the invite;
    - log exports send each of several lines that share a timestamp once, and report lines the engine rotated away before they were read (`export_gap` event, `enclave_log_export_gaps_total`);
    - synced secrets refresh while the engine is down;
    - the Vault client is verified against real HashiCorp Vault 1.20 and OpenBao 2.4 in Docker.
  - **Fixed**: a status save could undo a deletion. A background writer (certificate renewal, drift, refresh) that read a resource just before it was deleted saved its old phase over `deleting`, and the resource was never removed. Under load this hung a test for ten minutes. Deleting is now final in the store.
  - **Verified for real**: Slack, Discord and Telegram, set up through OpenTofu; a test, a firing alert and its resolution each arrived. Message wording fixed the same day: alert messages use the metric's title and unit, "this machine" and "1 minute", and link to the console only at an address others can open (new `enclave server --console-url`, also used for invite links). `pkg/api.FormatMetric` is shared by the CLI and notifications.
  - **Still open**: email through a real provider, and the real 1Password, AWS, Doppler and Infisical services, need the owner's accounts; a crash loop counts restarts between samples.
- **v0.6 "Data and Messaging" — built on every surface (2026-10-22, `L2-008`, ADR-029 – ADR-034).**
  - **Databases** of four engines: PostgreSQL, MySQL 8.4, MongoDB 7.0 or 8.0, ClickHouse 26.3 or 25.8. Each engine has its own connection facts and its own logical backups (`mysqldump`, `mongodump` archives, ClickHouse `BACKUP`). A restore refuses another engine's dump.
  - **Queues and topics** on one NATS JetStream broker (`es-system-broker`, started with the first queue or topic):
    - visibility timeout, retention, size limit, deduplication, maximum receives and dead-letter queues;
    - topics fan out to queues and to webhooks signed with HMAC-SHA256, retried with backoff;
    - every queue and topic has its own NATS user, limited to its own subjects;
    - API endpoints to send, receive, delete and peek messages and to list deliveries;
    - purge.
  - **Search** (`search` kind): OpenSearch 3.3 or 2.19 behind a password, with the Java heap set to half its memory.
  - **Email** (`email` kind): a Mailpit SMTP server per service. It keeps every message to look at, or relays through your provider. API endpoints send and read messages; the console has a viewer and a composer.
  - **CDN** (`cdn` kind): an nginx cache with its own hostname behind the edge, in front of an app or a bucket. It sends `X-Cache`, serves stale copies while the origin is down, and can be purged. A bucket behind a CDN becomes readable object by object.
  - **Transcoders** (`transcoder` kind): FFmpeg converts each new file in a bucket folder, with presets MP4 480p/720p/1080p, WebM, HLS, MP3 and a thumbnail. Each run is a network-less container fed and emptied by the control plane. A file can also be converted by hand.
  - **Surfaces**:
    - API: `L3-002` §9 and `api/openapi.yaml`;
    - CLI: `queue`, `topic`, `search`, `transcoder`, `cdn`, `email` and `db --engine`;
    - OpenTofu: `enclave_queue`, `enclave_topic`, `enclave_search`, `enclave_transcoder`, `enclave_cdn`, `enclave_email`, plus `engine` on databases;
    - console: six sections with Messages, Deliveries, Runs and Connect tabs, an engine choice, purge and transcode actions, and the broker on the machine card.
  - **Metrics**: `enclave_messages_sent_total`, `enclave_deliveries_total`, `enclave_dead_letters_total`, `enclave_purges_total`; transcodes in `enclave_runs_total`. Migration `0011_data_messaging_kinds`.
  - **Tested**:
    - unit and integration tests on the fake engine, with an in-memory broker and mail;
    - the broker against an embedded NATS server, with the same conformance table as the in-memory broker;
    - the real-Docker suite;
    - a new built-binary e2e of the `L2-008` shop through OpenTofu;
    - provider acceptance; console Vitest (208) and Playwright (15).
  - **Found on real Docker and fixed**:
    - a restart moved every published port (Docker Desktop picks a new one unless the binding names it), so ports are now chosen when a container is created;
    - Mailpit refused PLAIN sign-in to a relay without TLS, so it now uses LOGIN;
    - FFmpeg needed `/out` to exist;
    - MongoDB 8 refuses Docker Desktop's kernel 7.0.12 (SERVER-121912), so 7.0 is the default and the failure says what to do.
  - **Found by the requirement tests and fixed**:
    - search and email services ignored their `network`;
    - firewalls didn't accept them as targets. `RULES.firewallKinds` and `RULES.placeableKinds` are now generated, replacing two hard-coded lists in the console;
    - `enclave get/list/delete` didn't know the six new kinds.
  - **Not yet walked by hand**: a relay through a real email provider, and a CDN with a public certificate.
- **v0.6 "Data and Messaging" specified before any code (2026-10-21, doc-first).**
  - **Product**: `L2-008` covers the whole roadmap row: MySQL, MongoDB and ClickHouse databases; queues (visibility timeout, retries, dead letters) and topics (fan-out to queues and signed webhooks); OpenSearch search services; transcoders that convert media dropped in a bucket; a CDN in front of apps and buckets; email services that catch messages or relay them through the user's provider. Decided with the owner: the whole row, NATS JetStream, OpenSearch, catch + relay email. Surface requirements: `L2-001` CON-37 – CON-44, `L2-002` CLI-29 – CLI-36, `L2-003` TF-27 – TF-33; console patterns `L2.5-002` §13. `L1-002` marks v0.6 specified.
  - **Decisions**: DAR-021 – DAR-026 and ADR-029 – ADR-034 (broker, database engines, OpenSearch, Mailpit, nginx CDN, FFmpeg transcoders). The broker was spiked on Docker Desktop 29.7.2: per-queue bcrypt users with subject permissions, work-queue retention, deduplication, redelivery, dead-letter advisories kept in a stream, and users reloaded with `SIGHUP` without dropping connections.
  - **Engineering**: contract `L3-002` §9 (kinds, data endpoints for messages and emails, purge and transcoder run actions, validation, dependencies), `L3-001` components, `L3-005` §8, `L3-006` §8, `L3-007` §11; tests `L5-001` §2d and `L5-002` §9.
- **v0.5 "VMs and Volumes" — built on every surface (2026-10-21, `L2-007`, ADR-025 – ADR-028).**
  - **VMs** (`vm` kind) run by QEMU on the host, with HVF on macOS and KVM on Linux.
    - Images: Ubuntu 24.04 and Debian 12 from a pinned catalog (checksums checked), any cloud image by URL, or a snapshot.
    - SSH keys, inline or from a secret, for the user `enclave` with sudo; an optional first-boot script, written into a NoCloud seed in pure Go (go-diskfs).
    - CPUs, memory, a root disk that grows live, data disks and published ports; `start`, `stop` and `restart`; the boot console as logs.
    - VMs survive server restarts (adopted by pidfile and QMP). A crash is repaired; a power-off inside the VM is recorded as stopped. Without QEMU, VMs wait with the command that fixes it, and `GET /machine` says so. Migration `0010_compute_kinds`.
  - **VMs in networks**: each VM has a link container in its network, which carries its private IP, its `<name>.vm.internal` name, its firewalls (`vm/<name>` as target and source) and `internet: false`. QEMU streams Ethernet frames to the link over a loopback port; `es-vmlink` moves them to a tap device, forwards DNS and repairs the checksums Docker Desktop leaves unfilled. Moving a VM between networks doesn't restart it.
  - **Volumes** (`volume` kind): `disk` volumes (qcow2, thin, grow live) attach to one VM at a time (`VOLUME_ATTACHED`). `filesystem` volumes (engine volumes) mount into apps and jobs with `volumes`, are shared by replicas and kept across deploys.
  - **Snapshots** (`snapshot` kind): full copies kept on the machine. Disks are copied live with QMP `drive-backup`; filesystems through the engine's archive API. New volumes and VMs can start from them, and either side can be deleted afterwards.
  - **Surfaces**:
    - API `L3-002` §8, `api/openapi.yaml`;
    - CLI `vm` (create, update, start, stop, restart, ssh, console), `volume`, `snapshot`, and `--volume` on apps and jobs;
    - OpenTofu `enclave_vm`, `enclave_volume`, `enclave_snapshot`, and `volumes` on apps and jobs;
    - console sections VMs, Volumes and Snapshots, with an SSH card, a boot console tab, power buttons, a restart confirmation, Take snapshot, Create volume and Launch VM, a volumes editor on apps and jobs, VM availability, and "Use from code".
  - **Metrics**: `enclave_vms`, `enclave_vm_starts_total`, `enclave_image_downloads_total`, `enclave_snapshots_total`, `enclave_snapshot_seconds`.
  - **Tested**:
    - unit and integration on the fake engine and the new fake hypervisor;
    - real Docker (volumes, link containers);
    - real QEMU (`make engine-qemu`);
    - built-binary e2e with OpenTofu, including a VM;
    - provider acceptance, console Vitest and Playwright;
    - a live walk-through on an Apple M4 (`L5-001` §2c).
  - **Found live and fixed**: a recreated link container got a new device address, which the VM kept for about three minutes; the link device now has a fixed address, and traffic returns in 10 s.
  - **Not built**: domains and load balancers in front of a VM (`L2-007` VMN-06, a Should).
  - **Not yet observed**: the new CI step that runs QEMU with KVM on Linux.
- **CI**: Engine E2E opens `/dev/kvm`, installs QEMU and runs `make engine-qemu`; `make lint` vets the `qemu`-tagged tests (`L4-002` §4).
- **CLI**: whole numbers in `get` output print as integers (sizes showed as `4.9152e+06`).
- **v0.5 "VMs and Volumes" specified before any code (2026-10-21, doc-first).**
  - **Product**: `L2-007` covers virtual machines (images, size, SSH keys, first-boot script, power, boot console, SSH from the machine), VMs in networks with private DNS and firewalls, volumes (disks for VMs; folders for apps and jobs, kept across deploys) and snapshots that new volumes and VMs start from. Decided with the owner: QEMU on both macOS and Linux; volumes for both VMs and apps. Surface requirements: `L2-001` CON-32 – CON-36, `L2-002` CLI-24 – CLI-28, `L2-003` TF-22 – TF-26; console patterns `L2.5-002` §12. `L1-002` marks v0.5 specified.
  - **Decisions**: DAR-017 – DAR-020 and ADR-025 – ADR-028, spiked on an Apple M4 (macOS 26.4, QEMU 11.1.2, Docker Desktop 29.7.2):
    - QEMU processes on the host with HVF or KVM, driven over QMP. Debian 12 arm64 booted in 25 – 27 s from a NoCloud seed written in pure Go (go-diskfs).
    - A link container per VM gives it a private IP, a `.internal` name, firewalls and `internet: false`. QEMU streams Ethernet frames to the container over a loopback port. The VM and containers reached each other by name at about 160 MB/s, and recovered within 1 s when the container was recreated. Firewall rules in a `forward` chain allowed one container and blocked another.
    - Two findings shaped the design. Link-local link addresses aren't forwarded, so the link uses `198.18.0.0/30`. Docker Desktop delivers unfilled TCP and UDP checksums, so the helper recomputes them.
    - Volumes are qcow2 files for disks and engine volumes for filesystems. Snapshots are full copies; a live `drive-backup` copied 1.13 GiB in 0.8 s without pausing the VM.
    - QEMU accepts one QMP client at a time, and macOS limits socket paths to 104 bytes. Both are handled in ADR-025.
  - **Specifications, marked planned**:
    - API contract `L3-002` §8 (`VOLUME_ATTACHED`, `GROW_ONLY`);
    - data model `L3-005` §7;
    - security `L3-006` §7;
    - reliability `L3-007` §10;
    - components `L3-001`;
    - walk-throughs and suites `L5-001` §2c and `L5-002` §8;
    - prerequisites `L4-001` (QEMU per platform, service-manager kill mode).
- **v0.4 "Networking" — built on every surface (2026-10-21, `L2-006`, ADR-020 – ADR-024).**
  - **Networks** (`network` kind): a private IPv4 range with named subnets, isolated from other networks, optionally without internet. Apps, databases, caches and image jobs take `network` and `subnet`; every resource answers to `<name>.<kind>.internal` (`privateDns`) and reports its `privateIp`. The edge, the probe helper and the object store join every network. Migration `0008_network_kinds`.
  - **Firewalls** (`firewall` kind): allow rules (sources: any, CIDRs, networks, resources) loaded as nftables into each target's network namespace by a one-off helper with `NET_ADMIN` only, before a new revision takes traffic (about 0.1 s measured). Several firewalls add up; egress can be denied; rules follow sources across redeploys and are restored after restarts. Published host ports stay reachable.
  - **Replicas and load balancers**: apps run 1–10 replicas; domains spread requests across them (Caddy dynamic upstreams). The `loadbalancer` kind runs HAProxy 3.2 (pinned) for HTTP or TCP with weights, algorithms, health checks and graceful reloads, and reports healthy replicas.
  - **DNS zones and records** (`zone`, `record` kinds) at **Cloudflare** and **Route 53** through a plug-in interface (our own clients; SigV4 checked against AWS's published signatures). Records can point at the machine and follow its public address, identical records are adopted, others are never overwritten, and changes made at the provider are put back.
  - **Certificates through DNS-01 and wildcard domains**: a domain with `zone` gets its certificate through ACME DNS-01 (lego v4.35.2 core) — no inbound port needed, `*.example.com` allowed. Keys are encrypted in the new `certificates` table (migration `0009_certificates`) and served by the edge as loaded certificates; renewal at a third of the lifetime left.
  - **Surfaces**: API `L3-002` §7 and `api/openapi.yaml`; CLI `network`, `firewall` (`fw`), `lb`, `zone`, `record`, `--network/--subnet/--replicas`, `db update`, `domain --zone`; OpenTofu `enclave_network`, `enclave_firewall`, `enclave_load_balancer`, `enclave_zone` (`dns_provider`), `enclave_record` (`record_name`), placement and `replicas` on existing resources, `zone` on `enclave_domain`; console sections Networks, Firewalls, Load balancers and DNS (each zone lists its records and adds new ones), network and replica fields, rules as sentences, and "Use from code".
  - **Metrics**: `enclave_firewall_apply_total`, `enclave_firewall_apply_seconds`, `enclave_lb_healthy_targets`, `enclave_dns_calls_total`, `enclave_acme_orders_total`.
  - **Tested**: unit, integration on the fake engine, real Docker (isolation, enforcement, HAProxy, edge spread, Pebble DNS-01), OpenTofu acceptance, built-binary e2e with OpenTofu on Docker, console Vitest and Playwright. Not yet run against live Cloudflare, Route 53 or Let's Encrypt.
- **v0.4 "Networking" specified before any code (2026-10-21, doc-first).**
  - **Product**: `L2-006` covers private networks with subnets and private DNS names, firewalls, app replicas and load balancers, DNS zones and records at Cloudflare and Route 53, and certificates through DNS (DNS-01) with wildcard domains. Surface requirements: `L2-001` CON-26 – CON-31, `L2-002` CLI-18 – CLI-23, `L2-003` TF-16 – TF-21, and `L2-004` §5. `L1-002` moves DNS-01 and wildcards into v0.4.
  - **Decisions**: DAR-012 – DAR-016 and ADR-020 – ADR-024, with spikes on Docker Desktop 29.7.2:
    - one bridge network per network, subnets as ranges inside it (static addresses outside the automatic range work, `.internal` aliases resolve);
    - firewall rules as nftables in each target's network namespace, applied by a one-off helper (a drop policy loaded this way blocks traffic);
    - one HAProxy 3.2 container per load balancer, finding replicas through Docker's DNS (two replicas found, balanced and reported `UP`);
    - our own Cloudflare and Route 53 clients behind one plug-in interface;
    - DNS-01 through lego's ACME core in the control plane, with certificates loaded into the edge.
  - **Specifications, marked planned**: API contract `L3-002` §7; data model `L3-005` §6; security `L3-006` §6; reliability `L3-007` §9; components `L3-001`; console patterns `L2.5-002` §11; walk-throughs and suites `L5-001` §2b and `L5-002` §7; prerequisites `L4-001`.
- **v0.3 phase 5 — builds from Git (2026-10-21, `L2-005` BLD-01 – BLD-05, ADR-019).**
  - **Apps can be built from a Git repository** (`source`) instead of an image: https or ssh, private repositories through a credentials secret (`{"token"}` or `{"privateKey","knownHosts"}`, never trust on first use), with any Dockerfile and context, plus build arguments.
  - **Builds run on the machine's own BuildKit**, with the context sent over the build session as the Docker CLI does. Nothing else is installed.
  - **Every build is recorded**: commit, result and the end of its log, for the last 10 builds; `logs --build` reads them.
  - **Builds only when something changed**: a redeploy resolves the ref again and skips the build when the commit and build settings are unchanged. Drift repair never deploys a new commit by itself.
  - **A failing build names the step and keeps the serving revision**; Retry builds again. Only the serving and previous images are kept, and deleting the app removes them.
  - **Jobs** that run with a source app use its built image.
  - **Spike gate passed** (ADR-019): BuildKit through the Go SDK on Docker Desktop 29.7 and Linux Docker Engine 29.9.
  - **Surfaces**:
    - API: `AppSpec.source`, outputs `builtCommit`, `builtImage` and `lastBuild`, and `GET …/logs?build=true`.
    - CLI: `enclave app create|update --git URL --ref REF [--dockerfile] [--context] [--git-credentials] [--build-arg]`, and `logs app NAME --build`.
    - OpenTofu: a `source` block on `enclave_app`, with `built_commit`.
    - Console: "Deploy from" an image or a Git repository, source facts, and a Build log tab.
  - **Schema**: migration `0007_builds`.
- **v0.3 phase 4 — backups and restore (2026-10-21, `L2-005` BAK-01 – BAK-09, ADR-018).**
  - **New `backup` kind** for a database (`pg_dump`, custom format) or a cache (Redis RDB).
    - Destinations: a EnclaveStack bucket, or any S3-compatible service (`https://` endpoint, credentials from a secret).
    - Runs on a cron schedule in any time zone (default 03:00 daily).
  - **Streamed**: a dump goes straight into a multipart upload, never into the control plane's memory or disk. The SHA-256 is computed on the way, and a failed upload leaves no object or multipart upload behind.
  - **Retention**:
    - keeps the newest `keep` (default 7), with an optional age limit, and never deletes the newest backup;
    - counts only this backup's own runs, so two backups of one source into the same place don't delete each other's;
    - never deletes a run a restore is waiting for;
    - a run whose backup was removed says so and can't be restored.
  - **Restore**:
    - **Into a new database or cache** (the default; the source is untouched).
    - **Over the source**: needs its name typed, and a safety backup is taken first. If that fails, nothing changes.
    - Every restore checks the object's SHA-256 before anything changes.
    - Redis restores go through a fresh AOF, so the data survives restarts.
    - A failed replace leaves the source as it was, and Retry brings it back.
  - **Failures**: three in a row put a backup in `failed`; Retry resumes it. Deleting a backup keeps its stored backups and says so. Its source, bucket and credentials secret can't be deleted while it uses them.
  - **Surfaces**:
    - API: the `restore` action, `Run.artifact`, outputs `lastSuccessAt` and `restoredFrom`, `RUN_NOT_RESTORABLE`.
    - CLI: `enclave backup create --source database/NAME|cache/NAME|update|run|runs|restore`.
    - OpenTofu: `enclave_backup` (`source = { database = … }`, `bucket` or an `s3` block; changing the source replaces it).
    - Console: a Backups section; a Backups tab on databases and caches with "Set up backups"; Back up now; Runs with size and details; a Restore drawer offering "Into a new …" first.
  - **Design system**: `Choice`, a radio option shown as a card; and the `History` and `ArchiveRestore` icons.
  - **Schema**: migration `0006_backup_kind` (table rebuild).
- **v0.3 phase 3 — scheduled jobs (2026-10-21, `L2-005` JOB-01 – JOB-08, ADR-017).**
  - **New `job` kind**: a command on a cron schedule (5 fields or `@hourly`/`@daily`/`@weekly`/`@monthly`) in any IANA time zone. It runs with an app's image, command, environment and secrets (its own entries win) or with its own image.
  - **Every run is kept**: trigger, status, exit code, duration and the last 64 KiB of output, for 30 days or the newest 100.
  - **Run behaviour**:
    - Timeouts stop a run.
    - Overlap is `forbid` (skip, or `409 RUN_IN_PROGRESS` for a manual run) or `allow`.
    - After downtime, one catch-up run starts and the missed ones are recorded as one skipped entry.
    - Runs survive control-plane restarts: they are adopted and started at most once per claim.
  - **Surfaces**:
    - API: the `run` action, `GET …/runs` and `GET …/runs/{id}` (output needs session or write access).
    - CLI: `enclave job create|update|run [--wait]|runs|logs`.
    - OpenTofu: `enclave_job` (with plan-time app/image validation).
    - Console: a Jobs section, a schedule described in words with a next-runs preview, Run now, and a Runs tab with an output drawer.
  - **Schema**: migration `0004_jobs` (table rebuild plus `runs`).
- **v0.3 phase 2 — domains with automatic HTTPS (2026-10-21, `L2-005` DOM-01 – DOM-09, ADR-015).**
  - **New `domain` kind**: a hostname is routed to an app through a Caddy edge proxy (pinned by digest) that the reconciler configures.
  - **Certificates**: Let's Encrypt (`auto`, HTTP-01) or this machine's own CA (`internal`, the default for `*.localhost`), with a downloadable root certificate. Plain HTTP (`off`) is also available. HTTP redirects to HTTPS by default.
  - **Zero-drop deploys behind a domain**: domain traffic goes to the app's stable alias with dial retries, so app deploys drop nothing. Measured: 0 failed of 16,192 HTTPS requests during a rolling deploy.
  - **Safe by default**: the edge binds 127.0.0.1 unless the server is started with `--edge-address 0.0.0.0` (`--edge-http-port` and `--edge-https-port` are also available). A public domain on a loopback edge stops with that instruction.
  - **Clear failures**:
    - a domain waiting for DNS names the record to create;
    - a port conflict is reported on every domain and on the machine;
    - edge drift is repaired;
    - certificate expiry is tracked.
  - **Machine settings**: `publicAddress` (never auto-detected) and `acmeEmail`.
  - **Rules**: hostnames are unique (`HOSTNAME_TAKEN`) and immutable. Apps can't be deleted, or lose the port a domain uses, while a domain routes to them.
  - **Surfaces**:
    - API: `PATCH /machine` and `GET /machine/ca`.
    - CLI: `enclave domain create|update|ca` and `enclave machine set`.
    - OpenTofu: `enclave_domain`, `enclave_machine_settings` and the `enclave_ca` data source.
    - Console: a Domains section, "Add domain" on apps, the DNS record to create, a root-certificate download with steps, and settings for all domains.
  - **Tests**: the ACME path runs against Pebble, so no public internet is needed.
  - **Schema**: migration `0003_domain_kind` rebuilds `resources` with foreign keys off and verified.
- **v0.3 phase 1 — zero-downtime deploys with health checks (2026-10-21, `L2-005` DEP-01 – DEP-06, ADR-016).**
  - **Revisions**: every app deploy is a numbered revision (`es-app-<name>-r<N>`). A new revision takes traffic only after its health check passes. A revision that fails is discarded with the probe result and its last log lines, while the previous revision keeps serving. Numbers never repeat.
  - **Health checks**: `http`, `tcp`, `command` or `none`, with interval, timeout, retries and start period. They run from a pinned busybox probe container on the internal network, so they work with any image and on macOS. The default is TCP on the app's port.
  - **Strategies**: `rolling` (default) or `recreate`. Published apps always recreate and keep their host port.
  - **Recovery**: interrupted deploys are discarded and restarted after a crash, and v0.2 app containers are adopted.
  - **Progress**: each health-check attempt is shown as the resource's message, and deploy events are recorded.
  - **Surfaces**:
    - API: `healthCheck`, `strategy`, and the outputs `servingRevision`, `latestRevision` and `lastDeploy`.
    - CLI: `--health`, `--health-interval`, `--health-timeout`, `--health-retries`, `--health-start-period` and `--strategy`.
    - OpenTofu: a `health_check` block, `strategy` and `serving_revision`.
    - Console: a Deploys section in the app form, plus strategy, health check, serving revision and last deploy shown on the app.
  - **Schema**: migration `0002_app_revisions`.
- **v0.3 "Run a Real Product" specified, ahead of any code (2026-10-20, doc-first).**
  - **Product**: `L2-005` covers domains with automatic HTTPS, zero-downtime deploys with health checks, scheduled jobs, backups with restore, and builds from Git. Surface requirements: `L2-001` CON-19 – CON-25, `L2-002` CLI-13 – CLI-17, `L2-003` TF-11 – TF-15, and `L2-004` §4.
  - **Decisions**: DAR-008 – DAR-011 and ADR-015 – ADR-019.
    - The edge proxy is a Caddy container configured by the reconciler.
    - Health checks run from a probe-helper container, and app revisions roll over.
    - A scheduler keeps run history.
    - Backups are logical dumps streamed to S3.
    - Builds use the engine build API, gated on a spike.
  - **Specifications, marked planned**:
    - API contract: `L3-002` §6;
    - data model: `L3-005` §5;
    - security: `L3-006` §5;
    - reliability: `L3-007` §8;
    - components: `L3-001`;
    - console patterns: `L2.5-002` §10;
    - test walk-throughs and suites: `L5-001` §2a and `L5-002` §6;
    - prerequisites: `L4-001`.
- `L1-002` Coolify study and service roadmap (2026-10-20): what Coolify's subsystems do and which ideas EnclaveStack adopts (no code or templates reused), and the phased path to common AWS/GCP services: v0.3 domains/HTTPS, zero-downtime deploys, backups, schedules, builds; v0.4 networking; v0.5 VMs; v0.6 data and messaging; v0.7 operations; v0.8 many machines.
- **EnclaveStack v0.2 — "our own AWS" (2026-10-20).** One control-plane API with three equal surfaces: web console, `enclave` CLI and the OpenTofu provider `enclavestack/enclave` (L1-001 v2, ADR-003).
  - Control plane (Go): apps, databases (PostgreSQL 16/17), caches (Redis 7), buckets (S3-compatible) and secrets; declarative spec/status with an asynchronous reconciler — retries with exponential backoff and jitter, permanent-failure detection, crash recovery, drift repair every 60 s, engine-outage queuing (ADR-004, ADR-012, L3-007).
  - Engine drivers: Docker (real containers, volumes, network, health checks, preserved ports, buckets on Chainguard MinIO pinned by digest — ADR-013) and an in-memory fake with fault injection (ADR-006).
  - Store: embedded SQLite (WAL) with migrations (ADR-005, L3-005). Secrets AES-256-GCM encrypted at rest.
  - Auth: one-time setup code, argon2id passwords, sessions with CSRF header, scoped and revocable API tokens, sign-in throttling, per-client rate limiting (ADR-007, L3-006).
  - API: L0-003 error envelope, idempotency keys, ETag/If-Match, cursor pagination, request IDs, structured redacted logs, Prometheus metrics, health/readiness probes (L3-002 v2, ADR-010, ADR-011); `api/openapi.yaml` kept equal to the router by a test.
  - CLI: `enclave server` plus `login`, `token`, `db`/`cache`/`bucket`/`app`/`secret` create/update/delete, `ls`, `get`, `logs`, `events`, `retry`, `--wait`, `-o json`, stable exit codes (L2-002, ADR-008).
  - OpenTofu provider: five resources, two data sources, waits, replacements, import by name, drift removal, sensitive values, timeouts (L2-003, ADR-009); `examples/opentofu`.
  - Console v0.2 on the real API: create/edit/delete every kind, API tokens page, audited secret reveal, retry, events, "Use from code" (CLI + OpenTofu), engine banner, background refresh; contract types generated from `pkg/api` (L2-001 v2, L2.5-002).
- Tests (L5-002): unit, store/API/reconciler integration on real SQLite + HTTP, auth & security suite, CLI suite, OpenTofu acceptance (real `tofu`), Docker driver suite (real Docker), built-binary e2e (Docker + OpenTofu + SIGKILL recovery + drift), Playwright console e2e (real Chrome + real server), k6 load test with thresholds, architecture import rules, generated-contract freshness, OpenAPI/route parity.
- Tooling: `Makefile`, `.github/workflows/go.yml` (Go Quality, Go Tests, Provider Acceptance, Console E2E, Engine E2E, Load Test), `tests/load/run.sh`.
- Docs: L1-001 v2; L2-001 v2, L2-002, L2-003, L2-004; L2.5-002; L3-001 v4, L3-002 v3, L3-003 (ADR-003 – ADR-013), L3-004 (DAR-001 – DAR-007), L3-005, L3-006, L3-007; L4-001 v4, L4-002; L5-001 v4, L5-002, L5-003.
- Web console v0.1 (`console/`, 2026-10-20): sign-in and first-run setup, resource sections with live counts, searchable lists (`/` to focus), resource detail with deploy stages and Overview / Logs / Environment tabs, Restart and Redeploy with Undo, light/dark themes, phone layout. Runs against an in-memory mock behind the `EnclaveApi` interface until the Go control plane exists (L2-001, L3-002, ADR-002).
- Docs: `L1-001` product brief, `L2-001` console PRD, `L2.5-001` visual language and tokens, `L3-002` console API contract, `L3-001` v2 (components, ADR-001 Go + TypeScript, ADR-002 API adapters), `L4-001` v2 console setup, `L5-001` v2 console test section.
- pnpm workspace root (`package.json`, `pnpm-workspace.yaml`) so CI's lint / type-check / test jobs run the console.
- Governance scaffold from soupler-governance-template v1.2.1 (2026-10-20): doc layers, Statutory Integrity gate, hooks, workflows, rulesets, agent instructions.

### Fixed
- **Tests**: `TestFirewallsResolveSourcesAndFollowRedeploys` failed about once in five runs with `-race`. A redeploy reports ready just before it re-syncs firewalls, and a container restart in that gap was repaired without the event the test waited for. The test now waits for that sync. Staticcheck SA4000 in two v0.5 tests is also fixed.
- **Console**: the database form names the engine in the version label ("MySQL version").
- **Found and fixed while building v0.4 (2026-10-21).** DNS record names now accept underscores (`_dmarc`, `_acme-challenge`); the probe helper is created before firewall rules are rendered, so health checks aren't blocked; an app's firewall is re-applied once its domain's edge starts; the zone form loads secrets; a load balancer's healthy-replica count is refreshed when a target's deploy finishes, after HAProxy has settled; the delete dialog names a load balancer in words. Rolling deploys behind a load balancer dropped 0.8 % of requests (a stopped replica's address doesn't answer, and HAProxy's 5 s connect timeout outlasted clients); a 1 s connect timeout with retries on another replica brought it to 0 of about 36,000 over nine deploys (`make load-lb`).
- **Damaged documents reconstructed (2026-10-21).** `L3-001` §3 – §5 (data ownership, runtime flows, ADR-001, ADR-002), `L2-001` CON-09 – CON-11, and the lost oldest history rows of `L2-001`, `L2-002`, `L2-003` and `L3-001` are rewritten from DAR-001, the code, the scaffold commit and references across the repository; every reconstruction is marked as such. The stale `internal/edge` path in `L3-001` now names the real renderer.
- **Damaged documents repaired in structure (2026-10-21).** `L2-001`, `L2-002`, `L2-003` and `L3-001` had their version-history rows run into the preceding table, and had lost text in an earlier edit: the "Version history" heading and its oldest rows everywhere, and in `L3-001` sections 3 onward (data ownership, runtime flows, ADR-001 – ADR-002). No intact copy exists (the files were never committed), so the headings are restored and the loss is recorded in each file's history; the lost text is not reconstructed.
- Builds of real repositories failed on Docker Desktop with "failed to read dockerfile: archive/tar: invalid tar header". The context was sent as a chunked request body, which Docker Desktop's API proxy truncates past one chunk (Linux Engine was fine). Contexts now go through the build session, as the Docker CLI sends them. Found in the live check against GitHub; the driver test now builds a 2 MiB context.
- Retry after a failed build fell back to the old image and reported Ready with nothing new deployed. Retry now builds again.
- A missing public repository was reported as "check the credentials secret" when no credentials were set. It now says the repository doesn't exist or is private and needs a credentials secret.
- A source app's `redeployed` event said "Image pulled again". It now says what was built, or that nothing changed.
- `enclave get` printed nested spec fields in Go's `map[…]` syntax (a backup's destination, an app's source). They are compact JSON now.
- Action routes ignored a request body that L3-002 §6.3 says they reject: a body sent to `restart`, `redeploy`, `reconcile` or `run` was silently accepted. These now answer `400 MALFORMED_REQUEST`; only `restore` takes a body. Found while writing the backup contract tests.
- The protected-routes auth test used a hand-kept list that had missed every route added since v0.2 (runs, machine settings, the CA). It now reads the routes from `server.go`, so a new route is covered the day it is added.
- Backup retention problems found in review and the live check, each fixed with a regression test confirmed to fail without the fix:
  - Retention deleted objects from any backup of the same source in the same bucket and prefix.
  - A safety backup before a replace could evict the very run being restored.
  - A replace that failed permanently left the source database failing on every Retry.
- Test runs left the `es-system-probe` container running. The Docker and e2e suites now remove it when they created it.
- Stored times sorted wrongly as text. RFC3339Nano drops trailing zeros, so "…40.1Z" came after "…40.100182Z" in SQLite, which affected ordering, `next_attempt_at`/`next_run_at` due checks (up to a second late) and cursors. Times are now written with a fixed nine fractional digits, and migration `0005_fixed_width_timestamps` rewrote existing rows. Found by the job tests.
- Domains with internal certificates re-entered provisioning on every drift pass, because Caddy's internal certificates live 12 hours and the overdue check used a fixed 7-day window. The check is now relative to each certificate's lifetime (less than a tenth left). Found in the live check; regression test `TestCertificateRefreshIsRelativeToTheCertificatesLifetime`.
- The store reported every constraint failure as a conflict: a CHECK violation (a control-plane bug) reached users as "name already taken". Only UNIQUE violations are conflicts now, and only FOREIGN KEY violations are "in use"; anything else is an internal error.
- The CLI's exit codes came from a hand-kept list of error codes, so new conflict codes exited 1 instead of 5. They now follow each code's HTTP status (CLI-06).
- Console: a deleted resource made the page refresh in a loop (unstable callback identity), flooding the API until rate-limited; delete now settles in ~1.5 s instead of ~8 s.
- Every CLI command computed a 64 MiB argon2id timing hash at start-up (89 MB peak for `enclave version`); it is now lazy (22 MB), and password operations return their working set to the OS.

### Changed
- **Docs: v0.3 recorded as built in every layer (2026-10-21).**
  - The roadmap (`L1-002`) now says v0.3 is built but not yet released, and names the `backup` kind as built.
  - The v0.3 PRD (`L2-005`) has a delivery-status table.
  - Shipped requirements are marked in the PRDs: console CON-19 – CON-25 and CLI-13 – CLI-14 (the rest were marked when they shipped).
  - ADR-017 is marked implemented for backups too.
  - `L3-002` §6 lists the phases in order.
  - The README separates v0.2 (released) from v0.3 (built, unreleased).
- **Console redesigned in the Tandem layout with EnclaveStack's blue palette, on a new design system package `@enclavestack/ui` (2026-10-20, ADR-014, L2.5-001 §5, L2.5-002 §9).**
  - **Shared package**: tokens, typography, components and application layout now live in `packages/ui`. The console keeps behaviour and copy only, with no stylesheets, inline styles, colour literals or hand-written class names, and `console/src/design-system.test.ts` enforces this.
  - **Layout**: sidebar on the page ground with icon-circle navigation and counts; rounded list column of avatar cards; detail panel with a wash header, large avatar, numbered stage pill and segmented dark-pill tabs; a side drawer for create and edit; split sign-in and setup pages.
  - **Type**: Plus Jakarta Sans in the console.
  - **Tests**: 21 design-system tests (component behaviour, keyboard tabs, focus, token parity).
  - **Renamed buttons**: "+ New app" is now "New app", and "+ Add variable" is now "Add variable" (the icon carries the plus).
- Console: no eyebrow labels (`L2.5-001` v2) — the resource subtitle no longer sits above the detail heading, the "Last deploy" label above the stage track is gone (the track keeps an accessible name), and on the sign-in page the machine name now leads its card with the host below it.
