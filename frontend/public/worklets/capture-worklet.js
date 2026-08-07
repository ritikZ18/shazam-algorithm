/**
 * Microphone capture worklet.
 *
 * This lives in public/ rather than src/ on purpose. Imported from src with
 * Vite's `?url`, it fell under the 4KB assetsInlineLimit and was emitted as a
 * `data:text/javascript;base64,…` URI — which `audioWorklet.addModule()` treats
 * as an opaque origin and refuses in several browsers, and which would have
 * silently flipped back to a real file the moment this file grew past 4KB.
 * Served from public/ it is copied verbatim to a stable same-origin path, so the
 * behaviour no longer depends on the file's size.
 *
 * Plain JavaScript, not TypeScript: nothing transpiles this. It is loaded as-is.
 *
 * It runs on the audio render thread, where the deadline is roughly 2.7ms per
 * 128-frame quantum. Anything that allocates or blocks here causes an audible
 * glitch and, worse for us, a gap in the fingerprint. So it does exactly one
 * thing: accumulate 128-sample quanta into a larger block and post it across.
 *
 * Posting every 128 samples would flood the message port; 2048 at 44.1kHz is a
 * ~46ms cadence, which happens to line up with the engine's STFT hop of 512
 * samples at 11025Hz — one message is four analysis frames.
 */

const BLOCK_SIZE = 2048;

class CaptureProcessor extends AudioWorkletProcessor {
  constructor() {
    super();
    this.buffer = new Float32Array(BLOCK_SIZE);
    this.offset = 0;
    this.running = true;

    this.port.onmessage = (event) => {
      if (event.data === 'stop') this.running = false;
    };
  }

  process(inputs) {
    if (!this.running) return false;

    const input = inputs[0];
    if (!input || input.length === 0) return true;

    // Channel 0 only. Downmixing happens server-side in internal/audio so that
    // there is exactly one implementation of it; see the Phase 1 notes.
    const channel = input[0];
    if (!channel) return true;

    for (let i = 0; i < channel.length; i += 1) {
      this.buffer[this.offset] = channel[i];
      this.offset += 1;

      if (this.offset === BLOCK_SIZE) {
        // Transfer rather than copy: the buffer is handed off and a fresh one
        // allocated, which keeps the render thread free of a memcpy per block.
        const out = this.buffer;
        this.buffer = new Float32Array(BLOCK_SIZE);
        this.offset = 0;
        this.port.postMessage(out, [out.buffer]);
      }
    }

    return true;
  }
}

registerProcessor('capture-processor', CaptureProcessor);
