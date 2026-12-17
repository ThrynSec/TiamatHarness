import React from 'react';

export type ElementalFloor = 'volcanic' | 'swamp' | 'snowy' | 'ocean' | 'jungle';

export const ELEMENTAL_FLOORS: {
  id: ElementalFloor;
  label: string;
  badgeClass: string;
  toastText: string;
}[] = [
  {
    id: 'volcanic',
    label: 'Volcanic Floor',
    badgeClass: 'bg-orange-500/20 text-orange-600 dark:text-orange-400',
    toastText: 'Tiamat Awakens — Volcanic Lava Floor',
  },
  {
    id: 'swamp',
    label: 'Swamp Floor',
    badgeClass: 'bg-lime-500/20 text-lime-700 dark:text-lime-400',
    toastText: 'Tiamat Awakens — Emerald Swamp Floor',
  },
  {
    id: 'snowy',
    label: 'Snowy Floor',
    badgeClass: 'bg-sky-500/20 text-sky-700 dark:text-sky-300',
    toastText: 'Tiamat Awakens — Glacial Frost Floor',
  },
  {
    id: 'ocean',
    label: 'Ocean Floor',
    badgeClass: 'bg-cyan-500/20 text-cyan-700 dark:text-cyan-300',
    toastText: 'Tiamat Awakens — Abyssal Ocean Floor',
  },
  {
    id: 'jungle',
    label: 'Jungle Floor',
    badgeClass: 'bg-emerald-500/20 text-emerald-700 dark:text-emerald-300',
    toastText: 'Tiamat Awakens — Ancient Jungle Floor',
  },
];

export function pickRandomFloor(current: ElementalFloor | null): ElementalFloor {
  const candidates = ELEMENTAL_FLOORS.map((f) => f.id).filter((id) => id !== current);
  return candidates[Math.floor(Math.random() * candidates.length)];
}

export const ElementalFloorBackground: React.FC<{ floor: ElementalFloor }> = ({ floor }) => {
  return (
    <div
      aria-hidden="true"
      className="pointer-events-none fixed inset-0 z-0 overflow-hidden select-none"
    >
      {floor === 'volcanic' && (
        <>
          <div
            className="absolute inset-0"
            style={{
              background:
                'radial-gradient(circle at 50% 60%, rgba(185, 38, 12, 0.22) 0%, rgba(42, 12, 8, 0.34) 55%, rgba(14, 8, 8, 0.48) 100%)',
            }}
          />
          <svg className="absolute inset-0 h-full w-full lava-cracks-pulse" viewBox="0 0 1440 900" preserveAspectRatio="xMidYMid slice">
            <defs>
              <filter id="lava-glow" x="-20%" y="-20%" width="140%" height="140%">
                <feGaussianBlur stdDeviation="7" result="b1" />
                <feGaussianBlur stdDeviation="2.5" result="b2" />
                <feMerge><feMergeNode in="b1" /><feMergeNode in="b2" /><feMergeNode in="SourceGraphic" /></feMerge>
              </filter>
              <linearGradient id="magma-grad" x1="0%" y1="0%" x2="100%" y2="100%">
                <stop offset="0%" stopColor="#FF9E2C" />
                <stop offset="45%" stopColor="#FF4500" />
                <stop offset="100%" stopColor="#B80F0A" />
              </linearGradient>
            </defs>
            <g fill="none" stroke="#FF3B00" strokeWidth="9" strokeLinecap="round" strokeLinejoin="round" opacity="0.32" filter="url(#lava-glow)">
              <path d="M -20 180 L 140 240 L 290 210 L 430 330 L 620 300 L 790 420 L 980 390 L 1180 510 L 1460 470" />
              <path d="M 430 330 L 380 480 L 470 640 L 420 820 L 490 920" />
              <path d="M 790 420 L 720 590 L 840 720 L 790 920" />
              <path d="M 980 390 L 1060 230 L 1220 160 L 1380 40" />
              <path d="M 140 240 L 90 430 L 210 580 L 120 790 L -10 880" />
              <path d="M 1180 510 L 1260 690 L 1140 830 L 1240 920" />
              <path d="M 620 300 L 580 140 L 710 40 L 680 -20" />
            </g>
            <g fill="none" stroke="url(#magma-grad)" strokeWidth="3.2" strokeLinecap="round" strokeLinejoin="round" filter="url(#lava-glow)">
              <path d="M -20 180 L 140 240 L 290 210 L 430 330 L 620 300 L 790 420 L 980 390 L 1180 510 L 1460 470" />
              <path d="M 430 330 L 380 480 L 470 640 L 420 820 L 490 920" />
              <path d="M 790 420 L 720 590 L 840 720 L 790 920" />
              <path d="M 980 390 L 1060 230 L 1220 160 L 1380 40" />
              <path d="M 140 240 L 90 430 L 210 580 L 120 790 L -10 880" />
              <path d="M 1180 510 L 1260 690 L 1140 830 L 1240 920" />
              <path d="M 620 300 L 580 140 L 710 40 L 680 -20" />
              <path strokeWidth="1.8" d="M 290 210 L 340 110 L 270 -10" />
              <path strokeWidth="1.8" d="M 380 480 L 270 510 L 210 580" />
              <path strokeWidth="1.8" d="M 720 590 L 590 620 L 470 640" />
              <path strokeWidth="1.8" d="M 840 720 L 990 760 L 1140 830" />
            </g>
            <g fill="none" stroke="#FFE082" strokeWidth="1.1" strokeLinecap="round" opacity="0.85">
              <path d="M 140 240 L 290 210 L 430 330 L 620 300 L 790 420 L 980 390 L 1180 510" />
              <path d="M 430 330 L 380 480 L 470 640" />
              <path d="M 790 420 L 720 590 L 840 720" />
            </g>
          </svg>
        </>
      )}

      {floor === 'swamp' && (
        <>
          <div
            className="absolute inset-0"
            style={{
              background:
                'radial-gradient(circle at 35% 55%, rgba(74, 138, 62, 0.24) 0%, rgba(28, 52, 34, 0.34) 55%, rgba(12, 22, 16, 0.44) 100%)',
            }}
          />
          <svg className="absolute inset-0 h-full w-full lava-cracks-pulse" viewBox="0 0 1440 900" preserveAspectRatio="xMidYMid slice">
            <defs>
              <filter id="swamp-glow" x="-20%" y="-20%" width="140%" height="140%">
                <feGaussianBlur stdDeviation="8" result="b" />
                <feMerge><feMergeNode in="b" /><feMergeNode in="SourceGraphic" /></feMerge>
              </filter>
            </defs>
            {/* Murky bog pools */}
            <g fill="#4D7C0F" opacity="0.18" filter="url(#swamp-glow)">
              <ellipse cx="260" cy="260" rx="210" ry="110" />
              <ellipse cx="980" cy="320" rx="260" ry="130" />
              <ellipse cx="560" cy="690" rx="290" ry="140" />
              <ellipse cx="1220" cy="720" rx="190" ry="100" />
            </g>
            {/* Glowing acid-moss ripples & lily-pad rings */}
            <g fill="none" stroke="#A3E635" strokeWidth="2.2" opacity="0.45" filter="url(#swamp-glow)">
              <ellipse cx="260" cy="260" rx="140" ry="66" />
              <ellipse cx="260" cy="260" rx="72" ry="34" strokeDasharray="10 8" />
              <ellipse cx="980" cy="320" rx="175" ry="82" />
              <ellipse cx="980" cy="320" rx="95" ry="44" strokeDasharray="12 10" />
              <ellipse cx="560" cy="690" rx="190" ry="84" />
              <ellipse cx="1220" cy="720" rx="110" ry="52" />
            </g>
            {/* Floating swamp bubbles / glowing spores */}
            <g fill="#BEF264" opacity="0.6" filter="url(#swamp-glow)">
              <circle cx="230" cy="245" r="5" />
              <circle cx="295" cy="272" r="3.5" />
              <circle cx="940" cy="305" r="6" />
              <circle cx="1030" cy="340" r="4" />
              <circle cx="520" cy="665" r="5.5" />
              <circle cx="615" cy="710" r="3.5" />
              <circle cx="1195" cy="705" r="4.5" />
              <circle cx="420" cy="440" r="3" />
              <circle cx="780" cy="180" r="3.5" />
            </g>
          </svg>
        </>
      )}

      {floor === 'snowy' && (
        <>
          <div
            className="absolute inset-0"
            style={{
              background:
                'radial-gradient(circle at 50% 40%, rgba(186, 230, 253, 0.28) 0%, rgba(125, 179, 219, 0.2) 55%, rgba(30, 58, 95, 0.26) 100%)',
            }}
          />
          <svg className="absolute inset-0 h-full w-full lava-cracks-pulse" viewBox="0 0 1440 900" preserveAspectRatio="xMidYMid slice">
            <defs>
              <filter id="ice-glow" x="-20%" y="-20%" width="140%" height="140%">
                <feGaussianBlur stdDeviation="5" result="b" />
                <feMerge><feMergeNode in="b" /><feMergeNode in="SourceGraphic" /></feMerge>
              </filter>
            </defs>
            {/* Glacial ice-sheet fractures */}
            <g fill="none" stroke="#7DD3FC" strokeWidth="2.4" strokeLinecap="round" opacity="0.55" filter="url(#ice-glow)">
              <path d="M 0 140 L 220 260 L 410 190 L 640 340 L 890 250 L 1160 390 L 1440 310" />
              <path d="M 410 190 L 350 470 L 540 660 L 460 900" />
              <path d="M 890 250 L 820 520 L 990 730 L 930 900" />
              <path d="M 220 260 L 120 510 L 260 760 L 140 900" />
              <path d="M 1160 390 L 1290 610 L 1170 840" />
            </g>
            {/* Crisp white-frost crystalline highlights */}
            <g fill="none" stroke="#E0F2FE" strokeWidth="1.2" opacity="0.7">
              <path d="M 220 260 L 410 190 L 640 340 L 890 250" />
              <path d="M 350 470 L 540 660" />
              <path d="M 820 520 L 990 730" />
            </g>
            {/* Snowflakes / ice crystals */}
            <g fill="#E0F2FE" opacity="0.7" filter="url(#ice-glow)">
              <circle cx="180" cy="190" r="3" />
              <circle cx="520" cy="140" r="4" />
              <circle cx="760" cy="410" r="3.5" />
              <circle cx="1080" cy="210" r="4" />
              <circle cx="1310" cy="490" r="3" />
              <circle cx="310" cy="620" r="3.5" />
              <circle cx="690" cy="760" r="4" />
              <circle cx="1050" cy="660" r="3" />
            </g>
          </svg>
        </>
      )}

      {floor === 'ocean' && (
        <>
          <div
            className="absolute inset-0"
            style={{
              background:
                'radial-gradient(circle at 50% 35%, rgba(14, 165, 233, 0.22) 0%, rgba(12, 74, 110, 0.34) 58%, rgba(8, 28, 48, 0.48) 100%)',
            }}
          />
          <svg className="absolute inset-0 h-full w-full lava-cracks-pulse" viewBox="0 0 1440 900" preserveAspectRatio="xMidYMid slice">
            <defs>
              <filter id="ocean-glow" x="-20%" y="-20%" width="140%" height="140%">
                <feGaussianBlur stdDeviation="6" result="b" />
                <feMerge><feMergeNode in="b" /><feMergeNode in="SourceGraphic" /></feMerge>
              </filter>
            </defs>
            {/* Shimmering underwater caustic waves */}
            <g fill="none" stroke="#38BDF8" strokeWidth="3" strokeLinecap="round" opacity="0.4" filter="url(#ocean-glow)">
              <path d="M -40 160 Q 180 90 360 160 T 760 160 T 1160 160 T 1500 160" />
              <path d="M -40 310 Q 190 230 390 310 T 820 310 T 1240 310 T 1500 310" />
              <path d="M -40 480 Q 160 400 350 480 T 740 480 T 1130 480 T 1500 480" />
              <path d="M -40 650 Q 210 570 420 650 T 860 650 T 1280 650 T 1500 650" />
              <path d="M -40 810 Q 170 740 360 810 T 760 810 T 1160 810 T 1500 810" />
            </g>
            <g fill="none" stroke="#67E8F9" strokeWidth="1.4" opacity="0.55">
              <path d="M -20 220 Q 220 150 440 220 T 900 220 T 1480 220" />
              <path d="M -20 560 Q 240 490 470 560 T 940 560 T 1480 560" />
            </g>
          </svg>
        </>
      )}

      {floor === 'jungle' && (
        <>
          <div
            className="absolute inset-0"
            style={{
              background:
                'radial-gradient(circle at 60% 30%, rgba(16, 185, 129, 0.2) 0%, rgba(6, 78, 59, 0.3) 55%, rgba(6, 36, 26, 0.42) 100%)',
            }}
          />
          <svg className="absolute inset-0 h-full w-full lava-cracks-pulse" viewBox="0 0 1440 900" preserveAspectRatio="xMidYMid slice">
            <defs>
              <filter id="jungle-glow" x="-20%" y="-20%" width="140%" height="140%">
                <feGaussianBlur stdDeviation="5" result="b" />
                <feMerge><feMergeNode in="b" /><feMergeNode in="SourceGraphic" /></feMerge>
              </filter>
            </defs>
            {/* Winding jungle vines across ancient stone */}
            <g fill="none" stroke="#10B981" strokeWidth="3.2" strokeLinecap="round" opacity="0.48" filter="url(#jungle-glow)">
              <path d="M -20 100 C 160 180, 220 40, 400 150 S 680 280, 860 180 S 1180 60, 1460 190" />
              <path d="M -20 740 C 190 660, 280 820, 480 710 S 760 580, 980 690 S 1240 810, 1460 670" />
              <path d="M 180 -20 C 240 200, 110 380, 220 560 S 360 760, 260 920" />
              <path d="M 1220 -20 C 1140 210, 1300 390, 1190 590 S 1060 780, 1180 920" />
            </g>
            {/* Stylized fern leaves along vines */}
            <g fill="#34D399" opacity="0.34">
              <ellipse cx="240" cy="112" rx="28" ry="11" transform="rotate(-25 240 112)" />
              <ellipse cx="520" cy="215" rx="32" ry="12" transform="rotate(20 520 215)" />
              <ellipse cx="960" cy="150" rx="30" ry="11" transform="rotate(-18 960 150)" />
              <ellipse cx="1280" cy="165" rx="34" ry="12" transform="rotate(24 1280 165)" />
              <ellipse cx="320" cy="745" rx="30" ry="12" transform="rotate(15 320 745)" />
              <ellipse cx="820" cy="655" rx="34" ry="12" transform="rotate(-22 820 655)" />
              <ellipse cx="1180" cy="730" rx="28" ry="11" transform="rotate(20 1180 730)" />
              <ellipse cx="195" cy="430" rx="26" ry="10" transform="rotate(60 195 430)" />
              <ellipse cx="1220" cy="470" rx="26" ry="10" transform="rotate(-55 1220 470)" />
            </g>
            {/* Dappled golden sunbeams */}
            <g fill="#FDE68A" opacity="0.22" filter="url(#jungle-glow)">
              <circle cx="420" cy="320" r="24" />
              <circle cx="960" cy="420" r="32" />
              <circle cx="680" cy="560" r="20" />
            </g>
          </svg>
        </>
      )}
    </div>
  );
};
