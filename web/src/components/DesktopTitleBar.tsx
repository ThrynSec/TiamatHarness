import React from 'react';
import { Minus, Square, X } from 'lucide-react';

interface FloorMeta {
  label: string;
  badgeClass: string;
}

interface Props {
  activeFloorMeta: FloorMeta | null;
  onClearFloor: () => void;
}

export const DesktopTitleBar: React.FC<Props> = ({ activeFloorMeta, onClearFloor }) => (
  <div
    onMouseDown={(e) => {
      if (e.button === 0 && !(e.target as HTMLElement).closest('button')) {
        window.tiamatStartDrag?.();
      }
    }}
    onDoubleClick={(e) => {
      if (!(e.target as HTMLElement).closest('button')) {
        window.tiamatToggleMaximize?.();
      }
    }}
    className="relative z-10 flex h-9 shrink-0 select-none items-center justify-between border-b border-[var(--border)] bg-[var(--surface)]/85 px-3 backdrop-blur-sm"
  >
    <div className="flex items-center gap-2">
      <img src="/logo.png" alt="Tiamat" className="h-4 w-4 object-contain pointer-events-none" />
      <span className="font-serif text-sm tracking-wide pointer-events-none">Tiamat Harness</span>
      {activeFloorMeta && (
        <button
          type="button"
          onClick={onClearFloor}
          title="Clear elemental floor"
          className={`inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[10px] font-medium cursor-pointer ${activeFloorMeta.badgeClass}`}
        >
          {activeFloorMeta.label}
          <X className="h-2.5 w-2.5" />
        </button>
      )}
    </div>
    <div className="flex items-center gap-0.5">
      <button
        type="button"
        onClick={() => window.tiamatMinimize?.()}
        className="flex h-7 w-8 items-center justify-center rounded-md text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink)] transition-colors cursor-pointer"
        aria-label="Minimize"
      >
        <Minus className="h-3.5 w-3.5" />
      </button>
      <button
        type="button"
        onClick={() => window.tiamatToggleMaximize?.()}
        className="flex h-7 w-8 items-center justify-center rounded-md text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink)] transition-colors cursor-pointer"
        aria-label="Maximize"
      >
        <Square className="h-3 w-3" />
      </button>
      <button
        type="button"
        onClick={() => window.tiamatClose?.()}
        className="flex h-7 w-8 items-center justify-center rounded-md text-[var(--ink-muted)] hover:bg-rose-500 hover:text-white transition-colors cursor-pointer"
        aria-label="Close"
      >
        <X className="h-3.5 w-3.5" />
      </button>
    </div>
  </div>
);
