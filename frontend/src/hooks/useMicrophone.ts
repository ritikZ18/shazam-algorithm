import { useCallback, useEffect, useRef, useState } from 'react';
import type { MicError, MicErrorKind, MicState } from '../lib/types';

/**
 * Served verbatim from public/ rather than imported. See the header comment in
 * the worklet itself: a `?url` import inlined it as a data: URI that
 * addModule() rejects. BASE_URL keeps this correct if the app is ever deployed
 * under a subpath.
 */
const WORKLET_URL = `${import.meta.env.BASE_URL}worklets/capture-worklet.js`;

/**
 * getUserMedia plus the capture worklet, with every DOMException mapped to a
 * state the UI has a designed screen for.
 *
 * No component should ever see a raw DOMException. `NotAllowedError` is a
 * different screen from `NotFoundError` — one offers browser settings, the other
 * makes file upload the primary action — and that decision belongs here, at the
 * edge, not scattered through render code.
 */

const TARGET_SAMPLE_RATE = 44100;

function mapMicError(err: unknown): MicError {
  if (!(err instanceof Error)) {
    return { kind: 'unknown', message: 'The microphone could not be opened.' };
  }

  const kind: MicErrorKind =
    err.name === 'NotAllowedError' || err.name === 'SecurityError'
      ? 'denied'
      : err.name === 'NotFoundError' || err.name === 'OverconstrainedError'
        ? 'no-device'
        : 'unknown';

  switch (kind) {
    case 'denied':
      return {
        kind,
        message:
          "Microphone blocked. Enable it in your browser's site settings, then try again.",
      };
    case 'no-device':
      return { kind, message: 'No microphone found.' };
    default:
      return { kind, message: 'The microphone could not be opened.' };
  }
}

export interface UseMicrophone {
  state: MicState;
  error: MicError | null;
  /** For the spectrogram. Null until capture starts. */
  analyser: AnalyserNode | null;
  sampleRate: number;
  start: () => Promise<void>;
  stop: () => void;
}

export function useMicrophone(
  onFrame?: (samples: Float32Array, sampleRate: number) => void,
): UseMicrophone {
  const [state, setState] = useState<MicState>('idle');
  const [error, setError] = useState<MicError | null>(null);
  const [analyser, setAnalyser] = useState<AnalyserNode | null>(null);
  const [sampleRate, setSampleRate] = useState(TARGET_SAMPLE_RATE);

  const contextRef = useRef<AudioContext | null>(null);
  const streamRef = useRef<MediaStream | null>(null);
  const nodeRef = useRef<AudioWorkletNode | null>(null);

  // Held in a ref so changing the callback does not tear down live capture.
  const onFrameRef = useRef(onFrame);
  useEffect(() => {
    onFrameRef.current = onFrame;
  }, [onFrame]);

  const stop = useCallback(() => {
    nodeRef.current?.port.postMessage('stop');
    nodeRef.current?.disconnect();
    nodeRef.current = null;

    streamRef.current?.getTracks().forEach((track) => track.stop());
    streamRef.current = null;

    void contextRef.current?.close().catch(() => {
      /* already closed */
    });
    contextRef.current = null;

    setAnalyser(null);
    setState((prev) => (prev === 'active' || prev === 'requesting' ? 'idle' : prev));
  }, []);

  const start = useCallback(async () => {
    setError(null);

    // getUserMedia is undefined rather than failing on http:// origins, which
    // reads as "unsupported browser" unless it is checked for explicitly. This
    // will bite the moment someone opens the dev server on their phone by LAN IP.
    if (!window.isSecureContext) {
      setState('error');
      setError({
        kind: 'insecure-context',
        message:
          'The microphone needs a secure connection. Open this page over https, or on localhost.',
      });
      return;
    }
    if (!navigator.mediaDevices?.getUserMedia) {
      setState('error');
      setError({
        kind: 'unsupported',
        message: "This browser can't capture audio. Try uploading a file instead.",
      });
      return;
    }

    setState('requesting');
    try {
      const stream = await navigator.mediaDevices.getUserMedia({
        audio: {
          channelCount: 1,
          // All three defeat the fingerprint: they are tuned for speech and
          // will gate, duck and denoise exactly the musical detail the peaks
          // are extracted from.
          echoCancellation: false,
          noiseSuppression: false,
          autoGainControl: false,
        },
      });
      streamRef.current = stream;

      const context = new AudioContext({ sampleRate: TARGET_SAMPLE_RATE });
      contextRef.current = context;
      setSampleRate(context.sampleRate);

      // Some browsers hand back a suspended context even after a user gesture.
      if (context.state === 'suspended') await context.resume();

      await context.audioWorklet.addModule(WORKLET_URL);

      const source = context.createMediaStreamSource(stream);

      const analyserNode = context.createAnalyser();
      analyserNode.fftSize = 2048;
      // Without smoothing the bars strobe; with too much they lag the audio.
      analyserNode.smoothingTimeConstant = 0.72;
      analyserNode.minDecibels = -85;
      analyserNode.maxDecibels = -20;
      source.connect(analyserNode);

      const node = new AudioWorkletNode(context, 'capture-processor');
      node.port.onmessage = (event: MessageEvent<Float32Array>) => {
        onFrameRef.current?.(event.data, context.sampleRate);
      };
      source.connect(node);
      // Deliberately not connected to context.destination: routing the mic to
      // the speakers is a feedback loop.
      nodeRef.current = node;

      setAnalyser(analyserNode);
      setState('active');
    } catch (err) {
      const mapped = mapMicError(err);
      setError(mapped);
      setState(
        mapped.kind === 'denied'
          ? 'denied'
          : mapped.kind === 'no-device'
            ? 'no-device'
            : 'error',
      );
      stop();
    }
  }, [stop]);

  // Release the device if the component unmounts mid-capture; a stuck recording
  // indicator is alarming and, on mobile, drains the battery.
  useEffect(() => stop, [stop]);

  return { state, error, analyser, sampleRate, start, stop };
}
