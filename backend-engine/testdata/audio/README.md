# testdata/audio

Drop real recordings here to exercise the decoder against them. The directory is
empty in a clean checkout and nothing in CI depends on its contents.

`TestDecodeCorpus` walks this directory and decodes every file with a recognised
audio extension (`.wav .mp3 .flac .m4a .ogg .opus .webm .aac`), asserting that each
one decodes to the target sample rate and is not silent. With no files present the
test skips.

**Why no committed fixtures.** Every case the parser claims to handle — 8/16/24/32-bit
PCM, IEEE float, `WAVE_FORMAT_EXTENSIBLE`, chunks in unusual orders, unsized `data`
chunks from a pipe, truncated files — is synthesised in `helper_test.go` instead.
Constructing them in code keeps the failure message pointing at the exact byte that
was wrong, avoids binary blobs in git history, and sidesteps the licensing question
that committing real music would raise.

Audio placed here is ignored by git (see the repo `.gitignore`), so you can keep a
personal corpus without it ending up in a commit.
