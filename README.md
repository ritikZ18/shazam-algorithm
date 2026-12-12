# SignalIndex

**A noise-resilient acoustic fingerprinting and temporal retrieval engine, built from first principles in Go.**

SignalIndex converts a short microphone recording or audio file into sparse
spectral landmarks, retrieves candidates through an inverted fingerprint index,
and verifies them with time-offset alignment. It joins DSP kernels, compact data
structures, persistence, APIs, deployment, and a React client in one repository.

[Architecture](docs/ARCHITECTURE.md) · [Algorithm](docs/ALGORITHM.md) ·
[Evaluation](docs/EVALUATION.md) · [Implementation plan](docs/PLAN.md)

![Go](https://img.shields.io/badge/Go-1.22-00ADD8?logo=go&logoColor=white)
![React](https://img.shields.io/badge/React-19-61DAFB?logo=react&logoColor=111827)
![Docker](https://img.shields.io/badge/runtime-Docker-2496ED?logo=docker&logoColor=white)
![License](https://img.shields.io/badge/license-MIT-22c55e)

![SignalIndex recognition pipeline](docs/assets/recognition-pipeline.svg)

## Why this is more than a recognition demo

- Hand-written radix-2 Cooley–Tukey FFT and configurable STFT
- Sparse constellation maps from locally dominant spectral peaks
- Translation-invariant 32-bit anchor/target landmark hashes
- Inverted-index retrieval instead of catalogue-wide waveform comparison
- Temporal-consistency scoring and explicit false-positive rejection floors
- SQLite persistence behind a replaceable storage interface
- HTTP/WebSocket infrastructure and a React/TypeScript microphone client
- Race-tested CI, WAV-parser fuzzing, linting, and container validation

## Implementation status

The project is actively implemented. Roadmap items are identified explicitly
rather than presented as shipped features.

| Area | Status | Evidence |
| --- | --- | --- |
| Audio decode and normalization | Implemented | WAV parser plus FFmpeg-backed decode |
| DSP core | Implemented | Filtering, decimation, Hann window, FFT, STFT, PNG renderer |
| Constellation map | Implemented | Log-spaced bands, peak extraction, overlay renderer |
| Landmark hashing | Implemented | Configurable fan-out and packed 32-bit addresses |
| Storage | Implemented | SQLite, migrations, in-memory test double |
| Matching and ranking | Implemented | Inverted lookup, offset histogram, confidence scoring |
| Ingestion | Implemented | Local ingestion, metadata parsing, progress reporting |
| Retrieval/download | Implemented | Source resolution, yt-dlp bridge, verification, cache |
| HTTP API | Implemented core | Identify, song listing/detail/delete, stats and probes |
| WebSocket path | In progress | Typed browser protocol and reconnect/queue behavior |
| Web client | Implemented | React 19, microphone-to-REST recognition, file upload, spectrum, matches and history |
| Evaluation harness | Planned | `cmd/evaluate` is currently a placeholder |
| Postgres/WASM scale path | Planned | Deferred until a measured baseline exists |

## Recognition pipeline

```mermaid
flowchart LR
    A["Mic / audio file"] --> B["Decode + normalize"]
    B --> C["Hann-windowed STFT"]
    C --> D["Constellation peaks"]
    D --> E["32-bit landmark hashes"]
    E --> F["Inverted index lookup"]
    F --> G["Offset histogram"]
    G --> H["Track + confidence + timestamp"]
```

Wrong recordings can share isolated hashes, but their time offsets are scattered.
A genuine match produces many votes at one consistent offset.

![Temporal alignment](docs/assets/offset-alignment.svg)

## System architecture

```mermaid
flowchart LR
    UI["React client\nMic + file"] -->|"HTTP / WebSocket"| API["Go API\nAuth + CORS + limits"]
    CLI["CLI\nindex / find / fetch"] --> ENG["Recognition engine"]
    API --> ENG
    ENG --> DSP["DSP + fingerprinting"]
    ENG --> IDX["Storage interface\nSQLite / memory"]
    ENG --> DL["Resolver + cache\nyt-dlp"]
```

See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for component boundaries,
request flows, deployment topology, and design decisions.

## The fingerprint

Each spectral peak becomes an anchor and is paired with nearby target peaks:

```text
31                23                14                       0
┌─────────────────┬─────────────────┬────────────────────────┐
│ anchor freq  9b │ target freq  9b │   delta time      14b │
└─────────────────┴─────────────────┴────────────────────────┘
```

Only relative time is part of the hash. Absolute anchor time is stored in the
posting, so a clip from the middle reproduces the same hashes and reveals its
position through offset voting.

![Landmark hashing](docs/assets/landmark-hashing.svg)

Read [docs/ALGORITHM.md](docs/ALGORITHM.md) for the derivation, invariants,
parameter trade-offs, and known limitations.

## Quick start

Docker Compose is the supported runtime. It supplies Go, SQLite, FFmpeg, and
`yt-dlp`; the host needs Docker 24+ with Compose v2.

```bash
git clone https://github.com/ritikZ18/shazam-algorithm.git
cd shazam-algorithm
./start.sh doctor
cp .env.example .env
./start.sh dev
```

In another terminal:

```bash
./start.sh --index                 # indexes every supported file in ./demo-audio
./start.sh --find /testdata/audio/clip.wav
./start.sh --stats
```

Development:

```bash
./start.sh test --race
./start.sh lint
./start.sh fmt
./start.sh logs -f
```

## Deployment

The current recommended shape is a static Render site for the React client plus
one Docker web service with a persistent `/data` disk for SQLite and downloads.
The root [render.yaml](render.yaml) defines both resources. See
[docs/DEPLOYMENT.md](docs/DEPLOYMENT.md) for provisioning, secrets, index
population, backups, and operational limits.

## API surface

| Method | Path | Purpose |
| --- | --- | --- |
| `POST` | `/api/v1/identify` | Upload audio and return ranked candidates |
| `GET` | `/api/v1/songs` | List indexed songs |
| `GET` | `/api/v1/songs/{id}` | Read song and fingerprint metadata |
| `DELETE` | `/api/v1/songs/{id}` | Remove song and fingerprint postings |
| `POST` | `/api/v1/ingest` | Queue a recording for indexing |
| `POST` | `/api/v1/songs/{id}/download` | Start source retrieval |
| `GET` | `/api/v1/downloads/{job}` | Read download progress |
| `GET` | `/healthz`, `/readyz` | Liveness and readiness |
| `WS` | `/ws/identify` | Stream microphone frames |

Routes marked in progress are not a stable public API yet.

## Evaluation contract

The Go tests exercise clips, synthetic distractors, noise, unknown audio,
deterministic ordering, timestamps, and latency. They are regression gates—not a
published real-world benchmark.

No accuracy percentage is claimed until `cmd/evaluate` generates a versioned
report. The planned report covers top-1 accuracy by clip length/SNR, unknown-query
rejection, timestamp error, p50/p95 latency, index density, storage efficiency,
and parameter sweeps. See [docs/EVALUATION.md](docs/EVALUATION.md).

## Repository map

```text
backend-engine/
├── cmd/engine/             CLI and server entrypoint
├── cmd/evaluate/           planned benchmark harness
└── internal/
    ├── audio/              decode and canonical PCM
    ├── dsp/                FFT, windows, filters, STFT
    ├── fingerprint/        peaks, pairing, packed hashes
    ├── matcher/            lookup, alignment, confidence
    ├── store/              SQLite and memory backends
    ├── ingest/             indexing and metadata
    ├── downloader/         resolution, verification, cache
    └── api/                HTTP/WebSocket boundary
frontend/                   React 19 + TypeScript client
docs/                       architecture, algorithm, evaluation, deployment
```

## Scope

SignalIndex identifies a specific recording. It is not a cover-song detector,
query-by-humming engine, recommender, or semantic audio embedding model.

## Research lineage

- Avery Li-Chun Wang, *An Industrial-Strength Audio Search Algorithm*, ISMIR 2003
- Dan Ellis, `dpwe/audfprint`
- `worldveil/dejavu`
- `cgzirim/seek-tune`

The implementation is original to this repository while using these works to
cross-check the design and starting parameters.

## Contributing

Use it, modify it, build on it, or learn from it. If you find the project useful
and have an improvement that fits its direction, issues and pull requests are
welcome. Please keep benchmark claims reproducible and include tests for
behavioral changes.

## License

Released under the [MIT License](LICENSE). You are free to use, copy, modify,
merge, publish, and distribute the project under the terms of that license.
