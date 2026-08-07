import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { RecognitionSocket, encodeFrame, type SocketStatus } from '../lib/ws';
import type {
  Confidence,
  Match,
  RecognitionPhase,
  ServerFrame,
} from '../lib/types';

/**
 * Owns the recognition socket and the phase machine around it.
 *
 * The phase is deliberately separate from the microphone's state: the mic can be
 * live while recognition is still buffering toward the engine's three-second
 * minimum, and a result can be resolved while the mic is already stopped.
 * Collapsing them into one enum is the shortcut that makes states 5 and 6 in the
 * design system impossible to render correctly.
 */

/** The engine needs this much audio before a match is meaningful. */
export const MIN_RECOGNITION_SECONDS = 3;

export interface UseRecognition {
  phase: RecognitionPhase;
  matches: Match[];
  confidence: Confidence | null;
  /** 0..1 toward the three-second minimum; drives the buffering copy. */
  bufferedSeconds: number;
  error: string | null;
  socketStatus: SocketStatus;
  begin: () => void;
  pushAudio: (samples: Float32Array, sampleRate: number) => void;
  end: () => void;
  reset: () => void;
}

export function useRecognition(): UseRecognition {
  const [phase, setPhase] = useState<RecognitionPhase>('idle');
  const [matches, setMatches] = useState<Match[]>([]);
  const [confidence, setConfidence] = useState<Confidence | null>(null);
  const [bufferedSeconds, setBufferedSeconds] = useState(0);
  const [error, setError] = useState<string | null>(null);
  const [socketStatus, setSocketStatus] = useState<SocketStatus>('closed');

  const socketRef = useRef<RecognitionSocket | null>(null);
  const samplesSentRef = useRef(0);
  // Distinguishes "never connected" from "connected then dropped". Those need
  // different copy and different consequences for the microphone.
  const openedRef = useRef(false);
  // Phase is read inside socket callbacks, which close over their creation-time
  // value; the ref is the current one.
  const phaseRef = useRef<RecognitionPhase>('idle');

  const setPhaseBoth = useCallback((next: RecognitionPhase) => {
    phaseRef.current = next;
    setPhase(next);
  }, []);

  const handleFrame = useCallback(
    (frame: ServerFrame) => {
      switch (frame.type) {
        case 'partial':
          setMatches(frame.matches);
          // A provisional result must never be allowed to look final, so the
          // phase carries the distinction rather than leaving it to the card.
          if (phaseRef.current !== 'resolved') setPhaseBoth('partial');
          break;

        case 'result':
          setMatches([frame.match]);
          if (frame.detail) setConfidence(frame.detail);
          setPhaseBoth('resolved');
          break;

        case 'error':
          setError(frame.message);
          setPhaseBoth('error');
          break;
      }
    },
    [setPhaseBoth],
  );

  const handleStatus = useCallback(
    (status: SocketStatus) => {
      setSocketStatus(status);
      if (status === 'open') openedRef.current = true;
      if (status !== 'failed' || phaseRef.current === 'idle') return;

      // A socket that never opened means the engine has no streaming endpoint —
      // it is not built until Phase 8. Capture, the spectrogram and peak
      // detection all still work, so dropping into preview keeps the microphone
      // usable instead of reporting it as broken.
      //
      // A socket that opened and *then* dropped is a genuine mid-recognition
      // failure, and that one is an error.
      if (!openedRef.current) {
        setPhaseBoth('preview');
        return;
      }
      setError("Lost the connection to the engine. That attempt didn't finish.");
      setPhaseBoth('error');
    },
    [setPhaseBoth],
  );

  const socket = useMemo(
    () => new RecognitionSocket({ onFrame: handleFrame, onStatus: handleStatus }),
    [handleFrame, handleStatus],
  );

  useEffect(() => {
    socketRef.current = socket;
    return () => socket.close();
  }, [socket]);

  const reset = useCallback(() => {
    setMatches([]);
    setConfidence(null);
    setError(null);
    setBufferedSeconds(0);
    samplesSentRef.current = 0;
    setPhaseBoth('idle');
  }, [setPhaseBoth]);

  const begin = useCallback(() => {
    setMatches([]);
    setConfidence(null);
    setError(null);
    setBufferedSeconds(0);
    samplesSentRef.current = 0;
    openedRef.current = false;
    setPhaseBoth('buffering');
    socketRef.current?.connect();
  }, [setPhaseBoth]);

  const pushAudio = useCallback(
    (samples: Float32Array, sampleRate: number) => {
      const current = phaseRef.current;
      if (current === 'idle' || current === 'resolved' || current === 'error') return;

      // In preview there is nothing listening, so encoding and queueing frames
      // would burn CPU on a phone to fill a ring buffer that gets discarded.
      // The analyser still feeds the spectrogram and the orb directly.
      if (current !== 'preview') {
        socketRef.current?.send({
          type: 'audio',
          data: encodeFrame(samples),
          sampleRate,
          channels: 1,
        });
      }

      samplesSentRef.current += samples.length;
      const seconds = samplesSentRef.current / sampleRate;
      setBufferedSeconds(seconds);

      // Crossing the minimum is what turns "Listening…" from a promise into a
      // state where a partial result is worth showing.
      if (current === 'buffering' && seconds >= MIN_RECOGNITION_SECONDS) {
        setPhaseBoth('listening');
      }
      return;
    },
    [setPhaseBoth],
  );

  const end = useCallback(() => {
    const current = phaseRef.current;
    socketRef.current?.close();

    // Stopping before the engine committed to a match is a no-match, not a
    // silent return to idle: the user asked a question and deserves an answer.
    if (current === 'buffering' || current === 'listening' || current === 'partial') {
      setPhaseBoth('no-match');
      return;
    }
    // Preview never asked a question, so it has no answer to give.
    if (current === 'preview') setPhaseBoth('idle');
  }, [setPhaseBoth]);

  return {
    phase,
    matches,
    confidence,
    bufferedSeconds,
    error,
    socketStatus,
    begin,
    pushAudio,
    end,
    reset,
  };
}
