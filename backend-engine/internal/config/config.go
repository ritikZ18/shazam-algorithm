// Package config holds runtime configuration, including the tunable DSP parameters.
//
// Everything is env-var driven with working defaults, so an empty environment still
// produces a valid configuration. Values are namespaced under SHAZAM_; see
// .env.example at the repo root for the full list.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Version is the engine's build version, injected at link time:
//
//	-ldflags "-X github.com/.../internal/config.Version=v0.4.0"
//
// Reported by /api/v1/stats so a deployed frontend can say which engine it is
// talking to, which matters when the engine is on someone's laptop.
var Version = "dev"

// Config is the complete runtime configuration, assembled once at startup and
// threaded through the packages that need it.
type Config struct {
	DSP     DSP
	Audio   Audio
	Server  Server
	Storage Storage
}

// Storage locates the index and the files fetched alongside it.
type Storage struct {
	// DBPath is the SQLite index. Its directory is created on demand.
	DBPath string

	// DownloadDir is where Phase 7B writes original recordings.
	DownloadDir string
}

// Validate reports the first unusable storage setting.
func (s Storage) Validate() error {
	if s.DBPath == "" {
		return fmt.Errorf("storage: database path is empty")
	}
	if s.DownloadDir == "" {
		return fmt.Errorf("storage: download directory is empty")
	}
	return nil
}

// Server configures the HTTP listener.
type Server struct {
	Host string
	Port int

	// AllowedOrigins are the exact browser origins permitted to call the API.
	//
	// Exact, never "*". The engine can be published to the internet through a
	// tunnel while running on a personal machine, and a wildcard would let any
	// page anyone visits drive it — including the download endpoint, which spawns
	// a process and writes to local disk.
	AllowedOrigins []string

	// AccessKey is the shared secret every API request must present as
	// `Authorization: Bearer <key>`. Empty disables the check.
	//
	// Empty by default, because the default deployment is localhost and demanding
	// a key to run the thing on your own machine is friction with no threat behind
	// it. The moment the engine is published through a tunnel that reasoning
	// inverts: CORS stops browsers, and nothing else is stopping anyone. See
	// AuthEnabled and the tunnel warning in start.sh.
	AccessKey string

	ReadTimeout     time.Duration
	WriteTimeout    time.Duration
	IdleTimeout     time.Duration
	ShutdownTimeout time.Duration

	// MaxUploadBytes caps a single identify request.
	MaxUploadBytes int64
}

// Addr is the listen address.
func (s Server) Addr() string { return fmt.Sprintf("%s:%d", s.Host, s.Port) }

// AllowsOrigin reports whether a browser origin may call the API.
func (s Server) AllowsOrigin(origin string) bool {
	for _, allowed := range s.AllowedOrigins {
		if allowed == origin {
			return true
		}
	}
	return false
}

// AuthEnabled reports whether requests must carry an access key.
func (s Server) AuthEnabled() bool { return s.AccessKey != "" }

// MinAccessKeyLength is the shortest key the server will start with.
//
// A key that reaches the public internet is subject to unthrottled guessing, and
// the tunnel hostnames this deployment uses do get scanned. 24 characters of the
// output of `openssl rand -hex 16` is 128 bits; the bar is here so that a key
// typed by hand as "letmein" fails at startup, on the machine of the person who
// chose it, rather than silently protecting nothing.
const MinAccessKeyLength = 24

// Validate reports the first unusable server setting.
func (s Server) Validate() error {
	// Checked before the switch so a too-short key is reported even when some
	// other setting is also wrong — this is the one people will get wrong under
	// time pressure, with the tunnel already open.
	if s.AccessKey != "" && len(s.AccessKey) < MinAccessKeyLength {
		return fmt.Errorf("server: access key is %d characters, minimum is %d — "+
			"generate one with `openssl rand -hex 16`",
			len(s.AccessKey), MinAccessKeyLength)
	}
	switch {
	case s.Port <= 0 || s.Port > 65535:
		return fmt.Errorf("server: port must be in 1-65535, got %d", s.Port)
	case s.ReadTimeout <= 0:
		return fmt.Errorf("server: read timeout must be positive, got %v", s.ReadTimeout)
	case s.WriteTimeout <= 0:
		return fmt.Errorf("server: write timeout must be positive, got %v", s.WriteTimeout)
	case s.ShutdownTimeout <= 0:
		return fmt.Errorf("server: shutdown timeout must be positive, got %v", s.ShutdownTimeout)
	case s.MaxUploadBytes <= 0:
		return fmt.Errorf("server: max upload bytes must be positive, got %d", s.MaxUploadBytes)
	}
	for _, o := range s.AllowedOrigins {
		if o == "*" {
			// Refused rather than warned about: a wildcard here is the difference
			// between "my frontend can call this" and "every page on the internet
			// can call this", and the engine runs on someone's own machine.
			return fmt.Errorf("server: allowed origin cannot be \"*\" — list exact origins")
		}
		if o == "" {
			return fmt.Errorf("server: allowed origins contains an empty entry")
		}
	}
	return nil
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
		Server: Server{
			Host: "0.0.0.0",
			Port: 5000,
			// The Vite dev server plus the deployed frontend, so both work with no
			// configuration. Anything else goes in SHAZAM_ALLOWED_ORIGINS, which
			// replaces this list rather than adding to it.
			//
			// No trailing slashes: a browser's Origin header never has one, so an
			// entry with one silently matches nothing.
			AllowedOrigins: []string{
				"http://localhost:5173",
				"http://127.0.0.1:5173",
				"https://shazam-algorithm.onrender.com",
			},
			ReadTimeout: 30 * time.Second,
			// Generous: an identify request runs a decode and an FFT pass before it
			// can write anything back.
			WriteTimeout:    2 * time.Minute,
			IdleTimeout:     2 * time.Minute,
			ShutdownTimeout: 15 * time.Second,
			MaxUploadBytes:  32 << 20, // 32 MiB
		},
		Storage: Storage{
			// Relative, so a checkout works with no configuration. The container
			// overrides both to /data, which is the mounted volume.
			DBPath:      "./data/index.db",
			DownloadDir: "./data/downloads",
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

	c.Server = Server{
		Host:            e.str("HOST", c.Server.Host),
		Port:            e.int("PORT", c.Server.Port),
		AllowedOrigins:  e.origins("ALLOWED_ORIGINS", c.Server.AllowedOrigins),
		AccessKey:       strings.TrimSpace(e.str("ACCESS_KEY", c.Server.AccessKey)),
		ReadTimeout:     e.duration("SERVER_READ_TIMEOUT", c.Server.ReadTimeout),
		WriteTimeout:    e.duration("SERVER_WRITE_TIMEOUT", c.Server.WriteTimeout),
		IdleTimeout:     e.duration("SERVER_IDLE_TIMEOUT", c.Server.IdleTimeout),
		ShutdownTimeout: e.duration("SERVER_SHUTDOWN_TIMEOUT", c.Server.ShutdownTimeout),
		MaxUploadBytes:  e.bytes("SERVER_MAX_UPLOAD_BYTES", c.Server.MaxUploadBytes),
	}
	// Render, Railway, Fly and similar platforms expose the assigned listener
	// through the conventional PORT variable. SHAZAM_PORT still wins locally.
	if os.Getenv("SHAZAM_PORT") == "" {
		if raw := strings.TrimSpace(os.Getenv("PORT")); raw != "" {
			port, err := strconv.Atoi(raw)
			if err != nil {
				e.errs = append(e.errs, fmt.Errorf("PORT: %w", err))
			} else {
				c.Server.Port = port
			}
		}
	}

	c.Storage = Storage{
		DBPath:      e.str("DB_PATH", c.Storage.DBPath),
		DownloadDir: e.str("DOWNLOAD_DIR", c.Storage.DownloadDir),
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
	if err := c.Audio.Validate(); err != nil {
		return err
	}
	if err := c.Storage.Validate(); err != nil {
		return err
	}
	return c.Server.Validate()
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
