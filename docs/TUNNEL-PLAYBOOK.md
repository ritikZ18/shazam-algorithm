# Shipping an app with no server: public frontend, backend on your laptop

A playbook for the shape where you have **no budget for backend hosting** but still
want to hand someone a link that works.

The frontend deploys to any static host. The backend runs in Docker on a machine you
own and is published through a Cloudflare tunnel — an outbound connection, so no public
IP, no open port, no router configuration. The two are joined at *runtime*, not at build
time, which is the detail that makes the whole thing practical.

Written from a working implementation. Every gotcha in §5 is one that actually broke,
with the symptom it presented as, because the symptoms are almost never obviously
related to the cause.

**Stack-agnostic.** The examples are Go + React + Docker; nothing about the strategy is.

---

## 1. When this is the right shape

**Good for:** demos, portfolio pieces, showing a client, sharing with a handful of
testers, anything where the backend is expensive to host but cheap to run locally
(GPU work, large indexes, ffmpeg, local model inference).

**Not good for:** anything that needs to be up when your laptop is closed, anything
handling other people's data, anything you cannot afford to have go down without
warning.

The honest framing for whoever you share it with: *"this runs on my machine, it's up
while I'm around."*

---

## 2. The shape

```
   ┌────────────────┐        https        ┌──────────────────┐
   │  browser       │ ──────────────────► │  static host     │
   │  (anyone)      │                     │  (frontend)      │
   └────────┬───────┘                     └──────────────────┘
            │
            │  https, to a hostname the frontend learned at runtime
            ▼
   ┌────────────────────┐
   │ Cloudflare edge    │
   └────────┬───────────┘
            │  outbound tunnel, established from your machine
            ▼
   ┌────────────────────────────────────┐
   │  your laptop                       │
   │  ┌──────────────┐  ┌────────────┐  │
   │  │ cloudflared  │─►│  backend   │  │
   │  └──────────────┘  │  :5000     │  │
   │                    └────────────┘  │
   └────────────────────────────────────┘
```

Four moving parts:

| Part | Where | Notes |
| --- | --- | --- |
| Frontend | Static host (Render, Netlify, Pages, S3) | Deployed once. Never redeployed when the tunnel changes. |
| Backend | Docker on your machine | Only published to the tunnel, not to the host network. |
| `cloudflared` | Docker, same compose file | Outbound only. No inbound firewall rule. |
| Access key | Env var + the user types it once | The only thing between the URL and your disk. |

---

## 3. Quick tunnel vs named tunnel

| | Quick | Named |
| --- | --- | --- |
| Cloudflare account | not needed | needed |
| Domain | not needed | needed |
| Hostname | random, **changes on every restart** | stable |
| Lifetime | hours — Cloudflare reaps idle ones | as long as you run it |
| Setup | one command | dashboard + token |

Start with quick. Everything below assumes it, because the ephemeral hostname is what
forces the one design decision that matters (§4).

If you have a domain on Cloudflare, a named tunnel removes most of the friction and
lets you put Cloudflare Access in front, which is strictly better auth than §5.3.

---

## 4. The one design decision: resolve the backend address at runtime

**Do not bake the backend URL into the frontend build.**

A quick tunnel hands out a new random hostname every restart. If the URL is compiled in
(`VITE_API_URL` and friends), every backend restart means a rebuild and redeploy of the
frontend. That makes the arrangement not worth having.

Resolve in this order, first match wins:

1. **`?api=https://…` in the URL** — stored on arrival, so the link is needed once per
   device. This is how a fresh hostname gets adopted: paste the link into the phone.
2. **Whatever a previous visit stored** (localStorage).
3. **Build-time default** — useful for local dev.
4. **`http://localhost:<port>`** — the developer's case.

```ts
const STORAGE_KEY = 'apiUrl';

export function apiUrl(): string {
  const fromQuery = new URLSearchParams(location.search).get('api');
  if (fromQuery && isValidHttpUrl(fromQuery)) {
    localStorage.setItem(STORAGE_KEY, normalise(fromQuery));

    // Strip it from the address bar once stored. Otherwise every share of the
    // link carries your tunnel address, and it survives in browser history long
    // after the tunnel is gone.
    const clean = new URL(location.href);
    clean.searchParams.delete('api');
    history.replaceState({}, '', clean.toString());

    return normalise(fromQuery);
  }

  const stored = localStorage.getItem(STORAGE_KEY);
  if (stored && isValidHttpUrl(stored)) return normalise(stored);

  return import.meta.env.VITE_API_URL ?? 'http://localhost:5000';
}

// The value can arrive from a query parameter, which is attacker-controlled if
// someone is handed a crafted link. `javascript:` must never reach storage, let
// alone become a fetch target.
function isValidHttpUrl(candidate: string): boolean {
  try {
    const u = new URL(candidate.trim());
    return u.protocol === 'http:' || u.protocol === 'https:';
  } catch {
    return false;
  }
}
```

Give the user a way to **reset** it too (clear storage, forget the key). Without that, a
device that stored a dead hostname has no path back except devtools.

---

## 5. The gotchas

Each of these presented as something unrelated to its cause.

### 5.1 Never trust a log line for "is the tunnel up"

**Symptom:** your script prints a hostname and declares success. The link is dead for
everyone, including you.

`cloudflared` announces its assigned hostname **once**, at registration, and never
mentions it again. Cloudflare tears down idle quick tunnels after a few hours;
`cloudflared` then drops into a reconnect loop —

```
ERR failed to serve tunnel connection error="control stream encountered a failure while serving"
INF Retrying connection in up to 1m4s
```

— while that original announcement sits in the container log forever. Grepping the log
finds a hostname that has not resolved for hours.

**Fix:** the log only *nominates* a candidate. Serving a request is what promotes it.

```bash
tunnel_serves() {
  local url="$1"
  for _ in $(seq 1 10); do
    curl -fsS -m 5 -o /dev/null "$url/healthz" && return 0
    sleep 2
  done
  return 1
}

url="$(hostname_from_log)"
if ! tunnel_serves "$url"; then
  docker compose up -d --force-recreate cloudflared
  url="$(hostname_from_log)"
fi
```

A dead tunnel now fails on the machine that can fix it, instead of on the device you
sent the link to.

### 5.2 Ship health endpoints before you ship anything else

**Symptom:** the tunnel is fine, the frontend says the backend is down, and you cannot
tell which half is broken.

A container that exits on startup is indistinguishable from a misconfigured tunnel.
Neither the frontend nor `cloudflared` can tell you which. Add `/healthz` on day one,
before any real endpoint, and give the container a `HEALTHCHECK`.

Also: **do not** set `restart: unless-stopped` on a backend whose entrypoint can exit
immediately. It will loop forever while the tunnel cheerfully publishes a dead
container.

### 5.3 CORS is not authentication

**Symptom:** none. That is the problem.

CORS constrains **browsers**. Anyone with your hostname and `curl` is unaffected. If any
endpoint touches your disk, spawns a process, or costs money, a tunnel without auth is
an open door — and trycloudflare hostnames *do* get scanned.

Minimum viable auth, no user accounts needed:

```
Authorization: Bearer <shared key>
```

- Key from an env var. Empty disables the check (right for localhost, wrong otherwise).
- Compare in **constant time over digests**, not raw strings — `ConstantTimeCompare`
  returns early on a length mismatch, so raw comparison is constant-time in content but
  not in length.
- Enforce a **minimum key length at startup**, so `letmein` fails on your machine rather
  than silently protecting nothing. Generate with `openssl rand -hex 16`.
- Log rejections, but **never log the key or any prefix of it**.

The user types it once per device; store it next to the API URL.

### 5.4 Auth must run *inside* CORS, never in front of it

**Symptom:** every request fails with a generic network error. No status code, no
detail, no mention of a key. Works perfectly in `curl`.

Browsers send **no `Authorization` header on a preflight `OPTIONS`**. An auth check in
front of CORS rejects every preflight, so the real request is never sent.

```
recovery → request-id → logging → CORS → AUTH → routes
                                    ^^^^^^^^^^
                       CORS answers OPTIONS and returns before auth sees it
```

Pin it with a test that sends a preflight with no credentials and asserts it is *not*
a 401.

### 5.5 A 401 must still carry CORS headers

**Symptom:** wrong key looks like "check your internet connection".

If the 401 response lacks `Access-Control-Allow-Origin`, the browser refuses to let the
page read it. Your frontend sees a generic network failure and shows the wrong message —
so the user retries their connection instead of fixing their key.

### 5.6 Health endpoints must bypass auth

**Symptom:** the container restarts forever and looks like a crash loop.

Docker's healthcheck has no way to carry a key. Neither does `cloudflared`. Exempt
`/healthz` and `/readyz` explicitly, and keep them free of anything sensitive — liveness
should check that the process is alive and nothing else. A liveness probe that fails
when a *dependency* is down turns a brief outage into a restart loop.

### 5.7 https pages cannot open `ws://`

**Symptom:** WebSockets work locally, fail once deployed, mixed-content error in console.

The tunnel is https, so the socket must be `wss://`. Derive it, don't hardcode:

```ts
const socketUrl = apiUrl().replace(/^http/, 'ws') + path;
```

### 5.8 Set the CORS origin list to exact origins

Never `*`. A wildcard is the difference between "my frontend can call this" and "every
page on the internet can call this", and this backend is on your personal machine.
Always send `Vary: Origin`, even on a refusal, or a shared cache can serve one origin's
allow header to another. Log refusals — a browser reports a CORS rejection to JS as a
generic network error, so "works in curl, fails in the app" is nearly always this.

---

## 6. Implementation

### Compose

```yaml
services:
  backend:
    build: ./backend
    ports:
      - "5000:5000"          # host access for local dev only
    environment:
      APP_ACCESS_KEY: ${APP_ACCESS_KEY:-}
      APP_ALLOWED_ORIGINS: ${APP_ALLOWED_ORIGINS:-https://your-frontend.example}
    healthcheck:
      test: ["CMD", "curl", "-fsS", "http://localhost:5000/healthz"]
      interval: 30s

  cloudflared:
    image: cloudflare/cloudflared:latest
    profiles: [tunnel]        # off unless explicitly started
    depends_on: [backend]
    # `backend` resolves on the compose network, so the tunnel never needs the
    # port published to the host.
    command: >
      tunnel --no-autoupdate
      ${TUNNEL_TOKEN:+run --token ${TUNNEL_TOKEN}}
      ${TUNNEL_TOKEN:---url http://backend:5000}
    restart: unless-stopped
```

### One script

```bash
./run.sh              # local stack: backend detached, frontend in the foreground
./run.sh --tunnel     # publish, verify, print the link
./run.sh --doctor     # check docker, ffmpeg, ports, node version
```

The tunnel command should print, as its **last** output:

```
┌─ tunnel ─────────────────────────────────────────────

   backend   https://random-words-here.trycloudflare.com
   health    https://random-words-here.trycloudflare.com/healthz

  Send this, once per device
   link      https://your-frontend.example/?api=https://random-words-here.trycloudflare.com

  Protected — the backend refused an anonymous request. Whoever you
  share this with also needs the access key.

└──────────────────────────────────────────────────────
```

Ask the **running backend** whether it refuses an anonymous request rather than reading
your own env file. A stale container with the old environment is exactly the case that
would otherwise print a reassuring message and be wrong. Probe a real endpoint, not
`/healthz` — that one is exempt by design and would report every backend as open.

---

## 7. What to actually send someone

Two things:

1. **The link** — `https://your-frontend.example/?api=https://<tunnel>.trycloudflare.com`
   Needed once per device; after that the address is remembered.
2. **The access key** — separately, and ideally not in the same message.

And one sentence of honesty: *"this runs on my laptop, so it's up while I'm around, and
the link changes if I restart it."*

---

## 8. Running it for a day

Quick tunnels do not last. To keep a link alive for ~24 hours:

- **Keep the machine awake.** `caffeinate -s` on macOS, or disable sleep. A closed
  laptop is a dead tunnel — and worse, a *silently* dead one, since `cloudflared` will
  sit in a reconnect loop rather than exiting.
- **Expect the hostname to change** if the tunnel drops. Each change means resending the
  link. Runtime address resolution (§4) is what keeps that to a message rather than a
  redeploy.
- **Have the verify step in your startup path** (§5.1), so you find out before your users
  do.
- **Watch the logs** for the reconnect signature.

If you need it up reliably for a day or more, get a domain onto Cloudflare and use a
**named tunnel**. Stable hostname, survives restarts, and Cloudflare Access in front of
it is better auth than a shared key.

---

## 9. Checklist

Before sending anyone a link:

- [ ] Access key set, and the backend logs that auth is **on** at startup
- [ ] An anonymous request to a real endpoint returns 401 **through the tunnel**
- [ ] `/healthz` returns 200 through the tunnel without a key
- [ ] Preflight `OPTIONS` returns 204 and advertises `Authorization` in
      `Access-Control-Allow-Headers`
- [ ] A 401 carries `Access-Control-Allow-Origin`
- [ ] The frontend origin is in the allow-list, exactly, with no trailing slash
- [ ] The `?api=` link works on a device that has never visited before
- [ ] Sleep is disabled on the host
- [ ] You know how to reset a device that stored a dead address

---

## 10. Prompt version

To hand to an assistant on a fresh project:

> Set up this deployment shape: static frontend on a free host, backend in local Docker,
> joined by a Cloudflare quick tunnel.
>
> Requirements:
> - The frontend must resolve the backend address **at runtime** — `?api=` query param →
>   localStorage → build default → localhost — because a quick tunnel's hostname changes
>   on every restart and I will not redeploy the frontend for that. Strip the param from
>   the URL after storing it. Validate the scheme; reject `javascript:`.
> - Shared-key auth on every `/api/` route via `Authorization: Bearer`. Empty key
>   disables it. Constant-time comparison over SHA-256 digests. Refuse keys shorter than
>   24 characters at startup. Never log key material.
> - Auth middleware runs **inside** CORS, because browsers send no Authorization header
>   on a preflight. A 401 must still carry `Access-Control-Allow-Origin`.
> - `/healthz` and `/readyz` bypass auth — the container healthcheck cannot carry a key.
> - Exact CORS origins, never `*`. Always send `Vary: Origin`. Log refusals.
> - Derive WebSocket URLs from the API URL (`http` → `ws`), since an https page cannot
>   open a `ws://` socket.
> - One script with `--tunnel`, which must **verify the tunnel serves a request** before
>   printing the link — never trust the hostname in cloudflared's log, because it
>   announces once at registration and the line outlives the tunnel. Force-recreate and
>   retry if it does not answer.
> - The tunnel banner must state whether the backend is actually protected, determined by
>   probing a real endpoint anonymously — not by reading the env file.
>
> Write tests for: preflight with no credentials is not rejected; a 401 carries CORS
> headers; health endpoints are reachable without a key; every other route is not.
