import { useEffect } from 'react';

const KONAMI_SEQUENCE = [
  'ArrowUp',
  'ArrowUp',
  'ArrowDown',
  'ArrowDown',
  'ArrowLeft',
  'ArrowRight',
  'ArrowLeft',
  'ArrowRight',
  'b',
  'a',
];

export function useKonamiCode(onActivate: () => void) {
  useEffect(() => {
    let idx = 0;
    const onKeyDown = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null;
      if (target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.isContentEditable)) {
        return;
      }
      const key = e.key.length === 1 ? e.key.toLowerCase() : e.key;
      if (key === KONAMI_SEQUENCE[idx]) {
        idx++;
        if (idx === KONAMI_SEQUENCE.length) {
          idx = 0;
          onActivate();
        }
      } else {
        idx = key === KONAMI_SEQUENCE[0] ? 1 : 0;
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [onActivate]);
}

/**
 * Synthesizes a layered, resonant dragon roar using the Web Audio API (100% offline, zero asset bloat).
 */
export function playDragonRoar() {
  try {
    const AudioCtx = window.AudioContext || (window as unknown as { webkitAudioContext: typeof AudioContext }).webkitAudioContext;
    if (!AudioCtx) return;
    const ctx = new AudioCtx();
    const now = ctx.currentTime;
    const duration = 1.9;

    // Master gain with dramatic swell + long decay
    const master = ctx.createGain();
    master.gain.setValueAtTime(0.001, now);
    master.gain.exponentialRampToValueAtTime(0.55, now + 0.14);
    master.gain.exponentialRampToValueAtTime(0.38, now + 0.75);
    master.gain.exponentialRampToValueAtTime(0.001, now + duration);
    master.connect(ctx.destination);

    // Waveshaper for guttural roar grit
    const shaper = ctx.createWaveShaper();
    const curve = new Float32Array(256);
    for (let i = 0; i < 256; i++) {
      const x = (i * 2) / 256 - 1;
      curve[i] = Math.tanh(x * 3.5);
    }
    shaper.curve = curve;
    shaper.connect(master);

    // Layer 1: Deep vocal cord growl (sawtooth sweeping down)
    const growl = ctx.createOscillator();
    growl.type = 'sawtooth';
    growl.frequency.setValueAtTime(145, now);
    growl.frequency.exponentialRampToValueAtTime(92, now + 0.45);
    growl.frequency.exponentialRampToValueAtTime(48, now + duration);

    // Vibrato LFO for feral rasp
    const lfo = ctx.createOscillator();
    lfo.frequency.setValueAtTime(24, now);
    const lfoGain = ctx.createGain();
    lfoGain.gain.setValueAtTime(14, now);
    lfo.connect(lfoGain);
    lfoGain.connect(growl.frequency);

    const growlFilter = ctx.createBiquadFilter();
    growlFilter.type = 'lowpass';
    growlFilter.frequency.setValueAtTime(620, now);
    growlFilter.frequency.exponentialRampToValueAtTime(180, now + duration);

    growl.connect(growlFilter);
    growlFilter.connect(shaper);

    // Layer 2: Sub-bass chest rumble
    const sub = ctx.createOscillator();
    sub.type = 'triangle';
    sub.frequency.setValueAtTime(72, now);
    sub.frequency.exponentialRampToValueAtTime(34, now + duration);
    const subGain = ctx.createGain();
    subGain.gain.setValueAtTime(0.45, now);
    sub.connect(subGain);
    subGain.connect(master);

    // Layer 3: Fiery breath / roar noise burst
    const bufferSize = Math.floor(ctx.sampleRate * duration);
    const noiseBuffer = ctx.createBuffer(1, bufferSize, ctx.sampleRate);
    const output = noiseBuffer.getChannelData(0);
    for (let i = 0; i < bufferSize; i++) {
      output[i] = Math.random() * 2 - 1;
    }
    const noise = ctx.createBufferSource();
    noise.buffer = noiseBuffer;

    const bandpass = ctx.createBiquadFilter();
    bandpass.type = 'bandpass';
    bandpass.frequency.setValueAtTime(780, now);
    bandpass.frequency.exponentialRampToValueAtTime(260, now + duration);
    bandpass.Q.setValueAtTime(1.8, now);

    const noiseGain = ctx.createGain();
    noiseGain.gain.setValueAtTime(0.01, now);
    noiseGain.gain.exponentialRampToValueAtTime(0.42, now + 0.12);
    noiseGain.gain.exponentialRampToValueAtTime(0.001, now + duration);

    noise.connect(bandpass);
    bandpass.connect(noiseGain);
    noiseGain.connect(shaper);

    growl.start(now);
    lfo.start(now);
    sub.start(now);
    noise.start(now);

    growl.stop(now + duration);
    lfo.stop(now + duration);
    sub.stop(now + duration);
    noise.stop(now + duration);

    setTimeout(() => {
      ctx.close().catch(() => {});
    }, (duration + 0.25) * 1000);
  } catch {
    // Ignore audio errors if blocked by browser policy
  }
}
