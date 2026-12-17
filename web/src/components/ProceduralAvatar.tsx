import React from 'react';
import type { AvatarEyes, AvatarHead, AvatarPalette, AvatarState } from '../types';

export const PALETTE_HEX: Record<AvatarPalette, { label: string; fill: string }> = {
  warm_sage: { label: 'Warm Sage', fill: '#8FA895' },
  slate_mist: { label: 'Slate Mist', fill: '#7E96B0' },
  soft_terracotta: { label: 'Soft Terracotta', fill: '#C98A74' },
  muted_lavender: { label: 'Muted Lavender', fill: '#9E93B8' },
  sand_ochre: { label: 'Sand Ochre', fill: '#C7A977' },
  dusty_rose: { label: 'Dusty Rose', fill: '#C48B9F' },
  muted_teal: { label: 'Muted Teal', fill: '#6E9E9E' },
  tiamat_crimson: { label: 'Tiamat Crimson', fill: '#B85D5D' },
  warm_pebble: { label: 'Warm Pebble', fill: '#A69F95' },
  moss_olive: { label: 'Moss Olive', fill: '#8D9B6E' },
};

export const HEAD_SHAPES: { id: AvatarHead; label: string }[] = [
  { id: 'horned', label: 'Horned' },
  { id: 'crowned', label: 'Crowned' },
  { id: 'frilled', label: 'Frilled' },
  { id: 'wyrm', label: 'Wyrm' },
  { id: 'hatchling', label: 'Hatchling' },
  { id: 'drake', label: 'Drake' },
  { id: 'serpent', label: 'Serpent' },
  { id: 'gargoyle', label: 'Gargoyle' },
  { id: 'hydra', label: 'Hydra' },
  { id: 'crystal', label: 'Crystal' },
];

export const EYE_SHAPES: { id: AvatarEyes; label: string }[] = [
  { id: 'dots', label: 'Dots' },
  { id: 'arcs', label: 'Arcs' },
  { id: 'pills', label: 'Pills' },
  { id: 'stars', label: 'Stars' },
  { id: 'halfmoons', label: 'Halfmoons' },
  { id: 'hearts', label: 'Hearts' },
  { id: 'wink', label: 'Wink' },
  { id: 'cat', label: 'Cat' },
];

const PALETTE_KEYS = Object.keys(PALETTE_HEX) as AvatarPalette[];

function hashString(str: string): number {
  let h = 2166136261;
  for (let i = 0; i < str.length; i++) {
    h ^= str.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  return h >>> 0;
}

export function resolveAvatarAppearance(
  botId: string,
  palette?: string,
  head?: string,
  eyes?: string
): { palette: AvatarPalette; head: AvatarHead; eyes: AvatarEyes } {
  const h = hashString(botId || 'tiamat');
  const pLen = PALETTE_KEYS.length;
  const hLen = HEAD_SHAPES.length;

  const p =
    palette && palette in PALETTE_HEX
      ? (palette as AvatarPalette)
      : PALETTE_KEYS[h % pLen];
  const hd =
    head && HEAD_SHAPES.some((x) => x.id === head)
      ? (head as AvatarHead)
      : HEAD_SHAPES[Math.floor(h / pLen) % hLen].id;
  const e =
    eyes && EYE_SHAPES.some((x) => x.id === eyes)
      ? (eyes as AvatarEyes)
      : EYE_SHAPES[Math.floor(h / (pLen * hLen)) % EYE_SHAPES.length].id;

  return { palette: p, head: hd, eyes: e };
}

interface ProceduralAvatarProps {
  botId: string;
  palette?: string;
  head?: string;
  eyes?: string;
  state?: AvatarState;
  size?: number;
  className?: string;
}

export const ProceduralAvatar: React.FC<ProceduralAvatarProps> = ({
  botId,
  palette,
  head,
  eyes,
  state = 'idle',
  size = 36,
  className = '',
}) => {
  const resolved = resolveAvatarAppearance(botId, palette, head, eyes);
  const bgFill = PALETTE_HEX[resolved.palette].fill;
  const eyeColor = '#1C1B19';

  const bodyClass =
    state === 'idle'
      ? 'avatar-idle-body'
      : state === 'answering'
      ? 'avatar-answering-body'
      : state === 'error'
      ? 'avatar-error-body'
      : '';

  const eyeGroupClass =
    state === 'idle'
      ? 'avatar-idle-eyes'
      : state === 'thinking'
      ? 'avatar-thinking-eyes'
      : '';

  const renderDragonHead = () => {
    switch (resolved.head) {
      case 'crowned':
        // Regal 3-point dragon crown crest + sculpted jaw
        return (
          <g>
            <path
              d="M 16 20 L 12 7 L 23 15 L 32 5 L 41 15 L 52 7 L 48 20 L 54 31 L 50 43 L 41 53 Q 32 58 23 53 L 14 43 L 10 31 Z"
              fill={bgFill}
            />
            <circle cx="28.5" cy="44" r="1.3" fill={eyeColor} opacity="0.5" />
            <circle cx="35.5" cy="44" r="1.3" fill={eyeColor} opacity="0.5" />
          </g>
        );
      case 'frilled':
        // Flared ear-frills / fin-crests like an elemental wind/water dragon
        return (
          <g>
            <path
              d="M 18 19 L 7 12 L 12 24 L 6 33 L 14 39 L 17 48 Q 24 56 32 56 Q 40 56 47 48 L 50 39 L 58 33 L 52 24 L 57 12 L 46 19 Q 39 14 32 14 Q 25 14 18 19 Z"
              fill={bgFill}
            />
            <circle cx="28.5" cy="43.5" r="1.3" fill={eyeColor} opacity="0.5" />
            <circle cx="35.5" cy="43.5" r="1.3" fill={eyeColor} opacity="0.5" />
          </g>
        );
      case 'wyrm':
        // Sleek curved ram-horns + sharp diamond wyrm silhouette
        return (
          <g>
            <path
              d="M 19 18 Q 9 11 10 21 Q 11 26 15 27 L 11 36 L 20 47 L 32 58 L 44 47 L 53 36 L 49 27 Q 53 26 54 21 Q 55 11 45 18 Q 38 13 32 13 Q 26 13 19 18 Z"
              fill={bgFill}
            />
            <circle cx="29" cy="45" r="1.25" fill={eyeColor} opacity="0.5" />
            <circle cx="35" cy="45" r="1.25" fill={eyeColor} opacity="0.5" />
          </g>
        );
      case 'hatchling':
        // Adorable rounded baby dragon with stubby curved horns & chubby cheeks
        return (
          <g>
            <path
              d="M 18 18 Q 14 9 22 13 Q 27 11 32 11 Q 37 11 42 13 Q 50 9 46 18 Q 54 24 54 34 Q 54 46 44 52 Q 38 56 32 56 Q 26 56 20 52 Q 10 46 10 34 Q 10 24 18 18 Z"
              fill={bgFill}
            />
            <circle cx="28.8" cy="43" r="1.25" fill={eyeColor} opacity="0.48" />
            <circle cx="35.2" cy="43" r="1.25" fill={eyeColor} opacity="0.48" />
          </g>
        );
      case 'drake':
        // Armored drake with serrated top ridge & broad sturdy jaw
        return (
          <g>
            <path
              d="M 15 19 L 19 10 L 25 14 L 32 6 L 39 14 L 45 10 L 49 19 L 55 28 L 53 44 L 44 53 L 32 55 L 20 53 L 11 44 L 9 28 Z"
              fill={bgFill}
            />
            <circle cx="28" cy="44" r="1.35" fill={eyeColor} opacity="0.52" />
            <circle cx="36" cy="44" r="1.35" fill={eyeColor} opacity="0.52" />
          </g>
        );
      case 'serpent':
        // Celestial Eastern dragon with antler horns & flowing whiskers
        return (
          <g>
            <path
              d="M 20 17 L 14 6 L 19 11 L 22 5 L 25 14 Q 32 11 39 14 L 42 5 L 45 11 L 50 6 L 44 17 Q 51 24 51 34 Q 50 47 41 53 Q 36 57 32 57 Q 28 57 23 53 Q 14 47 13 34 Q 13 24 20 17 Z"
              fill={bgFill}
            />
            <path
              d="M 15 41 Q 7 43 6 49 M 49 41 Q 57 43 58 49"
              fill="none"
              stroke={bgFill}
              strokeWidth="2.4"
              strokeLinecap="round"
            />
            <circle cx="28.5" cy="44" r="1.25" fill={eyeColor} opacity="0.5" />
            <circle cx="35.5" cy="44" r="1.25" fill={eyeColor} opacity="0.5" />
          </g>
        );
      case 'gargoyle':
        // Sharp gothic winged-ear horns & chiseled angular chin
        return (
          <g>
            <path
              d="M 16 19 L 6 5 L 14 27 L 8 34 L 16 42 L 24 56 L 32 53 L 40 56 L 48 42 L 56 34 L 50 27 L 58 5 L 48 19 Q 40 13 32 13 Q 24 13 16 19 Z"
              fill={bgFill}
            />
            <circle cx="28.5" cy="43.5" r="1.3" fill={eyeColor} opacity="0.55" />
            <circle cx="35.5" cy="43.5" r="1.3" fill={eyeColor} opacity="0.55" />
          </g>
        );
      case 'hydra':
        // Regal Tiamat-inspired multi-spired crest with flared side horns
        return (
          <g>
            <path
              d="M 17 20 L 8 10 L 14 23 L 6 29 L 13 36 L 10 44 L 21 51 L 32 57 L 43 51 L 54 44 L 51 36 L 58 29 L 50 23 L 56 10 L 47 20 L 41 7 L 36 16 L 32 4 L 28 16 L 23 7 Z"
              fill={bgFill}
            />
            <circle cx="28.5" cy="44.5" r="1.3" fill={eyeColor} opacity="0.52" />
            <circle cx="35.5" cy="44.5" r="1.3" fill={eyeColor} opacity="0.52" />
          </g>
        );
      case 'crystal':
        // Faceted geometric gem-dragon with prismatic horns
        return (
          <g>
            <polygon
              points="18,17 11,6 25,13 32,7 39,13 53,6 46,17 55,29 51,43 39,55 32,57 25,55 13,43 9,29"
              fill={bgFill}
            />
            <polygon
              points="25,13 32,7 39,13 32,19"
              fill="#FFFFFF"
              opacity="0.22"
            />
            <circle cx="28.5" cy="44" r="1.25" fill={eyeColor} opacity="0.5" />
            <circle cx="35.5" cy="44" r="1.25" fill={eyeColor} opacity="0.5" />
          </g>
        );
      case 'horned':
      default:
        // Classic fierce-yet-cute twin-horned dragon head with cheek spikes
        return (
          <g>
            <path
              d="M 16 21 L 9 6 L 23 14 Q 32 10 41 14 L 55 6 L 48 21 L 56 26 L 51 35 L 54 42 L 45 47 Q 38 56 32 57 Q 26 56 19 47 L 10 42 L 13 35 L 8 26 Z"
              fill={bgFill}
            />
            <circle cx="28.5" cy="44" r="1.35" fill={eyeColor} opacity="0.55" />
            <circle cx="35.5" cy="44" r="1.35" fill={eyeColor} opacity="0.55" />
          </g>
        );
    }
  };

  const renderEyes = () => {
    if (state === 'error') {
      return (
        <g stroke={eyeColor} strokeWidth="2.6" strokeLinecap="round">
          <line x1="21" y1="27" x2="27" y2="33" />
          <line x1="27" y1="27" x2="21" y2="33" />
          <line x1="37" y1="27" x2="43" y2="33" />
          <line x1="43" y1="27" x2="37" y2="33" />
        </g>
      );
    }

    switch (resolved.eyes) {
      case 'arcs':
        return (
          <g fill="none" stroke={eyeColor} strokeWidth="2.8" strokeLinecap="round">
            <path d="M 19.5 32 Q 24 25.5 28.5 32" />
            <path d="M 35.5 32 Q 40 25.5 44.5 32" />
          </g>
        );
      case 'pills':
        return (
          <g fill={eyeColor}>
            <rect x="21.5" y="25.5" width="4.8" height="10.5" rx="2.4" />
            <rect x="37.7" y="25.5" width="4.8" height="10.5" rx="2.4" />
          </g>
        );
      case 'stars':
        return (
          <g fill={eyeColor}>
            <path d="M24 24.5 L25.6 29 L30 30.5 L25.6 32 L24 36.5 L22.4 32 L18 30.5 L22.4 29 Z" />
            <path d="M40 24.5 L41.6 29 L46 30.5 L41.6 32 L40 36.5 L38.4 32 L34 30.5 L38.4 29 Z" />
          </g>
        );
      case 'halfmoons':
        return (
          <g fill={eyeColor}>
            <path d="M 19.5 30 A 4.5 4.5 0 0 0 28.5 30 Z" />
            <path d="M 35.5 30 A 4.5 4.5 0 0 0 44.5 30 Z" />
            <line x1="19" y1="30" x2="29" y2="30" stroke={eyeColor} strokeWidth="2.2" strokeLinecap="round" />
            <line x1="35" y1="30" x2="45" y2="30" stroke={eyeColor} strokeWidth="2.2" strokeLinecap="round" />
          </g>
        );
      case 'hearts':
        return (
          <g fill={eyeColor}>
            <path d="M 24 35 C 24 35 18.8 31.6 18.8 28.6 C 18.8 26.8 20.2 25.6 21.8 25.6 C 22.8 25.6 23.6 26.2 24 27 C 24.4 26.2 25.2 25.6 26.2 25.6 C 27.8 25.6 29.2 26.8 29.2 28.6 C 29.2 31.6 24 35 24 35 Z" />
            <path d="M 40 35 C 40 35 34.8 31.6 34.8 28.6 C 34.8 26.8 36.2 25.6 37.8 25.6 C 38.8 25.6 39.6 26.2 40 27 C 40.4 26.2 41.2 25.6 42.2 25.6 C 43.8 25.6 45.2 26.8 45.2 28.6 C 45.2 31.6 40 35 40 35 Z" />
          </g>
        );
      case 'wink':
        return (
          <g>
            <circle cx="24" cy="30.5" r="3.4" fill={eyeColor} />
            <circle cx="25.2" cy="29.3" r="1.05" fill="#FFFFFF" opacity="0.85" />
            <path
              d="M 35.5 31.5 Q 40 26 44.5 31.5"
              fill="none"
              stroke={eyeColor}
              strokeWidth="2.8"
              strokeLinecap="round"
            />
          </g>
        );
      case 'cat':
        return (
          <g>
            <path d="M 19 30.5 Q 24 25 29 30.5 Q 24 36 19 30.5 Z" fill={eyeColor} />
            <ellipse cx="24" cy="30.5" rx="1.15" ry="3.4" fill={bgFill} />
            <path d="M 35 30.5 Q 40 25 45 30.5 Q 40 36 35 30.5 Z" fill={eyeColor} />
            <ellipse cx="40" cy="30.5" rx="1.15" ry="3.4" fill={bgFill} />
          </g>
        );
      case 'dots':
      default:
        return (
          <g fill={eyeColor}>
            <circle cx="24" cy="30.5" r="3.4" />
            <circle cx="40" cy="30.5" r="3.4" />
            <circle cx="25.2" cy="29.3" r="1.05" fill="#FFFFFF" opacity="0.85" />
            <circle cx="41.2" cy="29.3" r="1.05" fill="#FFFFFF" opacity="0.85" />
          </g>
        );
    }
  };

  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 64 64"
      className={`shrink-0 select-none ${className}`}
      aria-label={`Dragon avatar for ${botId} (${state})`}
    >
      {state === 'thinking' && (
        <circle
          cx="32"
          cy="32"
          r="29"
          fill="none"
          stroke={bgFill}
          strokeWidth="2.2"
          strokeDasharray="16 10"
          className="avatar-thinking-ring"
        />
      )}
      {state === 'error' && (
        <circle
          cx="32"
          cy="32"
          r="29"
          fill="none"
          stroke="#C25E5E"
          strokeWidth="2.5"
        />
      )}
      <g className={bodyClass}>
        {renderDragonHead()}
        <g className={eyeGroupClass}>{renderEyes()}</g>
      </g>
    </svg>
  );
};
