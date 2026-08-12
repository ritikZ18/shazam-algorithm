package downloader

import (
	"context"
	"fmt"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/audio"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/config"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/matcher"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/store"
)

// Verification, which is the part of this package that justifies the rest.
//
// The resolver picks a source from a title, a channel name and a duration. Those
// are metadata about the audio, not the audio, and they can all be right about a
// file that is the wrong recording — a remaster, a radio edit, a different
// pressing, a re-upload of a live take with the studio title. Nothing upstream
// can catch that.
//
// The fingerprinter can, and it already exists. Run the downloaded file back
// through the same pipeline that identified the query, match it against the same
// index, and ask whether the song that comes out is the song that was asked for.
// A wrong pick stops being a silent wrong answer and becomes a detectable,
// automatically recoverable error: the job discards the file and tries the next
// candidate. No new machinery — the whole check is a reuse of Phases 2 to 6.

// FingerprintVerifier checks a download by matching it against the index.
type FingerprintVerifier struct {
	Store store.Storage
	DSP   config.DSP
	Audio config.Audio

	// ClipSeconds is how much of the file to fingerprint. Zero uses
	// DefaultVerifyClipSeconds.
	ClipSeconds float64

	// MinMatchRatio is the confidence floor for accepting the file as the song.
	// Zero uses matcher.SuggestedMinMatchRatio.
	MinMatchRatio float64
}

// DefaultVerifyClipSeconds is how much of a download gets fingerprinted.
//
// Thirty seconds from the middle rather than the whole file. The middle because
// intros and outros are where a re-upload most often differs — an added station
// ident, a fade, a spoken introduction — while the body of a track is the part
// that either is or is not the recording. Thirty because that is comfortably more
// evidence than the query side ever has, and fingerprinting a five-minute file to
// answer a yes/no question is work the user waits through.
const DefaultVerifyClipSeconds = 30

// Verify reports whether the file at path is the song with the given ID.
func (v *FingerprintVerifier) Verify(ctx context.Context, path string, songID uint32) error {
	decoded, err := audio.DecodeFile(ctx, path, v.Audio)
	if err != nil {
		// Could not be checked, rather than checked and wrong. Retryable, because
		// a file that will not decode is a bad download and the next candidate may
		// be fine.
		return fmt.Errorf("%w: the downloaded file could not be decoded: %v", ErrVerificationFailed, err)
	}

	clip, err := v.clip(decoded)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrVerificationFailed, err)
	}

	matches, err := matcher.FindMatchesOpts(ctx, clip, v.Store, v.DSP, matcher.Options{
		Limit:         5,
		MinMatchRatio: v.minRatio(),
	})
	if err != nil {
		return fmt.Errorf("downloader: verifying the download: %w", err)
	}
	if len(matches) == 0 {
		// Nothing matched at all. That is not proof of a wrong recording — the
		// index is small and a clean download of an unusual mastering can fall
		// below the floor — but it is not confirmation either, and the whole point
		// of this check is to refuse to hand over a file we cannot vouch for.
		return fmt.Errorf("%w: the download did not match anything in the index", ErrVerificationFailed)
	}
	if top := matches[0]; top.SongID != songID {
		return fmt.Errorf("%w: it matched %q by %s instead",
			ErrVerificationFailed, top.SongTitle, top.SongArtist)
	}
	return nil
}

func (v *FingerprintVerifier) minRatio() float64 {
	if v.MinMatchRatio > 0 {
		return v.MinMatchRatio
	}
	return matcher.SuggestedMinMatchRatio
}

// clip takes the middle of a decoded recording.
func (v *FingerprintVerifier) clip(a *audio.AudioData) (*audio.AudioData, error) {
	want := v.ClipSeconds
	if want <= 0 {
		want = DefaultVerifyClipSeconds
	}

	total := a.DurationOf().Seconds()
	if total <= want {
		// Shorter than the clip: use all of it. Not an error — plenty of real
		// tracks are under thirty seconds, and an interlude is still a song.
		return a, nil
	}

	start := (total - want) / 2
	clip, err := a.Slice(start, start+want)
	if err != nil {
		return nil, fmt.Errorf("taking a %.0fs clip from %.0fs of audio: %w", want, total, err)
	}
	return clip, nil
}
