/**
 * Mirrors backend-engine/internal/models. Keep the two in step: a field renamed
 * on the Go side and not here fails silently as `undefined` rather than loudly.
 */

export interface Match {
  songId: number;
  songTitle: string;
  songArtist: string;
  youtubeId: string;
  /** Milliseconds into the track where the query recording starts. */
  timestamp: number;
  /** Aligned-hash count in the winning offset bucket. */
  score: number;
}

export interface Confidence {
  /** bestBucketCount / totalQueryHashes. */
  matchRatio: number;
  /**
   * topScore / secondScore. The real signal: a high score against a crowded
   * runner-up field means much less than a modest score standing alone.
   */
  separation: number;
  aligned: number;
  totalHashes: number;
  /** Offset histogram buckets. Index of the winner is `winningBucket`. */
  histogram?: number[];
  winningBucket?: number;
  /** Detected spectral peaks per second, from the engine. Never computed here. */
  peakDensity?: number;
}

export type JobState =
  | 'queued'
  | 'resolving'
  | 'downloading'
  | 'verifying'
  | 'ready'
  | 'failed';

export type DownloadFormat = 'mp3' | 'm4a' | 'opus' | 'flac' | 'wav';

export interface Job {
  id: string;
  songId: number;
  format: DownloadFormat;
  state: JobState;
  /** 0..1 */
  progress: number;
  path?: string;
  sizeBytes?: number;
  /**
   * Already human-readable when it arrives — render verbatim. Raw yt-dlp stderr
   * never reaches this field; the engine maps it first.
   */
  error?: string;
  /** Machine-readable failure cause, drives which copy §9 shows. */
  errorKind?: DownloadErrorKind;
}

export type DownloadErrorKind =
  | 'geo-blocked'
  | 'no-source'
  | 'downloader-stale'
  | 'verification-rejected'
  | 'rate-limited'
  | 'unknown';

export interface EngineStats {
  songs: number;
  fingerprints: number;
  ytdlpVersion: string;
  engineVersion: string;
}

/** Frames the engine pushes over the recognition socket. */
export type ServerFrame =
  | { type: 'partial'; matches: Match[]; confidence: number }
  | { type: 'result'; match: Match; confidence: number; detail?: Confidence }
  | { type: 'error'; message: string };

export interface ClientAudioFrame {
  type: 'audio';
  /** base64 PCM */
  data: string;
  sampleRate: number;
  channels: number;
}

/**
 * Where the recognition attempt currently is. Distinct from the microphone's own
 * state: the mic can be live while recognition is still buffering toward the 3s
 * minimum, and recognition can be resolved while the mic is already stopped.
 */
export type RecognitionPhase =
  | 'idle'
  | 'buffering'
  | 'listening'
  | 'analyzing'
  | 'partial'
  | 'resolved'
  | 'no-match'
  /**
   * The microphone is capturing but the engine cannot match.
   *
   * Distinct from 'error' on purpose. Until the Phase 6 matcher and the Phase 8
   * streaming endpoint exist, the socket refuses every connection — but capture,
   * the spectrogram and peak detection all work, and they are the interesting
   * part of the pipeline to look at. Reporting that as a failure told users the
   * microphone was broken when it was not.
   */
  | 'preview'
  | 'error';

/** Reasons the microphone is unavailable, mapped from DOMException at the edge. */
export type MicErrorKind =
  | 'denied'
  | 'no-device'
  | 'insecure-context'
  | 'unsupported'
  | 'unknown';

export interface MicError {
  kind: MicErrorKind;
  message: string;
}

export type MicState =
  | 'idle'
  | 'requesting'
  | 'active'
  | 'denied'
  | 'no-device'
  | 'error';
