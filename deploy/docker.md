# Running it as a service

The report is a single self-contained page and `fantasy serve` is all that runs: it
refreshes on an interval, pushes changes to connected browsers over SSE, and serves the
last good copy from memory so a failed refresh never takes the page down.

## Build and run

```bash
docker build -t laliga-fantasy .
docker run -d --name laliga-fantasy \
  -p 8000:8000 \
  -v laliga-fantasy:/data \
  laliga-fantasy
```

Or with compose:

```yaml
services:
  laliga-fantasy:
    build: .
    container_name: laliga-fantasy
    restart: unless-stopped
    ports:
      - "8000:8000"
    environment:
      TZ: Europe/Madrid
      # JSON on stdout instead of the terminal format, for a log collector.
      FANTASY_LOG_JSON: "1"
      # Optional: push the same JSON straight into VictoriaLogs / Loki / anything
      # that accepts JSON lines over HTTP.
      # FANTASY_LOG_URL: "http://logs:9428/insert/jsonline?_stream_fields=service"
      # With `serve --access-port 8001`, a second door for a Cloudflare tunnel where every
      # request needs a valid Access token (health endpoints excepted); --port stays the
      # private door. All three or none; the AUD tag is on the Access app's page.
      # FANTASY_ACCESS_TEAM_DOMAIN: "<team>.cloudflareaccess.com"
      # FANTASY_ACCESS_AUD: "<application audience tag>"
      # Who may sign in: LaLiga user ids or emails, comma separated, or "*". Unset, the users
      # of the accounts already saved, or the first login on a fresh install.
      # FANTASY_ALLOW: "me@example.com"
      # The key that seals the sessions on disk (32 bytes, base64 or hex). Unset, it is
      # generated into /data/secret.key, beside what it seals.
      # FANTASY_SECRET_KEY: ${FANTASY_SECRET_KEY}
    volumes:
      # Session, cache, favourites, standing instructions and the report all live
      # here. The session (and its key, unless given above) cannot be regenerated.
      - laliga-fantasy:/data

volumes:
  laliga-fantasy:
```

The image sets `FANTASY_DATA_DIR=/data`, which collapses config, state and cache into that
one directory so there is a single volume to mount. Outside a container the files follow the
XDG spec instead — see [Where things live](../docs/data.md).

Sessions are encrypted at rest (see [Encrypted at rest](../docs/login.md#encrypted-at-rest)). With
no `FANTASY_SECRET_KEY` the key is `/data/secret.key`, in the same volume, so a copy of the
volume still opens them. Set the variable from a secrets manager to keep the key off the volume,
and back the key up either way: losing it means logging in again.

The image is a two-stage build: `golang:1.26-alpine` compiles a static binary, `alpine:3.21`
carries it plus the page's assets and `tzdata`, so `date` in a shell there answers the same
hour the engine does. The Go side downloads nothing, so it builds anywhere, ARM included, and
the result is about 26 MB.

## The session

**Just open the page.** With no session, `/` serves the login instead of the report: it prints
the authorize URL, you sign in, the browser fails to open `authredirect://…` — which is
expected — and you paste the address bar back into the box. The container exchanges the code,
stores `tokens.json` at `0600` and builds the world. It also accepts a whole `tokens.json`
pasted in, and checks it against `/user/me` before accepting it, so a session that cannot read
anything is rejected there and then rather than hours later.

The league resolves itself afterwards, so there is nothing to configure before the first run.

The two older ways still work. **Copy the file into the volume**:

```bash
./fantasy auth browser
./fantasy auth code '<the redirect URL>'
./fantasy auth export > tokens.json
docker cp tokens.json laliga-fantasy:/data/tokens.json && rm tokens.json
```

The exported file is plaintext, and the container seals it on its first read. Copying the
sealed file instead works only when both sides share the key.

**Or pass it in the environment**, which is friendlier to a secrets manager:

```yaml
environment:
  # The whole tokens.json (`fantasy auth export`)...
  FANTASY_TOKENS: ${FANTASY_TOKENS}
  # ...or just the refresh token, exchanged on startup.
  # FANTASY_REFRESH_TOKEN: ${FANTASY_REFRESH_TOKEN}
```

Either variable is read **only when no token file exists**, is written to the volume at
`0600`, and rotation takes over from there — the refresh token changes on renewal, so the
variable goes stale and the file is the truth. You can drop it after the first start.

From then on the refresh token keeps the session alive, the same way the official app
does. `/healthz` reports how much life it has left, so a blackbox probe against it turns
"my token died" into an alert instead of a surprise.

## Endpoints

| Path | Purpose |
|---|---|
| `/` | the page: a shell the browser draws from the views it carries |
| `/api/state` | everything as JSON |
| `/api/lineup` | the lineup, formations and the bench |
| `/api/player/{id}` | one player: stats, value history and the actions available now |
| `/api/events` | SSE stream: a message whenever the state version moves |
| `/api/views` | every tab as data, with the live balance; asked again on each new version |
| `/healthz` | `200` while a recent document is being served (`ok`, or `stale` when the last refresh failed), `503` once it is older than 30 minutes; includes session TTL |
| `/refresh` | force a refresh now |
| `/api/session` | POST the pasted redirect (or a `tokens.json`) when there is no session |
| `/api/bid/prepare` · `/api/bid/confirm` | the two steps of every operation that moves money |
| `/api/always` · `/api/raid` · `/api/autoshield` · `/api/favourite` | standing instructions and stars |
| `/api/raise/schedule` · `/api/raise/cancel` | book a clause raise for an hour, or call it off |

## What it is allowed to do

By default the page can bid, sell, accept offers and pay clauses, and it carries out the
standing instructions (keep-listed, scheduled clause raids) on its own — that is what they
are for, since a clause opens when it opens.

Two things it also does unasked, because both are free and neither can be got wrong: it claims
the daily reward, and it fixes the lineup when the saved one fields fewer than eleven who can
play — a formation with more slots than you have players for that line, or a starter who is
injured or sanctioned. It only ever moves in the direction of more players on the pitch, so a
lineup that already fields eleven available players is left exactly as you set it.

| Flag | Effect |
|---|---|
| *(none)* | buttons work, standing instructions execute, reward and lineup are fixed |
| `--no-auto` | buttons work, standing instructions are shown but not executed; reward and lineup are left alone |
| `--read-only` | nothing that moves money is possible |

Writes go through a two-step confirmation with a single-use token, and the standing
instructions only ever touch players you named explicitly, never below a floor you set.

**Keep it off the open internet.** Anyone who can reach the page can spend your money. A
private network (a tailnet, a VPN) is the minimum, with basic auth on top if more than one
person can reach it; do not expose it to the internet.
