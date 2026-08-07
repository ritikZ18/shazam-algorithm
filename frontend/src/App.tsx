import { useCallback, useEffect, useRef, useState } from 'react';

import { TopBar } from './components/TopBar';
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
  // the browser's recording indicator lit for no reason.
  useEffect(() => {
    if (recognition.phase === 'resolved' && mic.state === 'active') mic.stop();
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
  const listening = mic.state === 'active';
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

      {/* Mobile-first: one column that becomes two at lg. The glass panels sit
          beside the spectrogram rather than over it, which is why the desktop
          layout is two columns at all — backdrop-filter over an animating canvas
          repaints every frame beneath it. */}
      <main className="mx-auto grid max-w-6xl gap-4 px-4 py-5 lg:grid-cols-[minmax(0,1fr)_minmax(0,1fr)] lg:gap-6">
        {/* ---------------- Signal ---------------- */}
        <section aria-label="Signal" className="space-y-4">
          {micBlocked ? (
            <div className="glass-md rounded-lg">
              <EmptyState
                icon={mic.state === 'no-device' ? 'alert' : 'microphone'}
                title={
                  mic.state === 'no-device' ? 'No microphone found' : 'Microphone blocked'
                }
                body={
                  mic.error?.message ??
                  "Enable it in your browser's site settings, then try again."
                }
                action={
                  <Button onClick={() => fileInputRef.current?.click()}>
                    <Icon name="upload" size={16} />
                    Use a file instead
                  </Button>
                }
                secondary={
                  <Button variant="ghost" onClick={() => void startListening()}>
                    Try again
                  </Button>
                }
              />
            </div>
          ) : (
            <div className="flex flex-col items-center gap-3 py-2">
              <ListenOrb state={orbState} onToggle={toggleListening} />
              <p className="text-[13px] text-brand-600" aria-live="polite">
                {statusLine}
              </p>
            </div>
          )}

          <Spectrogram
            analyser={mic.analyser}
            active={listening}
            className="h-24"
            theme={theme}
          />

          <div className="grid grid-cols-2 gap-3">
            <MetricCard
              label="Peak density"
              value={peakDensity !== undefined ? integer(peakDensity) : '—'}
              unit={peakDensity !== undefined ? '/s' : undefined}
            />
            <MetricCard
              label="Separation"
              value={separation !== undefined ? round(separation) : '—'}
              unit={separation !== undefined ? '×' : undefined}
            />
          </div>

          <div className="glass-sm rounded-lg p-3">
            <p className="mb-2 text-[11px] font-medium tracking-[0.02em] text-brand-600">
              Offset histogram
            </p>
            <OffsetHistogram
              buckets={
                confidence?.histogram ?? Array.from({ length: 16 }, () => 0)
              }
              {...(confidence?.winningBucket !== undefined
                ? { winner: confidence.winningBucket }
                : {})}
              {...(confidence ? { aligned: confidence.aligned } : {})}
              {...(confidence ? { total: confidence.totalHashes } : {})}
              {...(topMatch ? { offsetMs: topMatch.timestamp } : {})}
              animate={Boolean(confidence)}
            />
          </div>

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
          {!micBlocked && (
            <Button
              variant="ghost"
              className="w-full"
              onClick={() => fileInputRef.current?.click()}
            >
              <Icon name="upload" size={16} />
              {fileBusy ? 'Identifying…' : 'Identify a file'}
            </Button>
          )}
        </section>

        {/* ---------------- Results ---------------- */}
        <section aria-label="Results" aria-live="polite" className="space-y-4">
          <h2 className="text-[11px] font-medium tracking-[0.02em] text-brand-600">
            Top matches
          </h2>

          {indexEmpty ? (
            <div className="glass-md rounded-lg">
              <EmptyState
                icon="music"
                title="Nothing indexed yet"
                body="Run ./start.sh --index /testdata/audio to fingerprint a folder, then come back."
                action={
                  <Button variant="ghost" onClick={stats.refresh}>
                    Check again
                  </Button>
                }
              />
            </div>
          ) : topMatch ? (
            <>
              <MatchCard
                match={topMatch}
                confidence={confidence}
                provisional={provisional}
                onDownload={() => void onDownload(topMatch)}
              />
              {matches.length > 1 && (
                <ul className="glass-sm rounded-lg px-3 py-1">
                  {matches.slice(1, 5).map((m) => (
                    <MatchRow key={`${m.songId}-${m.timestamp}`} match={m} />
                  ))}
                </ul>
              )}
            </>
          ) : recognition.phase === 'no-match' ? (
            <div className="glass-md rounded-lg">
              <EmptyState
                icon="alert"
                title="No match"
                body="This recording isn't in the index yet, or the audio was too noisy to fingerprint."
                action={<Button onClick={() => void startListening()}>Listen again</Button>}
              />
            </div>
          ) : listening || buffering ? (
            <p className="px-1 text-[13px] text-brand-600">
              {buffering
                ? `Listening… the engine needs ${MIN_RECOGNITION_SECONDS} seconds before it can match.`
                : 'Listening…'}
            </p>
          ) : (
            <div className="glass-sm rounded-lg">
              <EmptyState
                icon="wave"
                title="Ready when you are"
                body="Play something and tap the button. You'll see the peaks being detected as it listens."
              />
            </div>
          )}

          {download.job && topMatch && (
            <>
              <h2 className="pt-1 text-[11px] font-medium tracking-[0.02em] text-brand-600">
                Downloads
              </h2>
              <DownloadRow
                job={download.job}
                title={topMatch.songTitle}
                onRetry={() => void download.restart()}
              />
            </>
          )}
        </section>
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
          // screen; the stored address and key are already gone by this point.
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
