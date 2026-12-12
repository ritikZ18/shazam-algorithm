import { useCallback, useEffect, useRef, useState } from 'react';

import { TopBar } from './components/TopBar';
import { Tile } from './components/Tile';
import { ListenOrb, type OrbState } from './components/ListenOrb';
import { Spectrogram } from './components/Spectrogram';
import { MetricCard } from './components/MetricCard';
import { OffsetHistogram } from './components/OffsetHistogram';
import { MatchCard } from './components/MatchCard';
import { MatchRow } from './components/MatchRow';
import { DownloadRow } from './components/DownloadRow';
import { EmptyState } from './components/EmptyState';
import { ErrorBanner } from './components/ErrorBanner';
import { Button } from './components/Button';
import { Icon } from './components/Icon';
import { HistorySheet } from './components/HistorySheet';
import { EngineSettings } from './components/EngineSettings';
import { ConnectGate } from './components/ConnectGate';
import { ThemePicker } from './components/ThemePicker';
import { AmbientBackdrop } from './components/AmbientBackdrop';
import { ToastStack, type ToastMessage } from './components/Toast';

import { useMicrophone } from './hooks/useMicrophone';
import { useRecognition, MIN_RECOGNITION_SECONDS } from './hooks/useRecognition';
import { useEngineStats } from './hooks/useEngineStats';
import { useDownloadJob } from './hooks/useDownloadJob';
import { useHistory } from './hooks/useHistory';
import { useTheme } from './hooks/useTheme';

import { identifyFile, ApiError } from './lib/api';
import { integer, newId, round } from './lib/format';
import type { Confidence, Match } from './lib/types';

const DEFAULT_FORMAT = 'mp3' as const;

export default function App() {
  const [historyOpen, setHistoryOpen] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [themeOpen, setThemeOpen] = useState(false);
  const [toasts, setToasts] = useState<ToastMessage[]>([]);
  const [fileBusy, setFileBusy] = useState(false);
  const [fileResult, setFileResult] = useState<{
    matches: Match[];
    confidence: Confidence;
  } | null>(null);
  const [fileError, setFileError] = useState<string | null>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);

  const stats = useEngineStats();
  const history = useHistory();
  const recognition = useRecognition();
  const { theme, setTheme } = useTheme();

  const pushAudio = useCallback(
    (samples: Float32Array, sampleRate: number) =>
      recognition.pushAudio(samples, sampleRate),
    [recognition],
  );
  const mic = useMicrophone(pushAudio);

  const download = useDownloadJob(history.syncJob);

  const toast = useCallback((text: string, tone?: ToastMessage['tone']) => {
    setToasts((prev) => [...prev, { id: newId(), text, ...(tone ? { tone } : {}) }]);
  }, []);

  const dismissToast = useCallback(
    (id: string) => setToasts((prev) => prev.filter((t) => t.id !== id)),
    [],
  );

  // ---------------------------------------------------------------------
  // Recognition lifecycle
  // ---------------------------------------------------------------------

  const stopListening = useCallback(() => {
    mic.stop();
    recognition.end();
  }, [mic, recognition]);

  const startListening = useCallback(async () => {
    setFileResult(null);
    setFileError(null);
    recognition.begin();
    await mic.start();
  }, [mic, recognition]);

  const toggleListening = useCallback(() => {
    if (mic.state === 'active') stopListening();
    else void startListening();
  }, [mic.state, startListening, stopListening]);

  // The mic keeps running after a result arrives, which wastes battery and keeps
  // the browser's recording indicator lit for no reason. The same applies when
  // the socket dies: capturing audio nothing is receiving drains the battery and
  // leaves the recording indicator on with no way to explain it.
  useEffect(() => {
    if (
      (recognition.phase === 'resolved' || recognition.phase === 'error') &&
      mic.state === 'active'
    ) {
      mic.stop();
    }
  }, [recognition.phase, mic]);

  // Commit a finished attempt to history exactly once.
  //
  // The guard is a plain boolean rather than a key derived from the match: an
  // identity key looks tidier but silently drops the second of two consecutive
  // recognitions of the same song at the same offset, which is exactly what
  // "Identify again" produces. Arming on entry to a non-terminal phase and
  // disarming on commit makes one attempt mean one row regardless of content.
  const committedRef = useRef(false);
  const { phase, matches: liveMatches, confidence: liveConfidence } = recognition;
  const addToHistory = history.add;

  useEffect(() => {
    if (phase === 'idle' || phase === 'buffering') committedRef.current = false;
  }, [phase]);

  useEffect(() => {
    if (phase !== 'resolved' && phase !== 'no-match') return;
    if (committedRef.current) return;
    committedRef.current = true;

    const top = liveMatches[0] ?? null;
    addToHistory({
      outcome:
        phase === 'no-match'
          ? 'no-match'
          : liveConfidence && liveConfidence.separation < 2
            ? 'low-confidence'
            : 'matched',
      match: top,
      confidence: liveConfidence ?? null,
    });
  }, [phase, liveMatches, liveConfidence, addToHistory]);

  // ---------------------------------------------------------------------
  // File fallback — the escape hatch for every microphone failure
  // ---------------------------------------------------------------------

  const onPickFile = useCallback(
    async (file: File) => {
      setFileBusy(true);
      setFileError(null);
      setFileResult(null);
      recognition.reset();
      try {
        const result = await identifyFile(file);
        setFileResult(result);
        const top = result.matches[0] ?? null;
        history.add({
          outcome: !top
            ? 'no-match'
            : result.confidence.separation < 2
              ? 'low-confidence'
              : 'matched',
          match: top,
          confidence: result.confidence,
        });
      } catch (err) {
        setFileError(
          err instanceof ApiError ? err.message : "That file couldn't be identified.",
        );
      } finally {
        setFileBusy(false);
      }
    },
    [history, recognition],
  );

  // ---------------------------------------------------------------------
  // Downloads
  // ---------------------------------------------------------------------

  const onDownload = useCallback(
    async (match: Match) => {
      const jobId = await download.start(match.songId, DEFAULT_FORMAT);
      if (!jobId) {
        toast(download.error ?? "Couldn't start that download.", 'danger');
        return;
      }
      const entry = history.entries.find((e) => e.match?.songId === match.songId);
      if (entry) {
        history.attachDownload(entry.id, {
          jobId,
          format: DEFAULT_FORMAT,
          state: 'queued',
          progress: 0,
        });
      }
      toast(`Downloading ${match.songTitle}`);
    },
    [download, history, toast],
  );

  useEffect(() => {
    if (download.job?.state === 'ready') toast('Downloaded', 'success');
  }, [download.job?.state, toast]);

  // ---------------------------------------------------------------------
  // History restart actions — the "start over" paths
  // ---------------------------------------------------------------------

  const onIdentifyAgain = useCallback(
    (id: string) => {
      history.restart(id);
      setHistoryOpen(false);
      recognition.reset();
      void startListening();
    },
    [history, recognition, startListening],
  );

  const onDownloadAgain = useCallback(
    (id: string) => {
      const match = history.restart(id);
      if (!match) return;
      setHistoryOpen(false);
      void onDownload(match);
    },
    [history, onDownload],
  );

  // ---------------------------------------------------------------------
  // Connection gate
  // ---------------------------------------------------------------------

  // Latched, not derived: the gate guards the first connection only. Once the
  // engine has answered, a later failure shows the banner instead of throwing the
  // interface away mid-use.
  const [everConnected, setEverConnected] = useState(false);
  useEffect(() => {
    if (stats.stats) setEverConnected(true);
  }, [stats.stats]);

  // ---------------------------------------------------------------------
  // Derived view state
  // ---------------------------------------------------------------------

  const engineOnline = stats.error === null && stats.stats !== null;
  const indexEmpty = stats.stats?.songs === 0;
  // Preview counts as listening for everything visual: the analyser is live, so
  // the spectrogram draws and the orb reacts. Only matching is unavailable.
  const listening = mic.state === 'active';
  const previewing = recognition.phase === 'preview';

  // Nothing but the microphone and the spectrum until an attempt has run.
  //
  // Results, telemetry and the histogram are all readouts of a recognition that
  // has not happened yet — on first load they are three tiles of em-dashes and
  // empty states, which is a lot of screen spent saying "nothing here". Holding
  // them back keeps the idle screen to the one thing there is to do, and means
  // the reveal itself marks that something was measured.
  const hasAttempted =
    recognition.phase !== 'idle' || fileResult !== null || fileBusy;
  const matches = fileResult?.matches ?? recognition.matches;
  const confidence = fileResult?.confidence ?? recognition.confidence;
  const topMatch = matches[0];
  const provisional = recognition.phase === 'partial';
  const buffering = recognition.phase === 'buffering';

  const orbState: OrbState =
    mic.state === 'requesting'
      ? 'requesting'
      : mic.state === 'denied' || mic.state === 'no-device'
        ? 'blocked'
        : listening
          ? 'listening'
          : recognition.phase === 'resolved'
            ? 'resolved'
            : 'idle';

  const micBlocked = mic.state === 'denied' || mic.state === 'no-device' || mic.state === 'error';

  // Telemetry shows em-dashes until something has actually been measured; zero
  // is a measurement, and printing it before one exists is a small lie.
  const peakDensity = confidence?.peakDensity;
  const separation = confidence?.separation;

  const statusLine = micBlocked
    ? 'Microphone unavailable'
    : mic.state === 'requesting'
      ? 'Allow microphone access to continue'
      : // The recognition socket failing while the mic is still open produced
        // "Listening · 0.0s buffered" over a dead connection — the orb claiming
        // to work while the banner said it had stopped. The error wins.
        recognition.phase === 'error'
        ? 'Connection lost'
        : recognition.phase === 'preview'
          ? 'Microphone live · matching not available yet'
          : buffering
          ? `Listening… ${round(recognition.bufferedSeconds, 1)}s of ${MIN_RECOGNITION_SECONDS}s`
          : listening
            ? `Listening · ${round(recognition.bufferedSeconds, 1)}s buffered`
            : recognition.phase === 'resolved'
              ? 'Identified'
              : 'Tap to identify';

  // Everything past this point calls the engine or displays something it
  // computed, so there is nothing worth rendering until it has answered once.
  if (!everConnected) {
    return (
      <div className="page-wash min-h-dvh">
        <AmbientBackdrop />
        <ConnectGate
          checking={stats.loading}
          error={stats.error}
          onConnect={stats.refresh}
          onOpenTheme={() => setThemeOpen(true)}
        />
        {/* Reachable from the gate too. It is the first screen anyone sees, and
            being stuck with a palette until you can get past a connection error
            is a poor first impression. */}
        <ThemePicker
          open={themeOpen}
          current={theme}
          onSelect={setTheme}
          onClose={() => setThemeOpen(false)}
        />
      </div>
    );
  }

  return (
    <div className="page-wash min-h-dvh">
      <AmbientBackdrop />
      <TopBar
        stats={stats.stats}
        online={engineOnline}
        historyCount={history.entries.length}
        onOpenHistory={() => setHistoryOpen(true)}
        onOpenSettings={() => setSettingsOpen(true)}
        onOpenTheme={() => setThemeOpen(true)}
      />

      {stats.error && (
        <ErrorBanner
          message={stats.error}
          onRetry={stats.refresh}
          onConfigure={() => setSettingsOpen(true)}
        />
      )}
      {recognition.error && (
        <ErrorBanner message={recognition.error} onRetry={() => recognition.reset()} />
      )}
      {fileError && (
        <ErrorBanner message={fileError} onDismiss={() => setFileError(null)} />
      )}

      {/* Bento.
          Tiles of varied size packed tightly, rather than full-width cards
          stacked down the page — which is what keeps the whole interface inside
          one viewport instead of demanding a scroll to reach the histogram.

          The desktop grid is capped to the viewport height with the results
          column scrolling internally, so the signal side never moves. On mobile
          it stacks and the page scrolls normally; forcing a 5-tile bento into
          640px would shrink everything past legibility. */}
      <main
        className="mx-auto grid w-full max-w-6xl auto-rows-min grid-cols-2 gap-2.5 px-3 py-3
                   lg:h-[calc(100dvh-3.5rem)] lg:grid-cols-12
                   lg:grid-rows-[minmax(0,1fr)_auto_auto_auto]
                   lg:gap-3 lg:overflow-hidden lg:px-4 lg:py-4"
      >
        {/* ---- Orb. The hero on mobile, a tall tile on desktop. ---- */}
        {micBlocked ? (
          <Tile className="col-span-2 lg:col-span-5 lg:row-start-1" label="Microphone">
            <EmptyState
              compact
              icon={mic.state === 'no-device' ? 'alert' : 'microphone'}
              title={
                mic.state === 'no-device' ? 'No microphone found' : 'Microphone blocked'
              }
              body={
                mic.error?.message ??
                "Enable it in your browser's site settings, then try again."
              }
              action={
                <Button size="sm" onClick={() => fileInputRef.current?.click()}>
                  <Icon name="upload" size={14} />
                  Use a file
                </Button>
              }
              secondary={
                <Button variant="ghost" size="sm" onClick={() => void startListening()}>
                  Try again
                </Button>
              }
            />
          </Tile>
        ) : (
          <Tile
            className="col-span-2 items-center justify-center lg:col-span-5 lg:row-start-1"
            tone="flush"
            padded={false}
          >
            <div className="flex flex-1 flex-col items-center justify-center gap-2.5 py-4">
              <ListenOrb
                state={orbState}
                onToggle={toggleListening}
                analyser={mic.analyser}
                size="md"
              />
              <p
                className="px-3 text-center text-[13px] font-medium text-brand-700"
                aria-live="polite"
              >
                {statusLine}
              </p>
              <Button
                variant="ghost"
                size="sm"
                onClick={() => fileInputRef.current?.click()}
              >
                <Icon name="upload" size={14} />
                {fileBusy ? 'Identifying…' : 'Use a file'}
              </Button>
            </div>
          </Tile>
        )}

        {/* ---- Spectrum. Always present: it is live the moment the mic opens,
                 and it is the other half of "the mic thing and the spectrum
                 thing" that the idle screen is meant to be. ---- */}
        <Tile
          label="Spectrum"
          className={`col-span-2 ${hasAttempted ? 'lg:col-span-5' : 'lg:col-span-5 lg:col-start-4'}`}
        >
          <Spectrogram
            analyser={mic.analyser}
            active={listening}
            className="h-16 sm:h-20"
            theme={theme}
          />
        </Tile>

        {/* ---- Everything below is a readout of a recognition, so it appears
                 only once one has been attempted. ---- */}
        {hasAttempted && (
          <>
        <Tile
          label="Top matches"
          className="col-span-2 lg:col-span-7 lg:row-span-4 lg:row-start-1"
        >
          <div
            aria-live="polite"
            className="flex min-h-0 flex-1 flex-col gap-2 lg:overflow-y-auto"
          >
            {indexEmpty ? (
              <EmptyState
                compact
                icon="music"
                title="The reference index is empty"
                body="Add permitted audio tracks to ./demo-audio, then run ./start.sh --index ./demo-audio. SignalIndex extracts spectral landmarks and stores them in SQLite; no model training is involved."
                action={
                  <Button variant="ghost" size="sm" onClick={stats.refresh}>
                    Check again
                  </Button>
                }
              />
            ) : topMatch ? (
              <>
                <MatchCard
                  match={topMatch}
                  confidence={confidence}
                  provisional={provisional}
                  onDownload={() => void onDownload(topMatch)}
                />
                {matches.length > 1 && (
                  <ul className="px-1">
                    {matches.slice(1, 5).map((m) => (
                      <MatchRow key={`${m.songId}-${m.timestamp}`} match={m} />
                    ))}
                  </ul>
                )}
              </>
            ) : recognition.phase === 'no-match' ? (
              <EmptyState
                compact
                icon="alert"
                title="No match"
                body="This recording isn't in the index yet, or the audio was too noisy to fingerprint."
                action={
                  <Button size="sm" onClick={() => void startListening()}>
                    Listen again
                  </Button>
                }
              />
            ) : previewing ? (
              <EmptyState
                compact
                icon="wave"
                title="Microphone is working"
                body="Watch the spectrum — fuchsia bars are the peaks being detected. Matching needs the engine's streaming endpoint, which lands with Phase 6."
              />
            ) : listening || buffering ? (
              <div className="flex flex-1 flex-col items-center justify-center gap-1 py-6 text-center">
                <p className="text-[14px] font-medium text-brand-900">Listening…</p>
                <p className="max-w-[34ch] text-[12px] text-brand-600">
                  {buffering
                    ? `The engine needs ${MIN_RECOGNITION_SECONDS} seconds of audio before it can match.`
                    : 'Watching for peaks.'}
                </p>
              </div>
            ) : (
              <EmptyState
                compact
                icon="wave"
                title="Ready when you are"
                body="Play something and tap the button. You'll see peaks light up as it listens."
              />
            )}

            {download.job && topMatch && (
              <div className="mt-1 border-t border-brand-600/12 pt-2">
                <p className="mb-1.5 text-[10px] font-semibold tracking-[0.08em] text-brand-600 uppercase">
                  Download
                </p>
                <DownloadRow
                  job={download.job}
                  title={topMatch.songTitle}
                  onRetry={() => void download.restart()}
                />
              </div>
            )}
          </div>
        </Tile>

        {/* ---- Telemetry pair. One line each, so two fit where one used to. ---- */}
        <Tile label="Signal" className="col-span-2 lg:col-span-5">
          <div className="flex flex-col gap-1.5">
            <MetricCard
              label="Peak density"
              value={peakDensity !== undefined ? integer(peakDensity) : '—'}
              unit={peakDensity !== undefined ? '/s' : undefined}
            />
            <div className="h-px bg-brand-600/10" />
            <MetricCard
              label="Separation"
              value={separation !== undefined ? round(separation) : '—'}
              unit={separation !== undefined ? '×' : undefined}
            />
          </div>
        </Tile>

        {/* ---- The signature element. Last on mobile, but never cut off. ---- */}
        <Tile label="Offset histogram" className="col-span-2 lg:col-span-5">
          <OffsetHistogram
            buckets={confidence?.histogram ?? Array.from({ length: 20 }, () => 0)}
            {...(confidence?.winningBucket !== undefined
              ? { winner: confidence.winningBucket }
              : {})}
            {...(confidence ? { aligned: confidence.aligned } : {})}
            {...(confidence ? { total: confidence.totalHashes } : {})}
            {...(topMatch ? { offsetMs: topMatch.timestamp } : {})}
            animate={Boolean(confidence)}
          />
        </Tile>
          </>
        )}

        <input
          ref={fileInputRef}
          type="file"
          accept="audio/*,.wav,.mp3,.flac,.m4a,.ogg,.opus,.webm"
          className="sr-only"
          onChange={(e) => {
            const file = e.target.files?.[0];
            if (file) void onPickFile(file);
            e.target.value = '';
          }}
        />
      </main>

      <HistorySheet
        open={historyOpen}
        entries={history.entries}
        onClose={() => setHistoryOpen(false)}
        onIdentifyAgain={onIdentifyAgain}
        onDownloadAgain={onDownloadAgain}
        onRemove={history.remove}
        onClear={history.clear}
      />

      <EngineSettings
        open={settingsOpen}
        onClose={() => setSettingsOpen(false)}
        onSaved={() => {
          recognition.reset();
          stats.refresh();
          toast('Engine address updated');
        }}
        onDisconnect={() => {
          // Releasing the latch is what sends the app back to the connect
          // screen; the stored address is already gone by this point.
          stopListening();
          recognition.reset();
          setEverConnected(false);
        }}
      />

      <ThemePicker
        open={themeOpen}
        current={theme}
        onSelect={setTheme}
        onClose={() => setThemeOpen(false)}
      />

      <ToastStack messages={toasts} onDismiss={dismissToast} />
    </div>
  );
}
