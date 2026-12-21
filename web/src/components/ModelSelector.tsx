import React, { useEffect, useMemo, useRef, useState } from 'react';
import { Check, ChevronDown, Search, Star, X } from 'lucide-react';

export interface ModelOption {
  provider: string;
  providerLabel?: string;
  model: string;
  label: string;
}

interface ModelSelectorProps {
  options: ModelOption[];
  value: string; // "provider::model"
  favorites: string[];
  onChange: (provider: string, model: string) => void;
  onToggleFavorite: (key: string) => void;
  direction?: 'up' | 'down';
  placeholder?: string;
  buttonClassName?: string;
}

export const ModelSelector: React.FC<ModelSelectorProps> = ({
  options,
  value,
  favorites,
  onChange,
  onToggleFavorite,
  direction = 'up',
  placeholder = 'Select a model…',
  buttonClassName,
}) => {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const rootRef = useRef<HTMLDivElement>(null);
  const searchRef = useRef<HTMLInputElement>(null);

  const favSet = useMemo(() => new Set(favorites), [favorites]);

  const activeOption = useMemo(
    () => options.find((o) => `${o.provider}::${o.model}` === value) ?? null,
    [options, value]
  );

  useEffect(() => {
    if (!open) {
      setQuery('');
      return;
    }
    const timer = window.setTimeout(() => searchRef.current?.focus(), 0);
    const onDocMouseDown = (e: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setOpen(false);
      }
    };
    document.addEventListener('mousedown', onDocMouseDown);
    document.addEventListener('keydown', onKeyDown);
    return () => {
      window.clearTimeout(timer);
      document.removeEventListener('mousedown', onDocMouseDown);
      document.removeEventListener('keydown', onKeyDown);
    };
  }, [open]);

  const { favMatches, otherMatches } = useMemo(() => {
    const q = query.trim().toLowerCase();
    const favs: ModelOption[] = [];
    const others: ModelOption[] = [];
    for (const o of options) {
      if (q) {
        const hay = `${o.label} ${o.model} ${o.provider} ${o.providerLabel || ''}`.toLowerCase();
        if (!hay.includes(q)) continue;
      }
      const key = `${o.provider}::${o.model}`;
      if (favSet.has(key)) {
        favs.push(o);
      } else {
        others.push(o);
      }
    }
    return { favMatches: favs, otherMatches: others };
  }, [options, query, favSet]);

  const allMatches = useMemo(() => [...favMatches, ...otherMatches], [favMatches, otherMatches]);

  const renderRow = (o: ModelOption) => {
    const key = `${o.provider}::${o.model}`;
    const isFav = favSet.has(key);
    const isSelected = key === value;
    return (
      <div
        key={key}
        role="option"
        aria-selected={isSelected}
        onClick={() => {
          onChange(o.provider, o.model);
          setOpen(false);
        }}
        className={`group flex items-center gap-2 rounded-lg px-2 py-1.5 text-xs cursor-pointer transition-colors ${
          isSelected
            ? 'bg-[var(--surface-subtle)] text-[var(--ink)] font-medium'
            : 'text-[var(--ink)]/90 hover:bg-[var(--surface-subtle)]/70'
        }`}
      >
        <button
          type="button"
          onClick={(e) => {
            e.stopPropagation();
            onToggleFavorite(key);
          }}
          title={isFav ? 'Remove from favorites' : 'Pin to top as favorite'}
          aria-label={isFav ? `Unstar ${o.label}` : `Star ${o.label}`}
          className={`shrink-0 rounded p-0.5 transition-colors cursor-pointer ${
            isFav
              ? 'text-amber-400 hover:text-amber-300'
              : 'text-[var(--ink-muted)]/50 hover:text-amber-400'
          }`}
        >
          <Star className={`h-3.5 w-3.5 ${isFav ? 'fill-amber-400' : ''}`} />
        </button>
        <span className="min-w-0 flex-1 truncate">{o.label}</span>
        {isSelected && <Check className="h-3.5 w-3.5 shrink-0 text-emerald-500" />}
      </div>
    );
  };

  return (
    <div ref={rootRef} className="relative inline-block">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        title={activeOption ? activeOption.label : placeholder}
        className={
          buttonClassName ||
          'inline-flex max-w-[260px] items-center gap-1.5 rounded-full border border-[var(--border)] bg-[var(--surface-subtle)] px-2.5 py-1 text-[11px] font-medium text-[var(--ink)] hover:border-[var(--ink)]/30 transition-colors cursor-pointer'
        }
      >
        {activeOption && favSet.has(`${activeOption.provider}::${activeOption.model}`) && (
          <Star className="h-3 w-3 shrink-0 fill-amber-400 text-amber-400" />
        )}
        <span className="truncate">{activeOption ? activeOption.label : placeholder}</span>
        <ChevronDown
          className={`h-3 w-3 shrink-0 text-[var(--ink-muted)] transition-transform ${
            open ? 'rotate-180' : ''
          }`}
        />
      </button>

      {open && (
        <div
          className={`absolute left-0 z-50 w-80 max-w-[85vw] overflow-hidden rounded-2xl border border-[var(--border)] bg-[var(--surface)] shadow-2xl ${
            direction === 'up' ? 'bottom-full mb-2' : 'top-full mt-2'
          }`}
        >
          {/* Search Bar */}
          <div className="flex items-center gap-2 border-b border-[var(--border)] px-3 py-2 bg-[var(--bg)]/60">
            <Search className="h-3.5 w-3.5 shrink-0 text-[var(--ink-muted)]" />
            <input
              ref={searchRef}
              type="text"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && allMatches.length > 0) {
                  e.preventDefault();
                  const first = allMatches[0];
                  onChange(first.provider, first.model);
                  setOpen(false);
                }
              }}
              placeholder="Search models…"
              className="w-full bg-transparent text-xs text-[var(--ink)] placeholder:text-[var(--ink-muted)] focus:outline-none"
            />
            {query && (
              <button
                type="button"
                onClick={() => {
                  setQuery('');
                  searchRef.current?.focus();
                }}
                className="rounded p-0.5 text-[var(--ink-muted)] hover:text-[var(--ink)] cursor-pointer"
                aria-label="Clear search"
              >
                <X className="h-3 w-3" />
              </button>
            )}
          </div>

          {/* Model List */}
          <div className="max-h-72 overflow-y-auto p-1.5 space-y-1">
            {allMatches.length === 0 ? (
              <div className="py-6 text-center text-xs text-[var(--ink-muted)]">
                No models matching &ldquo;{query}&rdquo;
              </div>
            ) : (
              <>
                {favMatches.length > 0 && (
                  <div className="space-y-0.5">
                    <div className="flex items-center gap-1 px-2 pt-1 pb-0.5 text-[10px] font-semibold uppercase tracking-wider text-amber-500">
                      <Star className="h-2.5 w-2.5 fill-amber-400 text-amber-400" /> Favorites
                    </div>
                    {favMatches.map(renderRow)}
                  </div>
                )}
                {favMatches.length > 0 && otherMatches.length > 0 && (
                  <div className="my-1 border-t border-[var(--border)]" />
                )}
                {otherMatches.length > 0 && (
                  <div className="space-y-0.5">{otherMatches.map(renderRow)}</div>
                )}
              </>
            )}
          </div>
        </div>
      )}
    </div>
  );
};
