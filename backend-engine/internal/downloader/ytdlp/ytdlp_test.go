package ytdlp_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/downloader/ytdlp"
)

// stub writes an executable standing in for yt-dlp and returns its path.
//
// A real binary rather than an interface, because the thing under test here *is*
// the process handling: argument passing, stream reading, exit status, timeout,
// and the pipe closing when the child dies. Stubbing that out would leave the
// bridge tested everywhere except the part that is hard.
func stub(t *testing.T, script string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stub is a shell script; the engine runs on Linux")
	}
	path := filepath.Join(t.TempDir(), "yt-dlp")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatalf("writing the stub: %v", err)
	}
	return path
}

// outputDir is the shell prologue that finds --paths in the argument list, which
// is also an assertion that the flag is passed the way the stub expects.
const outputDir = `
out=""
while [ $# -gt 0 ]; do
  case "$1" in
    --paths) out="$2"; shift 2 ;;
    *) shift ;;
  esac
done
`

func TestDownloadReadsProgressAndDestination(t *testing.T) {
	bin := stub(t, outputDir+`
echo "[youtube] abc: Downloading webpage"
echo "SHAZAMDL:0/1000"
echo "SHAZAMDL:250/1000"
echo "SHAZAMDL:1000/1000"
: > "$out/abc.mp3"
echo "[ExtractAudio] Destination: $out/abc.mp3"
`)

	var seen []float64
	res, err := ytdlp.New(bin).Download(context.Background(), ytdlp.Options{
		URL:       "https://example.com/watch?v=abc",
		OutputDir: t.TempDir(),
		Format:    "mp3",
	}, func(f float64) { seen = append(seen, f) })
	if err != nil {
		t.Fatalf("Download: %v\nstderr: %s", err, res.Stderr)
	}

	if !strings.HasSuffix(res.Path, "abc.mp3") {
		t.Errorf("path is %q, want the file yt-dlp named", res.Path)
	}
	if _, err := os.Stat(res.Path); err != nil {
		t.Errorf("the reported path does not exist: %v", err)
	}

	// Progress arrives during the run, not after it: the whole reason stdout is
	// read while the process lives.
	if len(seen) < 3 {
		t.Fatalf("saw %d progress callbacks, want the three the stub emitted", len(seen))
	}
	if seen[len(seen)-1] != 1 {
		t.Errorf("final progress is %v, want 1", seen[len(seen)-1])
	}
	for i, f := range seen {
		if f < 0 || f > 1 {
			t.Errorf("progress[%d] = %v, outside 0..1", i, f)
		}
	}
}

// A clean exit that produced no file is a failure, not a success with an empty
// path — the caller would otherwise cache a file that is not there.
func TestDownloadWithoutAnOutputFile(t *testing.T) {
	bin := stub(t, `echo "[download] nothing to do"`)

	_, err := ytdlp.New(bin).Download(context.Background(), ytdlp.Options{
		URL: "https://example.com/x", OutputDir: t.TempDir(), Format: "mp3",
	}, nil)
	if !errors.Is(err, ytdlp.ErrNoOutput) {
		t.Errorf("got %v, want ErrNoOutput", err)
	}
}

// yt-dlp naming a file it did not write.
func TestDownloadWhenTheNamedFileIsMissing(t *testing.T) {
	bin := stub(t, outputDir+`echo "[ExtractAudio] Destination: $out/ghost.mp3"`)

	_, err := ytdlp.New(bin).Download(context.Background(), ytdlp.Options{
		URL: "https://example.com/x", OutputDir: t.TempDir(), Format: "mp3",
	}, nil)
	if !errors.Is(err, ytdlp.ErrNoOutput) {
		t.Errorf("got %v, want ErrNoOutput", err)
	}
}

func TestDownloadCarriesStderrOnFailure(t *testing.T) {
	bin := stub(t, `
echo "ERROR: [youtube] abc: Video unavailable" >&2
exit 1
`)

	res, err := ytdlp.New(bin).Download(context.Background(), ytdlp.Options{
		URL: "https://example.com/x", OutputDir: t.TempDir(), Format: "mp3",
	}, nil)

	var exit *ytdlp.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("got %T (%v), want *ytdlp.ExitError", err, err)
	}
	// The output has to survive the failure, or the layer above has nothing to
	// classify and every failure becomes "it didn't work".
	if !strings.Contains(exit.Stderr, "Video unavailable") {
		t.Errorf("stderr did not reach the caller: %q", exit.Stderr)
	}
	if !strings.Contains(res.Stderr, "Video unavailable") {
		t.Errorf("the Result lost the stderr: %q", res.Stderr)
	}
}

// yt-dlp will sit on a stalled connection indefinitely, and an unkillable
// process holds a slot other jobs are queued behind.
func TestDownloadTimesOut(t *testing.T) {
	bin := stub(t, `sleep 30`)

	start := time.Now()
	_, err := ytdlp.New(bin).Download(context.Background(), ytdlp.Options{
		URL: "https://example.com/x", OutputDir: t.TempDir(), Format: "mp3",
		Timeout: 150 * time.Millisecond,
	}, nil)

	if !errors.Is(err, ytdlp.ErrRunTimeout) {
		t.Errorf("got %v, want ErrRunTimeout", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("took %v to give up on a 150ms timeout", elapsed)
	}
}

func TestDownloadCancellation(t *testing.T) {
	bin := stub(t, `sleep 30`)

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	if _, err := ytdlp.New(bin).Download(ctx, ytdlp.Options{
		URL: "https://example.com/x", OutputDir: t.TempDir(), Format: "mp3",
	}, nil); err == nil {
		t.Error("a cancelled download returned no error")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("cancellation took %v to take effect", elapsed)
	}
}

// A long line — yt-dlp emits format tables that blow past the scanner's default
// 64 KiB buffer, and a scan error mid-download would truncate the run.
func TestDownloadSurvivesVeryLongLines(t *testing.T) {
	bin := stub(t, outputDir+`
awk 'BEGIN { s=""; for (i=0;i<200000;i++) s=s "x"; print s }'
echo "SHAZAMDL:1/2"
: > "$out/long.mp3"
echo "[ExtractAudio] Destination: $out/long.mp3"
`)

	res, err := ytdlp.New(bin).Download(context.Background(), ytdlp.Options{
		URL: "https://example.com/x", OutputDir: t.TempDir(), Format: "mp3",
	}, nil)
	if err != nil {
		t.Fatalf("a 200 KiB line broke the download: %v", err)
	}
	if !strings.HasSuffix(res.Path, "long.mp3") {
		t.Errorf("path is %q", res.Path)
	}
}

func TestSearchParsesResults(t *testing.T) {
	bin := stub(t, `
echo '{"id":"aaa","title":"Kashmir","channel":"Led Zeppelin - Topic","duration":512.0,"view_count":8000000,"webpage_url":"https://youtu.be/aaa"}'
echo '{"id":"bbb","title":"Kashmir (Live)","uploader":"someone","duration":540.0,"view_count":1200}'
echo '{"title":"no id at all","duration":100}'
`)

	got, err := ytdlp.New(bin).Search(context.Background(), "led zeppelin kashmir", 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d results, want the 2 with IDs", len(got))
	}
	if got[0].ID != "aaa" || got[0].Duration != 512 || got[0].Views != 8_000_000 {
		t.Errorf("first result parsed as %+v", got[0])
	}
	// A missing webpage_url is filled in, because the resolver hands the URL
	// straight to a download and an empty one fails much later than here.
	if got[1].URL == "" {
		t.Error("the second result has no URL")
	}
	if !strings.Contains(got[1].URL, "bbb") {
		t.Errorf("derived URL is %q", got[1].URL)
	}
}

func TestSearchOnAFailedRun(t *testing.T) {
	bin := stub(t, `echo "ERROR: unable to extract" >&2; exit 1`)

	if _, err := ytdlp.New(bin).Search(context.Background(), "x", 5); err == nil {
		t.Error("a failed search returned no error")
	}
}

func TestVersionIsCachedAcrossCalls(t *testing.T) {
	// Each call appends; if Version ran twice the file would have two lines.
	counter := filepath.Join(t.TempDir(), "calls")
	bin := stub(t, `echo run >> `+counter+`
echo "2025.09.05"`)

	r := ytdlp.New(bin)
	for i := 0; i < 3; i++ {
		v, err := r.Version(context.Background())
		if err != nil {
			t.Fatalf("Version: %v", err)
		}
		if v != "2025.09.05" {
			t.Errorf("version is %q", v)
		}
	}

	body, err := os.ReadFile(counter)
	if err != nil {
		t.Fatalf("reading the call counter: %v", err)
	}
	if n := len(strings.Fields(string(body))); n != 1 {
		t.Errorf("the binary ran %d times for 3 Version calls", n)
	}
}

func TestMissingBinary(t *testing.T) {
	r := ytdlp.New("/nonexistent/yt-dlp-definitely-not-here")

	if err := r.Available(); !errors.Is(err, ytdlp.ErrNotInstalled) {
		t.Errorf("Available gave %v, want ErrNotInstalled", err)
	}
	if _, err := r.Download(context.Background(), ytdlp.Options{
		URL: "https://example.com/x", OutputDir: t.TempDir(), Format: "mp3",
	}, nil); !errors.Is(err, ytdlp.ErrNotInstalled) {
		t.Errorf("Download gave %v, want ErrNotInstalled", err)
	}
}
