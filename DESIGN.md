# voidgrid-management: design write-up

Status (2026-12-17): building. Management is stack for now, with secrets and backup staying standalone.

- **Built:** the release pipeline (tests gate the image, `ghcr.io/voidgrid/voidgrid-management` on `v*` tags), the huma
  API skeleton with OpenAPI and `/docs`, the account storage (SQLite, root key, sessions, recovery codes, audit),
  first-run setup (password with TOTP, or OIDC) behind a setup gate, login and logout, recovery, scoped machine
  tokens, and the audit list. Signing in with OIDC is not built yet.
- **Next:** stack's first part (A6), moved ahead of the app shell, theme and settings page. Its first slice, a
  read-only list of the stacks in the `VGM_STACK_DIRS` directories from Docker's labels, is built.
- **Open decisions** below that don't block this are still open: startup order after a reboot (deferred), the second
  rule kind, who alerts when management is down, and Docker secrets delivery for consumers (parked).

## History

- **2026-11-17:** first version, one app that absorbed secrets, backup and stack.
- **2026-12-08, morning:** briefly a federated single pane of glass over standalone apps. Replaced the same day.
- **2026-12-08, afternoon to 2026-12-14:** management as a platform, with everything else a plugin in its own
  container. Worked out in detail, then dropped as too much complexity for one person to build and read.
- **2026-12-14, earlier:** one app. Stack, backup and secrets are features of management, switched on in settings.
- **2026-12-14, current:** secrets and backup stay standalone, as they are. Management is stack for now, built so
  other features can be added later, or proxied in. The design below that describes moving secrets and backup in is
  kept as a record of that option; where it conflicts with this entry, this entry wins.

## Context

The user runs a Docker homelab with several hosts. voidgrid-management is the one required install: one UI, one
login, and one agent per host. These are its features, switched on in a settings page:

- **stack**, which doesn't exist yet. It manages compose stacks and replaces Dockhand and a manual deploy
  workflow. It is built first.
- **backup**, which exists today as a standalone app and stays one for now.
- **secrets**, which exists today as a standalone app and stays one for now. It keeps its client binary and API
  contract.

This is for the user only, not for anyone else.

## Decisions made

- **Standalone secrets and backup (2026-12-14).** Management is stack for now. Secrets and backup stay standalone
  apps, exactly as they are, and are not imported, switched on in settings or moved. Management is wired so features
  can be added later, and the user may proxy things in. Docker secrets delivery for secrets was looked at and the
  client binary stays as it is.
- **One app (2026-12-14).** Everything is a feature of management, in one container. See A2 for the accepted cost.
- **Features are switched on in settings (2026-12-14).** A switched-off feature has no pages or routes (A1).
- **The app is built once, in one repo (2026-12-14).** A Go package per feature, with the shared parts in the core:
  - **Auth:** OIDC, sessions and machine tokens. Start from the existing secrets app's auth package, a superset of
    the backup app's.
  - **Common services:** audit, httpsec and version.
  - **The terminal theme:** `terminal.css` and the `layout.html` shell, `#33ff66` on black, in monospace.
  - **Agent enrollment and PKI.**
- **One user (2026-12-14).** Management has a single account, like the other apps: no roles and no user list. A
  lab needs no more, and more users would add complexity to the security model. Adding users later is possible but
  not planned. The schema enforces one row, as in the secrets app.
- **Its own root key (2026-12-14).** Management reads its own 0600 root-key file, created once before the first run,
  like the secrets app does. It encrypts the TOTP seed and the OIDC client secret. It is not the secrets app's key;
  what happens to that key when secrets moves in stays on hold (I4, I5, I7).
- **One agent per host (2026-12-14).** See A8.
- **Existing installs are left alone (2026-12-08).** The running standalone secrets and backup installs stay
  exactly as they are, because they work. Nothing in this project changes them: no new versions, no config edits,
  no restarts, no writes to their data.
- **Moving over imports everything (2026-12-08).** When the user moves a feature into management, it MUST import
  the current install's configuration and data. Nothing is set up again by hand. See "Import of existing installs".
- **Kept from earlier versions:**
  - Nothing runs outside a container (no systemd service).
  - Go 1.27, plus a standard pre-commit setup: gitleaks, a lint script that runs golangci-lint v2.15.0 in Docker,
    and the shared markdownlint.
  - MCP comes last, and only if it proves worth it.

## What each existing app becomes

On hold (2026-12-14): secrets and backup stay standalone, so the moves below are not planned. They are kept as the
plan if a feature is brought in later.

- **The secrets app:**
  - Already has a huma `/api/v1` with OpenAPI, sessions, tokens, groups, audit, and the `run`/`agent` injection
    modes.
  - Becomes a feature: its auth and theme move into management's core, and its pages move into management's UI.
  - Machine tokens for consumers (`run`, sidecar) still work, and the client binary stays for now.
- **The backup app:**
  - Already has the server/agent split with mTLS enrollment, about 25 Kopia RPCs, and an HTML UI with six
    read-only JSON routes.
  - Becomes a feature: its enrollment and PKI become management's agent core, its Kopia RPCs become the backup part
    of the one agent, and its JSON routes become part of the API.
- **Stack:** greenfield, written as a feature from the start.

## Import of existing installs

On hold (2026-12-14): secrets and backup stay standalone, so nothing here is built. It is kept for if a feature is
brought in later.

Facts below are from the existing apps' code. The schema versions are checked at import time.

### Rules for every import

- **Source is never written.**
  - The importer never opens a live install's files for writing and never talks to its API in a way that
    changes state.
  - It never stops, restarts or reconfigures the old containers.
  - It reads through read-only mounts (I1).
- **Repeatable rehearsal.** An import can run any number of times while the old install keeps running, into a
  throwaway or fresh copy of the feature, to check the result. Re-running replaces the earlier import.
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
- **Machine tokens keep working.** They are stored as unsalted SHA-256, so management verifies the same hashes and no
  consumer gets a new token.

Containers that fetch secrets at start must keep working. Management must serve the same `/api/v1/env` contract and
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
  plaintext in the catalog today; management stores them encrypted with its own key.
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
  - The import is one-time in production. During testing it must run many times, so there is a way to reset a feature
    and import again.
- I3. Decided (2026-12-08): **keep the old secret ids and ciphertext.**
  - The importer copies the rows as they are, plus `sqlite_sequence`, so new ids continue after the old ones. It
    never decrypts a value to import it, only to verify it.
  - Management keeps INTEGER AUTOINCREMENT ids and the same associated data. Changing either needs a migration
    that re-wraps the data keys.
  - The old root key is stored encrypted under management's key. A later rotation re-wraps the data keys only; the
    values themselves never change (`key_version`).
- On hold (2026-12-14): **I4, I7 and the secrets part of I5 wait until secrets is converted.** The user will work on
  them then. They are I4, how the consumers of the secrets API switch over at cutover, and I7, how the consumer
  client binary changes. Proposals discussed so far: management takes over the old service's network name only after
  the old container is stopped, and publishes the client binary where the consumers fetch it. Rollback switches the
  feature off and starts the old container, and discards what was written after the switch. None of this is approved.
- I5. Decided (2026-12-08): **cutover is one feature at a time.** Still to define for each feature:
  - the switch itself (stop the old install, final import, un-pause the feature)
  - the rollback: switch the feature off and start the old install again, which was never changed
  - On hold (2026-12-14): the switch and rollback steps for each feature are defined when that service is moved into
    management, not before. Backup's come at step 4 of A6, secrets' at step 6.
- I6. Decided (2026-12-08): **management gets its own new OIDC client.**
  - The old installs' OIDC clients are never touched.
  - Their accounts, OIDC settings and recovery codes are not imported; only data is.
  - Imported audit entries are matched to the user by OIDC subject or email.
  - Management has its own recovery codes (A7).

## Stack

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
- **Compose control** runs through stack's agent side:
  - `docker compose` on the CLI for up, down, pull, restart and logs.
  - The Docker API for inspect, events and stats.
  - `docker compose config` is the only compose parser.
  - Compose paths are bind-mounted into the agent container at identical host paths.
- Update checks. Updates run `docker compose pull` then `docker compose up -d`, after a diff and your confirmation
  (S4).
- Self update of management and the agent (open decision S3).
- Compose file management, with an automatic backup before every edit.
- Linting for YAML, compose and `.env`.
- **IPAM:** stack writes literal `ipv4_address` pins into compose files, so the files stay self-contained. The
  network map comes from the same data. Existing networks and the per-network setting are S5.
- **Rules** live in a profile, with the user's own rules as the default, not hardcoded: Traefik, an auth
  provider and Sablier specifics are rules in the profile.
  - Starting point: the user's existing lint script's rules: static IP, no `ports:`, no named volumes,
    `user: 1000:1000`, `.yaml` only, `cap_drop`.
  - Rule source is open decision S6.
- **Deploy page:**
  1. Paste a repo URL, then pick a host and a target path.
  2. Stack clones the repo, runs `docker compose config`, then the rules engine.
  3. The gate questions become dropdowns: network, auth pattern, auth role (queried live from Traefik),
     Sablier, and the secrets mapping.
  4. A diff is shown.
  5. An explicit Deploy button. No LLM required.
- **Secrets:** uses the secrets feature as an ordinary call (A4).
- Volume pruning with a quick "Prune unused volumes" button; image management like Dockhand.
- Git or GitHub as backup for stack files, with gitleaks built in (open decision S1).
- Stack audit.
- Reverse proxy automation: Traefik only for now, with a Sablier option. Traefik middlewares such as f2b and
  crowdsec are queried from Traefik.
- **Security scans:** wrap both Trivy and Grype in the agent side; don't write a scanner.

## Dockhand parity

Added 2026-12-14. The user wants every Dockhand feature in stack, so Dockhand can be retired. The list
is from [Dockhand's README](https://github.com/Finsys/dockhand), which is the only source read. Dockhand is
licensed under the BSL 1.1, so features are copied as ideas and no code is.

Already in the design:

- Compose stacks, with an editor and a diff (S2).
- Deploy from a Git repo, as the deploy page, and Git history of stack files (S1).
- Multiple hosts, through the agent on each host (A8).
- Image management and volume pruning.
- The activity log, as management's audit.
- Sign-in, as management's login. Dockhand's Restic backups are the backup feature's job, not stack's.

Decided with the parity list (2026-12-14):

- **Vulnerability scans wrap both Trivy and Grype**, in the agent side. Stack doesn't write a scanner.
- **Newer version tags:** a check for newer tags of an image (for example `1.4` to `1.5`), not only a new digest
  behind the same tag. The update flow and its diff still apply (S4).

New to the design, to be designed:

- **Containers:** start, stop, restart, and live status, CPU, memory and ports.
- **Logs:** real-time streaming, over SSE.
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
  - **Notifications and approvals through Discord (2026-12-14).** Like an existing Discord bot of the user's: one
    message per item with buttons, an interactions endpoint, and an admin channel for buttons that change things.
    This is a feature of the core that every other feature can use, so it is designed there, not in stack.
    - Decided: a pending update posts to the admin channel with Approve and Skip, and only the
      Discord user linked to the management account can press them. A pending item whose diff adds a flagged item (a new
      mount, the Docker socket) can only be approved in the UI, never from Discord.
    - That bot's endpoint needs its own Traefik router without `f2b`, since Discord sends bad signatures on
      purpose. The same would apply here.
- S9. Decided (2026-12-14): **a scoped shell, no file browser, and an in-browser editor with lint.**
  - **Shell:** the stack agent runs `docker exec` with a terminal through the Docker API, streamed over a websocket
    through management's API (A10). It crosses the agent (A8).
  - **Scopes:** `exec` is a scope of its own, not part of read or write, so an AI token never gets
    it unless the user grants it explicitly.
  - **Audit:** each session writes an audit entry with who, which container, and start and end. What was typed is
    not recorded.
  - **Excluded by default:** management's own container and the agent containers, because they hold the root key and
    the Docker socket. There is no override in the UI.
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

Started 2026-12-14. The stack view is stack's UI inside management's terminal-style layout.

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
  feature. This is separate from S8's Discord approvals, which use the interactions endpoint with buttons.
- **Open:** who alerts when management or stack is down, since a dead component can't report itself. A candidate is
  the agent on each host, with its own copy of the channel settings. Not decided.
- **Deferred (2026-12-14):** what owns startup after a reboot, and managed boot. The user will take orchestration
  up once everything else is stable.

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

The platform is one app (2026-12-14, replacing the plugin design). Stack, backup and secrets are features of
management, switched on in settings. Earlier decisions A1, A2, A4 and A8 were written for plugins and are replaced
here. The plugin design is kept in git history.

- A1. Decided (2026-12-14): **features are switched on in a settings page.** There is nothing to install.
  - A switched-off feature has no pages, routes or nav entries.
  - **Self update trust (from the plugin design's image trust rule):** images only from `ghcr.io/voidgrid/`,
    started by an approved digest, never by the `:beta` tag. Stack records the digest when the user approves an
    update, shows a diff (old and new digest, version, any change to the service lines) and keeps the previous
    digest for rollback. Cosign signing is left out for now.
  - **Bootstrap:** one `docker-compose.yaml` and a documented first `up -d` brings up management. After that,
    stack manages the file, including management's own service. Management updates itself as in S3.
- A2. Decided (2026-12-14): **one app, one container.** This reverses the earlier out-of-process decision. With
  secrets and backup standalone, only stack lives in it for now, so the accepted cost below applies only if a feature
  is brought in.
  - Stack, backup and secrets run inside the management process, with one database and one API.
  - **Accepted cost:** an update or restart of management restarts secrets and backup too. Checked in the code
    (not tested at runtime):
    - The secrets client `run` retries for 30 seconds by default (`--timeout`), and the `agent` mode keeps the
      last values during an outage, so a restart of a few seconds is harmless.
    - A backup run in flight when the server restarts is marked failed, and the agent resumes any paused
      containers. The next run goes ahead.
  - **Docker socket:** management's container holds it, because stack lives in it.
  - A secrets and backup outage lasts as long as a management outage. The mitigations are fast restarts, the
    recover commands (A7) and crash alerts.
- A3. Decided (2026-12-14): **one repo, one binary,** with a Go package per feature. Splitting a feature out later is
  possible but not planned.
- A4. Decided (2026-12-14): **features call each other as ordinary Go calls.** There is no plugin contract, manifest,
  registration, signed identity header or reverse proxy.
- A5. Decided: existing installs are left alone, and moving over imports everything. The import's own decisions are
  I1–I7.
- A6. Decided (2026-12-14): **build order.** Management is stack for now, with secrets and backup standalone. This
  replaces the earlier order, which brought backup and secrets in after stack.
  1. **Management core:** the app shell, auth (lifted from the secrets app's auth package), the theme and layout,
     audit, settings and the API. Everything up to the API is built (see the status above); the shell, theme and
     settings page are not.
  2. **Stack, first part:** adopting existing stacks read-only, update diffs and self update (the S3 prototype is
     done). This is a working Dockhand replacement.
  3. **Agent:** one per host, when stack needs a second host (A8), from backup's enrollment and PKI layers.
  4. **Stack, second part:** the deploy page, IPAM, rules and linting. The deploy page's secrets mapping is left
     out while secrets is standalone.
  5. **Later, if ever:** bringing backup or secrets in as features, or proxying them (I1–I7 and A2's accepted cost
     apply then).
- A7. Decided (2026-12-14): **break-glass.** Management is one app now, so only stacks keep running without it.
  - **Local login:** management has its own recovery codes (I6), which work with no OIDC provider. Sessions already
    open keep working.
  - **What keeps running when management is down:** stacks, because they are plain compose files and adopting them
    was read-only (S2). Secrets, backup and the UI are down with management, which is the accepted cost in A2.
  - **Recover commands**, run with `docker exec` or `docker compose run` while management is down:
    - Management: `recover` prints a one-time code that starts an account reset (a new password, authenticator and
      recovery codes). It mints no token: there is no admin scope.
    - Secrets: the existing recover command (reset the account).
    - Backup: the pattern of the backup app's existing recover command (restore from a repository without the
      server).
    - Stacks: list the stacks and compose files it knows about, so plain `docker compose` works by hand.
  - **Cold start:** management starts without needing any other service. Startup order after a reboot is deferred until
    everything else is stable (see "Crash alerts").
- A8. Decided (2026-12-14): **one agent container per host,** with every feature's agent side compiled into one
  binary.
  - It handles enrollment, PKI and a gRPC service (Ping, RenewCertificate, Logs, and each feature's calls). It
    enrolls with a pinned enrollment code, the private CA renews its certificate, and management dials it over
    mutual TLS, as backup does today.
  - The agent holds the Docker socket on its host. Its permissions: the socket, the stack directories, and what
    backup needs. Stack's lint rules apply (`cap_drop`, `no-new-privileges`, a set user), and holding the Docker
    socket needs an explicit waiver.
  - Updating the agent uses the same helper pattern as S3, run on that host.
- A9. On hold (2026-12-14): **MCP comes later.** For now the user and any AI use the API (A10). If MCP is built, it
  is generated from the OpenAPI spec.
- A10. Decided (2026-12-14): **the API.**
  - **One API:** management serves one huma `/api/v1` with one OpenAPI document and a `/docs` page, so Swagger is
    not needed. A person or an AI uses one API and one token.
  - **Auth:** one token scheme, scoped per feature and by read/write. A scope for the shell (`exec`) is separate
    and is never part of read or write, so an AI token never gets it unless the user grants it explicitly.
  - **Secrets contract:** secrets keeps its `vgs_…` machine tokens and its `/api/v1/env` contract, served by
    management, so its consumers don't change (I4, I7).
  - **The UI is built on the same API.** Nothing is UI-only. The UI uses the session cookie and everything else
    uses tokens. gRPC is used only between management and the host agents.

## Open decisions: stack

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
  - **Backup:** it can cover the compose directories, including the `.env` files, once it exists.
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
- S3. Decided (2026-12-14): **management updates itself through a helper container, run by stack.** The agent updates
  through the same helper on its host (A8). Stacks the user manages update in the normal flow (S4). The image trust
  rule in A1 applies to both.
  - A container can't recreate itself: compose would stop the process doing the work partway through.
  - You approve the new digest in a diff first. Stack then starts a short-lived helper through the Docker API with
    `--rm`, the Docker socket, the compose directory at the same path as on the host, and a state directory. The
    compose file never moves. The Docker daemon owns the helper, so stopping stack doesn't stop it, and it is not
    part of the compose project.
  - The helper is the currently running (old, known-good) management image, run with an `updater` subcommand, so the
    update and rollback code is the old version's.
  - Steps: back up the compose file, replace the image line with the new digest (temp file and rename, comments
    and mode kept), run `docker compose up -d --no-deps --pull never management`, poll the new container's health until
    a timeout. On timeout, restore the backup and `up` again. Write the outcome (phase, old and new digest,
    result) to the state file, then exit.
  - If the helper dies midway, the state file shows the phase and the compose backup remains for manual recovery.
    The new management reports an unfinished update at startup, and the agent on each host warns if management
    hasn't come back after a timeout.
  - Stack refuses to start an update while one of its own operations is running.
  - **Tested in the prototype (2026-12-14):** see "Prototype results". Two additions came out of it. The helper runs
    as root, so it copies the owner and mode of the compose file onto every file it writes (the compose file, its
    backup and the state file). And stack reads the state file when the UI opens and on a timer, not only at
    startup, because a helper killed midway leaves the old container running.
- S4. Decided (2026-12-14): **updates via pull + `up -d` are shown in a diff and need your confirmation.**
  - Unattended updates are off by default, with a per-stack opt-in that can be turned on later.
  - This is the same rule as management's own updates (A1, S3).
- S5. Decided (2026-12-14): **IPAM is optional per network, with these features when it is on for a network.**
  - **Optional, per network:** a setting on each network, not one switch for stack. For a network where it is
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
  - **The rules are part of stack.** The profile lives in stack's data.
  - **Rules can be excepted.** Some containers need what a rule forbids, for example a specific UID:GID instead of
    `1000:1000`.
    - An exemption names the rule, the scope (one service, or a whole stack) and a required reason, and is
      recorded with a date.
    - Exemptions are stored with the stack, so they get the same history and rollback as its files (S1).
    - A lint finding on an exempted rule is shown as exempted, with the reason, and doesn't block an apply.
    - **The stack view shows which stacks and services have exemptions**, and which rules. The stack view is not
      designed yet, so this is a requirement for it.

## Where the plan is thin

- **Blast radius:** management's container and the agents hold the Docker socket (root-equivalent), and management
  also carries the login, secrets and backup.
  - Updates must use approved digests (A1).
  - It needs a `root-hardening` lint waiver; use `no-new-privileges` and `cap_drop: [ALL]`.
- **Single point of failure:** management is one app, so every feature except stacks themselves stops when it is down
  (see A2 and A7).

- **Multi-host path quirks:** a host may see another host's files under a different path, so each host
  needs a path mapping.
- **Sablier:** idle-stopped containers look unhealthy, so health and update logic must understand them.
- **Comments:** compose YAML edits must preserve comments (node-preserving Go YAML API), which is easy to get
  wrong.
- **Files outside a stack dir** (`include`, `extends`, an odd `env_file`) need extra mounts or a clear error.
- **Updates** need digest checks and a rollback story.
- **Traefik's API** lists only middlewares that are defined (f2b and crowdsec via plugins), not every plugin
  available.
- **Scope is large:** management core, the agent, three features and migrations. The user is
  reading the Go as they go.
