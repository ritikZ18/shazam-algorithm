package ytdlp

import (
	"strings"
	"testing"
	"time"
)

// The one rule in this package that is not negotiable: arguments are a slice, and
// nothing is ever interpolated into a shell. These tests are the standing proof.
func TestArgsPassHostileInputSafely(t *testing.T) {
	hostile := []string{
		"https://x.test/watch?v=a; rm -rf /",
		"https://x.test/watch?v=`whoami`",
		"https://x.test/watch?v=$(id)",
		"https://x.test/watch?v=a&&curl evil.test",
		"https://x.test/watch?v=a\nrm -rf /",
		`https://x.test/watch?v="a"'b'`,
	}

	for _, url := range hostile {
		args := Options{URL: url, OutputDir: "/tmp/out", Format: "mp3"}.Args()

		// The URL arrives as exactly one argument, unquoted and unescaped,
		// because exec.Command never invokes a shell to interpret it.
		last := args[len(args)-1]
		if last != url {
			t.Errorf("URL was rewritten:\n got %q\nwant %q", last, url)
		}
		// And it is behind the -- separator, so a URL starting with a dash cannot
		// be read as a flag.
		if args[len(args)-2] != "--" {
			t.Errorf("the URL is not preceded by --: %v", args[len(args)-2:])
		}
	}
}

func TestArgsCarryTheEssentialFlags(t *testing.T) {
	args := Options{
		URL: "https://x.test/v", OutputDir: "/data/dl", Format: "MP3", Quality: "5",
	}.Args()

	joined := strings.Join(args, " ")
	for _, want := range []string{
		"--no-playlist",   // a search or playlist link would fetch hundreds of files
		"--ignore-config", // the operator's config could move the output from under us
		"--extract-audio",
		"--audio-format mp3", // lowercased
		"--audio-quality 5",
		"--newline", // one line per event, not a redrawn carriage-return bar
		"--paths /data/dl",
		"--output %(id)s.%(ext)s", // the ID, never the title
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in:\n%s", want, joined)
		}
	}

	// Metadata is off unless asked for.
	if strings.Contains(joined, "--embed-metadata") {
		t.Error("--embed-metadata appeared without being requested")
	}
	if with := strings.Join(Options{
		URL: "u", OutputDir: "d", Format: "mp3", EmbedMetadata: true,
	}.Args(), " "); !strings.Contains(with, "--embed-metadata") {
		t.Error("EmbedMetadata did not add the flag")
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name string
		opts Options
		ok   bool
	}{
		{"complete", Options{URL: "u", OutputDir: "d", Format: "mp3"}, true},
		{"uppercase format", Options{URL: "u", OutputDir: "d", Format: "FLAC"}, true},
		{"no url", Options{OutputDir: "d", Format: "mp3"}, false},
		{"blank url", Options{URL: "   ", OutputDir: "d", Format: "mp3"}, false},
		{"no output dir", Options{URL: "u", Format: "mp3"}, false},
		{"no format", Options{URL: "u", OutputDir: "d"}, false},
		// An allowlist, because Format arrives from an HTTP request and reaches a
		// command line.
		{"executable format", Options{URL: "u", OutputDir: "d", Format: "exe"}, false},
		{"path as format", Options{URL: "u", OutputDir: "d", Format: "../../etc"}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.opts.Validate(); (err == nil) != tt.ok {
				t.Errorf("Validate() = %v, want ok=%v", err, tt.ok)
			}
		})
	}
}

func TestTimeoutDefaults(t *testing.T) {
	if got := (Options{}).timeout(); got != DefaultTimeout {
		t.Errorf("zero timeout became %v, want %v", got, DefaultTimeout)
	}
	if got := (Options{Timeout: time.Minute}).timeout(); got != time.Minute {
		t.Errorf("timeout is %v", got)
	}
}

func TestSearchURL(t *testing.T) {
	tests := []struct {
		name  string
		query string
		n     int
		want  string
	}{
		{"ordinary", "led zeppelin kashmir", 10, "ytsearch10:led zeppelin kashmir"},
		{"newlines collapse", "led\nzeppelin\rkashmir", 5, "ytsearch5:led zeppelin kashmir"},
		{"whitespace collapses", "  a   b  ", 3, "ytsearch3:a b"},
		{"zero becomes one", "a", 0, "ytsearch1:a"},
		{"negative becomes one", "a", -4, "ytsearch1:a"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SearchURL(tt.query, tt.n); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}

	// A newline in the query must not be able to become a second line of
	// anything downstream.
	if got := SearchURL("a\nytsearch1:b", 1); strings.Contains(got, "\n") {
		t.Errorf("a newline survived into %q", got)
	}
}
