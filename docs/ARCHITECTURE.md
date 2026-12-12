# Architecture

SignalIndex is a modular monolith: one Go engine owns the latency-sensitive
audio path, while persistence and delivery systems sit behind narrow interfaces.

## Components

```mermaid
flowchart TB
    UI["React client"] --> API["HTTP + WebSocket API"]
    CLI["Engine CLI"] --> CORE["Recognition core"]
    API --> CORE
    CORE --> DSP["DSP pipeline"]
    DSP --> FP["Fingerprinting"]
    FP --> ST["Storage interface"]
    ST --> SQL["SQLite"]
    ST --> MEM["Memory test store"]
    CORE --> DL["Resolver + bounded cache"]
```

## Indexing flow

1. Decode through the WAV parser or FFmpeg.
2. Normalize into mono floating-point PCM.
3. Low-pass and decimate to the configured working rate.
4. Produce overlapping Hann-windowed FFT frames.
5. Extract sparse local maxima in logarithmic frequency bands.
6. Pair anchors with target peaks and pack each pair into a 32-bit hash.
7. Persist postings with song ID and absolute anchor timestamp.

## Query flow

1. Run the query through the same DSP/fingerprint pipeline.
2. Batch lookup matching addresses in the inverted index.
3. Group postings by candidate song.
4. Calculate `databaseTime - queryTime` for every pair.
5. Quantize offsets into histogram buckets.
6. Rank candidates by aligned evidence and attach confidence signals.
7. Return a recording and timestamp, or no match.

## Deployment

```mermaid
flowchart LR
    B["Browser"] -->|"HTTPS"| CDN["Static frontend"]
    B -->|"HTTPS / WSS"| TUN["Cloudflare tunnel"]
    TUN --> API["Containerized Go engine"]
    API --> DB[("SQLite volume")]
    API --> FS["Bounded cache"]
```

The frontend resolves the engine at runtime, so a static build can connect to a
local engine without redeployment. Exact-origin CORS, WebSocket origin checks,
request limits, and optional API-key authentication protect the tunnel boundary.

## Key decisions

### Modular monolith before microservices

DSP, matching, and ingestion exchange domain objects frequently. Splitting them
would add serialization and operational failure modes before independent scaling
is justified.

### Replaceable storage

Core packages depend on `store.Storage`, not SQLite. The memory backend keeps
tests fast; SQLite supplies transactional persistence. A future Postgres backend
does not require matcher changes.

### Explicit uncertainty

The matcher exposes confidence thresholds rather than always returning the top
candidate. An honest miss is safer than a confident-looking false positive.

### Inspectable numerical stages

Spectrogram and constellation renderers expose intermediate state. Fingerprint
reports surface density, collapsed pairs, and skipped target-zone pairs.

## Failure behavior

| Failure | Behavior |
| --- | --- |
| Malformed audio | Reject with a typed error |
| Silent query | Return no-query-fingerprints |
| Unknown audio | Apply the confidence floor and return no match |
| Deleted song | Remove metadata and postings transactionally |
| Downloader failure | Isolate from recognition; keep a retriable job |
| Cache pressure | Evict within the byte budget |
| API panic | Recover at the boundary and log structurally |

## Scale path

Measurement comes first. Likely later steps are batched SQLite lookups,
hot-posting suppression, Postgres partitioning, asynchronous ingestion, and
WASM fingerprint extraction. Each must be justified by evaluation or profiling.
