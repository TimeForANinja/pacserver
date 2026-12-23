# PAC-Server Operations

Day-to-day operation and hotfixes. For architecture, all config fields, and development see [README.md](README.md).

## Where Things Are

All paths come from `config.yaml` in the server's working directory. Run every `pacserver` command from that directory.

| What | Config field | Notes |
| --- | --- | --- |
| Staging data | `stagingDir` | **Edit here.** Written by CI/CD and by you. |
| Prod data | `prodDir` | Last validated data, written by the server. **Never edit.** |
| Event log | `eventLogFile` | Reloads, rejections, and load problems with file and line |
| Access log | `accessLogFile` | One JSON line per request with the full decision: client IPs, chosen key, matched rule, served PAC (fields in the README) |

Both data directories have the same layout (defaults shown):

```text
zones.csv        # ip, prefix, pac[, comment]
routes.csv       # path, pac[, comment]
pacs/            # PAC templates; pacs/default.pac is served when no zone matches
```

## Commands

| Command | What it does |
| --- | --- |
| `pacserver --test` | Validates staging. Strict, read-only, exit code `1` on any problem. |
| `pacserver --test-prod` | Validates prod the same way. |
| `pacserver --reload` | The running server validates staging and, only if valid, copies it to prod and serves it. Exit code `1` with the reason if rejected; nothing changes then. |
| `pacserver --serve` | Starts the server (normally done by the service manager). `SIGTERM` drains open requests for up to 10 seconds. |
| `pacserver --version` | Prints the application version and exits. |

`--reload` must run on the server host: it calls `127.0.0.1`, which must be in `adminACLs`, and uses `adminSecret` from `config.yaml`.

## Hotfix Over SSH

1. `cd` to the server's working directory.
2. Edit the files in the staging directory.
3. Run `pacserver --test`. Fix the reported lines (e.g. `zones.csv line 11: ...`) until it passes.
4. Run `pacserver --reload` (or press **Validate staging and roll to prod** in the admin UI). On success the change is live and copied to prod.
5. Verify the result (see [Checking What a Client Gets](#checking-what-a-client-gets)).
6. Put the same change into the CI/CD source, or the next deployment overwrites your hotfix.

## Undo a Staging Edit

Prod always holds exactly what was last loaded successfully. To throw away edits in staging that never went live, copy prod back over staging:

```bash
cp -a <prodDir>/. <stagingDir>/
pacserver --test
```

To roll back a change that is already live, restore the previous version in staging (redeploy it, or edit it back) and run `pacserver --reload`. There is no older copy than prod.

## Checking What a Client Gets

From a network listed in `adminACLs`:

- Open `http://<host>:<port>/admin` and use **Lookup debug** (log in with `adminSecret`). It shows the request as the server saw it, the lookup key, the matched rule, the zone-tree path, and the PAC. Or
- `curl http://<host>:<port>/pac/<ip>`. This also works with a network (`/pac/10.43.0.0/16`, `/pac/10.43`) or a route (`/pac/wpad.dat`).

`curl` returns the same information as JSON. The public URLs never return debug output.

## File Format Quick Reference

- Blank lines and lines starting with `#` or `//` are ignored.
- `zones.csv`: `10.43.0.0, 16, pacs/germany.pac, optional comment`. IPv4 only; the PAC path is relative to the staging or prod directory. The most specific matching zone wins.
- `routes.csv`: `wpad.dat, pacs/wpad.dat, optional comment`. PAC paths are relative to the data directory; request paths are case-insensitive, and a route wins over the zones for that path.
- A network or route listed twice: the last entry wins and a warning is logged. This does not block a reload.
- Clients are identified by the first `X-Forwarded-For` hop (separated by `,`, `-` or `;`), otherwise by the source IP.

## When Something Goes Wrong

| Situation | What the server does | What you do |
| --- | --- | --- |
| `--reload` rejected | Keeps serving the previous data; prod is untouched; `app_staging_rejected` = `1` | Read the reason / event log, fix staging, `--test`, `--reload` |
| Restart with broken staging | Serves prod, logs `Staging rejected at startup`, `app_staging_rejected` = `1` | Fix staging, `--test`, `--reload` |
| Restart with valid staging that was never reloaded | **Rolls it to prod and serves it** | Don't leave unfinished edits in staging |
| Server does not start: `neither staging (...) nor prod (...) could be loaded` | Refuses to start | Fix staging until `--test` passes, then start again |
| Leftover `<prodDir>.tmp` or `<prodDir>.old` | Cleaned up or restored automatically on the next reload/start | Nothing |

Alert on `app_staging_rejected == 1`: the server is up but serves older data than staging holds. The admin UI shows a red banner in the same case.

With `ignoreMinors: true`, startup and reload accept staging with minor problems and skip the broken entries, while `--test` still reports them. Keep `ignoreMinors: false` in production.
