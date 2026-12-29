import React, { useCallback, useEffect, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  EraserIcon,
  PlayIcon,
  RefreshIcon,
  StopIcon,
} from '@hugeicons/core-free-icons';

import { api, formatErrorHint } from '@/api';
import {
  formatPtyErrorMessage,
  resolvePtyOutputCharset,
} from '@/components/terminal/terminalHelpers';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Field, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Spinner } from '@/components/ui/spinner';
import { Switch } from '@/components/ui/switch';
import { useI18n } from '@/lib/i18n';
import { notifyOpsecStatusChanged } from '@/lib/opsec';
import type { CmdExecEncoding, PTYMessage } from '@/types';

interface Props {
  siteId: string;
  shell: 'auto' | 'sh' | 'bash' | 'cmd' | 'powershell';
  cwd: string;
  encoding?: CmdExecEncoding;
  runtimeCharset?: string;
  disabled?: boolean;
  opsecEnabled?: boolean;
  opsecDisabling?: boolean;
  onDisableOpsec?: () => Promise<boolean>;
  onSwitchToCommandMode?: () => void;
  siteRuntime?: string;
  hostTrack?: string;
  streamCapable?: boolean;
}

type PtyConnState = 'disconnected' | 'connecting' | 'connected' | 'exited' | 'error';

const MAX_PTY_BUFFER_CHARS = 512 * 1024;
const DEFAULT_COLS = 100;
const DEFAULT_ROWS = 28;

function encodeUtf8Base64(text: string): string {
  const bytes = new TextEncoder().encode(text);
  let binary = '';
  for (let i = 0; i < bytes.length; i++) {
    binary += String.fromCharCode(bytes[i]);
  }
  return btoa(binary);
}

function createSafeTextDecoder(charset: string): TextDecoder {
  try {
    return new TextDecoder(charset, { fatal: false });
  } catch {
    return new TextDecoder('utf-8', { fatal: false });
  }
}

function decodeBase64Utf8(b64: string, decoder: TextDecoder): string {
  const binary = atob(b64);
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) {
    bytes[i] = binary.charCodeAt(i);
  }
  return decoder.decode(bytes, { stream: true });
}

function stripAnsiSequences(raw: string): { cleaned: string; pending: string } {
  let out = '';
  let pending = '';
  for (let i = 0; i < raw.length; i++) {
    const ch = raw.charCodeAt(i);
    if (ch === 0x1b) {
      if (i + 1 >= raw.length) {
        pending = raw.slice(i);
        break;
      }
      const next = raw.charCodeAt(i + 1);
      if (next === 0x5b) {
        // CSI sequence: ESC [ ... final byte 0x40..0x7e
        let j = i + 2;
        while (j < raw.length && (raw.charCodeAt(j) < 0x40 || raw.charCodeAt(j) > 0x7e)) {
          j++;
        }
        if (j >= raw.length) {
          if (raw.length - i <= 256) {
            pending = raw.slice(i);
            break;
          }
          i = j;
          continue;
        }
        i = j;
        continue;
      }
      if (next === 0x5d) {
        // OSC sequence: ESC ] ... BEL or ST (ESC \)
        let j = i + 2;
        let terminated = false;
        while (j < raw.length) {
          const c = raw.charCodeAt(j);
          if (c === 0x07) {
            terminated = true;
            break;
          }
          if (c === 0x1b) {
            if (j + 1 >= raw.length) {
              break;
            }
            if (raw.charCodeAt(j + 1) === 0x5c) {
              j++;
              terminated = true;
              break;
            }
          }
          j++;
        }
        if (!terminated) {
          if (raw.length - i <= 512) {
            pending = raw.slice(i);
            break;
          }
          i = j;
          continue;
        }
        i = j;
        continue;
      }
      if (next >= 0x20 && next <= 0x2f) {
        // nF sequence: ESC + intermediate bytes (0x20..0x2f) + final byte (0x30..0x7e)
        let j = i + 2;
        while (j < raw.length && raw.charCodeAt(j) >= 0x20 && raw.charCodeAt(j) <= 0x2f) {
          j++;
        }
        if (j >= raw.length) {
          if (raw.length - i <= 32) {
            pending = raw.slice(i);
            break;
          }
          i = j;
          continue;
        }
        if (raw.charCodeAt(j) >= 0x30 && raw.charCodeAt(j) <= 0x7e) {
          i = j;
          continue;
        }
      }
      if (next >= 0x40 && next <= 0x5f) {
        i += 1;
        continue;
      }
    }
    if (ch === 0x0d && i + 1 < raw.length && raw.charCodeAt(i + 1) === 0x0a) {
      continue;
    }
    out += raw[i];
  }
  return { cleaned: out, pending };
}

function appendBufferText(prev: string, cleaned: string): string {
  if (!cleaned) return prev;
  const combined = prev + cleaned;
  if (combined.length <= MAX_PTY_BUFFER_CHARS) return combined;
  return combined.slice(combined.length - MAX_PTY_BUFFER_CHARS);
}

function keyEventToTerminalBytes(e: React.KeyboardEvent<HTMLDivElement>): string | null {
  if (e.metaKey) return null;
  if (e.ctrlKey && !e.altKey) {
    const key = e.key.toLowerCase();
    if (key >= 'a' && key <= 'z') {
      if (key === 'c' && (window.getSelection()?.toString() || '').length > 0) {
        return null;
      }
      return String.fromCharCode(key.charCodeAt(0) - 96);
    }
  }
  switch (e.key) {
    case 'Enter':
      return '\r';
    case 'Backspace':
      return '\x7f';
    case 'Tab':
      return '\t';
    case 'Escape':
      return '\x1b';
    case 'ArrowUp':
      return '\x1b[A';
    case 'ArrowDown':
      return '\x1b[B';
    case 'ArrowRight':
      return '\x1b[C';
    case 'ArrowLeft':
      return '\x1b[D';
    case 'Home':
      return '\x1b[H';
    case 'End':
      return '\x1b[F';
    case 'Delete':
      return '\x1b[3~';
    default:
      if (e.key.length === 1 && !e.altKey) {
        return e.key;
      }
      return null;
  }
}

export const PtyTerminalPane: React.FC<Props> = ({
  siteId,
  shell,
  cwd,
  encoding = 'auto',
  runtimeCharset,
  disabled = false,
  opsecEnabled = false,
  opsecDisabling = false,
  onDisableOpsec,
  onSwitchToCommandMode,
  siteRuntime,
  hostTrack,
  streamCapable,
}) => {
  const { t, locale } = useI18n();
  const [connState, setConnState] = useState<PtyConnState>('disconnected');
  const [ptyId, setPtyId] = useState('');
  const [ptyMode, setPtyMode] = useState('');
  const [ptyPid, setPtyPid] = useState<number | null>(null);
  const [ptyShell, setPtyShell] = useState('');
  const [exitCode, setExitCode] = useState<number | null>(null);
  const [errorMsg, setErrorMsg] = useState('');
  const [opsecBlocked, setOpsecBlocked] = useState(false);
  const [allowPipeFallback, setAllowPipeFallback] = useState(true);
  const [buffer, setBuffer] = useState('');
  const [lineInput, setLineInput] = useState('');
  const [dims, setDims] = useState({ cols: DEFAULT_COLS, rows: DEFAULT_ROWS });

  const wsRef = useRef<WebSocket | null>(null);
  const viewportRef = useRef<HTMLElement | null>(null);
  const terminalBoxRef = useRef<HTMLDivElement | null>(null);
  const ptyIdRef = useRef('');
  const readyReceivedRef = useRef(false);
  const siteIdRef = useRef(siteId);
  siteIdRef.current = siteId;
  const mountedRef = useRef(true);
  const connGenRef = useRef(0);
  const decoderRef = useRef<TextDecoder>(new TextDecoder('utf-8', { fatal: false }));
  const pendingAnsiRef = useRef('');

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      connGenRef.current += 1;
    };
  }, []);

  useEffect(() => {
    if (!opsecEnabled) {
      setOpsecBlocked(false);
    }
  }, [opsecEnabled]);

  const closeCurrentSocket = useCallback(async (sendRestClose: boolean, targetSiteId?: string) => {
    const ws = wsRef.current;
    wsRef.current = null;
    if (ws) {
      try {
        if (ws.readyState === WebSocket.OPEN) {
          ws.send(JSON.stringify({ type: 'close' }));
        }
        ws.close();
      } catch {
        // ignore close errors
      }
    }
    const activePtyId = ptyIdRef.current;
    ptyIdRef.current = '';
    const resolvedSiteId = targetSiteId ?? siteIdRef.current;
    if (sendRestClose && activePtyId && resolvedSiteId) {
      try {
        await api.closeTerminalPty(resolvedSiteId, activePtyId);
      } catch {
        // ignore best-effort REST close
      }
    }
  }, []);

  useEffect(() => {
    const activeSiteId = siteId;
    connGenRef.current += 1;
    readyReceivedRef.current = false;
    decoderRef.current = new TextDecoder('utf-8', { fatal: false });
    pendingAnsiRef.current = '';
    setBuffer('');
    setExitCode(null);
    setErrorMsg('');
    setPtyId('');
    setPtyMode('');
    setPtyPid(null);
    setPtyShell('');
    setConnState('disconnected');
    return () => {
      connGenRef.current += 1;
      void closeCurrentSocket(true, activeSiteId);
    };
  }, [siteId, closeCurrentSocket]);

  useEffect(() => {
    const el = viewportRef.current;
    if (!el) return;
    el.scrollTop = el.scrollHeight;
  }, [buffer]);

  useEffect(() => {
    const box = terminalBoxRef.current;
    if (!box || typeof ResizeObserver === 'undefined') return;
    const measure = () => {
      const rect = box.getBoundingClientRect();
      if (rect.width <= 0 || rect.height <= 0) return;
      const cols = Math.max(40, Math.min(240, Math.floor((rect.width - 24) / 7.5)));
      const rows = Math.max(12, Math.min(80, Math.floor((rect.height - 24) / 18)));
      setDims((prev) => (prev.cols === cols && prev.rows === rows ? prev : { cols, rows }));
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(box);
    return () => ro.disconnect();
  }, []);

  useEffect(() => {
    if (connState !== 'connected') return;
    const ws = wsRef.current;
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(JSON.stringify({ type: 'resize', cols: dims.cols, rows: dims.rows }));
      return;
    }
    if (ptyId) {
      const timer = window.setTimeout(() => {
        void api
          .resizeTerminalPty(siteId, ptyId, { cols: dims.cols, rows: dims.rows })
          .catch(() => {});
      }, 150);
      return () => window.clearTimeout(timer);
    }
  }, [connState, dims.cols, dims.rows, ptyId, siteId]);

  const sendInput = useCallback((raw: string) => {
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) return;
    ws.send(
      JSON.stringify({
        type: 'input',
        data: raw,
        data_b64: encodeUtf8Base64(raw),
      })
    );
  }, []);

  const sendSignal = useCallback((signalName: 'SIGINT' | 'SIGTERM') => {
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) return;
    ws.send(JSON.stringify({ type: 'signal', signal_name: signalName }));
  }, []);

  const connect = useCallback(
    async (options?: { skipOpsecCheck?: boolean }) => {
      const ptyUnsupported = streamCapable === false;
      if (disabled || ptyUnsupported) return;
      if (!options?.skipOpsecCheck && opsecEnabled) {
        setOpsecBlocked(true);
        setErrorMsg('');
        return;
      }
      const gen = ++connGenRef.current;
      const connectSiteId = siteId;
      await closeCurrentSocket(true, connectSiteId);
      if (!mountedRef.current || connGenRef.current !== gen) return;

      readyReceivedRef.current = false;
      decoderRef.current = new TextDecoder('utf-8', { fatal: false });
      pendingAnsiRef.current = '';
      setOpsecBlocked(false);
      setConnState('connecting');
      setErrorMsg('');
      setExitCode(null);
      setPtyId('');
      setPtyMode('');
      setPtyPid(null);
      setPtyShell('');

      const url = api.terminalPtyWebSocketURL(connectSiteId, {
        cols: dims.cols,
        rows: dims.rows,
        shell,
        cwd,
        term: 'xterm-256color',
        allow_pipe_fallback: allowPipeFallback,
      });
      const ws = new WebSocket(url);
      wsRef.current = ws;

      const isStale = () =>
        !mountedRef.current || connGenRef.current !== gen || wsRef.current !== ws;

      ws.onopen = () => {
        if (isStale()) {
          try {
            ws.close();
          } catch {
            // ignore stale socket close errors
          }
          return;
        }
        terminalBoxRef.current?.focus();
      };

      ws.onmessage = (ev) => {
        if (isStale()) {
          try {
            ws.close();
          } catch {
            // ignore stale socket close errors
          }
          return;
        }
        try {
          const msg = JSON.parse(String(ev.data)) as PTYMessage;
          switch (msg.type) {
            case 'ready': {
              readyReceivedRef.current = true;
              if (msg.pty_id) {
                ptyIdRef.current = msg.pty_id;
                setPtyId(msg.pty_id);
              }
              const nextMode = msg.pty_mode || 'pty';
              decoderRef.current = createSafeTextDecoder(
                resolvePtyOutputCharset(nextMode, encoding, runtimeCharset)
              );
              setPtyMode(nextMode);
              setPtyPid(msg.pid ?? null);
              setPtyShell(msg.shell || '');
              setConnState('connected');
              terminalBoxRef.current?.focus();
              break;
            }
            case 'output': {
              const text = msg.data_b64
                ? decodeBase64Utf8(msg.data_b64, decoderRef.current)
                : msg.data || '';
              if (text) {
                const { cleaned, pending } = stripAnsiSequences(pendingAnsiRef.current + text);
                pendingAnsiRef.current = pending;
                if (cleaned) {
                  setBuffer((prev) => appendBufferText(prev, cleaned));
                }
              }
              break;
            }
            case 'exit': {
              const tail = decoderRef.current.decode();
              if (tail) {
                const { cleaned } = stripAnsiSequences(pendingAnsiRef.current + tail);
                if (cleaned) {
                  setBuffer((prev) => appendBufferText(prev, cleaned));
                }
              }
              pendingAnsiRef.current = '';
              setExitCode(msg.exit_code ?? 0);
              setConnState('exited');
              ptyIdRef.current = '';
              break;
            }
            case 'error':
              if (msg.error_code === 'opsec_blocked') {
                notifyOpsecStatusChanged(true);
                setOpsecBlocked(true);
                setConnState('disconnected');
                setErrorMsg('');
              } else {
                setErrorMsg(
                  formatPtyErrorMessage(msg.error_code, msg.error, t('term.pty_error_generic'))
                );
                setConnState('error');
              }
              break;
            default:
              break;
          }
        } catch (err) {
          setErrorMsg(formatErrorHint(err, locale));
        }
      };

      ws.onerror = () => {
        if (isStale()) return;
        setConnState('error');
        setErrorMsg((prev) => prev || t('term.pty_ws_error'));
        if (!readyReceivedRef.current) {
          void api
            .getOpsecStatus()
            .then(async (status) => {
              if (!mountedRef.current || connGenRef.current !== gen) return;
              if (status.enabled) {
                notifyOpsecStatusChanged(true);
                setOpsecBlocked(true);
                setErrorMsg('');
                setConnState('disconnected');
                return;
              }
              const activity = await api.listActivity({
                site_id: connectSiteId,
                action: 'cmd.pty',
                limit: 1,
              });
              if (!mountedRef.current || connGenRef.current !== gen) return;
              const latest = activity.items?.[0];
              if (!latest || latest.result_code === 'ok') return;
              const createdMs = Date.parse(latest.created_at);
              if (!Number.isFinite(createdMs) || Math.abs(Date.now() - createdMs) > 15_000) return;
              const rawDetailErr = latest.details?.result?.error_message;
              const detailErr = typeof rawDetailErr === 'string' ? rawDetailErr : '';
              const diagnostic = formatPtyErrorMessage(latest.result_code, detailErr, '');
              if (diagnostic) {
                setErrorMsg(diagnostic);
              }
            })
            .catch(() => {
              // preserve generic WS error if diagnostic lookup fails
            });
        }
      };

      ws.onclose = () => {
        if (isStale()) return;
        wsRef.current = null;
        ptyIdRef.current = '';
        const tail = decoderRef.current.decode();
        if (tail) {
          const { cleaned } = stripAnsiSequences(pendingAnsiRef.current + tail);
          if (cleaned) {
            setBuffer((prev) => appendBufferText(prev, cleaned));
          }
        }
        pendingAnsiRef.current = '';
        setConnState((prev) =>
          prev === 'connecting' || prev === 'connected' ? 'disconnected' : prev
        );
      };
    },
    [
      allowPipeFallback,
      closeCurrentSocket,
      cwd,
      dims.cols,
      dims.rows,
      disabled,
      encoding,
      locale,
      opsecEnabled,
      runtimeCharset,
      shell,
      siteId,
      streamCapable,
      t,
    ]
  );

  const handleDisableOpsecAndConnect = useCallback(async () => {
    if (!onDisableOpsec) return;
    const disabledOk = await onDisableOpsec();
    if (!mountedRef.current) return;
    if (disabledOk) {
      setOpsecBlocked(false);
      await connect({ skipOpsecCheck: true });
    }
  }, [connect, onDisableOpsec]);

  const disconnect = useCallback(async () => {
    connGenRef.current += 1;
    await closeCurrentSocket(true, siteId);
    if (!mountedRef.current) return;
    pendingAnsiRef.current = '';
    setConnState('disconnected');
  }, [closeCurrentSocket, siteId]);

  const connected = connState === 'connected';
  const connecting = connState === 'connecting';
  const ptyUnsupported = streamCapable === false;
  const isPipeFallback = ptyMode === 'pipe' || ptyMode === 'pipe_fallback';
  const normalizedRuntime = (siteRuntime || '').toLowerCase();

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-2" data-testid="terminal-pty-pane">
      {/* PTY Controls Strip */}
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border bg-card px-3 py-2">
        <div className="flex flex-wrap items-center gap-2">
          <Badge
            variant={connected ? 'default' : connState === 'error' ? 'destructive' : 'outline'}
            data-testid="pty-conn-badge"
          >
            <span>{t(`term.pty_state_${connState}`)}</span>
          </Badge>
          {ptyMode && (
            <Badge
              variant={isPipeFallback ? 'secondary' : 'info'}
              className="font-mono text-2xs"
              data-testid="pty-mode-badge"
            >
              <span>
                {isPipeFallback ? t('term.pty_mode_pipe_fallback') : t('term.pty_mode_native')}
              </span>
            </Badge>
          )}
          {ptyShell && <span className="font-mono text-2xs text-muted-foreground">{ptyShell}</span>}
          {ptyPid !== null && (
            <span className="font-mono text-2xs tabular-nums text-muted-foreground">
              PID {ptyPid}
            </span>
          )}
          <span className="font-mono text-2xs tabular-nums text-muted-foreground">
            {dims.cols}x{dims.rows}
          </span>
          {exitCode !== null && (
            <Badge variant="outline" className="font-mono text-2xs">
              <span>{t('term.exit_code', { code: exitCode })}</span>
            </Badge>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Field orientation="horizontal" className="w-auto">
            <Switch
              id="pty-pipe-fallback-switch"
              checked={ptyUnsupported ? false : allowPipeFallback}
              disabled={disabled || ptyUnsupported || connected || connecting}
              onCheckedChange={setAllowPipeFallback}
              data-testid="pty-pipe-fallback-switch"
            />
            <FieldLabel
              htmlFor="pty-pipe-fallback-switch"
              className="text-2xs font-normal text-muted-foreground"
            >
              {t('term.pty_allow_pipe_fallback')}
            </FieldLabel>
          </Field>

          {connected || connecting ? (
            <Button
              type="button"
              size="sm"
              variant="outline"
              data-testid="pty-disconnect-btn"
              onClick={() => void disconnect()}
            >
              <HugeiconsIcon icon={StopIcon} strokeWidth={2} data-icon="inline-start" />
              <span>{t('term.pty_disconnect')}</span>
            </Button>
          ) : (
            <Button
              type="button"
              size="sm"
              data-testid="pty-connect-btn"
              disabled={disabled || ptyUnsupported}
              onClick={() => void connect()}
            >
              <HugeiconsIcon
                icon={connState === 'exited' || connState === 'error' ? RefreshIcon : PlayIcon}
                strokeWidth={2}
                data-icon="inline-start"
              />
              <span>
                {connState === 'exited' || connState === 'error'
                  ? t('term.pty_reconnect')
                  : t('term.pty_connect')}
              </span>
            </Button>
          )}

          <Button
            type="button"
            size="sm"
            variant="outline"
            data-testid="pty-sigint-btn"
            disabled={!connected}
            onClick={() => sendSignal('SIGINT')}
          >
            <span>{t('term.pty_sigint_btn')}</span>
          </Button>
          <Button
            type="button"
            size="sm"
            variant="outline"
            data-testid="pty-clear-btn"
            disabled={!buffer}
            onClick={() => {
              pendingAnsiRef.current = '';
              setBuffer('');
            }}
          >
            <HugeiconsIcon icon={EraserIcon} strokeWidth={2} data-icon="inline-start" />
            <span>{t('term.clear')}</span>
          </Button>
        </div>
      </div>

      {streamCapable === false && (
        <div
          role="alert"
          data-testid="pty-stream-unsupported-hint"
          className="flex flex-wrap items-start gap-2 rounded-md border border-status-warn/60 bg-card px-3 py-2 text-xs text-foreground shadow-sm"
        >
          <HugeiconsIcon
            icon={Alert02Icon}
            strokeWidth={2}
            className="mt-0 size-4 shrink-0 text-status-warn"
          />
          <div className="flex min-w-0 flex-1 flex-col gap-1">
            <span className="font-semibold">{t('term.pty_stream_unsupported_title')}</span>
            <span className="text-muted-foreground">
              {normalizedRuntime === 'php' || normalizedRuntime === 'asp'
                ? t('term.pty_stream_unsupported_stateless', {
                    runtime: normalizedRuntime.toUpperCase(),
                  })
                : normalizedRuntime === 'dotnet'
                  ? t('term.pty_stream_unsupported_dotnet')
                  : t('term.pty_stream_unsupported_generic')}
              {hostTrack ? ` (${hostTrack})` : ''}
            </span>
          </div>
        </div>
      )}

      {opsecBlocked && (
        <div
          role="alert"
          data-testid="pty-opsec-blocked"
          className="flex flex-wrap items-start gap-2 rounded-md border border-status-warn/60 bg-card px-3 py-2 text-xs text-foreground shadow-sm"
        >
          <HugeiconsIcon
            icon={Alert02Icon}
            strokeWidth={2}
            className="mt-0 size-4 shrink-0 text-status-warn"
          />
          <div className="flex min-w-0 flex-1 flex-col gap-1">
            <span className="font-semibold">{t('opsec.pty_blocked_title')}</span>
            <span className="text-muted-foreground">{t('opsec.pty_blocked_desc')}</span>
          </div>
          {onDisableOpsec && (
            <Button
              type="button"
              size="sm"
              variant="default"
              data-testid="pty-opsec-disable-and-connect-btn"
              disabled={opsecDisabling || disabled}
              onClick={() => void handleDisableOpsecAndConnect()}
            >
              {opsecDisabling && <Spinner data-icon="inline-start" />}
              <span>{t('opsec.pty_disable_and_connect_button')}</span>
            </Button>
          )}
        </div>
      )}

      {errorMsg && (
        <div
          role="alert"
          data-testid="pty-error-alert"
          className="rounded-lg border border-destructive/40 bg-destructive/10 px-3 py-2 font-mono text-xs text-destructive"
        >
          {errorMsg}
        </div>
      )}

      {/* Interactive Terminal Surface */}
      <div
        ref={terminalBoxRef}
        tabIndex={0}
        role="application"
        aria-label={t('term.pty_surface_aria')}
        data-testid="pty-terminal-surface"
        className="flex min-h-0 flex-1 flex-col rounded-xl border border-border bg-card outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
        onKeyDown={(e) => {
          if ((e.key === 'Escape' && e.shiftKey) || e.key === 'F6') {
            e.preventDefault();
            terminalBoxRef.current?.blur();
            return;
          }
          if (!connected) return;
          const bytes = keyEventToTerminalBytes(e);
          if (bytes !== null) {
            e.preventDefault();
            sendInput(bytes);
          }
        }}
        onPaste={(e) => {
          if (!connected) return;
          const pasted = e.clipboardData?.getData('text');
          if (pasted) {
            e.preventDefault();
            sendInput(pasted);
          }
        }}
      >
        <ScrollArea
          variant="compact"
          className="min-h-0 flex-1"
          viewportRef={viewportRef}
          viewportClassName="p-3 font-mono text-xs"
        >
          {connecting && !buffer ? (
            <div className="flex items-center gap-2 text-muted-foreground">
              <Spinner className="size-4" />
              <span>{t('term.pty_connecting_hint')}</span>
            </div>
          ) : buffer ? (
            <pre
              data-testid="pty-output-buffer"
              className="whitespace-pre-wrap break-all font-mono text-xs leading-relaxed text-foreground select-text"
            >
              {buffer}
            </pre>
          ) : ptyUnsupported ? (
            <div
              className="flex flex-col items-start gap-3 py-4"
              data-testid="pty-unsupported-empty"
            >
              <p className="font-sans text-xs text-muted-foreground">
                {t('term.pty_unsupported_canvas_hint')}
              </p>
              {onSwitchToCommandMode && (
                <Button
                  type="button"
                  size="sm"
                  variant="default"
                  data-testid="pty-switch-command-btn"
                  onClick={onSwitchToCommandMode}
                >
                  {t('term.pty_switch_to_command')}
                </Button>
              )}
            </div>
          ) : (
            <p className="text-xs text-muted-foreground">{t('term.pty_idle_hint')}</p>
          )}
        </ScrollArea>
      </div>

      {/* Line Input Fallback / Quick Send Bar */}
      <form
        className="flex shrink-0 items-center gap-2 rounded-xl border border-border bg-card p-2"
        onSubmit={(e) => {
          e.preventDefault();
          if (!connected) return;
          sendInput(`${lineInput}\r`);
          setLineInput('');
        }}
      >
        <Input
          size="sm"
          className="flex-1 font-mono text-xs"
          data-testid="pty-line-input"
          aria-label={t('term.pty_line_input_aria')}
          placeholder={t('term.pty_line_input_ph')}
          disabled={!connected}
          value={lineInput}
          onChange={(e) => setLineInput(e.target.value)}
        />
        <Button type="submit" size="sm" disabled={!connected} data-testid="pty-line-send-btn">
          <span>{t('term.pty_send_line')}</span>
        </Button>
      </form>
    </div>
  );
};
