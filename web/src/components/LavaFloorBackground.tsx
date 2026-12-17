import React from 'react';

/**
 * Full-screen molten lava-cracked obsidian floor rendered behind the UI
 * when the Konami Code easter egg is activated.
 */
export const LavaFloorBackground: React.FC = () => {
  return (
    <div
      aria-hidden="true"
      className="pointer-events-none fixed inset-0 z-0 overflow-hidden select-none"
    >
      {/* Subtle obsidian volcanic floor tint */}
      <div
        className="absolute inset-0"
        style={{
          background:
            'radial-gradient(circle at 50% 60%, rgba(185, 38, 12, 0.22) 0%, rgba(42, 12, 8, 0.34) 55%, rgba(14, 8, 8, 0.48) 100%)',
        }}
      />

      {/* Glowing branching magma fissures */}
      <svg
        className="absolute inset-0 h-full w-full lava-cracks-pulse"
        viewBox="0 0 1440 900"
        preserveAspectRatio="xMidYMid slice"
        xmlns="http://www.w3.org/2000/svg"
      >
        <defs>
          <filter id="lava-glow" x="-20%" y="-20%" width="140%" height="140%">
            <feGaussianBlur stdDeviation="7" result="blur1" />
            <feGaussianBlur stdDeviation="2.5" result="blur2" />
            <feMerge>
              <feMergeNode in="blur1" />
              <feMergeNode in="blur2" />
              <feMergeNode in="SourceGraphic" />
            </feMerge>
          </filter>
          <linearGradient id="magma-grad" x1="0%" y1="0%" x2="100%" y2="100%">
            <stop offset="0%" stopColor="#FF9E2C" />
            <stop offset="45%" stopColor="#FF4500" />
            <stop offset="100%" stopColor="#B80F0A" />
          </linearGradient>
        </defs>

        {/* Outer heat halo */}
        <g
          fill="none"
          stroke="#FF3B00"
          strokeWidth="9"
          strokeLinecap="round"
          strokeLinejoin="round"
          opacity="0.32"
          filter="url(#lava-glow)"
        >
          <path d="M -20 180 L 140 240 L 290 210 L 430 330 L 620 300 L 790 420 L 980 390 L 1180 510 L 1460 470" />
          <path d="M 430 330 L 380 480 L 470 640 L 420 820 L 490 920" />
          <path d="M 790 420 L 720 590 L 840 720 L 790 920" />
          <path d="M 980 390 L 1060 230 L 1220 160 L 1380 40" />
          <path d="M 140 240 L 90 430 L 210 580 L 120 790 L -10 880" />
          <path d="M 1180 510 L 1260 690 L 1140 830 L 1240 920" />
          <path d="M 620 300 L 580 140 L 710 40 L 680 -20" />
        </g>

        {/* Bright molten core cracks */}
        <g
          fill="none"
          stroke="url(#magma-grad)"
          strokeWidth="3.2"
          strokeLinecap="round"
          strokeLinejoin="round"
          filter="url(#lava-glow)"
        >
          <path d="M -20 180 L 140 240 L 290 210 L 430 330 L 620 300 L 790 420 L 980 390 L 1180 510 L 1460 470" />
          <path d="M 430 330 L 380 480 L 470 640 L 420 820 L 490 920" />
          <path d="M 790 420 L 720 590 L 840 720 L 790 920" />
          <path d="M 980 390 L 1060 230 L 1220 160 L 1380 40" />
          <path d="M 140 240 L 90 430 L 210 580 L 120 790 L -10 880" />
          <path d="M 1180 510 L 1260 690 L 1140 830 L 1240 920" />
          <path d="M 620 300 L 580 140 L 710 40 L 680 -20" />
          {/* Secondary hairline fractures */}
          <path strokeWidth="1.8" d="M 290 210 L 340 110 L 270 -10" />
          <path strokeWidth="1.8" d="M 380 480 L 270 510 L 210 580" />
          <path strokeWidth="1.8" d="M 720 590 L 590 620 L 470 640" />
          <path strokeWidth="1.8" d="M 840 720 L 990 760 L 1140 830" />
          <path strokeWidth="1.8" d="M 1060 230 L 940 160 L 880 40" />
          <path strokeWidth="1.8" d="M 1260 690 L 1390 730 L 1470 680" />
        </g>

        {/* White-hot ember veins along the main junctions */}
        <g
          fill="none"
          stroke="#FFE082"
          strokeWidth="1.1"
          strokeLinecap="round"
          strokeLinejoin="round"
          opacity="0.85"
        >
          <path d="M 140 240 L 290 210 L 430 330 L 620 300 L 790 420 L 980 390 L 1180 510" />
          <path d="M 430 330 L 380 480 L 470 640" />
          <path d="M 790 420 L 720 590 L 840 720" />
          <path d="M 980 390 L 1060 230 L 1220 160" />
        </g>
      </svg>
    </div>
  );
};
