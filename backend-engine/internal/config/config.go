// Package config holds runtime configuration, including the tunable DSP parameters.
//
// Everything is env-var driven with working defaults, so an empty environment still
// produces a valid configuration. Values are namespaced under SHAZAM_; see
// .env.example at the repo root for the full list.
package config

import (
	"fmt"
	"time"
)

// Config is the complete runtime configuration, assembled once at startup and
// threaded through the packages that need it.
type Config struct {
	DSP   DSP
	Audio Audio
}

// Audio bounds the decoding stage: what it will accept, how long it may take, and
// what it must produce.
type Audio struct {
	// TargetSampleRate is the rate every decoded recording is normalised to before
	// it reaches the DSP chain. Zero keeps each file's native rate, which is only
	// useful for inspection — fingerprints are not comparable across rates.
	TargetSampleRate int

	// FFmpegPath is the decoder binary, looked up in PATH when not absolute.
	FFmpegPath string

	// DecodeTimeout caps a single decode. ffmpeg can sit indefinitely on malformed
	// input, and an ingest run should not stall on one bad file.
	DecodeTimeout time.Duration

	// MinDuration and MaxDuration bound what is worth fingerprinting. Below the
	// minimum there are too few frames to align; above the maximum is almost always
	// a DJ set, podcast or mis-tagged file, and it will dominate the index.
	MinDuration time.Duration
	MaxDuration time.Duration

	// MinSampleRate rejects recordings whose bandwidth cannot support the peak
	// bands: below this, the spectrum above MaxFreq is empty and matching degrades
	// silently rather than failing loudly.
	MinSampleRate int

	// MaxInputBytes caps how much encoded audio is read from any single source,
	// bounding memory for hostile or corrupt input.
	MaxInputBytes int64
}

// Default returns the configuration used when nothing is set in the environment.
func Default() Config {
	dsp := DefaultDSP()
	return Config{
		DSP: dsp,
		Audio: Audio{
			TargetSampleRate: dsp.DecodeSampleRate(),
			FFmpegPath:       "ffmpeg",
			DecodeTimeout:    2 * time.Minute,
			MinDuration:      time.Second,
			MaxDuration:      15 * time.Minute,
			MinSampleRate:    8000,
			MaxInputBytes:    512 << 20, // 512 MiB
		},
	}
}

// Load builds a Config from the environment, falling back to Default for anything
// unset. It returns every parse and validation failure at once.
func Load() (Config, error) {
	c := Default()
	e := &env{}

	c.DSP = DSP{
		SampleRate:   e.int("DSP_SAMPLE_RATE", c.DSP.SampleRate),
		DSPRatio:     e.int("DSP_RATIO", c.DSP.DSPRatio),
		WindowSize:   e.int("DSP_WINDOW_SIZE", c.DSP.WindowSize),
		HopSize:      e.int("DSP_HOP_SIZE", c.DSP.HopSize),
		MaxFreq:      e.float("DSP_MAX_FREQ", c.DSP.MaxFreq),
		TargetZone:   e.int("DSP_TARGET_ZONE", c.DSP.TargetZone),
		OffsetBucket: e.int("DSP_OFFSET_BUCKET_MS", c.DSP.OffsetBucket),
	}

	// The decode rate follows from the DSP settings unless it is pinned explicitly,
	// so overriding the working rate alone cannot desynchronise the decimation chain.
	c.Audio = Audio{
		TargetSampleRate: e.int("AUDIO_SAMPLE_RATE", c.DSP.DecodeSampleRate()),
		FFmpegPath:       e.str("FFMPEG_PATH", c.Audio.FFmpegPath),
		DecodeTimeout:    e.duration("AUDIO_DECODE_TIMEOUT", c.Audio.DecodeTimeout),
		MinDuration:      e.duration("AUDIO_MIN_DURATION", c.Audio.MinDuration),
		MaxDuration:      e.duration("AUDIO_MAX_DURATION", c.Audio.MaxDuration),
		MinSampleRate:    e.int("AUDIO_MIN_SAMPLE_RATE", c.Audio.MinSampleRate),
		MaxInputBytes:    e.bytes("AUDIO_MAX_INPUT_BYTES", c.Audio.MaxInputBytes),
	}

	if err := e.err(); err != nil {
		return Config{}, err
	}
	if err := c.Validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

// Validate checks the assembled configuration for internally inconsistent settings.
func (c Config) Validate() error {
	if err := c.DSP.Validate(); err != nil {
		return err
	}
	return c.Audio.Validate()
}

// Validate reports the first unusable audio setting.
func (a Audio) Validate() error {
	switch {
	case a.TargetSampleRate < 0:
		return fmt.Errorf("audio: target sample rate cannot be negative, got %d", a.TargetSampleRate)
	case a.FFmpegPath == "":
		return fmt.Errorf("audio: ffmpeg path is empty")
	case a.DecodeTimeout <= 0:
		return fmt.Errorf("audio: decode timeout must be positive, got %v", a.DecodeTimeout)
	case a.MinDuration <= 0:
		return fmt.Errorf("audio: min duration must be positive, got %v", a.MinDuration)
	case a.MaxDuration <= a.MinDuration:
		return fmt.Errorf("audio: max duration %v must exceed min duration %v", a.MaxDuration, a.MinDuration)
	case a.MinSampleRate <= 0:
		return fmt.Errorf("audio: min sample rate must be positive, got %d", a.MinSampleRate)
	case a.MaxInputBytes <= 0:
		return fmt.Errorf("audio: max input bytes must be positive, got %d", a.MaxInputBytes)
	}
	return nil
}
