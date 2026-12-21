import React, { useMemo } from 'react';
import { CheckSquare, Square } from 'lucide-react';
import type { ProviderConfig } from '../types';

interface Props {
  providers: ProviderConfig[];
  selected: string[];
  onChange: (next: string[]) => void;
  compact?: boolean;
  disabled?: boolean;
}

export const SwarmModelsChecklist: React.FC<Props> = ({
  providers,
  selected,
  onChange,
  compact = false,
  disabled = false,
}) => {
  const configuredProviders = useMemo(
    () => providers.filter((p) => p.configured && (p.models?.length ?? 0) > 0),
    [providers]
  );

  const allKeys = useMemo(() => {
    const out: string[] = [];
    for (const p of configuredProviders) {
      for (const m of p.models ?? []) {
        out.push(`${p.name}/${m.id}`);
      }
    }
    return out;
  }, [configuredProviders]);

  const selectedSet = useMemo(() => new Set(selected), [selected]);

  const toggle = (key: string) => {
    if (disabled) return;
    if (selectedSet.has(key)) {
      onChange(selected.filter((x) => x !== key));
    } else {
      onChange([...selected, key]);
    }
  };

  if (configuredProviders.length === 0) {
    return (
      <p className="text-xs text-[var(--ink-muted)]">
        Configure at least one API provider and detect its models first.
      </p>
    );
  }

  return (
    <div className="space-y-3">
      <div className="flex items-center justify-between gap-2">
        <span className="text-[11px] text-[var(--ink-muted)]">
          {selected.length === 0
            ? 'None selected (uses current/default model)'
            : `${selected.length} model${selected.length === 1 ? '' : 's'} allowed for Swarm`}
        </span>
        <div className="flex items-center gap-1.5">
          <button
            type="button"
            disabled={disabled}
            onClick={() => onChange(allKeys)}
            className="rounded-lg border border-[var(--border)] px-2 py-0.5 text-[11px] text-[var(--ink-muted)] hover:text-[var(--ink)] disabled:opacity-40 cursor-pointer"
          >
            Select all
          </button>
          <button
            type="button"
            disabled={disabled || selected.length === 0}
            onClick={() => onChange([])}
            className="rounded-lg border border-[var(--border)] px-2 py-0.5 text-[11px] text-[var(--ink-muted)] hover:text-[var(--ink)] disabled:opacity-40 cursor-pointer"
          >
            Clear
          </button>
        </div>
      </div>

      <div className={`space-y-2.5 ${compact ? 'max-h-56 overflow-y-auto pr-1' : ''}`}>
        {configuredProviders.map((p) => (
          <div
            key={p.name}
            className="rounded-xl border border-[var(--border)] bg-[var(--surface)] p-2.5 space-y-1.5"
          >
            <div className="text-[11px] font-semibold text-[var(--ink-muted)] px-1">
              {p.display_name || p.name}
            </div>
            <div className={compact ? 'space-y-1' : 'grid grid-cols-1 sm:grid-cols-2 gap-1'}>
              {(p.models ?? []).map((m) => {
                const key = `${p.name}/${m.id}`;
                const checked = selectedSet.has(key);
                return (
                  <button
                    key={key}
                    type="button"
                    disabled={disabled}
                    onClick={() => toggle(key)}
                    className={`flex items-center gap-2 rounded-lg px-2 py-1.5 text-left text-xs transition-colors cursor-pointer disabled:opacity-50 ${
                      checked
                        ? 'bg-[var(--surface-subtle)] text-[var(--ink)] font-medium'
                        : 'text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)]/60 hover:text-[var(--ink)]'
                    }`}
                  >
                    {checked ? (
                      <CheckSquare className="h-3.5 w-3.5 shrink-0 text-emerald-500" />
                    ) : (
                      <Square className="h-3.5 w-3.5 shrink-0 opacity-50" />
                    )}
                    <span className="truncate font-mono text-[11px]">{m.name || m.id}</span>
                  </button>
                );
              })}
            </div>
          </div>
        ))}
      </div>
    </div>
  );
};
