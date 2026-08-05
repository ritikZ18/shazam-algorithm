# frontend

Browser client: capture audio from the microphone, identify it, and offer the
original recording for download.

> **Status:** scaffolded only. UI design is deliberately deferred — see
> [docs/PLAN.md](../docs/PLAN.md), Phase 11.

## Intended structure

```
frontend/
├── public/            # static assets; also where fingerprint.wasm is served from
└── src/
    ├── components/    # UI components
    ├── hooks/         # useMicrophone, useRecognition, useDownload
    ├── lib/           # API client, WebSocket protocol, WASM loader
    └── styles/
```

## The three screens

1. **Listen** — tap to record, waveform animation, confidence meter that climbs
   as the WebSocket returns interim results.
2. **Result** — matched track with artwork, artist, timestamp within the song,
   and a **Download original** button wired to
   `POST /api/v1/songs/{id}/download`, then polling `GET /api/v1/downloads/{job}`
   for progress.
3. **History** — previous matches, re-downloadable.

## Decisions still open

| Decision | Options | Notes |
| --- | --- | --- |
| Framework | React + Vite, SvelteKit | Vite either way; Svelte is lighter for a 3-screen app |
| Styling | Tailwind, CSS modules | |
| State | Zustand, Context | Small surface, probably Context is enough |

## Why WASM matters here

The mic produces ~1.7 MB of PCM for a 10-second clip. Fingerprinting it in the
browser first reduces that to roughly 15 KB of hashes — about 100× less to
upload, noticeably faster on a phone connection, and raw audio never leaves the
device. The same Go code compiles to both native and `GOOS=js`, so the client
and server can never drift into producing different fingerprints.

Build the module from [`wasm/`](../wasm/) into `public/fingerprint.wasm`.
