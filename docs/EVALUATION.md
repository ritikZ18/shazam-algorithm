# Evaluation

This is the reproducibility contract for SignalIndex benchmarks. It separates
existing regression tests from unimplemented real-world evaluation.

## Current state

`backend-engine/cmd/evaluate` is a placeholder. No benchmark JSON is committed,
and the README intentionally makes no numerical accuracy claim.

Current Go tests cover clean clips, synthetic distractors, timestamp alignment,
additive noise, unknown-audio rejection, deterministic ordering, deletion,
empty/silent input, and a small-index latency budget. These are regression gates,
not a representative product benchmark.

## Reproducibility contract

Every published report must include:

1. Commit SHA and dirty-worktree state.
2. Go, FFmpeg, OS, CPU, and architecture versions.
3. Dataset/version, license, track count, and duration.
4. Deterministic seed and query-generation configuration.
5. Complete DSP/matcher configuration.
6. Warm-up policy and measured run count.
7. Machine-readable JSON plus Markdown generated from that JSON.

## Experiment matrix

| Dimension | Initial values |
| --- | --- |
| Query duration | 1 s, 2 s, 5 s, 10 s |
| Start offset | beginning, middle, end, seeded random |
| Additive SNR | clean, 20, 10, 0, -5, -10 dB |
| Codec | WAV, MP3, AAC/Opus where fixtures allow |
| Room effects | none, mild reverb, stronger reverb |
| Filtering | none, telephone band, low-pass |
| Query class | known, unknown, silence |
| Catalogue size | increasing fixed subsets |

## Metrics

- top-1/top-5 accuracy and unknown-query false-positive rate
- precision/recall across confidence thresholds
- timestamp absolute error p50/p95/p99
- fingerprint, lookup, and end-to-end latency p50/p95
- indexing throughput and peak resident memory
- hashes per second and bytes per indexed minute
- posting-list length, address-collapse, and hottest-address distributions

## Planned artifacts

```text
artifacts/evaluation/<commit>/
├── results.json
├── summary.md
├── latency.csv
├── accuracy-by-snr.svg
├── timestamp-error.svg
└── environment.json
```

The JSON will carry a `schemaVersion`. Charts and Markdown must be generated
from it; hand-edited benchmark numbers must never be the source of truth.

## Release checklist

- [ ] Implement `cmd/evaluate` with a stable JSON schema.
- [ ] Select and license a redistributable fixed corpus.
- [ ] Generate degradation fixtures deterministically.
- [ ] Run the full matrix from a clean release commit.
- [ ] Commit generated Markdown and SVG charts.
- [ ] Attach JSON, CSV, charts, and environment data to a release.
- [ ] Update README metrics only from the generated summary.
