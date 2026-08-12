package downloader_test

import (
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/downloader"
)

func TestSafeFilename(t *testing.T) {
	tests := []struct {
		name   string
		artist string
		title  string
		ext    string
		want   string
	}{
		{"ordinary", "Led Zeppelin", "Kashmir", "mp3", "Led Zeppelin - Kashmir.mp3"},
		{"extension with a dot", "A", "B", ".flac", "A - B.flac"},
		{"no artist", "", "Untitled Demo", "mp3", "Untitled Demo.mp3"},
		{"no title", "Someone", "", "mp3", "Someone.mp3"},

		// Traversal cannot survive, because the separators it is made of are gone.
		{"traversal in the title", "..", "../../etc/passwd", "mp3", "etc passwd.mp3"},
		{"backslash traversal", "x", `..\..\windows\system32`, "mp3", "x - windows system32.mp3"},
		{"absolute path", "", "/etc/shadow", "mp3", "etc shadow.mp3"},

		{"NUL byte", "Art\x00ist", "Ti\x00tle", "mp3", "Art ist - Ti tle.mp3"},
		{"control characters", "A\tB", "C\nD\rE", "mp3", "A B - C D E.mp3"},
		{"windows illegal set", "AC/DC", `Song: "Live"? <yes> |maybe|*`, "mp3",
			"AC DC - Song Live yes maybe.mp3"},

		// Windows device names, with and without an extension.
		{"reserved bare", "", "CON", "mp3", "_CON.mp3"},
		{"reserved lowercase", "", "nul", "mp3", "_nul.mp3"},
		{"reserved with extension in title", "", "com1.txt", "mp3", "_com1.txt.mp3"},
		{"reserved as a word is fine", "", "Contact", "mp3", "Contact.mp3"},

		{"leading dot", "", ".hidden", "mp3", "hidden.mp3"},
		{"trailing dots and spaces", "", "Song...   ", "mp3", "Song.mp3"},
		{"only dots", "", "...", "mp3", "download.mp3"},
		{"only illegal characters", "", `///\\\`, "mp3", "download.mp3"},
		{"empty everything", "", "", "mp3", "download.mp3"},
		{"no extension", "A", "B", "", "A - B"},

		{"collapses whitespace", "The    Band", "A   Song", "mp3", "The Band - A Song.mp3"},
		{"unicode is preserved", "宇多田ヒカル", "First Love", "m4a", "宇多田ヒカル - First Love.m4a"},
		{"emoji title survives", "", "🎵🎶", "mp3", "🎵🎶.mp3"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := downloader.SafeFilename(tt.artist, tt.title, tt.ext)
			if got != tt.want {
				t.Errorf("SafeFilename(%q, %q, %q)\n got %q\nwant %q",
					tt.artist, tt.title, tt.ext, got, tt.want)
			}
		})
	}
}

// The property that matters more than any single case: whatever goes in, what
// comes out is one path component that cannot escape a directory.
func TestSafeFilenameIsAlwaysOneComponent(t *testing.T) {
	inputs := []string{
		"../../../etc/passwd",
		`..\..\..\windows\system32\config\sam`,
		"/absolute/path",
		"C:\\Windows\\System32",
		"a/b/c",
		"\x00/\x00",
		"....//....//",
		strings.Repeat("../", 100),
	}

	for _, in := range inputs {
		got := downloader.SafeFilename(in, in, "mp3")

		if dir := filepath.Dir(got); dir != "." {
			t.Errorf("%q produced %q, which has directory %q", in, got, dir)
		}
		if strings.ContainsAny(got, `/\`) {
			t.Errorf("%q produced %q, which contains a separator", in, got)
		}
		if got == "" || got == "." || got == ".." {
			t.Errorf("%q produced %q", in, got)
		}
	}
}

// Filesystems cap a path component at 255 bytes, and a rune count says nothing
// about that: one CJK character is three bytes and one emoji is four.
func TestSafeFilenameLength(t *testing.T) {
	tests := []struct {
		name  string
		title string
	}{
		{"300 ascii characters", strings.Repeat("a", 300)},
		{"300 CJK characters", strings.Repeat("あ", 300)},
		{"300 emoji", strings.Repeat("🎵", 300)},
		{"a tracklist pasted into a tag", strings.Repeat("01. Some Song Title - ", 40)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := downloader.SafeFilename("Artist", tt.title, "mp3")

			if len(got) > 255 {
				t.Errorf("%d bytes, over the 255-byte component limit", len(got))
			}
			if !utf8.ValidString(got) {
				t.Errorf("truncation split a rune: %q is not valid UTF-8", got)
			}
			if !strings.HasSuffix(got, ".mp3") {
				t.Errorf("truncation ate the extension: %q", got)
			}
		})
	}
}

// Bytes that are not valid UTF-8 at all — which a tag written by any encoder in
// any decade can contain.
func TestSafeFilenameInvalidUTF8(t *testing.T) {
	got := downloader.SafeFilename("", "caf\xc3\x28 song", "mp3")

	if !utf8.ValidString(got) {
		t.Errorf("%q is not valid UTF-8", got)
	}
	if got == "" || got == ".mp3" {
		t.Errorf("invalid input produced %q", got)
	}
	t.Logf("invalid UTF-8 became %q", got)
}
