# Deployment

## Recommended portfolio deployment: Render

For the current architecture, deploy two resources from the root
`render.yaml`:

```text
Render static CDN                 Render web service
┌────────────────────┐  HTTPS   ┌──────────────────────────┐
│ React/Vite frontend│─────────▶│ Go engine + FFmpeg       │
│ signalindex        │   WSS    │ single instance          │
└────────────────────┘          ├──────────────────────────┤
                              │ /data persistent disk    │
                              │ index.db + downloads     │
                              └──────────────────────────┘
```

This is deliberately a single engine instance. SQLite and the attached disk are
local to one service; attempting horizontal scaling would create separate,
inconsistent indexes. Move to Postgres/object storage before adding instances.

### Deploy

1. Merge the deployment files to the branch you want Render to track.
2. In Render, choose **New → Blueprint** and select this repository.
3. Render reads `render.yaml` and proposes:
   - `signalindex`: a static Vite site
   - `signalindex-engine`: the Docker engine with a 5 GB disk at `/data`
4. Supply the two prompted variables:
   - frontend `VITE_ENGINE_URL=https://<engine-name>.onrender.com`
   - engine `SHAZAM_ALLOWED_ORIGINS=https://<frontend-name>.onrender.com`
5. Keep the generated `SHAZAM_ACCESS_KEY` private. It protects destructive
   administrative routes only; portfolio visitors never enter or receive it.
6. Confirm:

```bash
curl https://<engine-name>.onrender.com/healthz
curl https://<engine-name>.onrender.com/readyz
```

The engine image follows the platform-provided `PORT`, while local Docker
continues to use 5000.

### Populate the index

The persistent disk starts empty. Upload a licensed test corpus to
`/data/corpus` using Render's SSH/SCP access, then open the service Shell:

```bash
engine index /data/corpus
engine stats -songs
```

The resulting `/data/index.db` survives deploys and restarts. Keep the source
corpus only if you need to rebuild the index; otherwise remove it after verifying
the database and retaining an external backup.

### Operational limits

- A Render persistent disk requires a paid service.
- The disk allows only one service instance and prevents zero-downtime deploys.
- WebSockets reconnect during deploys because the old instance shuts down.
- The current `/api/v1/identify` route is suitable for demos; ingestion should
  remain an operator action until job limits and authorization are implemented.
- Back up `/data/index.db`; provider snapshots are not a substitute for a tested
  application-level restore.

## Alternative: frontend hosted, engine at home

The engine needs CPU, disk, ffmpeg and yt-dlp. Hosting that costs money. The
frontend is a pile of static files that any CDN serves free.

So: deploy the frontend, keep the engine on a machine you already own, and join
them with a Cloudflare tunnel.

```
Cloudflare Pages            Cloudflare edge            your machine
┌────────────────┐         ┌──────────────┐          ┌──────────────────────┐
│ vite build     │ ─https─▶│              │          │ cloudflared (docker) │
│ (static files) │ ─wss───▶│    tunnel    │◀─────────│ engine :5000         │
└────────────────┘         └──────────────┘ outbound │ data/  index.db      │
                                             only     └──────────────────────┘
```

The tunnel dials **out** from your machine. No port forwarding, no static IP, no
firewall rules, and nothing listening on your router.

---

## 1. Start the tunnel

```bash
./start.sh --tunnel
```

That brings the engine up and attaches `cloudflared`, then prints the public
address.

### Quick tunnel (no account, no domain)

The default. You get a random `https://<words>.trycloudflare.com` and it is
**different every time the container restarts**.

This is why the frontend resolves the engine address at runtime instead of baking
it into the build — otherwise every restart would mean a rebuild and redeploy.
Adopt a new address either way:

```
https://your-frontend.pages.dev/?engine=https://new-name.trycloudflare.com
```

It is stored on first load and the parameter is stripped from the address bar, so
the link is only needed once per device. There is also a **Set address** button on
the connection-error banner.

### Named tunnel (stable hostname, needs a domain on Cloudflare)

Create the tunnel in the Cloudflare dashboard, map a hostname to
`http://engine:5000`, then:

```bash
export TUNNEL_TOKEN='eyJhIjoi…'
./start.sh --tunnel
```

The hostname survives restarts, so it can go straight into `VITE_ENGINE_URL` at
build time and the runtime override becomes unnecessary. **Prefer this** if you
own a domain — it also unlocks Cloudflare Access (§4).

---

## 2. Deploy the frontend

Any static host. Cloudflare Pages pairs naturally with the tunnel:

```
build command       npm run build
build output        dist
root directory      frontend
node version        20 or newer          ← Tailwind v4 and Vite 7 both refuse 18
environment         VITE_ENGINE_URL=https://your-tunnel-hostname
```

`VITE_ENGINE_URL` is only a default; anything stored at runtime wins over it.

**Never put a secret in a `VITE_` variable.** They are compiled into the bundle
and served to every visitor. That constraint shapes the auth design in §5.

---

## 3. CORS — required before any of this works

The frontend is on `pages.dev`, the engine on `trycloudflare.com`. Different
origins, so the browser will block every request until the engine says otherwise.

Phase 8 must send, on every API response **and** on the `OPTIONS` preflight:

```
Access-Control-Allow-Origin: https://your-frontend.pages.dev
Access-Control-Allow-Methods: GET, POST, OPTIONS
Access-Control-Allow-Headers: Content-Type, Authorization
Access-Control-Max-Age: 86400
```

Allow a specific origin, not `*`. With credentials in play `*` is rejected by the
browser anyway, and it would let any site on the internet drive your engine.

A browser reports a CORS rejection to JavaScript as a generic network failure —
indistinguishable from the engine being down. If the app says "can't reach the
engine" while `curl` works, check the browser console: that asymmetry is almost
always CORS.

WebSockets do not use CORS. They send an `Origin` header instead, and the server
has to check it — see §5.

---

## 4. Before you share the URL

A tunnel makes your machine reachable by anyone who has the address, and
`trycloudflare.com` hostnames **do** get scanned. The exposure is not theoretical:

| Endpoint | What an anonymous caller gets |
| --- | --- |
| `POST /api/v1/identify` | 32 MB uploads, ffmpeg and FFT on your CPU |
| `POST /api/v1/songs/{id}/download` | **yt-dlp running on your machine, writing to your disk** |
| `WS /api/v1/stream` | An open socket per connection, unbounded |

The download endpoint is the one that matters. It spawns a process and fills a
disk you own.

**The zero-code option:** with a named tunnel, put Cloudflare Access in front of
the hostname. Free for up to 50 users, gives you email one-time-codes or Google
sign-in, and nothing reaches your machine until Cloudflare has authenticated the
caller. If all you want is a gate, stop here — you do not need §5.

§5 exists because per-user history and per-user sessions need the app to know
*who* someone is, not just *that* they got past a door. The two compose: Access as
the outer gate, app accounts for identity.

---

## 5. Application auth

The intended scheme, with the parameters corrected. Not yet built — it lands with
the Phase 8 API.

```
  planned: master key  ──▶  choose a username  ──▶  issued an access code
  (you share)        (once, per person)      (their password, from then on)

  returning:   username + access code  ──▶  JWT  ──▶  Authorization: Bearer …
```

### Entropy — the part that has to be right

Two numbers in the original sketch would not have survived contact with a scanner.

**The master key must be ~128 bits, not 24 bits.** 24 bits is 16.7 million
possibilities: a laptop tries that in seconds. Generate it properly:

```bash
openssl rand -base64 32     # ~192 bits
```

You type this once per person. Length costs you nothing.

**Prefer 8 base32 characters over 8 digits.** Identical to type, vastly stronger:

| Access code | Combinations | Entropy |
| --- | --- | --- |
| 8 digits | 10⁸ = 100 million | ~26.6 bits |
| 8 base32 chars | 32⁸ = 1.1 trillion | 40 bits |

Same eight keystrokes, **13,000× the search space**. Use Crockford base32 —
excludes `I`, `L`, `O`, `U`, so nothing is ambiguous when read aloud or typed.

If you keep 8 digits, rate limiting stops being a nice-to-have and becomes the
only thing standing between an attacker and an account.

### Rate limiting is not optional

Per username **and** per IP, on both the master-key and the login endpoints:

- 5 failed attempts → 15 minute lockout for that username
- exponential backoff per IP
- log every failure with a timestamp

Without this, 8 digits at 1,000 requests/second falls in about a day.

### Storing the code

Hash with **argon2id** (`golang.org/x/crypto/argon2`) or bcrypt. Never plaintext,
never SHA-256 — a fast hash over a 10⁸ space is a rainbow table.

```sql
CREATE TABLE users (
  id          INTEGER PRIMARY KEY,
  username    TEXT NOT NULL UNIQUE COLLATE NOCASE,
  code_hash   TEXT NOT NULL,        -- argon2id, includes its own salt
  created_at  INTEGER NOT NULL,
  last_seen   INTEGER,
  locked_until INTEGER              -- rate-limit state
);
```

`COLLATE NOCASE` so `Ritik` and `ritik` cannot both be registered.

### The session token

HS256 JWT signed with a server-side secret from `SHAZAM_JWT_SECRET`. Keep the
claims minimal — `sub`, `iat`, `exp` — and give it a real expiry (7 days is
reasonable here) rather than making it immortal.

Store it in `localStorage` and send `Authorization: Bearer …`. The alternative,
an httpOnly cookie, is better against XSS but needs `SameSite=None; Secure` plus
credentialed CORS across two origins, and gains little for a personal deployment.

### WebSockets cannot send an Authorization header

The browser `WebSocket` constructor takes a URL and nothing else. Putting the JWT
in the query string leaks it into every proxy log along the way.

The standard fix is a short-lived ticket:

```
GET  /api/v1/stream/ticket      Authorization: Bearer <jwt>   →  { ticket, expiresIn: 30 }
WS   /api/v1/stream?ticket=…    single use, 30 second TTL
```

The server must also check the `Origin` header on the upgrade — WebSockets are
exempt from CORS, so without that check any page on the internet can open a
socket to your engine using a logged-in user's browser.

### Endpoints

```
POST /api/v1/auth/register   { masterKey, username }  → { accessCode, token }
POST /api/v1/auth/login      { username, accessCode } → { token }
GET  /api/v1/auth/me         Bearer                   → { username, createdAt }
```

`accessCode` is returned **once**, at registration. Store only the hash, so a lost
code means an admin reset rather than a lookup.

Both register and login should take the same amount of time whether or not the
username exists. A response that is measurably faster for unknown users is a way
to enumerate accounts.

---

## 6. Checklist before sharing an address

- [ ] CORS restricted to the exact frontend origin, not `*`
- [ ] `Origin` checked on the WebSocket upgrade
- [ ] Auth on every route except `/healthz`
- [ ] Rate limiting on the auth endpoints
- [ ] Access codes argon2id-hashed
- [ ] `SHAZAM_JWT_SECRET` set, and not committed
- [ ] Download directory on a disk with room to lose
- [ ] A cap on concurrent download jobs
- [ ] `./start.sh --logs-tunnel` checked for traffic you did not make

---

## 7. Known limits of this shape

**Your machine is the server.** Lid closed, engine down. The frontend already
handles this — it shows the unreachable state rather than hanging — but there is
no failover, because there is nothing to fail over to.

**Quick tunnel URLs rotate.** Every restart. The runtime override makes that
survivable, not invisible. A named tunnel fixes it properly.

**Latency is your upstream.** Recognition streams PCM over the socket. On a slow
home connection the ring buffer in `lib/ws.ts` drops the oldest frames, which
degrades match quality rather than stalling — but the Phase 11 WASM path is the
real fix: fingerprint in the browser and send ~15 KB of hashes instead of ~1.7 MB
of audio, about a 100× reduction.

**Cloudflare's free tier is for websites.** Sustained high-volume audio streaming
through a quick tunnel is not what it is for. Fine for personal use; do not point
a crowd at it.
