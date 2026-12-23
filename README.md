# PAC-Server

PAC-Server serves Proxy Auto Config files based on the client's source IP or a static request path. It maps IP networks and paths to PAC templates, supports template variables inside PAC files, and exposes request and event logging for operations work.

## What It Does

- Serves different PAC files by client network
- Serves fixed PAC files for static paths such as `/wpad.dat`
- Resolves requests through a zone-to-template lookup tree
- Supports IPv4 only: the listener binds IPv4 only and zones must be IPv4 networks
- Renders PAC templates with `Filename` and `Contact`
- Exposes Prometheus metrics when enabled
- Supports reload without restarting the server; invalid data is never activated
- Keeps the last valid data on disk, so a broken edit plus a reboot cannot take it down
- Logs every request to the access log and errors or panics to the event log

Day-to-day operation and hotfixes are covered in [ADMIN.md](ADMIN.md).

## Runtime Modes

The binary supports five flags:

```bash
pacserver --serve
pacserver --test
pacserver --test-prod
pacserver --reload
pacserver --version
```

- `--serve` loads the data (see [Staging and Prod](#staging-and-prod)) and starts the single listener that serves PAC lookups, the admin UI, and metrics. On `SIGINT`/`SIGTERM` it stops accepting connections and waits up to 10 seconds for in-flight requests before exiting.
- `--test` validates the staging data and exits non-zero on any problem. It is strict regardless of `ignoreMinors` and changes nothing on disk.
- `--test-prod` does the same for the prod data.
- `--reload` POSTs to `/admin/reload` on the configured `port` using the configured admin secret. The running server validates staging and rolls it to prod; on rejection the command prints the reason and exits non-zero. The caller's source network must be listed in `adminACLs` (the default `127.0.0.1/32` covers local use).
- `--version` prints the application version and exits.

All commands read `config.yaml` from the current working directory; only `--serve` writes the event log file, the others log to stdout.

## Staging and Prod

The PAC data (zones, routes, PAC templates, default PAC) lives in two directories with the same layout:

- **staging** (`stagingDir`) is where CI/CD and operators write changes. The server only reads it.
- **prod** (`prodDir`) holds the last staging content that passed validation. Only the server writes it.

Rolling staging to prod (on startup and on every reload):

1. Copy the staging inputs to `<prodDir>.tmp`, syncing each file to disk
2. Validate the copy: unreadable inputs are always rejected; minor problems (invalid lines, unknown PAC references, broken templates) are rejected unless `ignoreMinors` is set
3. Swap the copy into place (`prod` → `prod.old`, `prod.tmp` → `prod`, remove `prod.old`) and activate it in memory

Because the copy is what gets validated, an edit landing in staging mid-reload can never reach prod unvalidated. If anything fails, prod on disk and the served data stay untouched.

On startup, if staging is rejected, the server serves prod instead, logs an error, and sets the `app_staging_rejected` metric to `1`. It refuses to start only when neither staging nor prod can be loaded. A crash during the directory swap leaves only `prod.old`, which is moved back on the next start. A rejected reload sets the same metric; a successful reload clears it.

## Request Flow

Every PAC request goes through four steps:

1. **Extract features**: socket source IP, the first `X-Forwarded-For` hop, and the request path (plus an explicit network in the path, for admin debug lookups only)
2. **Choose the lookup key**: the request path as a static route, and the client network (explicit debug network, else `X-Forwarded-For`, else source IP)
3. **Resolve the PAC**: a matching static route wins; otherwise, or on a route miss, the most specific zone for the client network is used, falling back to the default PAC
4. **Serve it**: the plain PAC on public routes, or a JSON debug view on the admin lookup

## Request Routes

- Paths listed in `routes.csv` serve their configured PAC (including `/wpad.dat`)
- Any other path (including `/`) resolves the best PAC for the client IP

The client IP is the first hop of `X-Forwarded-For` when present, otherwise the socket source IP. Besides the standard `,` separator, the header may use `-` or `;`, because some reverse proxies send values such as `<ip>-<user>`. Non-IPv4 values are ignored.

Public routes never return debug output. Use the admin lookup below for that.

## Admin Routes

- `GET /admin` renders the admin UI or a login prompt. The UI shows the lookup debug, a "Validate staging and roll to prod" button (same as `--reload`), a warning while staging is rejected, and a metrics overview with tables
- `POST /admin/login` stores the admin secret in a cookie
- `POST /admin/reload` validates staging and rolls it to prod; answers `204` on success or `422` with the rejection reason
- `GET /pac/*` performs a debug PAC lookup after stripping the `/pac` prefix (used by the admin UI's "Lookup debug" form):
  - `/pac/<ip>` looks up a specific IPv4 address as `/32`
  - `/pac/<ip>/<prefix>` looks up a specific IPv4 network
  - `/pac/<partial-ip>` such as `/pac/10.43` looks up the network covered by the given octets (`10.43.0.0/16`)
  - `/pac/<route>` such as `/pac/wpad.dat` looks up a static route
  - `/pac/` looks up the caller's own address

  The response is JSON following the four request steps:

  ```json
  {
    "request":   { "path": "/10.43.123.5", "source_ip": "192.0.2.1", "forwarded_ip": "", "path_network": "10.43.123.5/32" },
    "key":       { "route": "", "network": "10.43.123.5/32" },
    "match":     { "kind": "zone", "network": "10.43.123.0/24", "pac": "project-1337.pac", "comment": "..." },
    "tree_path": [ { "kind": "default", "network": "0.0.0.0/0", "pac": "default.pac" }, "...", "<the match>" ],
    "pac":       "<rendered PAC body>"
  }
  ```

  `match.kind` is `route`, `zone`, or `default`; `tree_path` is empty for route hits. If no PAC can be resolved, the status is `500`, `match` is `null`, and `error` explains why.
- `GET /metrics` exposes Prometheus metrics when `prometheusEnabled` is set

All admin routes live on the same listener as the PAC lookups. Every request on these routes first has its socket source address checked against the networks in `adminACLs` (`X-Forwarded-For` is not considered), and a non-matching source gets a 403. The admin UI, login, and reload endpoints additionally require the configured `adminSecret`, sent as the `X-Admin-Secret` header or the login cookie. Prometheus request metrics observe all traffic on the shared listener, including admin requests.

## Configuration

The application expects `config.yaml` in the current working directory.

| Field               | Type   | Default                  | Description                                             |
|---------------------|--------|--------------------------|---------------------------------------------------------|
| `stagingDir`        | string | `data/staging`           | Data directory written by CI/CD and operators           |
| `prodDir`           | string | `data/prod`              | Last validated data, written by the server only; must not be nested with `stagingDir`. `<prodDir>.tmp` and `<prodDir>.old` are used next to it |
| `ipMapFile`         | string | `zones.csv`              | CSV file mapping IP networks to PAC files               |
| `routeMapFile`      | string | `routes.csv`             | CSV file mapping request paths to PAC files             |
| `defaultPACFile`    | string | `default.pac`            | PAC served when no zone matches                         |
| `contactInfo`       | string | `Your Help Desk`         | Contact text injected into PAC templates                |
| `accessLogFile`     | string | `access.log`             | JSON-lines request access log file                      |
| `eventLogFile`      | string | `event.log`              | Application event log file                              |
| `port`              | uint16 | `8080`                   | Listener port for PAC, admin, and metrics               |
| `adminACLs`         | list   | `127.0.0.1/32`           | Source networks allowed on the admin routes; a legacy comma-separated string is also accepted |
| `adminSecret`       | string | empty                    | Shared secret for admin and reload endpoints            |
| `prometheusEnabled` | bool   | `false`                  | Enable Prometheus metrics                               |
| `prometheusPath`    | string | `/metrics`               | Metrics endpoint path                                   |
| `ignoreMinors`      | bool   | `false`                  | Accept staging on startup/reload despite minor problems (invalid lines, unknown PAC references, broken templates); the affected entries are skipped. Unreadable inputs are always rejected. Keep `false` in production |
| `loglevel`          | string | `INFO`                   | Event-log level: `DEBUG`, `INFO`, `WARN`, or `ERROR`    |

`ipMapFile`, `routeMapFile`, and `defaultPACFile` are relative paths inside `stagingDir` and `prodDir` and must not leave them.
PAC references in both CSV files are also relative to those directories; `pacs/` is an optional organizational subdirectory.
All files in staging are copied to prod. The data files are not checked when the config is loaded, so a broken staging can still fall back to prod.

## Zones CSV

The zones file is a CSV with an optional commented header. Blank lines and lines starting with `//` or `#` are ignored. Each line is parsed on its own, so an invalid line is reported and skipped without affecting the others.

| Column | Type | Description |
| --- | --- | --- |
| `0` | ip | IPv4 network address (host bits are masked off) |
| `1` | int | CIDR prefix length (`0`-`32`) |
| `2` | file | PAC file path relative to the data directory |
| `3` | text | Optional comment |

Example:

```csv
# network address, CIDR prefix length, PAC file, optional comment
192.168.1.0,24,default.pac
10.0.0.0,8,internal.pac
172.16.0.0,16,vpn.pac, VPN clients
```

If the same network is listed more than once, the last entry wins and a warning is logged. Duplicates do not count as load problems.

## Routes CSV

The routes file is a CSV using `path, PAC file, optional comment`, with an optional commented header and the same blank-line, comment, and per-line error handling as the zones file. Paths may be written with or without surrounding slashes and match case-insensitively. A path listed more than once uses the last entry and logs a warning. For example:

```csv
# path, PAC file, optional comment
# discovery
wpad.dat, wpad.dat, WPAD discovery route
team/proxy.pac, other/team.pac
```

## PAC Templates

PAC templates are rendered with the following variables:

| Variable | Meaning |
| --- | --- |
| `Filename` | Relative PAC filename |
| `Contact` | Contact text from `config.yaml` |

Example:

```js
// This is the {{ .Filename }} PAC file
// For changes please reach out to {{ .Contact }}

function FindProxyForURL(url, host) {
    return "DIRECT";
}
```

## Logging And Diagnostics

- Every request is written to the access log as a single JSON line (see [Access Log](#access-log)).
- Application logs go to stdout and the event log when serving.
- Unexpected panics are recovered and logged with a stack trace.
- Request handler errors and admin reload client failures are logged with contextual stack traces.
- Load problems name the file relative to the data directory and the line, e.g. `zones.csv line 11: ...`.
- The `app_staging_rejected` metric is `1` while the server serves older data because staging was rejected; alert on it.

## Access Log

One JSON line per request. Request fields are always present (`host`, `xff`, and `user_agent` only when sent); the lookup fields appear only for PAC lookups and are omitted when empty.

| Field | Meaning |
| --- | --- |
| `timestamp`, `method`, `host`, `path` | Request time (UTC) and request line; `path` is the full path, e.g. `/pac/10.43.1.7` |
| `status`, `latency_ms`, `response_bytes` | Final status (also for errors), handling time, uncompressed response size |
| `src_ip`, `xff`, `user_agent` | Socket source address, raw `X-Forwarded-For` header, `User-Agent` |
| `forwarded_ip` | 1. Extracted: first valid IPv4 hop of `X-Forwarded-For` |
| `path_network` | 1. Extracted: network named in an admin `/pac/` path (`invalid` for a bad prefix length) |
| `lookup_route`, `lookup_network` | 2. Chosen key: static route tried first, network for the zone lookup |
| `match_kind`, `match_route`, `match_network` | 3. Matched rule: `route`, `zone`, or `default`, with the route or zone network |
| `pac` | 4. PAC file served (empty if none could be resolved) |
| `debug` | `true` for admin `/pac/` lookups |

Example:

```json
{"timestamp":"2026-12-09T19:13:19.195Z","method":"GET","host":"wpad.example.com","path":"/","status":200,"latency_ms":0.084,"response_bytes":201,"src_ip":"10.0.0.5","xff":"172.16.1.9, 10.0.0.1","user_agent":"Mozilla/5.0 ...","forwarded_ip":"172.16.1.9","lookup_network":"172.16.1.9/32","match_kind":"zone","match_network":"172.16.1.0/24","pac":"countries/usa.pac"}
```

## Flow

The current startup flow is:

1. Load and validate `config.yaml`
2. `--reload`: ask the running server to roll staging to prod, report its verdict
3. `--test` / `--test-prod`: validate staging / prod and exit
4. `--serve`: roll staging to prod (falling back to prod if staging is rejected), then start the single listener

The flow diagram in `docs/flow.drawio` shows this flow, the "roll staging to prod" subroutine, reloads while serving, graceful shutdown, and the four-step request handling.

## Installation

Release assets also include `ADMIN.md` for day-to-day operation and hotfixes.

Download the latest Linux binary tagged with its release version:

```bash
VERSION=$(basename "$(curl -fsSLI -o /dev/null -w '%{url_effective}' https://github.com/timeforaninja/pacserver/releases/latest)")
curl -fsSL -o "pacserver-linux-amd64-${VERSION}" "https://github.com/timeforaninja/pacserver/releases/download/${VERSION}/pacserver-linux-amd64"
chmod +x "pacserver-linux-amd64-${VERSION}"
```

## Building

```bash
go build -o pacserver ./cmd/pacserver.go
```

## Testing

```bash
go test ./...
```

## Project Layout

```text
pacserver/
├── cmd/           # CLI entrypoint
├── internal/      # Server bootstrap, config, storage, and request routing
├── internal/admin/  # Admin UI and reload endpoints
├── pkg/acl/       # Source-IP ACL middleware for protecting routes
├── pkg/IPLUT/     # Generic IP lookup tree (on net/netip prefixes)
├── pkg/utils/     # Shared helpers
├── docs/          # Flow diagram and docs assets
├── demo_files/    # Example zones and PAC files (the demo config's staging dir)
├── README.md      # Architecture, configuration, development
└── ADMIN.md       # Day-to-day operation and hotfixes
```
