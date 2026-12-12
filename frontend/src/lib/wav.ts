/** Encode mono Float32 PCM as a browser-uploadable 16-bit WAV file. */
export function encodeMonoWav(
  chunks: readonly Float32Array[],
  sampleRate: number,
  totalSamples: number,
): Blob {
  const bytesPerSample = 2;
  const dataBytes = totalSamples * bytesPerSample;
  const buffer = new ArrayBuffer(44 + dataBytes);
  const view = new DataView(buffer);

  const text = (offset: number, value: string) => {
    for (let i = 0; i < value.length; i += 1) view.setUint8(offset + i, value.charCodeAt(i));
  };

  text(0, 'RIFF');
  view.setUint32(4, 36 + dataBytes, true);
  text(8, 'WAVE');
  text(12, 'fmt ');
  view.setUint32(16, 16, true);
  view.setUint16(20, 1, true);
  view.setUint16(22, 1, true);
  view.setUint32(24, sampleRate, true);
  view.setUint32(28, sampleRate * bytesPerSample, true);
  view.setUint16(32, bytesPerSample, true);
  view.setUint16(34, 16, true);
  text(36, 'data');
  view.setUint32(40, dataBytes, true);

  let offset = 44;
  let written = 0;
  for (const chunk of chunks) {
    for (let i = 0; i < chunk.length && written < totalSamples; i += 1) {
      const sample = Math.max(-1, Math.min(1, chunk[i] ?? 0));
      view.setInt16(offset, sample < 0 ? sample * 0x8000 : sample * 0x7fff, true);
      offset += bytesPerSample;
      written += 1;
    }
  }
  return new Blob([buffer], { type: 'audio/wav' });
}
