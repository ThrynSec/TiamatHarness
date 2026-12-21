import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import {
  Check,
  Code,
  Copy,
  Eye,
  FileCode2,
  FileText,
  Globe,
  RefreshCw,
  X,
} from 'lucide-react';
import { api } from '../api';
import type { EditedFileTab, WorkspaceFileResponse } from '../types';

interface Props {
  sessionId: string;
  remoteId?: string;
  open: boolean;
  tabs: EditedFileTab[];
  activePath: string;
  onSelectTab: (path: string) => void;
  onCloseTab: (path: string) => void;
  onClosePane: () => void;
  onOpenPane: () => void;
}

type ViewMode = 'preview' | 'raw';

function getExt(filePath: string): string {
  const base = filePath.split('/').pop() || filePath;
  const idx = base.lastIndexOf('.');
  return idx >= 0 ? base.slice(idx).toLowerCase() : '';
}

function getBaseName(filePath: string): string {
  return filePath.split('/').pop() || filePath;
}

function isWebExt(ext: string): boolean {
  return ext === '.html' || ext === '.htm' || ext === '.svg';
}

function isMarkdownExt(ext: string): boolean {
  return ext === '.md' || ext === '.markdown';
}

function defaultModeForExt(ext: string): ViewMode {
  if (isWebExt(ext) || isMarkdownExt(ext)) return 'preview';
  return 'raw';
}

function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

export const WorkspaceFilePane: React.FC<Props> = ({
  sessionId,
  remoteId,
  open,
  tabs,
  activePath,
  onSelectTab,
  onCloseTab,
  onClosePane,
  onOpenPane,
}) => {
  const [widthPx, setWidthPx] = useState<number>(() => {
    if (typeof window === 'undefined') return 460;
    return Math.min(580, Math.max(360, Math.round(window.innerWidth * 0.4)));
  });
  const [dragging, setDragging] = useState(false);
  const [modeByPath, setModeByPath] = useState<Record<string, ViewMode>>({});
  const [fileData, setFileData] = useState<WorkspaceFileResponse | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [copied, setCopied] = useState(false);
  const [refreshTick, setRefreshTick] = useState(0);

  const activeTab = useMemo(
    () => tabs.find((t) => t.path === activePath) ?? tabs[tabs.length - 1] ?? null,
    [tabs, activePath]
  );

  const dragStartRef = useRef<{ x: number; startWidth: number } | null>(null);

  const handleDragStart = useCallback(
    (e: React.MouseEvent) => {
      e.preventDefault();
      dragStartRef.current = { x: e.clientX, startWidth: widthPx };
      setDragging(true);
    },
    [widthPx]
  );

  useEffect(() => {
    if (!dragging) return;
    const onMove = (e: MouseEvent) => {
      if (!dragStartRef.current) return;
      const delta = dragStartRef.current.x - e.clientX;
      const maxW = Math.max(360, Math.round(window.innerWidth * 0.72));
      const next = Math.min(maxW, Math.max(280, dragStartRef.current.startWidth + delta));
      setWidthPx(next);
    };
    const onUp = () => {
      setDragging(false);
      dragStartRef.current = null;
    };
    window.addEventListener('mousemove', onMove);
    window.addEventListener('mouseup', onUp);
    return () => {
      window.removeEventListener('mousemove', onMove);
      window.removeEventListener('mouseup', onUp);
    };
  }, [dragging]);

  // Fetch file content whenever active tab or its updatedAt changes
  useEffect(() => {
    if (!open || !sessionId || !activeTab) return;
    let cancelled = false;
    setLoading(true);
    setError('');
    api
      .getSessionWorkspaceFile(sessionId, activeTab.path, remoteId || undefined)
      .then((res) => {
        if (!cancelled) {
          setFileData(res);
        }
      })
      .catch((err) => {
        if (!cancelled) {
          setFileData(null);
          setError(err instanceof Error ? err.message : String(err));
        }
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open, sessionId, remoteId, activeTab?.path, activeTab?.updatedAt, refreshTick]);

  const activeExt = activeTab ? getExt(activeTab.path) : '';
  const supportsPreview = isWebExt(activeExt) || isMarkdownExt(activeExt);
  const currentMode: ViewMode = activeTab
    ? modeByPath[activeTab.path] ?? defaultModeForExt(activeExt)
    : 'raw';

  const setCurrentMode = (m: ViewMode) => {
    if (!activeTab) return;
    setModeByPath((prev) => ({ ...prev, [activeTab.path]: m }));
  };

  const handleCopy = async () => {
    if (!fileData?.content) return;
    try {
      await navigator.clipboard.writeText(fileData.content);
      setCopied(true);
      setTimeout(() => setCopied(false), 1600);
    } catch {
      // Clipboard may be unavailable
    }
  };

  const iframeSrcDoc = useMemo(() => {
    if (!fileData || !activeTab) return '';
    if (activeExt === '.svg') {
      return `<!doctype html><html><head><meta charset="utf-8"><style>html,body{margin:0;padding:16px;min-height:100vh;box-sizing:border-box;display:flex;align-items:center;justify-content:center;background:#ffffff;}svg{max-width:100%;height:auto;}</style></head><body>${fileData.content}</body></html>`;
    }
    return fileData.content;
  }, [fileData, activeTab, activeExt]);

  const rawLines = useMemo(() => {
    if (!fileData?.content) return [];
    return fileData.content.split('\n');
  }, [fileData?.content]);

  // If pane is closed but there are edited files in this session, show a compact right-edge pill
  if (!open) {
    if (tabs.length === 0) return null;
    return (
      <button
        type="button"
        onClick={onOpenPane}
        title="Open edited workspace files"
        className="fixed right-3 top-1/2 -translate-y-1/2 z-30 flex items-center gap-1.5 rounded-full border border-[var(--border)] bg-[var(--surface)]/95 px-3 py-1.5 text-xs font-medium text-[var(--ink)] shadow-lg backdrop-blur-sm hover:bg-[var(--surface-subtle)] transition-colors cursor-pointer"
      >
        <FileCode2 className="h-3.5 w-3.5 text-[var(--ink-muted)]" />
        <span>Files ({tabs.length})</span>
      </button>
    );
  }

  if (tabs.length === 0 || !activeTab) return null;

  return (
    <aside
      style={{ width: `${widthPx}px` }}
      className="relative flex shrink-0 flex-col border-l border-[var(--border)] bg-[var(--surface)] min-w-[280px] max-w-[75vw] z-20"
    >
      {/* Left Resize Drag Handle */}
      <div
        onMouseDown={handleDragStart}
        title="Drag to resize"
        className={`absolute -left-1 top-0 bottom-0 w-2 cursor-col-resize z-30 transition-colors ${
          dragging ? 'bg-[var(--ink)]/30' : 'hover:bg-[var(--ink)]/15'
        }`}
      />

      {/* Browser-style Top Tab Bar */}
      <div className="flex items-end border-b border-[var(--border)] bg-[var(--surface-subtle)]/70 pt-1.5 px-1.5 gap-1">
        <div className="flex flex-1 items-end gap-1 overflow-x-auto overflow-y-hidden no-scrollbar min-w-0">
          {tabs.map((tab) => {
            const ext = getExt(tab.path);
            const isActive = tab.path === activeTab.path;
            const Icon = isWebExt(ext) ? Globe : isMarkdownExt(ext) ? FileText : FileCode2;
            return (
              <div
                key={tab.path}
                onClick={() => onSelectTab(tab.path)}
                title={tab.path}
                className={`group flex items-center gap-1.5 rounded-t-lg px-2.5 py-1.5 text-xs max-w-[170px] shrink-0 cursor-pointer border border-b-0 transition-colors select-none ${
                  isActive
                    ? 'bg-[var(--surface)] border-[var(--border)] text-[var(--ink)] font-medium'
                    : 'bg-transparent border-transparent text-[var(--ink-muted)] hover:bg-[var(--surface)]/50 hover:text-[var(--ink)]'
                }`}
              >
                <Icon className="h-3.5 w-3.5 shrink-0 opacity-75" />
                <span className="truncate">{getBaseName(tab.path)}</span>
                <button
                  type="button"
                  onClick={(e) => {
                    e.stopPropagation();
                    onCloseTab(tab.path);
                  }}
                  title="Close tab"
                  className="ml-0.5 rounded p-0.5 opacity-60 hover:opacity-100 hover:bg-[var(--surface-subtle)] cursor-pointer"
                >
                  <X className="h-3 w-3" />
                </button>
              </div>
            );
          })}
        </div>

        <button
          type="button"
          onClick={onClosePane}
          title="Collapse file viewer"
          className="mb-1 shrink-0 rounded-lg p-1.5 text-[var(--ink-muted)] hover:bg-[var(--surface)] hover:text-[var(--ink)] transition-colors cursor-pointer"
        >
          <X className="h-3.5 w-3.5" />
        </button>
      </div>

      {/* Active File Sub-Header Toolbar */}
      <div className="flex items-center justify-between gap-2 border-b border-[var(--border)] px-3 py-2 bg-[var(--surface)]">
        <div className="flex items-center gap-2 min-w-0">
          <span
            title={activeTab.path}
            className="truncate font-mono text-[11px] text-[var(--ink-muted)]"
          >
            {activeTab.path}
          </span>
          {fileData && (
            <span className="shrink-0 rounded-full bg-[var(--surface-subtle)] px-1.5 py-0.5 font-mono text-[10px] text-[var(--ink-muted)]">
              {formatBytes(fileData.size)}
            </span>
          )}
        </div>

        <div className="flex items-center gap-1 shrink-0">
          {supportsPreview && (
            <div className="flex items-center rounded-lg border border-[var(--border)] bg-[var(--bg)] p-0.5 text-[11px]">
              <button
                type="button"
                onClick={() => setCurrentMode('preview')}
                className={`flex items-center gap-1 rounded-md px-2 py-0.5 transition-colors cursor-pointer ${
                  currentMode === 'preview'
                    ? 'bg-[var(--surface-subtle)] text-[var(--ink)] font-medium'
                    : 'text-[var(--ink-muted)] hover:text-[var(--ink)]'
                }`}
              >
                <Eye className="h-3 w-3" />
                Preview
              </button>
              <button
                type="button"
                onClick={() => setCurrentMode('raw')}
                className={`flex items-center gap-1 rounded-md px-2 py-0.5 transition-colors cursor-pointer ${
                  currentMode === 'raw'
                    ? 'bg-[var(--surface-subtle)] text-[var(--ink)] font-medium'
                    : 'text-[var(--ink-muted)] hover:text-[var(--ink)]'
                }`}
              >
                <Code className="h-3 w-3" />
                {isWebExt(activeExt) ? 'Source' : 'Raw'}
              </button>
            </div>
          )}

          <button
            type="button"
            onClick={() => setRefreshTick((n) => n + 1)}
            title="Reload file"
            className="rounded-lg p-1.5 text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink)] transition-colors cursor-pointer"
          >
            <RefreshCw className={`h-3.5 w-3.5 ${loading ? 'animate-spin' : ''}`} />
          </button>

          {fileData && !fileData.is_binary && !fileData.truncated && (
            <button
              type="button"
              onClick={handleCopy}
              title="Copy file contents"
              className="rounded-lg p-1.5 text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink)] transition-colors cursor-pointer"
            >
              {copied ? (
                <Check className="h-3.5 w-3.5 text-emerald-500" />
              ) : (
                <Copy className="h-3.5 w-3.5" />
              )}
            </button>
          )}
        </div>
      </div>

      {/* Viewport */}
      <div className="relative flex-1 min-h-0 overflow-hidden bg-[var(--bg)]">
        {loading && !fileData ? (
          <div className="flex h-full items-center justify-center text-xs text-[var(--ink-muted)]">
            Loading {getBaseName(activeTab.path)}…
          </div>
        ) : error ? (
          <div className="p-5 text-xs text-rose-500">
            Could not load <span className="font-mono">{activeTab.path}</span>: {error}
          </div>
        ) : fileData?.is_binary ? (
          <div className="flex h-full flex-col items-center justify-center gap-2 p-6 text-center text-xs text-[var(--ink-muted)]">
            <FileCode2 className="h-7 w-7 opacity-40" />
            <p className="font-medium text-[var(--ink)]">Binary file</p>
            <p>
              {activeTab.path} ({formatBytes(fileData.size)}) cannot be displayed as text.
            </p>
          </div>
        ) : fileData?.truncated ? (
          <div className="flex h-full flex-col items-center justify-center gap-2 p-6 text-center text-xs text-[var(--ink-muted)]">
            <FileText className="h-7 w-7 opacity-40" />
            <p className="font-medium text-[var(--ink)]">File too large to preview</p>
            <p>
              {activeTab.path} is {formatBytes(fileData.size)} (preview limit is 2 MB).
            </p>
          </div>
        ) : fileData && currentMode === 'preview' && isWebExt(activeExt) ? (
          <div className="relative h-full w-full bg-white">
            {/* Sandboxed iframe: allow-scripts + allow-forms ONLY (no allow-same-origin) */}
            <iframe
              key={`${activeTab.path}-${activeTab.updatedAt}-${refreshTick}`}
              title={activeTab.path}
              sandbox="allow-scripts allow-forms"
              srcDoc={iframeSrcDoc}
              className={`h-full w-full border-0 bg-white ${dragging ? 'pointer-events-none' : ''}`}
            />
          </div>
        ) : fileData && currentMode === 'preview' && isMarkdownExt(activeExt) ? (
          <div className="h-full overflow-y-auto px-5 py-4">
            <div className="tiamat-prose text-sm leading-relaxed">
              <ReactMarkdown remarkPlugins={[remarkGfm]}>{fileData.content}</ReactMarkdown>
            </div>
          </div>
        ) : fileData ? (
          <div className="h-full overflow-auto font-mono text-xs leading-5">
            <table className="w-full border-collapse">
              <tbody>
                {rawLines.map((line, idx) => (
                  <tr key={idx} className="hover:bg-[var(--surface-subtle)]/40">
                    <td className="select-none border-r border-[var(--border)]/60 px-3 py-0.5 text-right align-top text-[11px] text-[var(--ink-muted)]/60 w-10">
                      {idx + 1}
                    </td>
                    <td className="whitespace-pre px-3 py-0.5 text-[var(--ink)]">
                      {line || ' '}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : null}
      </div>
    </aside>
  );
};
