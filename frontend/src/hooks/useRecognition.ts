import { useCallback, useEffect, useRef, useState } from 'react';
import { ApiError, identifyFile } from '../lib/api';
import type { Confidence, Match, RecognitionPhase } from '../lib/types';
import { encodeMonoWav } from '../lib/wav';

export const MIN_RECOGNITION_SECONDS = 3;
export const AUTO_SUBMIT_SECONDS = 8;

export interface UseRecognition {
  phase: RecognitionPhase;
  matches: Match[];
  confidence: Confidence | null;
  bufferedSeconds: number;
  error: string | null;
  begin: () => void;
  pushAudio: (samples: Float32Array, sampleRate: number) => void;
  end: () => void;
  reset: () => void;
}

/**
 * Buffers a bounded microphone sample, encodes it as WAV, then reuses the same
 * REST recognition path as file upload. WebSockets remain a future optimisation
 * for partial results; they are not required for one-shot identification.
 */
export function useRecognition(): UseRecognition {
  const [phase, setPhase] = useState<RecognitionPhase>('idle');
  const [matches, setMatches] = useState<Match[]>([]);
  const [confidence, setConfidence] = useState<Confidence | null>(null);
  const [bufferedSeconds, setBufferedSeconds] = useState(0);
  const [error, setError] = useState<string | null>(null);

  const phaseRef = useRef<RecognitionPhase>('idle');
  const chunksRef = useRef<Float32Array[]>([]);
  const sampleRateRef = useRef(44100);
  const sampleCountRef = useRef(0);
  const requestRef = useRef<AbortController | null>(null);

  const setPhaseBoth = useCallback((next: RecognitionPhase) => {
    phaseRef.current = next;
    setPhase(next);
  }, []);

  const clearCapture = useCallback(() => {
    chunksRef.current = [];
    sampleCountRef.current = 0;
    setBufferedSeconds(0);
  }, []);

  const submit = useCallback(async () => {
    const sampleRate = sampleRateRef.current;
    const totalSamples = sampleCountRef.current;
    if (totalSamples < sampleRate * MIN_RECOGNITION_SECONDS) {
      setError(`Record at least ${MIN_RECOGNITION_SECONDS} seconds before stopping.`);
      setPhaseBoth('error');
      return;
    }
    if (phaseRef.current === 'analyzing') return;

    setPhaseBoth('analyzing');
    const controller = new AbortController();
    requestRef.current?.abort();
    requestRef.current = controller;

    const wav = encodeMonoWav(chunksRef.current, sampleRate, totalSamples);
    const recording = new File([wav], 'microphone-sample.wav', { type: 'audio/wav' });
    try {
      const result = await identifyFile(recording, controller.signal);
      if (controller.signal.aborted) return;
      setMatches(result.matches);
      setConfidence(result.confidence);
      setPhaseBoth(result.matches.length > 0 ? 'resolved' : 'no-match');
    } catch (err) {
      if (controller.signal.aborted) return;
      setError(err instanceof ApiError ? err.message : "That recording couldn't be identified.");
      setPhaseBoth('error');
    } finally {
      if (requestRef.current === controller) requestRef.current = null;
      chunksRef.current = [];
    }
  }, [setPhaseBoth]);

  const reset = useCallback(() => {
    requestRef.current?.abort();
    requestRef.current = null;
    setMatches([]);
    setConfidence(null);
    setError(null);
    clearCapture();
    setPhaseBoth('idle');
  }, [clearCapture, setPhaseBoth]);

  const begin = useCallback(() => {
    requestRef.current?.abort();
    requestRef.current = null;
    setMatches([]);
    setConfidence(null);
    setError(null);
    clearCapture();
    setPhaseBoth('buffering');
  }, [clearCapture, setPhaseBoth]);

  const pushAudio = useCallback(
    (samples: Float32Array, sampleRate: number) => {
      const current = phaseRef.current;
      if (current !== 'buffering' && current !== 'listening') return;

      sampleRateRef.current = sampleRate;
      const maxSamples = Math.round(sampleRate * AUTO_SUBMIT_SECONDS);
      const remaining = maxSamples - sampleCountRef.current;
      if (remaining <= 0) return;

      const accepted = samples.length <= remaining ? samples.slice() : samples.slice(0, remaining);
      chunksRef.current.push(accepted);
      sampleCountRef.current += accepted.length;
      const seconds = sampleCountRef.current / sampleRate;
      setBufferedSeconds(seconds);

      if (current === 'buffering' && seconds >= MIN_RECOGNITION_SECONDS) {
        setPhaseBoth('listening');
      }
      if (sampleCountRef.current >= maxSamples) void submit();
    },
    [setPhaseBoth, submit],
  );

  const end = useCallback(() => {
    if (phaseRef.current === 'buffering' || phaseRef.current === 'listening') void submit();
  }, [submit]);

  useEffect(() => () => requestRef.current?.abort(), []);

  return { phase, matches, confidence, bufferedSeconds, error, begin, pushAudio, end, reset };
}
