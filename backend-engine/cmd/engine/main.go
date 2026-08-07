// Command engine is the entrypoint for the shazam-algorithm recognition engine.
//
// It bundles every operator-facing action behind subcommands so there is a single
// binary to build, ship and run:
//
//	engine index       <dir>     build the fingerprint index from local audio
//	engine find        <file>    identify a recording
//	engine fetch       <song-id> download the original recording for a matched song
//	engine serve                 run the HTTP + WebSocket API
//	engine stats                 report index statistics
//	engine erase       <what>    clear fingerprints and/or songs
//	engine spectrogram <file>    render a spectrogram PNG
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/api"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/audio"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/config"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/dsp"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/fingerprint"
)

var errNotImplemented = errors.New("not implemented yet")

type command struct {
	name    string
	summary string
	run     func(ctx context.Context, args []string) error
}

func main() {
	commands := []command{
		{"index", "Build the fingerprint index from a directory of audio", runIndex},
		{"find", "Identify a song from an audio file", runFind},
		{"fetch", "Download the original recording of a matched song", runFetch},
		{"serve", "Run the HTTP and WebSocket API server", runServe},
		{"stats", "Report index statistics", runStats},
		{"erase", "Clear fingerprints, songs, or everything", runErase},
		{"spectrogram", "Render a spectrogram PNG from an audio file", runSpectrogram},
	}

	flag.Usage = func() { usage(commands) }
	flag.Parse()

	if flag.NArg() == 0 {
		usage(commands)
		os.Exit(2)
	}

	// Cancel on SIGINT/SIGTERM so long-running index and serve commands can
	// shut down cleanly rather than leaving a half-written transaction behind.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	name, args := flag.Arg(0), flag.Args()[1:]
	for _, c := range commands {
		if c.name == name {
			if err := c.run(ctx, args); err != nil {
				fmt.Fprintf(os.Stderr, "engine %s: %v\n", name, err)
				os.Exit(1)
			}
			return
		}
	}

	fmt.Fprintf(os.Stderr, "engine: unknown command %q\n\n", name)
	usage(commands)
	os.Exit(2)
}

func usage(commands []command) {
	fmt.Fprint(os.Stderr, "shazam-algorithm recognition engine\n\nUsage:\n  engine <command> [flags]\n\nCommands:\n")
	for _, c := range commands {
		fmt.Fprintf(os.Stderr, "  %-12s %s\n", c.name, c.summary)
	}
	fmt.Fprint(os.Stderr, "\nRun 'engine <command> -h' for command flags.\n")
}

// runIndex walks a directory, fingerprints every audio file it finds and writes
// the result to the index. Phase 7.
func runIndex(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("index", flag.ExitOnError)
	fs.Int("workers", 0, "concurrent fingerprint workers (0 = NumCPU)")
	fs.Bool("force", false, "re-index songs that are already present")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return errNotImplemented
}

// runFind fingerprints a query recording and reports the ranked matches. Phase 6.
func runFind(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("find", flag.ExitOnError)
	fs.Int("limit", 20, "maximum number of matches to report")
	fs.Bool("debug", false, "write spectrogram and constellation PNGs to ./debug")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return errNotImplemented
}

// runFetch resolves a matched song to its best available source and downloads the
// original recording for the user. Phase 7.
func runFetch(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("fetch", flag.ExitOnError)
	fs.String("out", "./data/downloads", "directory to write the downloaded audio to")
	fs.String("format", "mp3", "output audio format (mp3, m4a, opus, wav, flac)")
	fs.String("quality", "0", "yt-dlp audio quality (0 = best)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return errNotImplemented
}

// runServe starts the API server.
//
// Partial Phase 8: health, readiness and stats. Identify, download and the
// recognition socket need Phase 5 storage and Phase 6 matching. This exists
// early because the engine is deployed behind a tunnel, where a container that
// exits on startup is indistinguishable from a misconfigured tunnel.
func runServe(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	port := fs.Int("port", 0, "port to listen on (overrides SHAZAM_PORT)")
	host := fs.String("host", "", "address to bind (overrides SHAZAM_HOST)")
	origin := fs.String("origin", "", "extra browser origin to allow, comma-separated")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	// Flags win over the environment, which wins over the defaults.
	if *port != 0 {
		cfg.Server.Port = *port
	}
	if *host != "" {
		cfg.Server.Host = *host
	}
	for _, o := range strings.Split(*origin, ",") {
		if o = strings.TrimRight(strings.TrimSpace(o), "/"); o != "" {
			cfg.Server.AllowedOrigins = append(cfg.Server.AllowedOrigins, o)
		}
	}
	if err := cfg.Server.Validate(); err != nil {
		return err
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
	slog.SetDefault(logger)

	// Say so at startup rather than letting every decode fail one at a time.
	if err := audio.CheckFFmpeg(cfg.Audio); err != nil {
		logger.Warn("ffmpeg unavailable — only WAV input will decode", "error", err)
	}

	srv, err := api.New(cfg, api.WithLogger(logger))
	if err != nil {
		return err
	}
	return srv.Run(ctx)
}

// runStats reports index size, song count and hash distribution. Phase 5.
func runStats(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("stats", flag.ExitOnError)
	fs.Bool("collisions", false, "include the hash collision histogram")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return errNotImplemented
}

// runErase clears stored data. Phase 5.
func runErase(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("erase", flag.ExitOnError)
	fs.Bool("yes", false, "skip the confirmation prompt")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return errNotImplemented
}

// runSpectrogram decodes a file and renders its spectrogram.
//
// This exists because a spectrogram is the first point in the pipeline where a
// mistake becomes *visible* rather than merely producing worse numbers. Aliasing,
// an off-by-one in framing and a wrong window all look obviously wrong in an
// image and are nearly undetectable in a unit test written against the same
// misunderstanding that caused them. Run it on a real song: you should see beats
// as vertical stripes and sustained notes as horizontal lines.
func runSpectrogram(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("spectrogram", flag.ExitOnError)
	out := fs.String("out", "", "output PNG path (default: debug/<name>.png)")
	from := fs.Float64("from", 0, "start offset in seconds")
	duration := fs.Float64("duration", 0, "seconds to render (0 = to the end)")
	peaks := fs.Bool("peaks", false, "overlay the extracted constellation peaks")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: engine spectrogram [flags] <audio-file>")
	}
	path := fs.Arg(0)

	cfg, err := config.Load()
	if err != nil {
		return err
	}

	decoded, err := audio.DecodeFile(ctx, path, cfg.Audio)
	if err != nil {
		return err
	}

	if *from > 0 || *duration > 0 {
		end := decoded.Duration
		if *duration > 0 {
			end = *from + *duration
		}
		if decoded, err = decoded.Slice(*from, end); err != nil {
			return err
		}
	}

	spec, err := dsp.Spectrogram(decoded, cfg.DSP)
	if err != nil {
		return err
	}

	target := *out
	if target == "" {
		base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		if *peaks {
			base += "-peaks"
		}
		target = dsp.DebugPath(base + ".png")
	}

	fmt.Printf("%s\n  %s\n  source: %.1fs, %d Hz, %d channel(s), peak %.3f\n",
		target, dsp.SpectrogramSummary(spec, cfg.DSP),
		decoded.Duration, decoded.SampleRate, decoded.Channels, decoded.Peak())

	if !*peaks {
		return dsp.SaveSpectrogramPNG(target, spec)
	}

	found, err := fingerprint.ExtractPeaks(spec, cfg.DSP)
	if err != nil {
		return err
	}
	seconds := float64(len(spec)) * cfg.DSP.FrameDuration()
	fmt.Printf("  %s\n", fingerprint.Summary(found, seconds))

	// Density is the dial that propagates into hashes/sec, index size and query
	// cost, so it is worth saying out loud when it leaves the useful range rather
	// than leaving it to be discovered as poor recall in Phase 6.
	if d := fingerprint.Density(found, seconds); d < 10 || d > 60 {
		fmt.Fprintf(os.Stderr,
			"  warning: %.1f peaks/sec is outside the useful 10-60 range\n", d)
	}

	return fingerprint.SaveConstellationPNG(target, spec, found, cfg.DSP)
}
