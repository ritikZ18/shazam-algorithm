package ytdlp

import (
	"math"
	"testing"
)

// Most lines yt-dlp writes are not progress: format selection, warnings, ffmpeg
// chatter and its own summary all arrive on the same stream. A parser that
// panicked or guessed on those would take the download down with it.
func TestParseProgress(t *testing.T) {
	tests := []struct {
		name string
		line string
		want float64
		ok   bool
	}{
		{"start", "SHAZAMDL:0/1000", 0, true},
		{"partway", "SHAZAMDL:250/1000", 0.25, true},
		{"complete", "SHAZAMDL:1000/1000", 1, true},
		{"padded", "  SHAZAMDL: 250 / 1000  ", 0.25, true},
		{"float bytes", "SHAZAMDL:250.5/1001.0", 0.25025, true},

		// Over-run: yt-dlp's total is an estimate when the server sent no
		// content-length, and a bar reading 104% looks like a bug in the wrong
		// place.
		{"over one hundred percent", "SHAZAMDL:1200/1000", 1, true},

		// Unknown total — a live stream, or a server that sent no length. There
		// is a download happening but no fraction, and inventing one produces a
		// bar that jumps backwards.
		{"NA total", "SHAZAMDL:500/NA", 0, false},
		{"zero total", "SHAZAMDL:500/0", 0, false},
		{"negative total", "SHAZAMDL:500/-1", 0, false},

		{"not progress", "[download] Destination: /tmp/a.mp3", 0, false},
		{"empty", "", 0, false},
		{"prefix only", "SHAZAMDL:", 0, false},
		{"no separator", "SHAZAMDL:1000", 0, false},
		{"garbage numerator", "SHAZAMDL:abc/1000", 0, false},
		{"garbage denominator", "SHAZAMDL:1000/abc", 0, false},
		{"truncated mid-write", "SHAZAMDL:12", 0, false},
		{"double separator", "SHAZAMDL:1/2/3", 0, false},
		{"ffmpeg noise", "size=    1024kB time=00:00:30.00 bitrate= 279.6kbits/s", 0, false},
		{"a title that mentions the prefix", "[download] SHAZAMDL: The Song", 0, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := ParseProgress(tt.line)
			if ok != tt.ok {
				t.Fatalf("ok = %v, want %v (got %v)", ok, tt.ok, got)
			}
			if ok && math.Abs(got-tt.want) > 1e-6 {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

// Whatever comes in, the output is a usable fraction or an honest no.
func TestParseProgressNeverReturnsNonsense(t *testing.T) {
	lines := []string{
		"SHAZAMDL:" + string(rune(0)) + "/1000",
		"SHAZAMDL:1e309/1",   // overflows float64
		"SHAZAMDL:-500/1000", // negative bytes downloaded
		"SHAZAMDL:NaN/1000",
		"SHAZAMDL:Inf/Inf",
		"SHAZAMDL:/",
		"SHAZAMDL://",
	}

	for _, line := range lines {
		got, ok := ParseProgress(line)
		if !ok {
			continue
		}
		if math.IsNaN(got) || math.IsInf(got, 0) || got < 0 || got > 1 {
			t.Errorf("%q produced %v", line, got)
		}
	}
}

// The final file is not the one yt-dlp downloads: extraction re-encodes and the
// extension changes underneath the output template, so asking is more reliable
// than predicting.
func TestDestinationOf(t *testing.T) {
	tests := []struct {
		name string
		line string
		want string
		ok   bool
	}{
		{"extract audio", "[ExtractAudio] Destination: /data/dl/abc.mp3", "/data/dl/abc.mp3", true},
		{"download", "[download] Destination: /data/dl/abc.webm", "/data/dl/abc.webm", true},
		{"merger, quoted", `[Merger] Merging formats into "/data/dl/abc.mkv"`, "/data/dl/abc.mkv", true},
		{"already downloaded", "[download] /data/dl/abc.mp3 has already been downloaded", "/data/dl/abc.mp3", true},
		{"leading whitespace", "   [ExtractAudio] Destination: /a/b.mp3", "/a/b.mp3", true},
		{"spaces in the path", "[ExtractAudio] Destination: /data/My Music/abc.mp3", "/data/My Music/abc.mp3", true},

		{"progress line", "SHAZAMDL:1/2", "", false},
		{"empty destination", "[ExtractAudio] Destination: ", "", false},
		{"unrelated", "[youtube] abc: Downloading webpage", "", false},
		{"empty", "", "", false},
		{"deleting original", "Deleting original file /data/dl/abc.webm (pass -k to keep)", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := DestinationOf(tt.line)
			if ok != tt.ok {
				t.Fatalf("ok = %v, want %v (got %q)", ok, tt.ok, got)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
