# shazam-algorithm

An audio fingerprinting and song recognition engine written in Go — a from-scratch
implementation of the algorithm described in Avery Wang's 2003 paper
*"An Industrial-Strength Audio Search Algorithm"* (the paper behind Shazam).

Record a few seconds of a song from a noisy room, and the engine tells you what it is,
which recording it came from, and the exact timestamp within the track.

> **Status:** Design phase. No code yet — see [docs/PLAN.md](docs/PLAN.md) for the
> full phase-by-phase implementation plan.

---

## Table of contents

- [What this is](#what-this-is)
- [How it works](#how-it-works)
  - [1. Decode and condition the audio](#1-decode-and-condition-the-audio)
  - [2. Spectrogram (STFT)](#2-spectrogram-stft)
  - [3. Constellation map (peak picking)](#3-constellation-map-peak-picking)
  - [4. Combinatorial hashing](#4-combinatorial-hashing)
  - [5. Matching by histogram alignment](#5-matching-by-histogram-alignment)
- [Why this design works](#why-this-design-works)
- [Reference parameters](#reference-parameters)
- [Planned architecture](#planned-architecture)
- [Planned CLI](#planned-cli)
- [Planned HTTP API](#planned-http-api)
- [Getting started](#getting-started)
- [Roadmap](#roadmap)
- [Prior art and credits](#prior-art-and-credits)
- [License](#license)

---

## What this is

A complete, self-contained music identification stack:

| Layer | What it does |
| --- | --- |
| **DSP core** | Hand-rolled FFT, windowing, low-pass filtering, decimation, STFT |
| **Fingerprinter** | Spectral peak picking → constellation map → combinatorial hashes |
| **Index** | Inverted index from 32-bit hash → (song ID, anchor timestamp) |
| **Matcher** | Time-offset histogram alignment with confidence scoring |
| **Ingestion** | Bulk-index local audio; enrich metadata from Spotify/MusicBrainz |
| **Downloader** | Resolve a matched song to its source and fetch the original via `yt-dlp` |
| **API** | HTTP + WebSocket server for one-shot and streaming recognition |
| **Client** | Browser UI with mic capture (WASM fingerprinting on-device) — later phase |

Non-goals: this is **not** a cover-song detector, a melody/humming search
(query-by-humming is a different problem), or a music recommender. It matches
*specific recordings*. A live version of a track will not match the studio version.

## How it works

The whole system is one idea repeated: **turn audio into a small set of
noise-immune landmarks, then look for landmarks that line up in time.**

```
 ┌──────────┐    ┌────────────┐    ┌─────────────┐    ┌───────────┐    ┌──────────┐
 │  audio   │───▶│ spectrogram│───▶│ constellation│──▶│  hashes   │───▶│  index   │
 │ (any fmt)│    │   (STFT)   │    │  (peaks)     │   │ (32-bit)  │    │ (hash→…) │
 └──────────┘    └────────────┘    └─────────────┘    └───────────┘    └──────────┘
                                                                            │
 ┌──────────┐    ┌────────────┐    ┌─────────────┐    ┌───────────┐         │
 │ 5s query │───▶│ …same path…│───▶│  candidate  │◀──│  lookup   │◀────────┘
 │  (mic)   │    │            │    │  scoring    │   │           │
 └──────────┘    └────────────┘    └─────────────┘    └───────────┘
                                          │
                                          ▼
                            ┌──────────────────────────┐
                            │ ranked matches + offset  │
                            │ "Track X @ 1:23, 94/100" │
                            └──────────────────────────┘
```

### 1. Decode and condition the audio

Any input format (MP3, M4A, FLAC, OGG, WebM from a browser mic) is normalised to a
common shape before it ever touches the DSP code:

- **Mono** — mixed down from stereo. Phase differences between channels are noise here.
- **Low-passed at 5 kHz** — a first-order IIR filter. This is the anti-aliasing step for
  the decimation that follows, and it also discards a band that contributes little to
  recognition but a lot to compute cost.
- **Decimated 4×** — 44.1 kHz → ~11.025 kHz. By Nyquist, ~11 kHz preserves everything
  below 5.5 kHz, which is where the perceptually dominant energy of most music lives.
  This makes the FFT 4× cheaper and the fingerprints 4× smaller.
- **Float64 samples in [-1, 1]** — one canonical in-memory representation.

### 2. Spectrogram (STFT)

The signal is chopped into overlapping frames of 1024 samples advancing by 512
(50% overlap), each multiplied by a **Hann window** to suppress spectral leakage from
the hard frame boundaries, then transformed with a radix-2 **Cooley–Tukey FFT**.

The result is a 2-D magnitude matrix: time on one axis, frequency on the other.

At 11.025 kHz with a 1024-point window:

- frequency resolution ≈ **10.8 Hz** per bin (513 usable bins)
- frame rate ≈ **21.5 frames/sec**, i.e. one column every **~46 ms**

That is the fundamental time/frequency trade-off of this design. Bigger windows buy
frequency precision at the cost of temporal precision; these values are the sweet spot
the reference implementations converged on.

### 3. Constellation map (peak picking)

A spectrogram is still far too much data, and most of it is not robust — background
noise, codec artefacts, and room reverb all reshape the low-energy parts.

What *does* survive is **local maxima**: if a frequency is the loudest thing in its
neighbourhood, it usually stays the loudest thing even after the signal has been
played through a phone speaker, bounced off a wall, and recorded through a laptop mic.

So each frame is split into logarithmically-spaced frequency bands (narrow at the
bottom, wide at the top — matching how human pitch perception works), the strongest
bin in each band is taken, and only those above the frame's mean peak magnitude are
kept.

The output is a sparse scatter of `(time, frequency)` points — the **constellation
map**. It looks like a star field, and it is the actual "fingerprint" of the audio.
It is also roughly 0.1% the size of the spectrogram.

### 4. Combinatorial hashing

A single peak is not distinctive — thousands of songs contain a 440 Hz peak. A *pair*
of peaks separated by a specific time gap is far rarer.

So each peak is treated as an **anchor**, and paired with the next few peaks that
follow it (the **target zone**, fanout of 5). Each anchor→target pair is packed into a
single **32-bit address**:

```
 bit  31                23                14                       0
      ┌─────────────────┬─────────────────┬────────────────────────┐
      │ anchor freq  9b │ target freq  9b │   Δtime (ms)      14b  │
      └─────────────────┴─────────────────┴────────────────────────┘

 address = (anchorFreq << 23) | (targetFreq << 14) | deltaMs
```

Stored alongside it is the **couple** — the anchor's absolute time in the track and the
song ID:

```go
type Couple struct {
    AnchorTimeMs uint32
    SongID       uint32
}
```

Crucially, the address contains only *relative* time (Δ between the two peaks), never
absolute time. That is what makes a fingerprint from the middle of a song match the
same fingerprint in the indexed track — the hash is **translation-invariant**.

Fanout is the central tuning knob: it multiplies both the index size and the
probability that *some* pair survives noise. Fanout 5 means one peak generates five
hashes, so losing a peak degrades the match rather than breaking it.

### 5. Matching by histogram alignment

Query lookup is a hash-table hit, but raw hash collisions are meaningless on their own —
across a large catalogue, plenty of wrong songs will share individual hashes by chance.

The trick is that a *correct* match doesn't just share hashes, it shares them at a
**consistent time offset**. If the query is a 5-second clip starting at 1:23 into the
track, then *every* genuine hash match satisfies:

```
offset = dbAnchorTime − queryAnchorTime ≈ 83000 ms   (constant)
```

Wrong songs produce hash matches too, but their offsets are scattered uniformly.

So for each candidate song, all matching pairs are projected onto their offset,
binned into 100 ms buckets (absorbing jitter from frame quantisation), and the
**tallest bucket wins**. Its height is the score; its position is the timestamp within
the track.

This turns a fuzzy similarity problem into **peak detection in a 1-D histogram** —
extremely cheap, and it produces a sharp spike for a true match against a flat floor
for false ones. That gap is what makes confidence thresholding reliable.

## Why this design works

| Property | Where it comes from |
| --- | --- |
| **Noise robustness** | Peaks are local maxima; noise raises the floor but rarely dethrones a peak |
| **Translation invariance** | Hashes encode Δtime, not absolute time — any clip matches any position |
| **Sub-linear search** | Hash lookup, not comparison against every song |
| **Sharp confidence signal** | Histogram spike vs. flat floor separates true and false matches cleanly |
| **Compact index** | ~O(few thousand) hashes per song, 8 bytes of payload each |

## Reference parameters

Starting values, mirroring the reference implementation. All become tunable config in
Phase 9 and get swept against the evaluation harness.

| Parameter | Value | Notes |
| --- | --- | --- |
| Working sample rate | 11025 Hz | after 4× decimation from 44.1 kHz |
| Low-pass cutoff | 5000 Hz | first-order IIR, anti-aliasing |
| Decimation ratio | 4 | |
| Window size (FFT) | 1024 | radix-2 |
| Hop size | 512 | 50% overlap |
| Window function | Hann | |
| Frequency resolution | ~10.8 Hz | 11025 / 1024 |
| Frame duration | ~46.4 ms | 512 / 11025 |
| Peak bands | 6, logarithmic | bins `[0,10) [10,20) [20,40) [40,80) [80,160) [160,512)` |
| Target zone / fanout | 5 | targets per anchor |
| Address width | 32 bits | 9 + 9 + 14 |
| Max Δtime | 16383 ms | 14 bits |
| Offset bucket | 100 ms | scoring histogram |
| Results returned | top 20 | ranked by score |

## Planned architecture

```
shazam-algorithm/
├── start.sh                    # single entrypoint — see ./start.sh help
├── docker-compose.yml
│
├── backend-engine/             # Go module: recognition engine + API
│   ├── Dockerfile              #   multi-stage; bakes in ffmpeg + yt-dlp
│   ├── cmd/
│   │   ├── engine/             #   index, find, fetch, serve, stats, erase
│   │   └── evaluate/           #   accuracy + benchmark harness
│   ├── internal/
│   │   ├── models/             #   shared domain types
│   │   ├── config/             #   env config + tunable DSP params
│   │   ├── audio/              #   decode → mono float64 PCM
│   │   ├── dsp/                #   FFT, windows, filters, decimation, STFT
│   │   ├── fingerprint/        #   peaks, bands, combinatorial hashing
│   │   ├── matcher/            #   retrieval, offset histogram, scoring
│   │   ├── store/              #   Storage interface
│   │   │   ├── sqlite/         #     embedded default
│   │   │   └── memory/         #     fast test double
│   │   ├── ingest/             #   build the index
│   │   ├── metadata/           #   Spotify / MusicBrainz enrichment
│   │   ├── downloader/         #   deliver the original track to the user
│   │   │   ├── resolve/        #     match → best source recording
│   │   │   ├── ytdlp/          #     yt-dlp process bridge
│   │   │   └── cache/          #     content-addressed download cache
│   │   └── api/                #   HTTP handlers + WebSocket streaming
│   ├── migrations/
│   └── testdata/               #   sine sweeps, clips, noise profiles
│
├── frontend/                   # browser client (Phase 11)
├── wasm/                       # browser-side fingerprinting (Phase 11)
├── deploy/                     # deployment manifests
├── data/                       # gitignored: index.db + downloads/
└── docs/
    ├── PLAN.md                 # ← the full implementation plan
    └── ALGORITHM.md            # deep-dive math notes
```

The engine is one Go module and one container. The downloader sits inside it
rather than beside it as a separate service: it consumes the matcher's output to
resolve the right source recording, so splitting it out would mean serialising
domain types across a process boundary for no benefit at this scale.

## Planned CLI

Everything goes through `./start.sh`. It wraps Docker Compose so there is one
command to learn and no host toolchain to install beyond Docker itself.

```bash
./start.sh doctor                  # check host dependencies
./start.sh dev                     # build, start, follow logs
./start.sh restart                 # rebuild and recreate after a code change
./start.sh logs -f
./start.sh stop

# Engine operations (paths are container paths)
./start.sh index /testdata/audio           # fingerprint a directory
./start.sh find  /testdata/audio/clip.wav  # identify a recording
./start.sh fetch 42 -format mp3            # download the original of song 42
./start.sh stats
./start.sh erase all

# Development
./start.sh test --race
./start.sh lint
./start.sh fmt
./start.sh --local test            # use a host Go toolchain instead of Docker
```

Run `./start.sh help` for the full command list.

## Planned HTTP API

| Method | Path | Purpose |
| --- | --- | --- |
| `POST` | `/api/v1/identify` | Upload audio, get ranked matches |
| `GET` | `/api/v1/songs` | List indexed songs (paginated) |
| `GET` | `/api/v1/songs/{id}` | Song detail + fingerprint count |
| `DELETE` | `/api/v1/songs/{id}` | Remove song and its fingerprints |
| `POST` | `/api/v1/ingest` | Queue a song for indexing |
| `POST` | `/api/v1/songs/{id}/download` | Fetch the original recording; returns a job ID |
| `GET` | `/api/v1/downloads/{job}` | Download job status and progress |
| `GET` | `/api/v1/downloads/{job}/file` | Stream the finished audio to the user |
| `GET` | `/api/v1/stats` | Index statistics |
| `GET` | `/healthz` `/readyz` | Probes |
| `WS` | `/ws/identify` | Streaming recognition from live mic |

## Getting started

> The scaffolding is in place; the engine itself is not implemented yet. This
> documents the intended workflow.

**Prerequisites — Docker only.**

`ffmpeg`, `yt-dlp`, SQLite and the Go toolchain are all baked into the engine
image, so there is nothing else to install. On Windows that means Docker Desktop
with WSL integration enabled for your Ubuntu distro.

| Tool | Version | Required? |
| --- | --- | --- |
| Docker + Compose v2 | 24+ | **yes** |
| Go | 1.22+ | only for `--local` runs |
| Node.js | 20+ | only for the frontend, Phase 11 |

```bash
git clone git@github.com:ritikZ18/shazam-algorithm.git
cd shazam-algorithm

./start.sh doctor            # verify Docker is present and running
cp .env.example .env         # optional: Spotify credentials for metadata
./start.sh dev               # build the image and start the engine
```

Then, in another shell:

```bash
./start.sh index /testdata/audio
./start.sh find  /testdata/audio/clip.wav
```

## Roadmap

Detailed breakdown in [docs/PLAN.md](docs/PLAN.md).

| Phase | Title | Outcome |
| --- | --- | --- |
| 0 | Foundations | Repo skeleton, Docker image, `start.sh`, CI |
| 1 | Audio I/O | Decode anything → mono float64 PCM |
| 2 | DSP core | FFT, windowing, filtering, spectrogram + PNG debug output |
| 3 | Constellation map | Peak extraction, overlay visualisation |
| 4 | Fingerprinting | Combinatorial hashing, bit-packed addresses |
| 5 | Storage | Storage interface, SQLite implementation |
| 6 | Matching | Offset histogram scoring — **first end-to-end match** |
| 7 | Ingestion & delivery | Bulk indexing, metadata enrichment, yt-dlp download of the original track |
| 8 | API | HTTP + WebSocket server |
| 9 | Evaluation | Accuracy harness, noise robustness, parameter sweeps |
| 10 | Scale | Postgres backend, concurrency, profiling, Docker |
| 11 | Client | Web UI, mic capture, WASM fingerprinting |

## Prior art and credits

- **Avery Li-Chun Wang**, *"An Industrial-Strength Audio Search Algorithm"*,
  ISMIR 2003 — the original paper.
- **[cgzirim/seek-tune](https://github.com/cgzirim/seek-tune)** — the Go implementation
  this project takes structural and parameter inspiration from.
- **["I Recreated Shazam's Algorithm from Scratch"](https://youtu.be/a0CVCcb0RJM)** —
  walkthrough video by the seek-tune author.
- **dpwe/audfprint**, **worldveil/dejavu** — well-documented Python implementations
  useful for cross-checking behaviour.

## License

TBD.
