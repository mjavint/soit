# SOIT — Secure Odoo Infra Tools

`soit` is a single Go binary that replaces the legacy shell scripts used to
operate this Odoo Docker infrastructure. Every mutating command follows the
same contract:

1. **Inspect** the current state (files, containers, database, certificates).
2. **Plan** what would change (`--dry-run` prints it and stops).
3. **Apply** only the differences, with atomic writes and backups.

Re-running a command with the same inputs performs no writes and no nginx
reloads.

> **Referencia completa de argumentos y flags:** [`USAGE.md`](USAGE.md)
> (sintaxis, defaults, contexto y ejemplos por comando).
>
> **Wiki operativa:** [`docs/wiki/Home.md`](docs/wiki/Home.md)
> (instalación, flujos, runbook, troubleshooting, arquitectura y releases).
> Despliegue web: <https://mjavint.github.io/soit/> (GitHub Pages, CI).

---

## Install

```bash
cd soit
make build          # ./bin/soit
make install        # $GOBIN/soit

./bin/soit install  # copy the running binary to a directory on PATH
```

`soit install` never downloads anything and never invokes sudo. It chooses
`/usr/local/bin` for root when writable, and `~/.local/bin` (or `~/bin` when it
is already on PATH) for other users. Use `--dir` to override the target. If the
directory is not on PATH, the command prints the exact `export PATH=...` line.

Precompiled binaries (Linux, macOS y Windows, amd64/arm64) are published from `v*` tags
via goreleaser. Los archivos son `.tar.gz` en Linux/macOS y `.zip` en Windows,
cada uno con el binario (`soit` o `soit.exe`) en la raíz, junto a `checksums.txt`.
No hay instalador `curl | sh`.

Requires Go 1.27+ (the module pins `go 1.27.3`; older toolchains download it
automatically when `GOTOOLCHAIN=auto`).

Runtime requirements: Docker with the Compose plugin. No `dig`, `date -d`,
`xargs -r`, `tac` or `rsync` is needed. La operación de infraestructura (stacks,
nginx, certbot, PostgreSQL) está orientada a hosts Linux/macOS con Docker;
en Windows se soporta el binario/instalación/actualización y su uso en entornos
compatibles (p. ej. Docker Desktop/WSL2).

## Upgrade the binary

`soit upgrade` updates the **binary** from GitHub Releases. It is separate from
`soit update`, which updates Docker images for the infrastructure and stacks.

```bash
soit upgrade --check        # exit 3 when a newer stable release exists
soit upgrade                # download, verify SHA-256, replace atomically
soit upgrade --dry-run      # show the plan without touching the binary
soit upgrade --prerelease   # include release candidates
soit upgrade --version v0.1.0
sudo soit upgrade           # when the binary lives in /usr/local/bin
```

Checksum verification is mandatory: a release without `checksums.txt`, or an
asset whose SHA-256 does not match, is rejected. No downloaded code is executed
and no shell installer is used. The running binary is resolved through symlinks
and replaced with an atomic rename in the same directory.

Optional environment variables:

| Variable | Purpose |
| --- | --- |
| `GITHUB_TOKEN` / `SOIT_GITHUB_TOKEN` | Raise the GitHub API rate limit (public repos) or access a private fork. |
| `SOIT_UPDATE_REPO` | Override the default repository `mjavint/soit` (format `owner/name`). |
| `SOIT_UPDATE_API_URL` | Override the GitHub API base URL (GitHub Enterprise or tests). |

## Root discovery

`soit` looks for `docker-compose.infra.yml` in this order:

1. `--root <path>`
2. `SOIT_ROOT`
3. the current directory and every parent directory
4. an `odoo-infra/` child of each directory on the way up

So both `cd odoo-infra && soit doctor` and `cd odoo-stack && soit doctor` work.

## Configuration

Precedence: **flags > environment > `.env` > defaults**.

Recognized keys: `PROJECT_NAME`, `POSTGRES_USER`, `POSTGRES_PASSWORD`,
`PG_VERSION`, `ACME_EMAIL`. Also `SOIT_ROOT`,
`SOIT_PUBLIC_IP`, `SOIT_ODOO_ADMIN_PASSWD` and `SOIT_AUTH_PASSWORD` where
relevant.

The Odoo version is **not** an infra `.env` value. It is a per-instance
argument (`--odoo-version`) so different stacks can run different Odoo
releases (the pinned `odoo:<version>` image in each
`stacks/<name>/docker-compose.yml` is the source of truth once created).

Secrets are never printed: `soit config show` redacts every key containing
`PASSWORD`, `SECRET`, `TOKEN`, `PRIVATE` or `API_KEY`.

```bash
soit config show
soit config show -o json
soit config validate
```

## Commands

| Command | Purpose |
| --- | --- |
| `soit doctor [--strict]` | Read-only diagnostics: docker, compose, network, infra, certificates, timers, secrets and unpinned images |
| `soit infra init [dir]` | Create a new infra tree (dirs, compose, `.env`) without Docker |
| `soit infra up` | Start db, nginx and certbot only |
| `soit infra down` / `stop` / `start` / `restart` | Infra lifecycle (down/stop refuse while stacks run unless `--force`) |
| `soit infra ps` / `infra health` | Infra status and health |
| `soit infra logs [-f] [--tail N]` | Infra logs |
| `soit infra pull\|update\|build` | Infra image maintenance |
| `soit infra validate` | Validate `docker-compose.infra.yml` without starting anything |
| `soit infra backup [--no-secrets]` | Back up infra files (ZIP) |
| `soit infra compose <args...>` | Escape hatch to `docker compose` for infra |
| `soit stack list` | List stacks and their databases |
| `soit stack up [stack...] [--with-infra]` | Start stacks only; requires infra unless `--with-infra` |
| `soit stack down [stack...]` | Remove stacks in reverse order (no infra) |
| `soit stack validate [stack...]` | Validate stack compose files without starting anything |
| `soit stack remove <stack> [--volumes] [--files]` | Down one stack; optionally remove volumes/files |
| `soit stack order [stack...] [--first X] [--reset]` | Show/set default startup order (`stacks/.order`) |
| `soit stack backup [stack...] [--include-data]` | Back up stack files (ZIP) |
| `soit stack start\|stop\|restart [stack...]` | Stack lifecycle (start/restart require infra unless `--with-infra`) |
| `soit stack ps` / `soit stack health [--wait] [--check]` | Stack status and health (exit 3 when unhealthy with `--check`) |
| `soit stack logs [stack] [-f] [--tail N]` | Stack logs (concurrent when no target) |
| `soit stack pull\|update\|build` | Stack image maintenance; `update` recreates only stacks whose image IDs changed |
| `soit stack exec <stack> <service> -- <cmd...>` | Run a command inside a stack service |
| `soit stack compose <stack> <args...>` | Escape hatch to `docker compose` for one stack |
| `soit backup [--no-secrets]` | Back up infra + every stack (config only, ZIP) |
| `soit instance create <domain> --odoo-version <ver>` | Converge stack + database + TLS + nginx + health (version is a required per-instance argument) |
| `soit instance status [stack]` / `list` | DNS, database, Odoo version, certificate and health summary |
| `soit cert list\|status [--check]` | Certificate inventory |
| `soit cert issue <domain> [--bootstrap]` | Request a certificate only when needed |
| `soit cert renew [domain] [--simulate]` | Renew; `--simulate` runs certbot `--dry-run` |
| `soit cert reload` / `reload-if-changed` | Reload nginx now / only after a certificate changed |
| `soit cert install-timer [--print-cron]` | Install `/etc/cron.d/soit-cert-reload` (host timer) |
| `soit service list` | Sites in `nginx/conf.d` (including `.disabled`) |
| `soit service expose <domain> --backend host:port [--websocket host:port] [--auth-basic]` | Generic TLS reverse proxy |
| `soit service disable\|enable\|remove <domain>` | Site lifecycle |
| `soit db list\|create\|drop` | Database management |
| `soit db backup <db> --stack <name> [--format odoo\|custom]` | Database + filestore backup as an Odoo ZIP |
| `soit db restore <backup.zip> --db <name> --stack <name>` | Streamed restore + filestore sync |
| `soit install [--dir <dir>]` | Copy the running binary to a directory on PATH (no network, no sudo) |
| `soit upgrade [--check] [--prerelease] [--version <tag>]` | Self-update the binary from GitHub Releases (alias `self-update`); `--check` exits 3 when an update exists |
| `soit version` | Build information |

Hidden aliases keep the legacy aggregated behavior (infra + stacks):
`up`, `down`, `start`, `stop`, `restart`, `ps`, `status`, `health`, `logs`,
`pull`, `update`, `build`, `list`, `ls`, `exec`, `certs`.

## Idempotency contract

* **Read before write.** Generated files carry a `# managed-by: soit` marker.
  A differing file without the marker is refused unless `--force` is passed.
* **Atomic writes.** Content goes to a temporary file in the same directory,
  is fsynced and renamed. A backup of the previous version is stored under
  `.soit/backups/` (last 10 kept).
* **No-op means no write.** Equal bytes produce no write, no `nginx -t`, no
  reload.
* **Validated reloads.** nginx configurations are applied with `nginx -t`;
  failures roll the file back and re-test. Reload uses `nginx -s reload` with a
  `docker kill -s HUP` fallback.
* **Certificates are reused** while they cover the domain and have more than
  30 days left. `--force` reissues.
* **Databases are created only when absent.** Restore defaults to
  `--on-exists=fail`; `skip` and `replace` (requires `--yes`) are explicit.
* **Single writer.** Mutating commands take an advisory `flock` on
  `.soit/soit.lock` (default wait 15s, `--lock-timeout`).
* **No secrets in argv or logs.** Dumps are streamed over stdin to
  `psql`/`pg_restore`; the database password never appears on a command line.

## Configuration files it owns

| Path | Marker |
| --- | --- |
| `nginx/conf.d/<domain>.conf` | `# managed-by: soit` |
| `stacks/<name>/docker-compose.yml` | `# managed-by: soit` |
| `stacks/<name>/odoo.conf` (new instances) | `# managed-by: soit` |
| `stacks/.order` | `# managed-by: soit` |

Targeted edits to an existing `odoo.conf` are allowed and backed up: `db_name`
is converged even without the marker, and managed files also get a one-time
migration of the old `logfile` value plus `http_interface = 0.0.0.0` when
missing (required by Odoo 20 in Docker).

## Instance creation

```bash
soit instance create odoo18.example.com --odoo-version 18.0
soit instance create odoo18.example.com --odoo-version 18.0 --dry-run
soit instance create odoo17c.example.com --odoo-version 17.0 --skip-dns --skip-challenge   # private/staging
```

`--odoo-version` is required and pins the `odoo:<version>` image in the new
stack's `docker-compose.yml`. It is an argument, not a `.env` value, so one
infra can host e.g. a 17.0 stack and an 18.0 stack side by side.

Steps, all skipped when already satisfied:

1. Validate domain and verify DNS points at this server (unless `--skip-dns`).
2. Require `db` and `nginx` to be running (`soit infra up` or `soit up`).
3. Create `stacks/<subdomain>/` with compose, `odoo.conf`, `addons/`, `data/`.
   `data/filestore`, `data/sessions` and `data/addons` are created too; when
   running as root, `data/` is chowned to the Odoo image UID/GID so Odoo can
   create the filestore during `--init=base`.
   The Odoo admin password comes from `--admin-passwd`,
   `SOIT_ODOO_ADMIN_PASSWD`, or is generated and stored in
   `.soit/secrets/<stack>.admin_passwd` (0600).
4. Create the database only if missing.
5. Bootstrap HTTP-01, probe it, issue the certificate, then write the TLS
   vhost.
6. Initialize Odoo (`--init=base`) only when the database has no tables.
   Odoo logs are forced to stderr for this one-shot run, so a failure shows
   the real exception instead of only an exit code.
7. `docker compose up -d --wait`, install the reload timer (unless
   `--no-timer`), and wait for `/web/health`.

Generated `odoo.conf` files use `logfile = /dev/stdout`, so Odoo logs are
visible through `soit stack logs`. Existing managed stacks are migrated to
that value the next time `instance create` runs.

If initialization fails, soit ignores the harmless ReportLab warning
`Can't find .pfb for face 'Courier'` when selecting the error summary and
prints actionable hints: inspect `soit stack logs <stack>`, retry manually with
`--logfile=/dev/stderr`, fix filestore ownership when Odoo cannot write
`/var/lib/odoo/filestore`, or create with `--skip-init` and restore a dump with
`soit db restore`.

## Backup and restore

```bash
soit db backup ydr_prod --stack ydrsoluciones
soit db restore dbs/backup.zip --db ydr_prod --stack ydrsoluciones
soit db restore dbs/backup.zip --db ydr_prod --on-exists=replace --yes
soit db restore dbs/backup.zip --db test --filestore=skip --no-chown
```

* The ZIP is extracted to `.soit/tmp/restore-*` (removed afterwards) with
  zip-slip protection.
* `.sql` (plain) and `.dump`/`.backup`/`PGDMP` (custom) dumps are detected
  automatically.
* The dump is streamed to `docker compose exec -T db pg_restore|psql`.
* Success is verified by counting tables; the last log lines are shown on
  failure. Logs live in `.soit/logs/restore-*.log`.
* The filestore is synced file by file; ownership is detected from the Odoo
  image (`uid/gid` of `odoo:<version>`; version comes from `--odoo-version`
  or is inferred from the target stack's compose file), with a warning and
  exact `chown` command when not running as root.
* `odoo.conf` is converged to the new `db_name`; Odoo is restarted only when
  the config changed; health is verified.

## Certificate renewal

The certbot container has no Docker socket, so it cannot signal nginx. The
tool installs a host timer instead:

```bash
sudo soit cert install-timer            # /etc/cron.d/soit-cert-reload, every 15 min
soit cert install-timer --print-cron    # inspect without writing
sudo soit cert uninstall-timer
```

The timer runs `soit cert reload-if-changed --quiet`: it compares certificate
mtimes with `.soit/cert-reload.json` and reloads nginx only when a renewal
actually happened. The legacy `/etc/cron.d/odoo-nginx-reload` entry is reported
by `soit doctor` and can be removed once the new timer is installed.

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | Success (including “nothing to do”) |
| 1 | Error |
| 2 | Usage error |
| 3 | Drift detected (`--check`, `upgrade --check`) or `doctor --strict` warnings |

## Dry-run

`--dry-run` is global. Read-only queries (compose `ps`, `psql SELECT`,
`nginx -t`) still run so the plan reflects reality; mutations print
`+ command` instead of executing. `soit cert renew --simulate` is different: it
runs certbot's own `--dry-run`, which validates the renewal flow without
consuming rate limits.

## Legacy scripts

The four original scripts are untouched. See
[`../scripts/README-DEPRECATED.md`](../scripts/README-DEPRECATED.md) for the
mapping and the reasons they were replaced.

## Development

```bash
make test          # go test ./...
make test-race
make vet
make lint          # golangci-lint
make vuln          # govulncheck
make build
make release-snapshot
```

Layout:

```
cmd/soit            entry point
internal/cli        cobra commands
internal/app        dependency wiring
internal/config     dotenv parsing, precedence, redaction
internal/infra      root discovery, stacks, flock
internal/compose    docker compose wrapper
internal/nginx      test/reload/rollback and site lifecycle
internal/certs      certificate parsing, certbot, timer
internal/instance   full instance orchestration
internal/service    generic TLS exposure
internal/database   psql/pg_restore/pg_dump helpers
internal/backup     ZIP backups (database + filestore, infra, stacks)
internal/restore    ZIP extraction and restore flow
internal/filestore  rsync-like copy and ownership
internal/fileutil   atomic writes, markers, backups
internal/templates  embedded nginx/compose/odoo templates
internal/naming     validation shared by every command
internal/runner     the only place that executes processes
internal/ui         text/JSON output and exit codes
docs/wiki           operational wiki (install, runbook, troubleshooting)
```
