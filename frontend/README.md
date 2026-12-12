# frontend

Browser client: capture audio from the microphone, identify it, and offer the
original recording for download.

Microphone recognition is one-shot: the browser captures up to eight seconds,
encodes mono PCM as WAV, and submits it to the same `POST /api/v1/identify`
endpoint used by file upload. The unfinished WebSocket path is reserved for
future continuous/partial recognition and is not required for the main flow.

**Stack:** Vite 7 · React 19 · TypeScript · Tailwind CSS v4
**Direction:** mobile-first. The single-column layout is the base; the
two-column engine console is the `lg:` enhancement.

## Running it

```bash
./start.sh --frontend install
./start.sh --frontend dev        # http://localhost:5173
./start.sh --frontend build
./start.sh --frontend typecheck
```

`start.sh` puts a suitable Node on PATH itself. **Node 20+ is required** —
Tailwind v4 and Vite 7 both refuse anything older, and the system Node in this
WSL image is 18 (also past end-of-life). If nvm has a newer version installed,
`start.sh` finds and uses it; otherwise it fails with the install command rather
than producing a confusing toolchain error.

Point the client at the engine with `VITE_ENGINE_URL` — see `.env.example`. When
testing on a phone this must be the host's LAN address, not `localhost`.

> **Microphone needs a secure context.** `getUserMedia` is unavailable over plain
> http except on `localhost`, so opening the dev server by LAN IP on a phone will
> hit the "needs a secure connection" state rather than a permission prompt. Use
> an https tunnel for real device testing. The file-upload path works either way,
> which is why it exists as the escape hatch from every microphone failure.

## Fonts

Two licensed variable faces are expected in `public/fonts/` and are **not** in
the repo — see [`public/fonts/README.md`](public/fonts/README.md). Without them
the fallback stack renders and nothing breaks, but the design will not look
right.

## Structure

```
frontend/
├── public/
│   ├── fonts/                  licensed woff2, downloaded separately
│   └── worklets/
│       └── capture-worklet.js  served verbatim — see note below
└── src/
    ├── components/             13 components, one concern each
    ├── hooks/                  one hook per concern, no shared store
    ├── lib/                    types, REST client, socket, formatting, storage
    └── styles/                 theme.css (tokens) + keyframes.css
```

**Why the worklet lives in `public/`.** Imported from `src` with Vite's `?url`,
it fell under the 4 KB `assetsInlineLimit` and was emitted as a
`data:text/javascript;base64,…` URI. `audioWorklet.addModule()` treats a `data:`
URL as an opaque origin and refuses it in several browsers — and the behaviour
would have flipped silently the moment the file grew past 4 KB. From `public/`
it is copied verbatim to a stable same-origin path.

## State lives in the browser

There is no in-memory store. Recognition history is persisted to `localStorage`
through `lib/storage.ts`, which is versioned and degrades to an in-memory map
when storage is unavailable (Safari private browsing throws on write). The UI
says so plainly when that happens rather than promising persistence it is not
delivering.

`usePersistentState` debounces writes, flushes on `visibilitychange` and
`pagehide` — iOS Safari frequently never fires `beforeunload` — and syncs across
tabs via the `storage` event.

Every history entry offers **Identify again** and, where a download exists,
**Download again**. Both discard the entry's prior result and any attached job
first, so a re-run is a genuinely fresh attempt rather than a refresh over stale
telemetry.

## Design system

The full handoff — colour, glass recipe, typography, motion budget, the 18-state
coverage table and the copy rules — is
[`docs/UI-DESIGN-SYSTEM.md`](../docs/UI-DESIGN-SYSTEM.md).

Three things are worth repeating because breaking them is easy:

1. **Fuchsia is signal only** — detected peaks, the winning histogram bucket,
   live progress. At most two on screen at once. A third means one of them is not
   a signal event.
2. **Glass needs all three ingredients** — something saturated behind it, the
   blur, and the 1px white inner border. Drop one and it collapses to flat
   lavender.
3. **Never put glass over the spectrogram canvas.** `backdrop-filter` repaints
   every layer beneath it, so a glass panel over a 60fps canvas costs frames. The
   desktop layout is two columns precisely so the panels sit *beside* it.

## Still to do

- The offset histogram renders whatever `Confidence.histogram` contains; the
  engine does not populate that field yet (Phase 6).
- Phase 11's WASM path — fingerprint in the browser and upload ~15 KB of hashes
  instead of ~1.7 MB of PCM. `lib/ws.ts` currently streams PCM.
- Responsive sweep and the accessibility pass have not been run against a real
  device.
