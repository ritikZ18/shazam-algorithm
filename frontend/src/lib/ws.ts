import { ENGINE_URL } from './api';
import type { ClientAudioFrame, ServerFrame } from './types';

/**
 * The recognition socket.
 *
 * Two things here are load-bearing and easy to get wrong.
 *
 * Backpressure: audio arrives from the worklet at a fixed rate whether or not
 * the socket is draining. Queuing without a bound turns a slow connection into
 * an out-of-memory crash on a phone, so the queue is a small ring that drops the
 * *oldest* frames. Dropping old audio degrades the match; dropping new audio
 * stalls it permanently.
 *
 * Reconnection: a dropped socket mid-recognition is a lost recognition, not a
 * recoverable state — the engine's buffer is gone. So this reconnects for the
 * next attempt but reports the failure rather than silently resuming.
 */

const MAX_QUEUED_FRAMES = 32;
/** Stop queueing when the socket's own buffer is already this far behind. */
const BUFFER_HIGH_WATER = 512 * 1024;

export type SocketStatus = 'closed' | 'connecting' | 'open' | 'failed';

export interface RecognitionSocketHandlers {
  onFrame: (frame: ServerFrame) => void;
  onStatus: (status: SocketStatus) => void;
}

export function streamUrl(): string {
  const base = ENGINE_URL.replace(/^http/, 'ws');
  return `${base}/api/v1/stream`;
}

export class RecognitionSocket {
  private socket: WebSocket | null = null;
  private queue: ClientAudioFrame[] = [];
  private closedByCaller = false;
  private droppedFrames = 0;
  private readonly handlers: RecognitionSocketHandlers;

  constructor(handlers: RecognitionSocketHandlers) {
    this.handlers = handlers;
  }

  get dropped(): number {
    return this.droppedFrames;
  }

  connect(): void {
    if (this.socket && this.socket.readyState <= WebSocket.OPEN) return;

    this.closedByCaller = false;
    this.handlers.onStatus('connecting');

    let socket: WebSocket;
    try {
      socket = new WebSocket(streamUrl());
    } catch {
      this.handlers.onStatus('failed');
      return;
    }
    this.socket = socket;

    socket.onopen = () => {
      this.handlers.onStatus('open');
      this.flush();
    };

    socket.onmessage = (event: MessageEvent<string>) => {
      let frame: ServerFrame;
      try {
        frame = JSON.parse(event.data) as ServerFrame;
      } catch {
        // A malformed frame is the engine's bug, not something to show a user.
        return;
      }
      this.handlers.onFrame(frame);
    };

    socket.onerror = () => {
      // onerror carries no useful detail by spec; onclose does the reporting.
      if (this.socket === socket && socket.readyState !== WebSocket.OPEN) {
        this.handlers.onStatus('failed');
      }
    };

    socket.onclose = () => {
      if (this.socket === socket) this.socket = null;
      this.handlers.onStatus(this.closedByCaller ? 'closed' : 'failed');
    };
  }

  send(frame: ClientAudioFrame): void {
    const socket = this.socket;
    if (!socket || socket.readyState !== WebSocket.OPEN) {
      this.enqueue(frame);
      return;
    }
    // Respect the socket's own backlog: bufferedAmount growing means the network
    // is slower than the microphone, and piling on makes it strictly worse.
    if (socket.bufferedAmount > BUFFER_HIGH_WATER) {
      this.droppedFrames += 1;
      return;
    }
    socket.send(JSON.stringify(frame));
  }

  private enqueue(frame: ClientAudioFrame): void {
    if (this.queue.length >= MAX_QUEUED_FRAMES) {
      this.queue.shift();
      this.droppedFrames += 1;
    }
    this.queue.push(frame);
  }

  private flush(): void {
    const socket = this.socket;
    if (!socket || socket.readyState !== WebSocket.OPEN) return;
    for (const frame of this.queue) socket.send(JSON.stringify(frame));
    this.queue = [];
  }

  close(): void {
    this.closedByCaller = true;
    this.queue = [];
    this.droppedFrames = 0;
    this.socket?.close();
    this.socket = null;
    this.handlers.onStatus('closed');
  }
}

/**
 * Float32 PCM in [-1,1] → base64 16-bit PCM, which is what the engine's decode
 * path expects. Conversion uses 32768 in both directions to match
 * internal/audio's scales exactly; using 32767 here would introduce a drift
 * between what the browser sends and what the fingerprinter was tested against.
 */
export function encodeFrame(samples: Float32Array): string {
  const pcm = new Int16Array(samples.length);
  for (let i = 0; i < samples.length; i += 1) {
    const s = Math.max(-1, Math.min(1, samples[i] ?? 0));
    pcm[i] = Math.max(-32768, Math.min(32767, Math.round(s * 32768)));
  }

  const view = new Uint8Array(pcm.buffer);
  // Chunked so a long buffer cannot blow the argument limit of String.fromCharCode.
  let binary = '';
  const CHUNK = 0x8000;
  for (let i = 0; i < view.length; i += CHUNK) {
    binary += String.fromCharCode(...view.subarray(i, i + CHUNK));
  }
  return btoa(binary);
}
