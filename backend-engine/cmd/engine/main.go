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
//	engine fingerprint <file>    hash a recording and report the distribution
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/api"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/audio"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/config"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/dsp"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/fingerprint"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/ingest"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/matcher"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/models"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/store/sqlite"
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
		{"fingerprint", "Hash an audio file and report the address distribution", runFingerprint},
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

// runIndex fills the index from a directory of audio.
func runIndex(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("index", flag.ExitOnError)
	workers := fs.Int("workers", 0, "concurrent fingerprint workers (0 = NumCPU)")
	force := fs.Bool("force", false, "rebuild songs that are already indexed")
	verbose := fs.Bool("v", false, "print skipped files too")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: engine index [flags] <directory>")
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	st, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	reporter := ingest.NewReporter(os.Stdout)
	reporter.Verbose = *verbose

	res, err := ingest.New(st, cfg).Directory(ctx, fs.Arg(0), ingest.Options{
		Workers:  *workers,
		Force:    *force,
		Progress: reporter.Handle,
	})
	reporter.Summary(res)

	// A cancelled run is not a failed one — it stopped because someone asked it
	// to, and everything it finished is committed and will be skipped next time.
	if errors.Is(err, context.Canceled) {
		fmt.Println("\ninterrupted — re-run to continue from here")
		return nil
	}
	return err
}

// runFind identifies a recording against the index.
func runFind(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("find", flag.ExitOnError)
	limit := fs.Int("limit", 5, "maximum number of matches to report")
	from := fs.Float64("from", 0, "start offset in seconds")
	duration := fs.Float64("duration", 0, "seconds of the file to use (0 = all)")
	all := fs.Bool("all", false, "show candidates below the confidence floor too")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: engine find [flags] <audio-file>")
	}
	path := fs.Arg(0)

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	st, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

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

	// The confidence policy lives here, not in the matcher. A command-line tool
	// has to decide what to print, and this is where the cost of a wrong answer
	// against a missed one is actually known.
	opts := matcher.Options{Limit: *limit, MinMatchRatio: matcher.SuggestedMinMatchRatio}
	if *all {
		// Every floor off, not just the confidence one. The flag exists for the
		// case where a recording that should match does not, and the useful
		// distinction there is between "the evidence was thin" and "there was no
		// evidence" — which a candidate list truncated by two other thresholds
		// cannot tell you.
		opts.MinMatchRatio = -1
		opts.MinAlignedHashes = 1
		opts.MinMatchedPairs = 1
	}

	start := time.Now()
	matches, err := matcher.FindMatchesOpts(ctx, decoded, st, cfg.DSP, opts)
	elapsed := time.Since(start)

	if errors.Is(err, matcher.ErrNoQueryHashes) {
		fmt.Printf("%s\n  no hashes — the recording is silent or too short to frame\n", path)
		return nil
	}
	if err != nil {
		return err
	}

	fmt.Printf("%s\n  %.1fs of audio, queried in %v\n\n",
		path, decoded.Duration, elapsed.Round(time.Millisecond))

	if len(matches) == 0 {
		fmt.Println("  no match")
		if *all {
			fmt.Println("  nothing in the index shares a single aligned hash with this recording")
		} else {
			fmt.Printf("  nothing cleared the %.0f%% confidence floor; -all shows what was considered\n",
				100*matcher.SuggestedMinMatchRatio)
		}
		return nil
	}
	if *all {
		fmt.Printf("  showing everything, including below the %.0f%% confidence floor\n\n",
			100*matcher.SuggestedMinMatchRatio)
	}

	fmt.Printf("  %-4s %-30s %-20s %10s %8s %7s %6s\n",
		"", "title", "artist", "at", "aligned", "ratio", "sep")
	for i, m := range matches {
		sep := "∞"
		if !math.IsInf(m.Separation, 1) {
			sep = fmt.Sprintf("%.2f", m.Separation)
		}
		fmt.Printf("  %-4d %-30s %-20s %10s %8d %6.1f%% %6s\n",
			i+1, truncate(m.SongTitle, 30), truncate(m.SongArtist, 20),
			timestamp(m.Timestamp), m.AlignedHashes, 100*m.MatchRatio, sep)
	}

	top := matches[0]
	fmt.Printf("\n  %s at %s — %d of %d query hashes agreed\n",
		top.SongTitle, timestamp(top.Timestamp), top.AlignedHashes, top.QueryHashes)
	return nil
}

// timestamp formats milliseconds as m:ss.
func timestamp(ms uint32) string {
	totalSeconds := ms / 1000
	return fmt.Sprintf("%d:%02d.%03d", totalSeconds/60, totalSeconds%60, ms%1000)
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

	st, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	srv, err := api.New(cfg, api.WithLogger(logger), api.WithStore(st), api.WithStats(statsAdapter{st}))
	if err != nil {
		return err
	}
	return srv.Run(ctx)
}

type statsAdapter struct {
	store interface {
		Stats(context.Context) (models.Stats, error)
	}
}

func (a statsAdapter) Stats(ctx context.Context) (api.Stats, error) {
	got, err := a.store.Stats(ctx)
	if err != nil {
		return api.Stats{}, err
	}
	return api.Stats{Songs: got.Songs, Fingerprints: got.Fingerprints}, nil
}

// openStore connects to the index with the current DSP settings.
//
// The signature is passed on every open, so an index built with different
// parameters refuses to load rather than silently matching nothing. That check
// is the entire reason config.DSP.Signature() exists.
func openStore(ctx context.Context, cfg config.Config) (*sqlite.Store, error) {
	return sqlite.Open(ctx, sqlite.Options{
		Path:         cfg.Storage.DBPath,
		DSPSignature: cfg.DSP.Signature(),
	})
}

// runStats reports what is in the index.
func runStats(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("stats", flag.ExitOnError)
	songs := fs.Bool("songs", false, "list the indexed songs")
	limit := fs.Int("limit", 50, "how many songs to list")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	st, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	stats, err := st.Stats(ctx)
	if err != nil {
		return err
	}

	fmt.Printf("%s\n  %d songs, %d fingerprints\n  dsp signature: %s\n",
		cfg.Storage.DBPath, stats.Songs, stats.Fingerprints, cfg.DSP.Signature())
	if stats.Songs > 0 {
		fmt.Printf("  %.0f fingerprints per song\n",
			float64(stats.Fingerprints)/float64(stats.Songs))
	}

	if !*songs {
		return nil
	}
	list, err := st.ListSongs(ctx, *limit, 0)
	if err != nil {
		return err
	}
	fmt.Printf("\n  %-6s %-32s %-24s %s\n", "id", "title", "artist", "source")
	for _, s := range list {
		source := s.YouTubeID
		if source == "" {
			source = "—"
		}
		fmt.Printf("  %-6d %-32s %-24s %s\n", s.ID, truncate(s.Title, 32), truncate(s.Artist, 24), source)
	}
	if len(list) == *limit && stats.Songs > *limit {
		fmt.Printf("  ... %d more, raise -limit to see them\n", stats.Songs-*limit)
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}

// runErase removes songs and their fingerprints.
//
// Deleting one song cascades to its fingerprints; deleting everything is the
// whole file. Both are irreversible and re-indexing is expensive, so neither
// happens without -yes.
func runErase(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("erase", flag.ExitOnError)
	yes := fs.Bool("yes", false, "confirm — required, since this cannot be undone")
	song := fs.Uint("song", 0, "erase one song by id instead of everything")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	st, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	if *song != 0 {
		target, err := st.GetSong(ctx, uint32(*song))
		if err != nil {
			return err
		}
		if !*yes {
			return fmt.Errorf("would erase song %d (%s — %s) and every fingerprint "+
				"belonging to it; re-run with -yes", target.ID, target.Artist, target.Title)
		}
		if err := st.DeleteSong(ctx, uint32(*song)); err != nil {
			return err
		}
		fmt.Printf("erased song %d (%s — %s)\n", target.ID, target.Artist, target.Title)
		return nil
	}

	stats, err := st.Stats(ctx)
	if err != nil {
		return err
	}
	if !*yes {
		return fmt.Errorf("would erase all %d songs and %d fingerprints from %s; "+
			"re-run with -yes", stats.Songs, stats.Fingerprints, cfg.Storage.DBPath)
	}

	list, err := st.ListSongs(ctx, 0, 0)
	if err != nil {
		return err
	}
	for _, s := range list {
		if err := st.DeleteSong(ctx, s.ID); err != nil {
			return fmt.Errorf("erasing song %d: %w", s.ID, err)
		}
	}
	fmt.Printf("erased %d songs and %d fingerprints\n", stats.Songs, stats.Fingerprints)
	return nil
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

// runFingerprint hashes one file and reports what came out.
//
// This is the collision-statistics tool. Its job is to answer three questions
// that no unit test can answer on synthetic audio: how many hashes a real track
// yields, how much of its address space it actually reaches, and whether any
// single address is carrying enough of the load to be worthless as evidence. An
// address produced by a thousand pairs will match every query against this song
// and distinguish nothing, while costing a full lookup each time.
//
// It reads a file and writes nothing, so it is safe to point at anything.
func runFingerprint(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("fingerprint", flag.ExitOnError)
	top := fs.Int("top", 10, "how many of the busiest addresses to list")
	songID := fs.Uint("song", 1, "song ID to stamp on the couples")
	from := fs.Float64("from", 0, "start offset in seconds")
	duration := fs.Float64("duration", 0, "seconds to hash (0 = to the end)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: engine fingerprint [flags] <audio-file>")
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

	// Time the hashing separately from the DSP in front of it. The Phase 4 budget
	// is two seconds for a three-minute track, and a decode that dominates the
	// total would hide a regression in the part being measured.
	start := time.Now()
	spec, err := dsp.Spectrogram(decoded, cfg.DSP)
	if err != nil {
		return err
	}
	peaks, err := fingerprint.ExtractPeaks(spec, cfg.DSP)
	if err != nil {
		return err
	}
	dspElapsed := time.Since(start)

	start = time.Now()
	fps, rep, err := fingerprint.FingerprintReport(peaks, uint32(*songID), cfg.DSP)
	if err != nil {
		return err
	}
	hashElapsed := time.Since(start)

	counts, _, err := fingerprint.AddressCounts(peaks, cfg.DSP)
	if err != nil {
		return err
	}
	dist := fingerprint.Distribute(counts)

	seconds := float64(len(spec)) * cfg.DSP.FrameDuration()
	fmt.Printf("%s\n  source: %.1fs, %d Hz, %d channel(s)\n  %s\n  %s\n  %s\n",
		path, decoded.Duration, decoded.SampleRate, decoded.Channels,
		fingerprint.Summary(peaks, seconds), rep, dist)
	fmt.Printf("  timing: %v spectrogram+peaks, %v hashing\n", dspElapsed, hashElapsed)
	fmt.Printf("  dsp signature: %s\n", cfg.DSP.Signature())

	if rep.Skipped > 0 {
		fmt.Fprintf(os.Stderr,
			"  warning: %d pairs skipped past %d ms — the constellation has a sparse stretch\n",
			rep.Skipped, fingerprint.MaxDeltaMs)
	}
	// The Phase 4 definition of done. Said out loud here rather than left to be
	// discovered as poor precision in Phase 6.
	if dist.BusiestShare > 0.01 {
		fmt.Fprintf(os.Stderr,
			"  warning: busiest address carries %.2f%% of the pairs, over the 1%% bar\n",
			100*dist.BusiestShare)
	}

	if *top <= 0 || len(counts) == 0 {
		return nil
	}

	busiest := make([]struct {
		addr uint32
		n    int
	}, 0, len(counts))
	for addr, n := range counts {
		busiest = append(busiest, struct {
			addr uint32
			n    int
		}{addr, n})
	}
	// Count descending, then address ascending — map order is not an order, and a
	// listing that reshuffles between runs cannot be diffed.
	sort.Slice(busiest, func(i, j int) bool {
		if busiest[i].n != busiest[j].n {
			return busiest[i].n > busiest[j].n
		}
		return busiest[i].addr < busiest[j].addr
	})
	if len(busiest) > *top {
		busiest = busiest[:*top]
	}

	fmt.Printf("\n  busiest addresses (%d of %d shown)\n", len(busiest), len(counts))
	fmt.Printf("  %-12s %-28s %8s %8s  %s\n", "address", "decoded", "pairs", "share", "anchor time")
	for _, b := range busiest {
		parts := fingerprint.UnpackAddress(b.addr)
		anchorHz, targetHz := parts.Hz(cfg.DSP)
		fmt.Printf("  %#08x   %-28s %8d %7.3f%%  %d ms\n",
			b.addr,
			fmt.Sprintf("%.0f→%.0f Hz, Δ%dms", anchorHz, targetHz, parts.DeltaMs),
			b.n, 100*float64(b.n)/float64(dist.Total),
			fps[b.addr].AnchorTimeMs)
	}
	return nil
}
