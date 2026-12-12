# Demo reference audio

Place only audio you own or have permission to fingerprint in this directory.
SignalIndex does not train a model or upload these files: the local indexer
extracts deterministic landmark hashes into `data/index.db`.

From the repository root:

```bash
./start.sh --index
./start.sh --stats
```

`--index` defaults to this directory. Re-running it is resumable: tracks already
present in the index are skipped unless the engine's `-force` option is used.

For a realistic recognition test, index the complete reference track and query
with a different 8–10 second recording or excerpt of that track.
