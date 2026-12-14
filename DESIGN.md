# voidgrid-management: design write-up

Status: design in progress. Nothing built. No code is written until the open decisions below are settled.

## History

- **2026-11-17:** first version, one app that absorbed secrets, backup and stack.
- **2026-12-08, morning:** briefly a federated single pane of glass over standalone apps. Replaced the same day.
- **2026-12-08, current:** voidgrid-management is the platform, and everything else is a plugin. Everything below
  follows this direction.

## Context

The user runs a Docker homelab with several hosts. voidgrid-management is the one required install: one UI, one
login, and one host agent per host. These are its features, all delivered as plugins:

- **secrets**, which exists today as a standalone app.
- **backup**, which exists today as a standalone app.
- **stack**, which doesn't exist yet. It manages compose stacks and replaces Dockhand and a manual deploy
  workflow.

This is for the user only, not for anyone else.

## Decisions made

- **Management is required (2026-12-08).** Plugins don't run without it, and there is no standalone mode.
- **Everything is a plugin (2026-12-08).** secrets, backup and stack are all plugins of voidgrid-management.
- **Single track (2026-12-08).** A feature is built once, as a plugin, and shows up in management's UI. Plugins
  have no standalone UI of their own.
- **The core lives in voidgrid-management (2026-12-08).** There is no separate core module. The plugin SDK is part
  of management:
  - **The plugin contract and its types.**
  - **Auth:** OIDC, sessions and machine tokens. Start from the existing secrets app's auth package, a superset of
    the backup app's.
  - **Common services:** audit, httpsec and version.
  - **The terminal theme:** `terminal.css` and the `layout.html` shell, `#33ff66` on black, in monospace.
  - **Agent enrollment and PKI.**
- **One core agent per host, plus one agent container per plugin (2026-12-14, replaces 2026-12-08).**
  - The core agent handles enrollment, PKI and the core gRPC service (Ping, RenewCertificate, Logs). A plugin's
    agent side runs in its own container, delivered by stack (A1, A8). The agent doesn't ship plugins.
  - Base: the backup app's enrollment, PKI and registry layers. Enrollment uses a pinned enrollment code, the
    private CA renews certificates, and the server dials the agent over mutual TLS.
  - Each plugin's agent container has its own gRPC service.
- **Monorepo (2026-12-08).** Plugins live in voidgrid-management as `plugins/secrets`, `plugins/backup` and
  `plugins/stack`. The SDK and every plugin change together in one commit. Each plugin can still be built as its
  own image, and a plugin can be split into its own repo later, once the contract settles.
- **Existing installs are left alone (2026-12-08).** The running standalone secrets and backup installs stay
  exactly as they are, because they work. Nothing in this project changes them: no new versions, no config edits,
  no restarts, no writes to their data.
- **Moving over imports everything (2026-12-08).** When the user moves to management, each plugin MUST import the
  current install's configuration and data. Nothing is set up again by hand. See "Import of existing installs".
- **One-click plugin install (2026-12-08).** The user installs a plugin from management's UI in one click. The
  mechanism is decided in A1.
- **Kept from earlier versions:**
  - Nothing runs outside a container (no systemd service).
  - Go 1.27, plus a standard pre-commit setup: gitleaks, a lint script that runs golangci-lint v2.15.0 in Docker,
    and the shared markdownlint.
  - MCP comes last, and only if it proves worth it.

## What a plugin provides (draft)

- **Manifest:** name, version, the management API version it targets, the hosts it needs an agent part on,
  permissions (Docker socket, paths), and migrations.
- **Server side:** routes and pages mounted inside management's UI, its own tables or database, and background
  jobs.
- **Agent side:** a gRPC service that runs on host agents, where needed (backup and stack yes, secrets probably
  only for its `run`/sidecar injection).
- **Management gives every plugin:** the signed-in user, audit, the theme and layout, settings storage, agent
  access, and log/event streaming (SSE).

## What each existing app needs

- **The secrets app:**
  - Already has a huma `/api/v1` with OpenAPI, sessions, tokens, groups, audit, and the `run`/`agent` injection
    modes.
  - Becomes a plugin: its auth and theme move into management's core, and its pages move into management's UI.
  - Machine tokens for consumers (`run`, sidecar) still work.
- **The backup app:**
  - Already has the server/agent split with mTLS enrollment, about 25 Kopia RPCs, and an HTML UI with six
    read-only JSON routes.
  - Becomes a plugin: its enrollment and PKI become management's agent core, and its Kopia RPCs become the backup
    plugin's agent service.
- **Stack:** greenfield, written as a plugin from the start.

## Import of existing installs

Facts below are from the existing apps' code. The schema versions are checked at import time.

### Rules for every import

- **Source is never written.**
  - The importer never opens a live install's files for writing and never talks to its API in a way that
    changes state.
  - It never stops, restarts or reconfigures the old containers.
  - It reads through read-only mounts (I1).
- **Repeatable rehearsal.** An import can run any number of times while the old install keeps running, into a
  throwaway or fresh plugin, to check the result. Re-running replaces the earlier import.
- **Imported but dormant until cutover.**
  - Two servers must never drive the same agents or Kopia repositories at once: double backups, and
    maintenance racing on one repo.
  - Imported backup jobs, schedules and maintenance stay paused, and imported agents are not contacted, until the
    user cuts over (I5).
- **Known schema versions only.** The importer reads `schema_migrations` and refuses a version it wasn't built
  for, rather than guessing. Both apps run pre-release builds, so the version must be checked at import time, not
  assumed.
- **Every imported row is checked.** Each import ends with a report: counts per table, and whether each secret
  decrypts and each repository connects (read-only). Fixture tests cover both apps' schemas.

### Secrets import

What is imported:

- **Every table:**
  - secrets, machine tokens and grants
  - groups and members
  - the audit log
  - the account: users, OIDC settings and recovery codes
  - Sessions and in-progress resets are dropped.
- **The root key.** Without it nothing decrypts.
  - Secret values are bound to their secret `id` through the encryption's associated data. The import either keeps
    every `id` or decrypts and re-encrypts each value (I3).
  - TOTP seeds and the OIDC client secret are encrypted with the root key directly.
- **Machine tokens keep working.** They are stored as unsalted SHA-256, so the plugin verifies the same hashes and
  no consumer gets a new token.

Containers that fetch secrets at start must keep working. The plugin must serve the same `/api/v1/env` contract and
publish a compatible client binary. Otherwise each consumer's URL and mount change at cutover (I4, I7).

The secrets account and OIDC settings have to be merged with management's own login (I6).

### Backup import

What is imported:

- **Every catalog table:**
  - agents and repositories
  - jobs, runs and snapshots
  - repository-to-agent links
  - maintenance runs
  - settings: notifications, OIDC, recovery codes, schedules and per-repo state
  - Pending registrations, the setup token and sign-out markers are dropped.
- **Agent ids and repository ids are kept.** Kopia records snapshots under host = agent id and a fixed user, and
  Kopia config folders are named after the repository id and a fingerprint. Changing either id loses snapshot
  history.
- **The PKI** (CA certificate and key), so enrolled agents don't re-enroll. The server certificate can be reissued
  from the same CA.
- **Credentials are encrypted on the way in.** Kopia passwords, S3/SFTP credentials and the OIDC client secret are
  plaintext in the catalog today; the plugin stores them encrypted with management's key.
- **Env-only and mount config:** cache sizes and dirs, the poll interval, the restore path and the SFTP key path,
  read from the old compose file, which the container labels point to.
- **Not imported:** the session key (users sign in again) and the Kopia caches (rebuilt; copying them is optional).

The agent changes too, from the old backup agent to management's host agent:

- **Without re-enrollment:** the new agent must take over the old agent's identity (its key, certificate and CA
  certificate from its data dir) and its mounts.
- **This is per host:** every host in the catalog's agents table.

### Open decisions: import

- I1. Decided (2026-12-08): **read the existing stacks read-only.** The importer reads the old installs' data dirs
  and compose files through read-only mounts. No export command is added to either old app.
  - To test before relying on it: opening a WAL-mode SQLite database read-only while its server is running and
    writing. The check is that the reader sees a consistent snapshot and fails cleanly, rather than reading torn
    pages, when it can't use the `-shm`. If that doesn't hold, the importer takes a consistent in-memory copy
    first (SQLite backup API from the read-only handle).
- I2. Decided (2026-12-08): **a first-run import, repeatable for testing.**
  - On first run, management looks for the old installs: running containers of the two old apps, with the paths
    taken from their compose labels.
  - It checks that each is a supported version: the image version and the `schema_migrations` version.
  - It then shows an import function for each one found.
  - The import is one-time in production. During testing it must run many times, so there is a way to reset a
    plugin and import again.
- I3. Decided (2026-12-08): **keep the old secret ids and ciphertext.**
  - The importer copies the rows as they are, plus `sqlite_sequence`, so new ids continue after the old ones. It
    never decrypts a value to import it, only to verify it.
  - The plugin keeps INTEGER AUTOINCREMENT ids and the same associated data. Changing either needs a migration
    that re-wraps the data keys.
  - The old root key is stored encrypted under management's key. A later rotation re-wraps the data keys only; the
    values themselves never change (`key_version`).
- On hold (2026-12-14): **I4, I7 and the secrets part of I5 wait until secrets is converted.** The user will work on
  them then. They are I4, how the consumers of the secrets API switch over at cutover, and I7, how the consumer
  client binary changes. Proposals discussed so far: the plugin takes over the old service's network name only
  after the old container is stopped, and publishes the client binary where the consumers fetch it. Rollback stops
  the plugin and starts the old container, and discards what was written after the switch. None of this is
  approved.
- I5. Decided (2026-12-08): **cutover is one plugin at a time.** Still to define for each plugin:
  - the switch itself (stop the old install, final import, un-pause the plugin)
  - the rollback: stop the plugin and start the old install again, which was never changed
  - On hold (2026-12-14): the switch and rollback steps for each plugin are defined when that service is moved to
    a plugin, not before. Backup's come at step 4 of A6, secrets' at step 6.
- I6. Decided (2026-12-08): **management gets its own new OIDC client.**
  - The old installs' OIDC clients are never touched.
  - Their accounts, OIDC settings and recovery codes are not imported; only data is.
  - Imported audit entries are matched to the user by OIDC subject or email.
  - Management has its own recovery codes (A7).

## Stack plugin

Stack material carried over from the 2026-11-17 doc and an earlier stack design.

- Terminal feel, through management's theme.
- Manage existing compose stacks in place without changing anything: point it at the right directories. Think
  Dockhand, but for existing stacks and focused on compose. No swarm or K8s.
- Any compose file on any path can be managed; there is no required stacks directory.
- **Stack discovery:** running compose containers carry labels (`com.docker.compose.project`, `.working_dir`,
  `.config_files`, `.environment_file`) holding the correct host paths.
  - Adopting a stack means reading those labels.
  - Stopped containers keep their labels, so Sablier-idled stacks show up.
  - A stack that is fully `down` is registered by path.
- **Compose control** runs through the stack plugin's agent side:
  - `docker compose` on the CLI for up, down, pull, restart and logs.
  - The Docker API for inspect, events and stats.
  - `docker compose config` is the only compose parser.
  - Compose paths are bind-mounted into the agent container at identical host paths.
- Update checks. Updates run `docker compose pull` then `docker compose up -d`, after a diff and your confirmation (S4).
- Self update of management and the agent (open decision S3).
- Compose file management, with an automatic backup before every edit.
- Linting for YAML, compose and `.env`.
- **IPAM:** the plugin writes literal `ipv4_address` pins into compose files, so the files stay self-contained. The
  network map comes from the same data. Existing networks and the per-network setting are S5.
- **Rules** live in a profile, with the user's own rules as the default, not hardcoded: Traefik, an auth
  provider and Sablier specifics are rules in the profile.
  - Starting point: the user's existing lint script's rules: static IP, no `ports:`, no named volumes,
    `user: 1000:1000`, `.yaml` only, `cap_drop`.
  - Rule source is open decision S6.
- **Deploy page:**
  1. Paste a repo URL, then pick a host and a target path.
  2. The plugin clones the repo, runs `docker compose config`, then the rules engine.
  3. The gate questions become dropdowns: network, auth pattern, auth role (queried live from Traefik),
     Sablier, and the secrets mapping.
  4. A diff is shown.
  5. An explicit Deploy button. No LLM required.
- **Secrets:** uses the secrets plugin through management. How plugins call each other is open decision A4.
- Volume pruning with a quick "Prune unused volumes" button; image management like Dockhand.
- Git or GitHub as backup for stack files, with gitleaks built in (open decision S1).
- Stack audit.
- Reverse proxy automation: Traefik only for now, with a Sablier option. Traefik middlewares such as f2b and
  crowdsec are queried from Traefik.
- **Security scans:** wrap both Trivy and Grype in the agent side; don't write a scanner.

## Dockhand parity

Added 2026-12-14. The user wants every Dockhand feature in the stack plugin, so Dockhand can be retired. The list
is from [Dockhand's README](https://github.com/Finsys/dockhand), which is the only source read. Dockhand is
licensed under the BSL 1.1, so features are copied as ideas and no code is.

Already in the design:

- Compose stacks, with an editor and a diff (S2).
- Deploy from a Git repo, as the deploy page, and Git history of stack files (S1).
- Multiple hosts, through the core agent and the per-plugin agent containers (A8).
- Image management and volume pruning.
- The activity log, as management's audit.
- Sign-in, as management's login. Dockhand's Restic backups are the backup plugin's job, not stack's.

Decided with the parity list (2026-12-14):

- **Vulnerability scans wrap both Trivy and Grype**, in the agent side. Stack doesn't write a scanner.
- **Newer version tags:** a check for newer tags of an image (for example `1.4` to `1.5`), not only a new digest
  behind the same tag. The update flow and its diff still apply (S4).

New to the design, to be designed:

- **Containers:** start, stop, restart, and live status, CPU, memory and ports.
- **Logs:** real-time streaming, over the SSE log stream management already gives plugins.
- **Shell:** an interactive terminal into any container.
- **Compose and `.env` editor:** in the browser, with lint as you type (S9). There is no file browser.
- **Images:** tags, sizes, available updates, layers and cleanup of unused images.
- **Volumes:** list and prune. There is no volume file browser.
- **Networks:** list, plus a graph of how services connect across stacks (the IPAM map is its data, S5).
- **Stack graph editor:** a visual editor for services, networks and secrets.
- **New stack:** deploy from a pasted compose file, through the rules (S7).
- **Schedules:** cron-style automation for prune, updates and cleanup (S8).

Open decisions:

- S7. Decided (2026-12-14): **no separate templates feature.** The templates in Dockhand are Portainer templates,
  and the user wouldn't deploy from one.
  - **"New stack" instead:** the user pastes or posts a compose file (for example a `docker-compose.yaml.example`
    from a project) and deploys from it. It uses the same pipeline as the deploy page: `docker compose config`, the
    rules engine, the gate questions, a diff, and an explicit Deploy button.
  - A pasted file that doesn't match the rules is imported through them: findings are shown, and the user fixes
    them or exempts them with a reason before deploying.
  - **Portainer templates are part of New stack (2026-12-14).** They are another source, next to pasting a compose
    file, and go through the same import and rules.
    - A template list is JSON, loaded from a URL or a file. Each entry has a type: 1 is a single container, 2 is a
      Swarm stack, 3 is a compose stack. Format: <https://docs.portainer.io/advanced/app-templates/format>.
    - A type 1 template is converted to one compose service. A type 3 template points at a compose file and is
      fetched like a repo. Type 2 is skipped, because stack has no Swarm support.
    - Matching the rules is the real work. Named volumes are converted to bind mounts (the gate question asks for
      the host path), published ports are dropped (the Traefik and auth gate questions replace them), and the rest
      of the rules apply as usual. A template's env variables with defaults or select lists become form fields.
    - Not yet checked: real template lists, their licenses, and the stack-specific fields of the format.
- S8. Decided (2026-12-14): **schedules, by risk.**
  - **Runs unattended:** update checks (new digests and newer tags), vulnerability scans with Trivy and Grype, lint
    and drift checks, pruning unused images and the build cache, and the optional push of stack history (S1).
  - **Needs the per-stack opt-in from S4:** applying updates. An opted-in stack updates on its schedule only with no
    drift, no unset-variable warning and no new permission. The service must pass its health check afterward, or
    it rolls back to the previous digest. Ingress goes last.
  - **Never scheduled:** pruning volumes. It deletes data and can't be undone, so it is a manual button that lists
    what goes.
  - **Results:** a scheduled check that finds something applies nothing. It creates a pending item with the diff,
    waiting for approval. Every run writes an audit entry through management. Image pruning keeps the previous
    version of an updated image for a number of days, so a rollback always has its image.
  - **How it runs:** cron entries in 24-hour time in the user's timezone, stored in stack's data with the same history
    and rollback as stack files (S1). One operation per stack at a time: a schedule that finds the stack busy skips
    that run and logs it. A missed run is logged and not replayed.
  - **Notifications and approvals through Discord (2026-12-14).** Like an existing Discord bot of the user's: one message
    per item with buttons, an interactions endpoint, and an admin channel for buttons that change things. This is
    a management-level feature that every plugin can use, so it is designed there, not in stack.
    - Decided: a pending update posts to the admin channel with Approve and Skip, and only a
      Discord user linked to a management admin can press them. A pending item with a flagged permission change
      (A1b) can only be approved in the UI, never from Discord.
    - That bot's endpoint needs its own Traefik router without `f2b`, since Discord sends bad signatures on
      purpose. The same would apply here.
- S9. Decided (2026-12-14): **a scoped shell, no file browser, and an in-browser editor with lint.**
  - **Shell:** the stack agent runs `docker exec` with a terminal through the Docker API, streamed over a websocket
    through management's API (A10). It crosses the core agent, so the A8 check on long streams covers it.
  - **Scopes:** `exec` is a scope of its own, not part of a plugin's read or write scope, so an AI token never gets
    it unless the user grants it explicitly.
  - **Audit:** each session writes an audit entry with who, which container, and start and end. What was typed is
    not recorded.
  - **Excluded by default:** the secrets container and the agent containers, because they hold the root key and
    the Docker socket. A plugin's manifest can flag its containers as no-exec. There is no override in the UI.
  - **No file browser** for containers or volumes (the user, 2026-12-14). The user doesn't need it.
  - **Compose and `.env` editor, with lint as you type, like a markdown editor's validator** (markers in the
    editor and a Problems panel that jumps to the line). Every lint layer shows in it, including the rules (S6):
    `docker compose config`, the CEL rules, exemptions, and the later source-level rules. Edits go through the
    stack's history (S1) and the diff and confirmation (S2).
    - Such an editor uses CodeMirror 6 with `@codemirror/lint` and runs its linter in the browser.
    - **A Lint button (the user's proposal, 2026-12-14), not lint on a typing pause.** The browser can't run
      `docker compose config`, so as you type only checks that need no server run in the browser (YAML and `.env`
      syntax). The Lint button sends the buffer to stack's API and runs the full lint in a one-shot runner
      container. Save and apply always lint first, because the rules gate every apply (S2).
    - This removes the typing-pause timing and any warm runner container to clean up. Rule findings appear when
      the user clicks or saves, not live. The prototype measured about 0.4 s for 30 services in a runner
      container, so a button click feels instant.
    - Findings point to a key path, which stack maps back to a line in the buffer (S6).
- S10. Decided (2026-12-14): **stack only sees containers that belong to stacks in the defined stacks directories.**
  - Anything else on a host is not shown at all, not even read-only. For example, containers that other software
    starts through the Docker API have no compose labels, so they are out of scope and the user doesn't need to
    see them here.
  - The user runs everything else as compose, so there is no need for plain containers.
  - **Defined stacks directories:** a setting per host, with one or more directories. A container is in scope when
    its `com.docker.compose.working_dir` label is under one of them. A stack that is fully `down` is registered by
    path inside a defined directory. This narrows S2's "any path": stack can still run compose from any path, but
    it only adopts stacks inside a defined directory.
  - **Consequence for pruning, decided:** Docker's prune removes anything unused on the
    host, which can include volumes and images that things outside the stacks created, such as containers
    started by other software. Stack prunes only objects attributable to defined stacks:
    volumes and networks by their compose project label, and images only when a defined stack references them
    (older versions included). It never runs a host-wide "prune all unused".

## Stack view

Started 2026-12-14. The stack view is the stack plugin's UI inside management's terminal-style layout.

Decided:

- **Home is the stacks list, listed by host** (the user, 2026-12-14). One group per host, with that host's stacks in
  it. Each host group is collapsible.
- **Collapsed hosts still show their stacks with issues** (the user, 2026-12-14): a partially collapsed view, so a
  collapsed host can't hide a problem. Healthy stacks are hidden behind a line such as "12 more stacks, healthy".
- **Exemptions show in the stack view** (S6): which stacks and services have them, and for which rules.

- **Sablier-managed stacks show an icon** (the user, 2026-12-14). Stack reads it from the container labels
  `sablier.enable=true` and `sablier.group=<name>`, which it already has from adoption (S2).
  - The icon is on the stack row and on each service in the stack detail, with the group name on hover.
  - **Some stacks are mixed:** only part of a stack's services may be Sablier-managed. The stack row shows the
    icon as partial, and the detail shows which services.
  - **Idle is derived from it:** a container with `sablier.enable=true` that is stopped or `created` is idle,
    not unhealthy. That is how the issue rule below tells idle from a real problem.

- **What counts as an issue** in the partially collapsed view (approved as written for now, 2026-12-14):
  a stack that is partly running or unhealthy (idle stopped by Sablier is not an issue), drift, lint errors (not
  warnings), a failed update or rollback, a failed scheduled run, and a critical vulnerability. Pending updates
  are not issues, since they show in the pending banner. A stack with only exemptions is not an issue either.

- **Stack detail tabs** (approved 2026-12-14):
  - **Overview:** a table of the stack's services with state, health, image tag, CPU, memory, uptime, the Sablier
    icon and the network address. Published ports aren't shown, since the rules forbid `ports:`. Where a Traefik
    router label exists, it shows the URL. Stack buttons: Start, Stop, Restart and Update (the diff first, S4).
    Service buttons: Restart only. Nothing recreates from this tab (S2).
  - **Compose:** the editor with two files, the compose file and `.env`, plus a file picker when the stack has
    overrides. It has the Lint button and the Problems panel, and each finding has an Exempt button that asks for a
    reason. The flow is edit, Lint, a diff that lists which services will recreate, then Apply with confirmation.
    Apply makes a history commit.
  - **Logs and Shell:** side by side. Logs: one service or all, follow, and search. Shell: pick a container and open
    a terminal. Excluded containers are disabled and show why (S9).
  - **Images:** one row per service with the current tag and digest, any newer tag, and the last scan. Trivy and
    Grype results sit next to each other, counted by severity. Buttons: Scan and Update (the diff first).
  - **History:** the stack's git history with diffs and rollback, which goes through the diff and confirmation
    (S1, S2). Below it, the stack's operations log: updates, scheduled runs, shell sessions and exemption changes.
  - **Exemptions:** a table of rule, scope, reason and date, where an exemption can be removed. Adding one happens
    from the Problems panel, so it always has a finding behind it.
  - **Settings:** the ingress flag, the unattended-update opt-in and the schedule (S4, S8), IPAM on or off for each
    of the stack's networks (S5), and the optional GitHub push for the stack's history (S1).

- **List columns** (approved 2026-12-14), on each stack row inside its host group:
  - **Name:** the stack name, with the Sablier icon (full or partial) and the ingress marker beside it.
  - **State:** running, partly running, down or idle, with a count such as 3/4 running. Idle is shown apart from
    unhealthy.
  - **Updates:** a badge for a pending update, or a newer tag such as `1.4 → 1.5`. Empty when there is nothing. It
    opens the diff.
  - **Issues:** small chips, shown only when present: drift, lint errors as a count (warnings in a lighter style),
    a failed update, rollback or scheduled run, and critical vulnerabilities as a count. Each chip opens the tab
    that explains it (Compose, History or Images). These chips are exactly the issue list above, so a collapsed
    host shows a stack because of them.
  - **Exemptions:** a count, muted, since an exemption isn't an issue. It opens the Exemptions tab.
  - **Last change:** when the stack was last applied or updated, in 24-hour time.
  - A stack with no issues, no update and no exemptions shows only its name, state and last change.

Also approved as written (2026-12-14), to be changed later if needed:

- **Pending banner:** above the list, pending items that wait for approval, with their update diffs.
- **Host-level pages:** Networks (graph and per-network IPAM), Volumes and Images with the scoped prune, Schedules,
  and New stack.

## Prototype results

Run 2026-12-14 on a workstation with Docker 29.10.2 and Compose v5.8.1, using throwaway compose projects. The
prototype code lives outside this repo.

- **Resolved config (S6): pass.** `docker compose config --format json` gives volumes in long form with a `type`
  and an absolute source, and published ports in long form. The `version` field is absent and `name` is always
  filled in, so the `version` and project-name rules need the file text.
- **Drift check (S2): pass.** `docker compose config --hash` matches the `config-hash` label on a running container.
  A variable exported in the shell overrides `.env` and changes the hash. An unset variable only prints a warning on
  stderr and exits 0, so stack must read stderr, not rely on the exit code.
- **Runner container (S2): pass.** With the stack directory mounted at its host path, the runner's hashes match the
  host's. `up -d --no-deps` recreated only the changed service and left the other container's id unchanged.
- **Self-update helper (S3): pass, with two fixes.**
  - A good update: the helper, started from inside the old stack, outlived it, finished and removed itself.
  - A bad version that never becomes healthy: the helper restored the compose file and brought the old version
    back.
  - A helper killed midway: the compose file stayed edited and the old container kept running. The drift check
    showed the mismatch and the backup was intact. This led to the two additions in S3.
  - The helper runs as root and left root-owned files. Copying owner and mode fixed it.
- **Ingress last (S2): pass.** A batch updated two services and then the ingress service, started from inside that
  ingress container. It finished in order.
- **Lint time: pass.** About 0.08 s for `config` on the host and 0.4 s in a runner container for 30 services. Five
  CEL rules took 0.4 ms for 150 evaluations, and flagged a named volume, published ports and a missing `user`
  correctly.
- **compose-lint 1.11.1 (MIT):** found security issues in a tiny file, reports line numbers, and has JSON and SARIF
  output. Added to the lint baseline (S6).
- **Not tested yet:** long Kopia streams through the core agent over unix sockets (A8), which belongs with the agent
  prototype.

## Crash alerts (requirement)

Added 2026-12-14. A crashed container must raise an alert, because nothing else will tell the user once stack owns
restarts or boot, and a stack that is down is easy to miss.

- **Alert on:** a container that exits non-zero, is OOM-killed, stays unhealthy for a set time, or loops on
  restarts.
- **Do not alert on:** a container the user stopped on purpose, or one Sablier stopped. Stack already tells idle from
  a real problem.
- **One detector:** the same conditions as the issue list in the stack view, so the detector drives both the list
  and the alerts.
- **Channels:** Discord and email, the channels the backup app already supports. Management offers them to every
  plugin. This is separate from S8's Discord approvals, which use the interactions endpoint with buttons.
- **Open:** who alerts when management or stack is down, since a dead component can't report itself. A candidate is
  the core agent on each host, with its own copy of the channel settings. Not decided.
- **Not decided here:** what owns startup after a reboot. That is a separate discussion.

## Parked ideas

Thoughts kept for later. None of these is decided.

- **Deliver secrets without the client binary (2026-12-14).** If stack starts the containers, it could fetch secrets
  from the secrets API and run `docker compose up` with them in the process environment, using compose's top-level
  `secrets:` with an `environment:` source. Compose mounts each one as a file in the container.
  - Tested in a throwaway project: the file in the container held the right value, the secret did not appear in the
    container's environment in `docker inspect`, and the config hash was the same for different values, so no drift
    and no recreate on a change. A plain `environment:` variable does show in `docker inspect` and changes the hash.
  - Trade-offs: the app must read a file (many images support a `_FILE` variable; otherwise a wrapper), a changed
    value is picked up only when the container is recreated, and a container started outside stack gets no secrets.
  - It would replace the client binary and its mount, and fits stack owning startup order after a reboot.

## Open decisions: architecture

- A1. Decided (2026-12-14): **install always goes through the stack plugin, by its API.**
  - Management asks the stack plugin to install a plugin. Stack adds the service to the compose file, then starts
    only that service (`docker compose up -d --no-deps <service>`). The rest of the stack is never restarted.
  - Management itself needs no Docker socket for this.
  - The stack plugin has to exist first, so it ships with the base install (bootstrap, ties to S3).
  - Sub-questions, open (2026-12-14):
    - A1a. Decided (2026-12-14): **the plugin's image carries its own manifest**, including its compose service
      lines (image, networks, mounts, env). Stack pulls the image, reads the manifest, and shows the service lines
      in a diff before adding them. There is no catalog in management.
    - A1b. Decided (2026-12-14): **images only from `ghcr.io/voidgrid/`, started by an approved digest.**
      - Stack records the digest when you approve an install, and starts the plugin by that digest, not by the
        `:beta` tag. Cosign signing is left out for now.
      - Update flow: stack checks what the tag points to now, and a new digest is pulled and its manifest read. You
        see a diff (old and new digest, version, any change to the service lines) and approve it. Stack records
        the new digest and runs `up -d --no-deps <service>`, so only that plugin recreates. Rollback is the
        previous digest, which stack keeps.
      - A new permission in the manifest (a mount, the Docker socket) is its own highlighted line in the diff.
      - Unattended updates are off by default. A per-plugin opt-in is possible only while its manifest
        permissions are unchanged (S4).
      - **Stack** does the work and enforces the rules: digest checks, pull, manifest read, diff, compose edit,
        `up`, the `ghcr.io/voidgrid/` restriction, and the approved and previous digests. It does not trust
        management to enforce them.
      - **Management** shows the diff, authenticates the user, writes the audit entry and passes the approval to
        stack's API. An AI token can read pending updates but can't approve them unless scoped to.
    - A1c. Decided (2026-12-14): **a plugin update is shown in a diff and approved by you** (see A1b). Only that
      plugin's service recreates. Unattended updates are off by default, with a per-plugin opt-in only while the
      manifest permissions are unchanged. Same rule as S4.
    - A1d. Decided (2026-12-14): **a plugin's agent side is its own container on each host that needs it.** It is
      delivered by the same install flow as the server side (A1a, A1b), by stack on that host. See A8.
    - A1e. Decided (2026-12-14): **bootstrap is one `docker-compose.yaml` and a documented first `up -d`** that
      brings up management, stack and secrets. After that, stack manages the file, including its own service and
      management's. Stack updates itself as in S3.
- A2. Decided (2026-12-14): **out of process, in one docker-compose.**
  - Each plugin runs as its own container, talking to management over an internal API (gRPC or HTTP). Go's `plugin`
    package is not an option.
  - Management and every plugin are services in a single docker-compose, and the stack plugin manages that compose
    for deployment.
  - **Secrets always stays up, and so does its API.** A crash or restart of management or any other plugin must
    not take secrets down. This ties to A7.
  - A1 and A8 follow from this and are decided. Still to settle: the wire protocol between management and a plugin
    (see A10). Stack managing the compose that contains itself is a bootstrap case; it ties to S3.
- A3. Decided: monorepo (see "Decisions made").
- A4. Decided (2026-12-14): **plugin-to-plugin calls go through management, and the manifest declares what a plugin
  may call.**
  - A plugin's manifest lists its dependencies (for example secrets, read only; stack, list stacks) and the API
    version it needs of each.
  - A plugin calls another through management's aggregated API (`/api/v1/<plugin>/...`) with its own scoped service
    token, the same API a person or an AI uses. Management checks the call against the manifest, writes an audit
    entry, and proxies it.
  - The install diff shows the dependencies the plugin will be allowed to call. A missing dependency blocks the
    install and offers to install it too, and an incompatible dependency version is caught before it breaks the
    caller.
  - Cost: cross-plugin calls fail while management is down. Consumers fetching secrets at boot are not
    plugin-to-plugin calls and still call secrets directly (A2).
- A5. Decided: existing installs are left alone, and moving over imports everything. The import's own
  decisions are I1–I7.
- A6. Decided (2026-12-14): **build order, secrets last.** Nothing can be a plugin before the contract exists, and
  installing goes through stack (A1). Secrets goes last because it is the most structural: its root key, secret
  ids and ciphertext can't be redone by hand, while backups can be redone if needed.
  1. **Management core:** the plugin contract and manifest, auth (from the existing secrets app's auth package), the theme
     and layout, audit, and the aggregated API.
  2. **Core agent:** enrollment and PKI, from backup's `internal/{enroll,pki}`.
  3. **Stack plugin, first part:** adopting existing stacks read-only, the plugin install flow, update diffs and
     self update (the S3 prototype comes first). This is a working Dockhand replacement, with the old installs
     untouched.
  4. **Backup plugin**, with its agent containers and its dormant import.
  5. **Stack plugin, second part:** the deploy page, IPAM, rules and linting. The deploy page's secrets mapping
     is added after step 6, because it needs the secrets plugin.
  6. **Secrets plugin:** a lift of existing code, with its import and cutover (I4, I5, I7, on hold until then).
- A7. Decided (2026-12-14): **management is for control, never a runtime dependency, and each plugin has a host-level
  recover command.**
  - **Local login:** management has its own recovery codes (I6), which work with no OIDC provider. Sessions already
    open keep working.
  - **Plugins keep running without management:**
    - Secrets keeps serving its API with machine tokens (A2).
    - Backup jobs keep running on their schedule.
    - Stacks are plain compose files, and adopting them was read-only (S2), so stopping stack or management leaves
      them running.
    - Only the UI, the aggregated API and cross-plugin calls stop.
  - **Recover commands**, run with `docker exec` or `docker compose run` while management is down:
    - Management: reset the recovery codes and mint a break-glass admin token.
    - Secrets: the existing `recover` (reset the account).
    - Backup: the pattern of the backup app's existing recover command (restore from a repository without the server).
    - Stack: list the stacks and compose files it knows about, so plain `docker compose` works by hand.
  - **Cold start after a full outage:** a documented start order in the compose file, using healthchecks: secrets
    first, then management, then everything else. Management must start without needing any other plugin.
- A8. Decided (2026-12-14): **per-plugin agent containers.**
  - Each host runs a small core agent (enrollment, PKI, Ping, RenewCertificate, Logs) plus one agent container per
    plugin that needs a part there (backup, stack, and secrets only if its sidecar injection needs one).
  - A plugin's agent container comes from the plugin's own manifest, pinned by approved digest, and is started
    with `up -d --no-deps` like any other service. Updating one never restarts another.
  - **No certificates for plugin agents.** Only the core agent speaks mTLS to management (enrolled with the `vbr1-`
    code and renewed by the private CA, as backup does today). Plugin agent containers talk to the core agent over
    a unix socket in a per-host directory mounted into them, and file permissions on that directory control who
    can connect. They hold no keys of their own.
  - **One port per host, routed by gRPC service name.** Management dials the core agent's single mTLS port, and the
    core agent forwards each call by service name to the matching plugin agent's socket, adding the caller's
    identity. Plugin agents publish no host ports. Cost: every agent call crosses the core agent, and updating it
    briefly interrupts agent traffic on that host. The prototype must check that long Kopia streams pass through it.
  - **Permissions are the service lines.** The manifest has no separate permission list (A1a), so it can't drift
    from what runs. The install and update diff highlights the Docker socket, any read-write bind mount, running
    as root, added capabilities, privileged mode and host networking. The approved set is stored per plugin
    version (A1b), and an update that adds an item needs a fresh, highlighted approval. Stack's lint rules apply
    (`cap_drop`, `no-new-privileges`, a set user), and holding the Docker socket needs an explicit waiver.
- A9. On hold (2026-12-14): **MCP comes later.** For now the user and any AI use the aggregated API (A10). If MCP is
  built, it is generated from the merged OpenAPI spec.
- A10. Decided (2026-12-14): **the API.**
  - **Aggregation:** management aggregates every plugin's API as `/api/v1/<plugin>/...` plus one merged OpenAPI
    document, so a person or an AI uses one API and one token. If MCP is built (A9), it is generated from that
    merged spec.
  - **Style:** every plugin's server side is HTTP and JSON, a huma `/api/v1` with its own OpenAPI document, as
    secrets has today. huma serves `/openapi.json`, `/openapi.yaml` and a `/docs` page, so Swagger is not needed.
    Management's merged spec has its own `/docs`. gRPC stays only between management or a plugin and its host
    agents (mTLS). The wire protocol between management and a plugin is plain HTTP on the internal network.
  - **Auth through management:** one token scheme, minted in management and scoped per plugin and by read/write.
    Management checks the token and forwards the call with a signed identity header, which a plugin trusts only
    over the internal network.
  - **Auth direct to a plugin:** only plugins that must work with management down accept their own tokens. That is
    secrets, with its existing `vgs_…` machine tokens, so the consumers don't change. Everything else is reachable
    only through management.
  - **Secrets keeps its own endpoint**, serving the same `/api/v1/env` contract (I4), and it is also reachable
    through the aggregated API.
  - **The UI is built on the same API.** Nothing is UI-only. The UI uses the session cookie and everything else
    uses tokens. Backup's six read-only JSON routes become part of its plugin API.

## Open decisions: stack plugin

- S1. Decided (2026-12-14): **stack owns the history of stack files, with an optional GitHub push.** It replaces the
  user's current workflow of copying stack files into a separate repo by hand.
  - **Local history:** a git history for each stack in stack's own data directory, using a separate git dir with
    the stack directory as the work tree. No `.git` is created inside the user's stack directories, and any
    existing repo is untouched. Every edit stack makes is a commit. The UI shows the diff and offers rollback
    through the normal confirmation (S2).
  - **Secrets:** `.env` files and anything matching the secret patterns are excluded from the history.
    **Gitleaks is built in** and scans before each commit and again before each push. A finding blocks it.
  - **GitHub is optional:** off by default and set per stack, pushing only while enabled. The documentation says
    the remote must be a private repo, and the UI says so where the remote is set.
  - **Backup plugin:** it can cover the compose directories, including the `.env` files, once it exists.
  - Not needed until the deploy page. The first stack part only needs the file backup before every edit.
- S2. Decided (2026-12-14): **do not recreate stacks.** The user dislikes this (a Dockhand failing).
  - **Adoption is read-only and never runs `up`.** Listing, inspecting and adopting use the Docker API and the
    labels on running containers, with no files.
  - **No standing mounts.** For each file or compose action, stack's agent starts a one-shot runner container (the
    same image, with `docker compose`) through the socket, with only that stack's directory mounted at its host
    path, then removes it. Any path works, adding a stack needs no agent restart, and the agent never holds a broad
    read-write mount. Same pattern as the S3 helper.
  - **Compose always runs on the real files.** Stack never rebuilds a container from `docker inspect`. It passes
    every file from the labels (`config_files`, `environment_file`, `working_dir`, the project name) and the same
    profiles.
  - **Drift check at adoption.** Stack compares each service's config hash from `docker compose config` with the
    hash label on the running container. A mismatch (for example a variable that was exported in a shell when the
    stack was started, or a missing override file) marks the stack as drifted, and applying is blocked until the
    user resolves it. An apply is also blocked when `docker compose config` reports an unset variable.
  - **Changes show what recreates.** Before applying an edit, the diff lists the services that will be recreated
    (new config hash differs from the running one) and recreation needs the user's confirmation. An edit that
    recreates nothing applies without a prompt. Apply starts only the changed services
    (`up -d --no-deps <service>`).
  - **Ingress (Traefik).** A stack or service can be flagged as ingress. Updating it uses the helper-container
    pattern of S3, so the job runs outside the process behind it. It is updated last in any batch, alone, and the
    job waits for it to be healthy. Job state is kept on the server, not in the browser, so the UI shows
    "reconnecting" and picks the job back up.
  - **Tested in the prototype (2026-12-14):** see "Prototype results".
- S3. Decided (2026-12-14): **stack updates itself through a helper container.** Everything else (management, the
  core agent, every other plugin) updates in the normal flow (A1b).
  - A container can't recreate itself: compose would stop the process doing the work partway through.
  - You approve the new digest in a diff first. Stack then starts a short-lived helper through the Docker API with
    `--rm`, the Docker socket, the compose directory at the same path as on the host, and a state directory. The
    compose file never moves. The Docker daemon owns the helper, so stopping stack doesn't stop it, and it is not
    part of the compose project.
  - The helper is the currently running (old, known-good) stack image, run with an `updater` subcommand, so the
    update and rollback code is the old version's.
  - Steps: back up the compose file, replace the image line with the new digest (temp file and rename, comments
    and mode kept), run `docker compose up -d --no-deps --pull never stack`, poll the new container's health until
    a timeout. On timeout, restore the backup and `up` again. Write the outcome (phase, old and new digest,
    result) to the state file, then exit.
  - If the helper dies midway, the state file shows the phase and the compose backup remains for manual recovery.
    The new stack reports an unfinished update at startup, and management warns if stack hasn't come back after a
    timeout.
  - Stack refuses to start an update while one of its own operations is running.
  - **Tested in the prototype (2026-12-14):** see "Prototype results". Two additions came out of it. The helper runs
    as root, so it copies the owner and mode of the compose file onto every file it writes (the compose file, its
    backup and the state file). And stack reads the state file when the UI opens and on a timer, not only at
    startup, because a helper killed midway leaves the old container running.
- S4. Decided (2026-12-14): **updates via pull + `up -d` are shown in a diff and need your confirmation.**
  - Unattended updates are off by default, with a per-stack opt-in that can be turned on later.
  - This is the same rule as plugin updates (A1b, A1c).
- S5. Decided (2026-12-14): **IPAM is optional per network, with these features when it is on for a network.**
  - **Optional, per network:** a setting on each network, not one switch for the plugin. For a network where it is
    off, stack never writes `ipv4_address` for it and leaves it out of the network map.
  - **Query:** stack reads a network's current allocations (`docker network inspect`) and picks free addresses
    outside any `ip_range`.
  - **Warning:** a network with no `ip_range` is flagged, because Docker's dynamic allocation could collide with a
    pinned address.
  - **Redesigning a network is a separate, explicit operation.** A network's address settings can't be changed
    once it exists, so adding an `ip_range` means removing and recreating the network, which recreates every
    attached container. Stack lists every container it will recreate and needs confirmation (S2).
  - Not yet checked against the user's real networks, so how many lack an `ip_range` is unknown.
- S6. Decided (2026-12-14): **rules.** Format, source and exemptions are decided below.
  - **Format, decided:** rules are data the user edits in the UI or as a file, with no rebuild.
    - Each rule has a name, a severity (warning or error), a message, which services it applies to, and a
      [CEL](https://github.com/google/cel-go) (module `cel.dev/cel-go`) expression evaluated over the resolved compose file.
    - Stack gets that file from `docker compose config --format json` in the one-shot runner container (S2), so
      files are merged, variables filled in, and short volume syntax is in long form with a type. The prototype
      confirmed this on a test project.
    - Example: `no-named-volumes` is `service.volumes.all(v, v.type != "volume")`. The engine runs each rule per
      service and reports the service, the key path and the message. Lint, edit diffs and deploy diffs show it,
      and an error blocks the apply.
    - Findings point to a service and key path, not a line. Stack can map the path back to the file's YAML nodes.
    - The profile is a file in stack's data directory, so it gets the same history and rollback as stack files
      (S1). The user's rules are the default profile, in this same format and not hardcoded.
    - Rules that need data from outside the file (the auth role, Traefik middlewares) are the deploy page's
      gate questions (step 5), not plain rules.
  - **Ported dclint rules (2026-12-14).** [dclint](https://github.com/zavoloklom/docker-compose-linter) is MIT
    licensed, and the profile credits it. Its rules are ported into the default profile instead of running dclint,
    so there is no Node dependency. The [rules page](https://github.com/zavoloklom/docker-compose-linter/blob/main/docs/rules.md)
    was read, but the individual rule pages were not, so each rule's exact behavior is checked when it is ported.
    - **Data rules, ported now as CEL rules (6):** no duplicate container names, no duplicate exported ports, no
      unbound port interfaces, the container-name pattern, an explicit image tag, and no `build` and `image`
      together. The duplicate checks also get the other stacks' names and ports from stack, because a clash
      with another stack is the real problem.
    - **Style rules, later (6):** alphabetical order of services, ports and `depends_on`, key order, top-level
      order, and no quotes in volumes. The user wants them eventually. They are about how the file is written, so
      like the source-level rules they wait for the second rule kind. Auto-fix (reordering) must preserve comments.
    - **Source-level rules, later (3):** no `version` field, require a project `name`, and quoting. They need the
      file's YAML nodes, not the resolved data, so they wait for a second rule kind. Quoting becomes one rule
      with a setting (ports and risky values, or all strings) instead of dclint's per-section rules. The
      convention is the user's to pick when it is built.
    - **Lint baseline (2026-12-14):** `docker compose config`, then stack's profile, then compose-lint.
      compose-lint (MIT) adds security checks (no-new-privileges, `cap_drop`, resource limits, digest pinning,
      read-only root filesystem) and reports line numbers. It runs in the runner image, which then needs Python.
      Its own suppressions are not used: our exemptions (S6) are the only exemption record, and compose-lint
      findings are filtered through them. Its `cap_drop` check overlaps with the user's own rule. `.env` linting
      has no tool yet and is a gap.
  - **Source, decided:** a one-time import. The current rules (from the user's existing lint script)
    are rewritten once as CEL rules in the profile. After that the profile is the only home of the rules, and
    stack never reads the old source again.
  - **The rules are part of the stack plugin.** The profile lives in the plugin's data, not in management.
  - **Rules can be excepted.** Some containers need what a rule forbids, for example a specific UID:GID instead of
    `1000:1000`.
    - An exemption names the rule, the scope (one service, or a whole stack) and a required reason, and is
      recorded with a date.
    - Exemptions are stored with the stack, so they get the same history and rollback as its files (S1).
    - A lint finding on an exempted rule is shown as exempted, with the reason, and doesn't block an apply.
    - **The stack view shows which stacks and services have exemptions**, and which rules. The stack view is not
      designed yet, so this is a requirement for it.

## Where the plan is thin

- **Blast radius:** the agent holds the Docker socket (root-equivalent) and runs code that management delivers.
  - Plugin delivery must be authenticated, for example signed artifacts or pinned digests.
  - It needs a `root-hardening` lint waiver; use `no-new-privileges` and `cap_drop: [ALL]`.
- **Single point of failure:** management being required means every feature stops when it is down (see A7).
- **Contract churn:** the plugin contract will change often early on; the monorepo keeps each change in one commit.
- **Multi-host path quirks:** a host may see another host's files under a different path, so each host
  needs a path mapping.
- **Sablier:** idle-stopped containers look unhealthy, so health and update logic must understand them.
- **Comments:** compose YAML edits must preserve comments (node-preserving Go YAML API), which is easy to get
  wrong.
- **Files outside a stack dir** (`include`, `extends`, an odd `env_file`) need extra mounts or a clear error.
- **Updates** need digest checks and a rollback story.
- **Traefik's API** lists only middlewares that are defined (f2b and crowdsec via plugins), not every plugin
  available.
- **Scope is large:** management core, agent core, plugin delivery, three plugins and migrations. The user is
  reading the Go as they go.
