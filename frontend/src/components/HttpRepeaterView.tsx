import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Activity01Icon,
  Alert02Icon,
  ArrowDown01Icon,
  ArrowUp01Icon,
  Cancel01Icon,
  Copy01Icon,
  Delete02Icon,
  Download01Icon,
  Globe02Icon,
  PlayIcon,
  PlusSignIcon,
  RefreshIcon,
  Search01Icon,
  Upload01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { ApiError, api, classifyError, type AppError } from '@/api';
import { useDebouncedPreferences } from '@/hooks/useDebouncedPreferences';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import { EmptyState, type EmptyAction, type EmptyStateProps } from '@/components/empty/EmptyState';
import { DiagnosticsWireframe } from '@/components/empty/EmptyWireframes';
import { ImportRequestDialog } from '@/components/http-repeater/ImportRequestDialog';
import { JsonTreeView } from '@/components/http-repeater/JsonTreeView';
import { MarkupCodeView } from '@/components/http-repeater/MarkupCodeView';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Field, FieldLabel } from '@/components/ui/field';
import { HairlineList, HairlineListItem } from '@/components/ui/hairline-list';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import { pushToast } from '@/components/ui/toast';
import { ToolPageHeader } from '@/components/ui/tool-page-header';
import { TooltipLabel } from '@/components/ui/tooltip';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { useHistoryHydration } from '@/hooks/useHistoryHydration';
import { copyText } from '@/lib/clipboard';
import {
  COMMON_CONTENT_TYPES,
  COMMON_HTTP_HEADERS,
  HTTP_REPEATER_METHODS,
  applyQueryParamsToUrl,
  buildClientRawRequestPreview,
  createDefaultDraft,
  createMemoryRepeaterHistoryEntry,
  detectResponseFormat,
  formatByteSize,
  formatXmlOrHtml,
  mergeUrlEditIntoQueryParams,
  nextRowId,
  type RepeaterDraft,
  type RepeaterHistoryEntry,
} from '@/lib/httpRepeaterParsers';
import { useI18n } from '@/lib/i18n';
import { formatLocalDateTime, formatRelativeTime } from '@/lib/time';
import type {
  HttpRepeaterFormDataItem,
  HttpRepeaterHistoryRecord,
  HttpRepeaterKeyValue,
  HttpRepeaterMethod,
  HttpRepeaterSendRequest,
  HttpRepeaterSendResponse,
  Site,
  SiteHTTPRepeaterPreferences,
} from '@/types';

interface Props {
  site: Site;
  offlineCachedMode?: boolean;
  preferences?: SiteHTTPRepeaterPreferences;
  onUpdatePreferences?: (patch: SiteHTTPRepeaterPreferences) => void;
  initialTargetUrl?: { url: string; nonce: number } | null;
  onOpenSettings?: () => void;
  onBackToDiagnostics?: () => void;
  onReconnect?: () => void;
  reconnecting?: boolean;
}

type RequestTab = 'params' | 'headers' | 'body' | 'auth' | 'raw';
type ResponseTab = 'body' | 'headers' | 'raw';
type BodyRenderMode = 'tree' | 'pretty' | 'source';
type RawSide = 'decoded_response' | 'response' | 'request';

function buildRepeaterSendPayload(draft: RepeaterDraft): HttpRepeaterSendRequest {
  return {
    method: draft.method,
    url: draft.url.trim(),
    query_params: draft.queryParams.map((p) => ({
      key: p.key,
      value: p.value,
      enabled: p.enabled,
    })),
    headers: draft.headers.map((h) => ({
      key: h.key,
      value: h.value,
      enabled: h.enabled,
    })),
    body_type: draft.bodyType,
    body_text: draft.bodyText,
    form_data: draft.formData.map((f) => ({
      key: f.key,
      type: f.type,
      value: f.value,
      file_name: f.file_name,
      content_type: f.content_type,
      content_base64: f.content_base64,
      enabled: f.enabled,
    })),
    urlencoded: draft.urlencoded.map((u) => ({
      key: u.key,
      value: u.value,
      enabled: u.enabled,
    })),
    auth: draft.auth,
    timeout_ms: Math.max(500, Math.min(25000, draft.timeoutMs || 10000)),
    follow_redirects: draft.followRedirects,
    insecure_tls: draft.insecureTls,
  };
}

function recordToHistoryEntry(rec: HttpRepeaterHistoryRecord): RepeaterHistoryEntry {
  const baseDraft = createDefaultDraft();
  const rawObj =
    rec.draft && typeof rec.draft === 'object' ? (rec.draft as Record<string, unknown>) : {};
  const rawDraft = rawObj as Partial<RepeaterDraft>;
  const rawQueryParams = rawDraft.queryParams ?? rawObj.query_params;
  const rawHeaders = rawDraft.headers;
  const rawFormData = rawDraft.formData ?? rawObj.form_data;
  const rawUrlEncoded = rawDraft.urlencoded;
  const rawBodyType = (rawDraft.bodyType ?? rawObj.body_type) as RepeaterDraft['bodyType'];
  const rawBodyText = rawDraft.bodyText ?? rawObj.body_text;
  const rawTimeoutMs = rawDraft.timeoutMs ?? rawObj.timeout_ms;
  const rawFollowRedirects = rawDraft.followRedirects ?? rawObj.follow_redirects;
  const rawInsecureTls = rawDraft.insecureTls ?? rawObj.insecure_tls;

  const draft: RepeaterDraft = {
    ...baseDraft,
    ...rawDraft,
    method: rawDraft.method || rec.method || 'GET',
    url: typeof rawDraft.url === 'string' ? rawDraft.url : rec.url,
    queryParams: Array.isArray(rawQueryParams)
      ? (rawQueryParams as RepeaterDraft['queryParams'])
      : [],
    headers: Array.isArray(rawHeaders) ? rawHeaders : [],
    bodyType: rawBodyType || baseDraft.bodyType,
    bodyText: typeof rawBodyText === 'string' ? rawBodyText : baseDraft.bodyText,
    formData: Array.isArray(rawFormData) ? (rawFormData as RepeaterDraft['formData']) : [],
    urlencoded: Array.isArray(rawUrlEncoded) ? rawUrlEncoded : [],
    auth: rawDraft.auth && typeof rawDraft.auth === 'object' ? rawDraft.auth : { type: 'none' },
    timeoutMs: typeof rawTimeoutMs === 'number' ? rawTimeoutMs : baseDraft.timeoutMs,
    followRedirects:
      typeof rawFollowRedirects === 'boolean' ? rawFollowRedirects : baseDraft.followRedirects,
    insecureTls: typeof rawInsecureTls === 'boolean' ? rawInsecureTls : baseDraft.insecureTls,
  };
  return {
    id: rec.id,
    timestamp: rec.created_at,
    method: rec.method,
    url: rec.url,
    statusCode: rec.status_code,
    statusText: rec.status_text,
    durationMs: rec.duration_ms,
    bodySize: rec.body_size,
    errorCode: rec.error_code,
    errorMessage: rec.error_message,
    draft,
    hasResponse: rec.has_response ?? Boolean(rec.response),
    response: rec.response,
  };
}

function buildEmptyActions(
  first: EmptyAction | false | undefined,
  second?: EmptyAction | false
): EmptyStateProps['actions'] {
  if (first && second) return [first, second];
  if (first) return [first];
  if (second) return [second];
  return undefined;
}

function methodBadgeClass(method: string): string {
  switch (method.toUpperCase()) {
    case 'GET':
      return 'border-status-ok-border bg-status-ok-subtle text-status-ok-fg';
    case 'POST':
      return 'border-status-info-border bg-status-info-subtle text-status-info-fg';
    case 'PUT':
    case 'PATCH':
      return 'border-status-warn-border bg-status-warn-subtle text-status-warn-fg';
    case 'DELETE':
      return 'border-status-danger-border bg-status-danger-subtle text-status-danger-fg';
    default:
      return 'border-border bg-muted/60 text-muted-foreground';
  }
}

function statusBadgeClass(code: number): string {
  if (code >= 200 && code < 300) {
    return 'border-status-ok-border bg-status-ok-subtle text-status-ok-fg';
  }
  if (code >= 300 && code < 400) {
    return 'border-status-info-border bg-status-info-subtle text-status-info-fg';
  }
  if (code >= 400 && code < 500) {
    return 'border-status-warn-border bg-status-warn-subtle text-status-warn-fg';
  }
  if (code >= 500) {
    return 'border-status-danger-border bg-status-danger-subtle text-status-danger-fg';
  }
  return 'border-border bg-muted/60 text-muted-foreground';
}

function readFileAsBase64(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      const result = typeof reader.result === 'string' ? reader.result : '';
      const comma = result.indexOf(',');
      resolve(comma >= 0 ? result.slice(comma + 1) : result);
    };
    reader.onerror = () => reject(reader.error ?? new Error('failed to read file'));
    reader.readAsDataURL(file);
  });
}

const REPEATER_SPLIT_STORAGE_KEY = 'noone:http_repeater_split_pct';
const DEFAULT_REPEATER_SPLIT_PCT = 46;
const MIN_REPEATER_SPLIT_PCT = 28;
const MAX_REPEATER_SPLIT_PCT = 72;
const CLIENT_VALIDATION_ERROR_CODES = new Set([
  'invalid_url',
  'invalid_method',
  'invalid_header',
  'invalid_argument',
]);

function clampRepeaterSplitPct(value: number): number {
  return Math.min(MAX_REPEATER_SPLIT_PCT, Math.max(MIN_REPEATER_SPLIT_PCT, Math.round(value)));
}

function readStoredRepeaterSplitPct(): number {
  try {
    const raw = Number(localStorage.getItem(REPEATER_SPLIT_STORAGE_KEY));
    if (Number.isFinite(raw) && raw > 0) {
      return clampRepeaterSplitPct(raw);
    }
  } catch {
    // ignore storage errors
  }
  return DEFAULT_REPEATER_SPLIT_PCT;
}

export const HttpRepeaterView: React.FC<Props> = ({
  site,
  offlineCachedMode = false,
  preferences,
  onUpdatePreferences,
  initialTargetUrl = null,
  onOpenSettings,
  onBackToDiagnostics,
  onReconnect,
  reconnecting = false,
}) => {
  const { t, locale } = useI18n();
  const { queuePreferencesPatch } = useDebouncedPreferences<SiteHTTPRepeaterPreferences>(
    onUpdatePreferences,
    300
  );

  const [draft, setDraft] = useState<RepeaterDraft>(() => {
    const base = createDefaultDraft();
    return {
      ...base,
      ...(initialTargetUrl?.url ? { url: initialTargetUrl.url } : {}),
      timeoutMs: preferences?.timeout_ms ?? base.timeoutMs,
      followRedirects: preferences?.follow_redirects ?? base.followRedirects,
      insecureTls: preferences?.insecure_tls ?? base.insecureTls,
    };
  });
  const [timeoutDraft, setTimeoutDraft] = useState<string>(() =>
    String(preferences?.timeout_ms ?? createDefaultDraft().timeoutMs)
  );
  const [urlError, setUrlError] = useState('');

  const commitTimeoutDraft = useCallback(
    (rawValue: string): number => {
      const parsed = Number.parseInt(rawValue.trim(), 10);
      const clamped = Number.isFinite(parsed) ? Math.max(500, Math.min(25000, parsed)) : 10000;
      setTimeoutDraft(String(clamped));
      setDraft((prev) => (prev.timeoutMs === clamped ? prev : { ...prev, timeoutMs: clamped }));
      queuePreferencesPatch({ timeout_ms: clamped }, true);
      return clamped;
    },
    [queuePreferencesPatch]
  );

  useEffect(() => {
    if (!initialTargetUrl?.url) return;
    setUrlError('');
    setDraft((prev) => ({
      ...createDefaultDraft(),
      method: 'GET',
      url: initialTargetUrl.url,
      timeoutMs: prev.timeoutMs,
      followRedirects: prev.followRedirects,
      insecureTls: prev.insecureTls,
    }));
  }, [initialTargetUrl]);
  const [reqTab, setReqTabState] = useState<RequestTab>(() => preferences?.req_tab ?? 'params');
  const [respTab, setRespTabState] = useState<ResponseTab>(() => preferences?.resp_tab ?? 'body');
  const [bodyRenderMode, setBodyRenderMode] = useState<BodyRenderMode>('tree');
  const [rawSide, setRawSide] = useState<RawSide>('response');
  const [importOpen, setImportOpen] = useState(false);
  const [historyOpen, setHistoryOpenState] = useState(() => preferences?.history_open ?? true);

  useEffect(() => {
    if (preferences?.timeout_ms !== undefined) {
      setDraft((prev) =>
        prev.timeoutMs === preferences.timeout_ms
          ? prev
          : { ...prev, timeoutMs: preferences.timeout_ms! }
      );
      setTimeoutDraft(String(preferences.timeout_ms));
    }
  }, [preferences?.timeout_ms]);
  useEffect(() => {
    if (preferences?.follow_redirects !== undefined) {
      setDraft((prev) =>
        prev.followRedirects === preferences.follow_redirects
          ? prev
          : { ...prev, followRedirects: preferences.follow_redirects! }
      );
    }
  }, [preferences?.follow_redirects]);
  useEffect(() => {
    if (preferences?.insecure_tls !== undefined) {
      setDraft((prev) =>
        prev.insecureTls === preferences.insecure_tls
          ? prev
          : { ...prev, insecureTls: preferences.insecure_tls! }
      );
    }
  }, [preferences?.insecure_tls]);
  useEffect(() => {
    if (preferences?.history_open !== undefined) setHistoryOpenState(preferences.history_open);
  }, [preferences?.history_open]);
  useEffect(() => {
    if (preferences?.req_tab !== undefined) setReqTabState(preferences.req_tab);
  }, [preferences?.req_tab]);
  useEffect(() => {
    if (preferences?.resp_tab !== undefined) setRespTabState(preferences.resp_tab);
  }, [preferences?.resp_tab]);

  const setReqTab = useCallback(
    (next: RequestTab) => {
      setReqTabState(next);
      queuePreferencesPatch({ req_tab: next }, true);
    },
    [queuePreferencesPatch]
  );

  const setRespTab = useCallback(
    (next: ResponseTab) => {
      setRespTabState(next);
      queuePreferencesPatch({ resp_tab: next }, true);
    },
    [queuePreferencesPatch]
  );

  const toggleHistoryOpen = useCallback(() => {
    setHistoryOpenState((prev) => {
      const next = !prev;
      queuePreferencesPatch({ history_open: next }, true);
      return next;
    });
  }, [queuePreferencesPatch]);
  const [historySearch, setHistorySearch] = useState('');
  const [historyLoadFailed, setHistoryLoadFailed] = useState(false);
  const [historyReloadNonce, setHistoryReloadNonce] = useState(0);
  const [history, setHistory] = useState<RepeaterHistoryEntry[]>([]);
  const [historyLoaded, setHistoryLoaded] = useState(false);
  const [activeHistoryId, setActiveHistoryId] = useState<string>('');
  const historyRef = useRef<RepeaterHistoryEntry[]>(history);
  const historyLoadFailedRef = useRef(false);
  const loadedHistorySiteIdRef = useRef<string>('');
  const activeHistoryIdRef = useRef(activeHistoryId);
  activeHistoryIdRef.current = activeHistoryId;
  const [respSearch, setRespSearch] = useState('');
  const [respMatchIndex, setRespMatchIndex] = useState(0);
  const [respMatchCount, setRespMatchCount] = useState(0);
  const [serverRawRequest, setServerRawRequest] = useState<string | null>(null);

  const [sending, setSending] = useState(false);
  const showSendSpinner = useDelayedLoading(sending);
  const showHistoryListSkeleton = useDelayedLoading(!historyLoaded && history.length === 0);
  const {
    hydrating: historyHydrating,
    showSkeleton: showHistoryResponseSkeleton,
    hydrate: hydrateHistory,
    cancel: cancelHistoryHydration,
  } = useHistoryHydration();
  const [response, setResponse] = useState<HttpRepeaterSendResponse | null>(null);
  const [errorRaw, setErrorRaw] = useState<unknown>(null);
  const abortRef = useRef<AbortController | null>(null);
  const historyResponsesRef = useRef<Map<string, HttpRepeaterSendResponse>>(new Map());
  const [requestSplitPct, setRequestSplitPct] = useState<number>(readStoredRepeaterSplitPct);
  const [resizingSplit, setResizingSplit] = useState(false);
  const rightWorkspaceRef = useRef<HTMLDivElement | null>(null);
  const splitDragCleanupRef = useRef<(() => void) | null>(null);
  const multipartFileInputRefs = useRef<Map<string, HTMLInputElement>>(new Map());

  useEffect(() => {
    return () => {
      splitDragCleanupRef.current?.();
      splitDragCleanupRef.current = null;
    };
  }, []);

  const persistSplitPct = useCallback((pct: number) => {
    try {
      localStorage.setItem(REPEATER_SPLIT_STORAGE_KEY, String(pct));
    } catch {
      // ignore storage errors
    }
  }, []);

  const handleSplitPointerDown = useCallback(
    (e: React.PointerEvent<HTMLDivElement>) => {
      if (e.button !== 0) return;
      const container = rightWorkspaceRef.current;
      if (!container) return;
      const totalHeight = container.getBoundingClientRect().height;
      if (totalHeight <= 0) return;
      e.preventDefault();
      splitDragCleanupRef.current?.();
      const startY = e.clientY;
      const startPct = requestSplitPct;
      setResizingSplit(true);

      const computePct = (clientY: number) =>
        clampRepeaterSplitPct(startPct + ((clientY - startY) / totalHeight) * 100);

      const onMove = (ev: PointerEvent) => {
        setRequestSplitPct(computePct(ev.clientY));
      };
      const cleanup = () => {
        window.removeEventListener('pointermove', onMove);
        window.removeEventListener('pointerup', onUp);
        window.removeEventListener('pointercancel', onUp);
        splitDragCleanupRef.current = null;
      };
      const onUp = (ev: PointerEvent) => {
        const finalPct = computePct(ev.clientY);
        setRequestSplitPct(finalPct);
        setResizingSplit(false);
        persistSplitPct(finalPct);
        cleanup();
      };

      splitDragCleanupRef.current = cleanup;
      window.addEventListener('pointermove', onMove);
      window.addEventListener('pointerup', onUp);
      window.addEventListener('pointercancel', onUp);
    },
    [persistSplitPct, requestSplitPct]
  );

  const resetSplitPct = useCallback(() => {
    setRequestSplitPct(DEFAULT_REPEATER_SPLIT_PCT);
    persistSplitPct(DEFAULT_REPEATER_SPLIT_PCT);
  }, [persistSplitPct]);

  const applyResolvedResponse = useCallback((resolved: HttpRepeaterSendResponse) => {
    setResponse(resolved);
    setErrorRaw(null);
    setRawSide(
      resolved.decompressed && resolved.decoded_raw_response ? 'decoded_response' : 'response'
    );
    const detected = detectResponseFormat(resolved.content_type || '', resolved.body_text || '');
    if (detected === 'json') setBodyRenderMode('tree');
    else if (detected === 'xml' || detected === 'html') setBodyRenderMode('pretty');
    else setBodyRenderMode('source');
  }, []);

  const applyHistoryEntry = useCallback(
    (entry: RepeaterHistoryEntry, showToast = false) => {
      const active = abortRef.current;
      abortRef.current = null;
      active?.abort();
      cancelHistoryHydration();
      setSending(false);
      setUrlError('');
      setActiveHistoryId(entry.id);
      setTimeoutDraft(String(entry.draft.timeoutMs));
      setDraft({
        ...entry.draft,
        queryParams: entry.draft.queryParams.map((p) => ({ ...p, id: p.id || nextRowId('qp') })),
        headers: entry.draft.headers.map((h) => ({ ...h, id: h.id || nextRowId('hdr') })),
        urlencoded: entry.draft.urlencoded.map((u) => ({ ...u, id: u.id || nextRowId('form') })),
        formData: entry.draft.formData.map((f) => ({ ...f, id: f.id || nextRowId('fd') })),
        auth: { ...entry.draft.auth },
      });
      const cached = historyResponsesRef.current.get(entry.id) ?? entry.response;
      if (cached) {
        historyResponsesRef.current.set(entry.id, cached);
        applyResolvedResponse(cached);
        if (showToast) {
          pushToast(t('repeater.history_restored'), 'info');
        }
      } else if (entry.hasResponse) {
        setResponse(null);
        setErrorRaw(null);
        hydrateHistory(
          (signal) => api.listSiteHttpRepeaterHistory(site.id, { entryId: entry.id }, signal),
          {
            onSuccess: (res) => {
              const fetchedResp = res.entries?.[0]?.response;
              if (fetchedResp) {
                historyResponsesRef.current.set(entry.id, fetchedResp);
                applyResolvedResponse(fetchedResp);
              } else if (entry.errorCode || entry.errorMessage) {
                setResponse(null);
                setErrorRaw({
                  code: entry.errorCode || 'http_repeater_failed',
                  message: entry.errorMessage || entry.errorCode || 'Request failed',
                });
              }
              if (showToast) {
                pushToast(t('repeater.history_restored'), 'info');
              }
            },
            onError: (err) => {
              setErrorRaw(err);
            },
          }
        );
      } else if (entry.errorCode || entry.errorMessage) {
        setResponse(null);
        setErrorRaw({
          code: entry.errorCode || 'http_repeater_failed',
          message: entry.errorMessage || entry.errorCode || 'Request failed',
        });
        if (showToast) {
          pushToast(t('repeater.history_restored'), 'info');
        }
      } else {
        setResponse(null);
        setErrorRaw(null);
        if (showToast) {
          pushToast(t('repeater.history_restored'), 'info');
        }
      }
    },
    [applyResolvedResponse, cancelHistoryHydration, hydrateHistory, site.id, t]
  );

  useEffect(() => {
    const ctrl = new AbortController();
    const switchedSite = loadedHistorySiteIdRef.current !== site.id;
    loadedHistorySiteIdRef.current = site.id;
    setHistoryLoaded(false);
    if (switchedSite) {
      cancelHistoryHydration();
      historyResponsesRef.current.clear();
      historyRef.current = [];
      setHistory([]);
      setActiveHistoryId('');
    }
    void (async () => {
      try {
        const res = await api.listSiteHttpRepeaterHistory(
          site.id,
          {
            limit: 50,
            includeResponse: offlineCachedMode ? 'latest' : 'none',
          },
          ctrl.signal
        );
        if (ctrl.signal.aborted) return;
        const entries = (res.entries || []).map(recordToHistoryEntry);
        for (const item of entries) {
          if (item.response) {
            historyResponsesRef.current.set(item.id, item.response);
          }
        }
        const currentEntries = historyRef.current;
        const merged = [
          ...currentEntries,
          ...entries.filter((item) => !currentEntries.some((existing) => existing.id === item.id)),
        ].slice(0, 50);
        historyRef.current = merged;
        historyLoadFailedRef.current = false;
        setHistory(merged);
        setHistoryLoadFailed(false);
        setHistoryLoaded(true);
        if (offlineCachedMode && merged.length > 0 && !activeHistoryIdRef.current) {
          applyHistoryEntry(merged[0], false);
        }
      } catch {
        if (ctrl.signal.aborted) return;
        const preserved = historyRef.current;
        const loadFailed = preserved.length === 0;
        historyRef.current = preserved;
        historyLoadFailedRef.current = loadFailed;
        setHistory(preserved);
        setHistoryLoadFailed(loadFailed);
        setHistoryLoaded(true);
      }
    })();
    return () => {
      ctrl.abort();
    };
  }, [applyHistoryEntry, cancelHistoryHydration, historyReloadNonce, offlineCachedMode, site.id]);

  useEffect(() => {
    if (reqTab !== 'raw') return;
    if (!draft.url.trim()) {
      setServerRawRequest(null);
      return;
    }
    const ctrl = new AbortController();
    const timer = window.setTimeout(() => {
      void api
        .previewSiteHttpRequest(site.id, buildRepeaterSendPayload(draft), ctrl.signal)
        .then((res) => {
          if (!ctrl.signal.aborted) {
            setServerRawRequest(res.raw_request);
          }
        })
        .catch(() => {
          if (!ctrl.signal.aborted) {
            setServerRawRequest(null);
          }
        });
    }, 120);
    return () => {
      window.clearTimeout(timer);
      ctrl.abort();
    };
  }, [draft, reqTab, site.id]);

  useEffect(() => {
    return () => {
      abortRef.current?.abort();
    };
  }, []);

  const error: AppError | null = useMemo(
    () => (errorRaw ? classifyError(errorRaw, locale) : null),
    [errorRaw, locale]
  );

  const jsonBodyStatus = useMemo(() => {
    if (draft.bodyType !== 'json' || !draft.bodyText.trim()) return 'empty';
    try {
      JSON.parse(draft.bodyText);
      return 'valid';
    } catch {
      return 'invalid';
    }
  }, [draft.bodyText, draft.bodyType]);

  const fallbackRawRequest = useMemo(() => buildClientRawRequestPreview(draft), [draft]);
  const liveRawRequest = serverRawRequest ?? fallbackRawRequest;

  const responseFormat = useMemo(() => {
    if (!response || response.is_binary) return 'text';
    return detectResponseFormat(response.content_type || '', response.body_text || '');
  }, [response]);

  const parsedResponseJson = useMemo(() => {
    if (!response || response.is_binary || responseFormat !== 'json')
      return { ok: false, data: null };
    try {
      return { ok: true, data: JSON.parse(response.body_text) as unknown };
    } catch {
      return { ok: false, data: null };
    }
  }, [response, responseFormat]);

  const filteredHistory = useMemo(() => {
    const q = historySearch.trim().toLowerCase();
    if (!q) return history;
    return history.filter((item) => {
      const codeStr = item.statusCode ? String(item.statusCode) : '';
      return (
        item.url.toLowerCase().includes(q) ||
        item.method.toLowerCase().includes(q) ||
        codeStr.includes(q) ||
        (item.draft.bodyText && item.draft.bodyText.toLowerCase().includes(q))
      );
    });
  }, [history, historySearch]);

  const enabledParamCount = draft.queryParams.filter((p) => p.enabled && p.key.trim()).length;
  const enabledHeaderCount = draft.headers.filter((h) => h.enabled && h.key.trim()).length;

  const handleUrlChange = (nextUrl: string) => {
    setUrlError('');
    setDraft((prev) => ({
      ...prev,
      url: nextUrl,
      queryParams: mergeUrlEditIntoQueryParams(nextUrl, prev.queryParams),
    }));
  };

  const updateQueryParams = (updater: (rows: HttpRepeaterKeyValue[]) => HttpRepeaterKeyValue[]) => {
    setDraft((prev) => {
      const nextParams = updater(prev.queryParams);
      return {
        ...prev,
        queryParams: nextParams,
        url: applyQueryParamsToUrl(prev.url, nextParams),
      };
    });
  };

  const updateHeaders = (updater: (rows: HttpRepeaterKeyValue[]) => HttpRepeaterKeyValue[]) => {
    setDraft((prev) => ({ ...prev, headers: updater(prev.headers) }));
  };

  const updateUrlEncoded = (updater: (rows: HttpRepeaterKeyValue[]) => HttpRepeaterKeyValue[]) => {
    setDraft((prev) => ({ ...prev, urlencoded: updater(prev.urlencoded) }));
  };

  const updateFormData = (
    updater: (rows: HttpRepeaterFormDataItem[]) => HttpRepeaterFormDataItem[]
  ) => {
    setDraft((prev) => ({ ...prev, formData: updater(prev.formData) }));
  };

  const handleFormatRequestBody = () => {
    if (draft.bodyType === 'json') {
      try {
        const pretty = JSON.stringify(JSON.parse(draft.bodyText), null, 2);
        setDraft((prev) => ({ ...prev, bodyText: pretty }));
      } catch {
        pushToast(t('repeater.json_invalid'), 'error');
      }
    } else if (draft.bodyType === 'xml') {
      setDraft((prev) => ({ ...prev, bodyText: formatXmlOrHtml(prev.bodyText) }));
    }
  };

  const handleFilePick = async (rowId: string, file: File | undefined) => {
    if (!file) return;
    if (file.size > 6 * 1024 * 1024) {
      pushToast(t('repeater.file_too_large'), 'error');
      return;
    }
    try {
      const b64 = await readFileAsBase64(file);
      updateFormData((rows) =>
        rows.map((r) =>
          r.id === rowId
            ? {
                ...r,
                file_name: file.name,
                content_type: file.type || 'application/octet-stream',
                content_base64: b64,
                file_size: file.size,
              }
            : r
        )
      );
    } catch {
      pushToast(t('repeater.file_read_failed'), 'error');
    }
  };

  const handleImportDraft = (imported: RepeaterDraft) => {
    setUrlError('');
    setDraft(imported);
    setTimeoutDraft(String(imported.timeoutMs));
    setErrorRaw(null);
    if (imported.bodyType !== 'none') {
      setReqTab('body');
    } else if (imported.queryParams.length > 0) {
      setReqTab('params');
    }
    pushToast(t('repeater.import_success'), 'success');
  };

  const handleNewRequest = useCallback(() => {
    const active = abortRef.current;
    abortRef.current = null;
    active?.abort();
    cancelHistoryHydration();
    setSending(false);
    setUrlError('');
    setActiveHistoryId('');
    setResponse(null);
    setErrorRaw(null);
    setRespSearch('');
    setRespMatchIndex(0);
    setRespMatchCount(0);
    setServerRawRequest(null);
    setDraft((prev) => {
      const fresh = createDefaultDraft();
      setTimeoutDraft(String(prev.timeoutMs));
      return {
        ...fresh,
        timeoutMs: prev.timeoutMs,
        followRedirects: prev.followRedirects,
        insecureTls: prev.insecureTls,
      };
    });
  }, [cancelHistoryHydration]);

  const handleRestoreHistory = (entry: RepeaterHistoryEntry) => {
    applyHistoryEntry(entry, true);
  };

  const handleCopyText = useCallback(
    (text: string) => {
      void copyText(text).then((ok) => {
        pushToast(ok ? t('common.copied') : t('common.copy_failed'), ok ? 'success' : 'error');
      });
    },
    [t]
  );

  const recordHistoryEntry = useCallback(
    async (entry: Omit<RepeaterHistoryEntry, 'id' | 'timestamp' | 'memoryOnly'>) => {
      try {
        const saved = await api.appendSiteHttpRepeaterHistory(site.id, {
          method: entry.method,
          url: entry.url,
          status_code: entry.statusCode,
          status_text: entry.statusText,
          duration_ms: entry.durationMs,
          body_size: entry.bodySize,
          error_code: entry.errorCode,
          error_message: entry.errorMessage,
          draft: entry.draft,
          response: entry.response,
        });
        const mapped = recordToHistoryEntry(saved.entry);
        const cachedResp = mapped.response ?? entry.response;
        if (cachedResp) {
          historyResponsesRef.current.set(mapped.id, cachedResp);
        }
        const next = [mapped, ...historyRef.current.filter((item) => item.id !== mapped.id)].slice(
          0,
          50
        );
        historyRef.current = next;
        setHistory(next);
        setActiveHistoryId(mapped.id);
        if (historyLoadFailedRef.current) {
          historyLoadFailedRef.current = false;
          setHistoryLoadFailed(false);
        }
      } catch {
        const memEntry = createMemoryRepeaterHistoryEntry(entry);
        const next = [memEntry, ...historyRef.current].slice(0, 50);
        historyRef.current = next;
        setHistory(next);
        pushToast(t('repeater.history_save_failed_storage'), 'error');
      }
    },
    [site.id, t]
  );

  const handleSend = useCallback(async () => {
    if (offlineCachedMode) return;
    const trimmedUrl = draft.url.trim();
    if (!trimmedUrl) {
      setUrlError(t('repeater.url_required'));
      return;
    }
    let parsedUrl: URL;
    try {
      parsedUrl = new URL(trimmedUrl);
    } catch {
      setUrlError(t('repeater.url_invalid'));
      return;
    }
    if (
      (parsedUrl.protocol !== 'http:' && parsedUrl.protocol !== 'https:') ||
      !parsedUrl.hostname
    ) {
      setUrlError(t('repeater.url_invalid_scheme_host'));
      return;
    }
    setUrlError('');

    const resolvedTimeout = commitTimeoutDraft(timeoutDraft);
    const effectiveDraft: RepeaterDraft = {
      ...draft,
      timeoutMs: resolvedTimeout,
    };

    abortRef.current?.abort();
    cancelHistoryHydration();
    const ctrl = new AbortController();
    abortRef.current = ctrl;
    setSending(true);
    setResponse(null);
    setErrorRaw(null);

    try {
      const res = await api.sendSiteHttpRequest(
        site.id,
        buildRepeaterSendPayload(effectiveDraft),
        ctrl.signal
      );

      if (abortRef.current !== ctrl || ctrl.signal.aborted) return;

      setResponse(res);
      setErrorRaw(null);
      setRawSide(res.decompressed && res.decoded_raw_response ? 'decoded_response' : 'response');
      const detected = detectResponseFormat(res.content_type || '', res.body_text || '');
      if (detected === 'json') setBodyRenderMode('tree');
      else if (detected === 'xml' || detected === 'html') setBodyRenderMode('pretty');
      else setBodyRenderMode('source');

      void recordHistoryEntry({
        method: effectiveDraft.method,
        url: res.url || trimmedUrl,
        statusCode: res.status_code,
        statusText: res.status_text,
        durationMs: res.duration_ms,
        bodySize: res.body_size,
        draft: effectiveDraft,
        response: res,
      });
    } catch (err) {
      if (abortRef.current !== ctrl || ctrl.signal.aborted) return;
      setResponse(null);
      setErrorRaw(err);
      const classified = classifyError(err, locale);
      const isClientValidationError =
        (err instanceof ApiError &&
          err.status === 400 &&
          CLIENT_VALIDATION_ERROR_CODES.has(err.code)) ||
        CLIENT_VALIDATION_ERROR_CODES.has(classified.code);
      if (!isClientValidationError) {
        void recordHistoryEntry({
          method: effectiveDraft.method,
          url: trimmedUrl,
          errorCode: classified.code,
          errorMessage: err instanceof Error ? err.message : String(err),
          draft: effectiveDraft,
        });
      }
    } finally {
      if (abortRef.current === ctrl) {
        abortRef.current = null;
        setSending(false);
      }
    }
  }, [
    cancelHistoryHydration,
    commitTimeoutDraft,
    draft,
    locale,
    offlineCachedMode,
    recordHistoryEntry,
    site.id,
    t,
    timeoutDraft,
  ]);

  const handleCancel = () => {
    const active = abortRef.current;
    abortRef.current = null;
    active?.abort();
    setSending(false);
  };

  if (site.archived_at && !offlineCachedMode) {
    return (
      <EmptyState
        size="page"
        picture={<DiagnosticsWireframe accent={false} locked />}
        title={t('empty.locked_archived', { tool: t('nav.http_repeater') })}
        description={t('empty.locked_archived_desc')}
        actions={buildEmptyActions(
          onOpenSettings && {
            label: t('empty.open_site_settings'),
            onClick: onOpenSettings,
            variant: 'primary',
          },
          onBackToDiagnostics && {
            label: t('empty.back_to_diagnostics'),
            onClick: onBackToDiagnostics,
            variant: 'ghost',
          }
        )}
      />
    );
  }

  if (offlineCachedMode && historyLoaded && history.length === 0) {
    return (
      <EmptyState
        size="page"
        data-testid="http-repeater-cached-empty"
        icon={{ name: 'offline', tone: 'accent' }}
        title={t('repeater.cached_empty_title')}
        description={t('repeater.cached_empty_desc')}
        actions={buildEmptyActions(
          onReconnect && {
            label: t('ws.reconnect'),
            onClick: onReconnect,
            variant: 'secondary',
            icon: RefreshIcon,
            busy: reconnecting,
          },
          onBackToDiagnostics && {
            label: t('empty.back_to_diagnostics'),
            onClick: onBackToDiagnostics,
            variant: 'ghost',
          }
        )}
      />
    );
  }

  return (
    <div
      className="flex min-h-0 flex-1 flex-col gap-3 overflow-hidden"
      data-testid="http-repeater-view"
      onKeyDown={(e) => {
        if ((e.metaKey || e.ctrlKey) && e.key === 'Enter' && !sending && !offlineCachedMode) {
          e.preventDefault();
          void handleSend();
        }
      }}
    >
      <datalist id="repeater-common-headers">
        {COMMON_HTTP_HEADERS.map((h) => (
          <option key={h} value={h} />
        ))}
      </datalist>
      <datalist id="repeater-common-content-types">
        {COMMON_CONTENT_TYPES.map((ct) => (
          <option key={ct} value={ct} />
        ))}
      </datalist>

      <ToolPageHeader
        icon={Globe02Icon}
        title={t('repeater.title')}
        subtitle={t('repeater.subtitle')}
        badges={
          <>
            <Badge variant="outline" className="font-mono text-2xs">
              net.http_repeater
            </Badge>
            {offlineCachedMode && (
              <Badge
                variant="outline"
                className="border-status-warn-border bg-status-warn-subtle text-2xs text-status-warn-fg"
                data-testid="http-repeater-cached-badge"
              >
                {t('repeater.cached_readonly_badge')}
              </Badge>
            )}
          </>
        }
        actions={
          <>
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={offlineCachedMode}
              onClick={handleNewRequest}
              data-testid="http-repeater-new-btn"
            >
              <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2} />
              {t('http_repeater.new_request')}
            </Button>
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={offlineCachedMode}
              onClick={() => setImportOpen(true)}
              data-testid="http-repeater-import-btn"
            >
              <HugeiconsIcon icon={Download01Icon} strokeWidth={2} />
              {t('repeater.import_btn')}
            </Button>
            <Button
              type="button"
              variant={historyOpen ? 'secondary' : 'outline'}
              size="sm"
              onClick={toggleHistoryOpen}
              data-testid="http-repeater-history-toggle-btn"
            >
              <HugeiconsIcon icon={Activity01Icon} strokeWidth={2} />
              {t('repeater.history_btn')}
              {history.length > 0 && (
                <Badge variant="outline" className="ms-1 font-mono text-3xs">
                  {history.length}
                </Badge>
              )}
            </Button>
          </>
        }
      />

      {/* Main layout: optional left history + right editor/response */}
      <div
        className={cn(
          'grid min-h-0 flex-1 gap-3 overflow-hidden',
          historyOpen
            ? 'grid-rows-[minmax(140px,30%)_minmax(0,1fr)] lg:grid-cols-[240px_minmax(0,1fr)] lg:grid-rows-1 xl:grid-cols-[280px_minmax(0,1fr)]'
            : 'grid-cols-1'
        )}
      >
        {historyOpen && (
          <div
            className="flex min-h-0 flex-col overflow-hidden rounded-lg border border-border bg-card"
            data-testid="http-repeater-history-panel"
          >
            <div className="flex shrink-0 items-center justify-between gap-2 border-b border-border/70 px-3 py-2">
              <span className="text-xs font-semibold text-foreground">
                {t('repeater.history_title')}
              </span>
            </div>

            {historyLoadFailed && (
              <Alert
                role="alert"
                className="m-2 shrink-0 border-status-warn-border bg-status-warn-subtle px-3 py-2"
                data-testid="http-repeater-history-load-failed-banner"
              >
                <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="text-status-warn-fg" />
                <AlertDescription className="text-2xs leading-snug">
                  <div>{t('repeater.history_load_failed_storage')}</div>
                  <div className="mt-2 flex flex-wrap items-center justify-end gap-2">
                    <Button
                      type="button"
                      variant="ghost"
                      size="xs"
                      onClick={() => {
                        historyLoadFailedRef.current = false;
                        setHistoryLoadFailed(false);
                      }}
                      data-testid="http-repeater-history-load-failed-dismiss"
                    >
                      {t('common.dismiss')}
                    </Button>
                    <Button
                      type="button"
                      variant="outline"
                      size="xs"
                      disabled={!historyLoaded}
                      aria-busy={!historyLoaded || undefined}
                      onClick={() => setHistoryReloadNonce((n) => n + 1)}
                      data-testid="http-repeater-history-load-failed-retry"
                    >
                      <HugeiconsIcon
                        icon={RefreshIcon}
                        strokeWidth={2}
                        data-icon="inline-start"
                        className={!historyLoaded ? 'animate-spin' : undefined}
                      />
                      <span>{t('common.retry')}</span>
                    </Button>
                  </div>
                </AlertDescription>
              </Alert>
            )}

            {history.some((item) => item.memoryOnly) && (
              <div
                className="flex shrink-0 flex-wrap items-center gap-2 px-3 py-2 text-2xs text-muted-foreground"
                data-testid="http-repeater-history-persistence-summary"
              >
                <span>
                  {t('repeater.history_summary_persisted', {
                    count: history.filter((item) => !item.memoryOnly).length,
                  })}
                </span>
                <span className="text-status-warn-fg">
                  {t('repeater.history_summary_memory', {
                    count: history.filter((item) => item.memoryOnly).length,
                  })}
                </span>
              </div>
            )}

            <div className="relative shrink-0 border-b border-border/50 bg-muted/20 p-2">
              <HugeiconsIcon
                icon={Search01Icon}
                strokeWidth={2}
                className="size-4 pointer-events-none absolute top-1/2 start-4 -translate-y-1/2 text-muted-foreground"
              />
              <Input
                size="sm"
                value={historySearch}
                onChange={(e) => setHistorySearch(e.target.value)}
                aria-label={t('repeater.history_search_placeholder')}
                placeholder={t('repeater.history_search_placeholder')}
                className={cn('ps-8 text-xs', historySearch && 'pe-8')}
                data-testid="http-repeater-history-search"
              />
              {historySearch && (
                <button
                  type="button"
                  aria-label={t('common.clear')}
                  data-testid="http-repeater-history-search-clear-btn"
                  onClick={() => setHistorySearch('')}
                  className="absolute top-1/2 end-3 inline-flex size-5 -translate-y-1/2 cursor-pointer items-center justify-center rounded-sm text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
                >
                  <HugeiconsIcon icon={Cancel01Icon} size={12} strokeWidth={2} />
                </button>
              )}
            </div>

            <ScrollArea
              className="min-h-0 flex-1"
              viewportClassName="pe-4"
              viewportProps={{ 'data-testid': 'http-repeater-history-scroll' }}
            >
              {!historyLoaded && history.length === 0 ? (
                showHistoryListSkeleton ? (
                  <div
                    className="flex flex-col gap-2 py-2"
                    data-testid="http-repeater-history-skeleton"
                  >
                    <Skeleton className="h-12 w-full rounded-md" />
                    <Skeleton className="h-12 w-full rounded-md" />
                    <Skeleton className="h-12 w-full rounded-md" />
                    <Skeleton className="h-12 w-full rounded-md" />
                  </div>
                ) : null
              ) : filteredHistory.length === 0 ? (
                <div className="py-6 text-center text-xs text-muted-foreground">
                  {history.length === 0
                    ? t('repeater.history_empty')
                    : t('repeater.history_no_match')}
                </div>
              ) : (
                <HairlineList>
                  {filteredHistory.map((item) => (
                    <HairlineListItem
                      key={item.id}
                      selected={activeHistoryId === item.id}
                      className="group flex items-start gap-2 px-2 py-3 text-start transition-colors hover:bg-muted/40"
                      data-testid="http-repeater-history-item"
                    >
                      <button
                        type="button"
                        className="flex min-w-0 flex-1 flex-col gap-1 text-start"
                        onClick={() => handleRestoreHistory(item)}
                      >
                        <div className="flex items-center gap-1">
                          <Badge
                            variant="outline"
                            className={cn(
                              'px-1 py-0 font-mono text-3xs',
                              methodBadgeClass(item.method)
                            )}
                          >
                            {item.method}
                          </Badge>
                          {item.statusCode ? (
                            <Badge
                              variant="outline"
                              className={cn(
                                'px-1 py-0 font-mono text-3xs',
                                statusBadgeClass(item.statusCode)
                              )}
                            >
                              {item.statusCode}
                            </Badge>
                          ) : (
                            <Badge
                              variant="outline"
                              className="border-status-danger-border bg-status-danger-subtle px-1 py-0 font-mono text-3xs text-status-danger-fg"
                            >
                              ERR
                            </Badge>
                          )}
                          {item.durationMs !== undefined && (
                            <span className="ms-auto font-mono text-3xs text-muted-foreground">
                              {item.durationMs}ms
                            </span>
                          )}
                        </div>
                        <span
                          className="truncate font-mono text-2xs text-foreground"
                          title={item.url}
                        >
                          {item.url}
                        </span>
                        <div className="flex flex-wrap items-center gap-2">
                          <span
                            className="text-3xs text-muted-foreground"
                            title={formatLocalDateTime(item.timestamp)}
                          >
                            {formatRelativeTime(item.timestamp, locale)}
                          </span>
                          {item.memoryOnly && (
                            <Badge
                              variant="outline"
                              className="border-status-warn-border bg-status-warn-subtle px-1 py-0 text-3xs text-status-warn-fg"
                              data-testid="http-repeater-history-memory-badge"
                            >
                              {t('repeater.history_memory_badge')}
                            </Badge>
                          )}
                        </div>
                      </button>
                    </HairlineListItem>
                  ))}
                </HairlineList>
              )}
            </ScrollArea>
          </div>
        )}

        {/* Right workspace: Request Builder + Response Viewer */}
        <div
          ref={rightWorkspaceRef}
          className={cn(
            'flex min-h-0 min-w-0 flex-col overflow-hidden',
            resizingSplit && 'select-none'
          )}
        >
          {/* Request card */}
          <div
            className="flex min-h-0 flex-col gap-2 overflow-hidden rounded-2xl border border-border bg-card p-3"
            style={{ flex: `${requestSplitPct} 1 0%` }}
            data-testid="http-repeater-request-panel"
          >
            {/* Method + URL + Send bar */}
            <div className="flex shrink-0 flex-wrap items-center gap-2">
              <NativeSelect
                size="sm"
                aria-label={t('repeater.method_label')}
                value={draft.method}
                onChange={(e) =>
                  setDraft((prev) => ({ ...prev, method: e.target.value as HttpRepeaterMethod }))
                }
                className="w-28 shrink-0 font-mono font-semibold"
                data-testid="http-repeater-method-select"
              >
                {HTTP_REPEATER_METHODS.map((m) => (
                  <NativeSelectOption key={m} value={m}>
                    {m}
                  </NativeSelectOption>
                ))}
              </NativeSelect>

              <Input
                size="sm"
                value={draft.url}
                onChange={(e) => handleUrlChange(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' && !sending) {
                    e.preventDefault();
                    void handleSend();
                  }
                }}
                aria-label={t('repeater.url_label')}
                aria-invalid={Boolean(urlError) || undefined}
                aria-describedby={urlError ? 'http-repeater-url-error' : undefined}
                placeholder={t('repeater.url_placeholder')}
                className={cn(
                  'min-w-[200px] flex-1 font-mono text-xs',
                  urlError && 'border-destructive focus-visible:ring-destructive/40'
                )}
                data-testid="http-repeater-url-input"
              />

              {sending ? (
                <Button
                  type="button"
                  variant="destructive"
                  size="sm"
                  onClick={handleCancel}
                  data-testid="http-repeater-cancel-btn"
                >
                  <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} />
                  {t('common.cancel')}
                </Button>
              ) : (
                <Button
                  type="button"
                  size="sm"
                  disabled={offlineCachedMode}
                  onClick={() => void handleSend()}
                  data-testid="http-repeater-send-btn"
                >
                  <HugeiconsIcon icon={PlayIcon} strokeWidth={2} />
                  {t('repeater.send_btn')}
                </Button>
              )}
            </div>

            {urlError && (
              <p
                id="http-repeater-url-error"
                role="alert"
                data-testid="http-repeater-url-error"
                className="shrink-0 text-2xs text-destructive"
              >
                {urlError}
              </p>
            )}

            {/* Request options strip */}
            <div className="flex shrink-0 flex-wrap items-center gap-4 text-xs text-muted-foreground">
              <div className="flex items-center gap-2">
                <label htmlFor="repeater-timeout-ms" className="shrink-0">
                  {t('repeater.timeout_label')}
                </label>
                <Input
                  id="repeater-timeout-ms"
                  size="sm"
                  type="number"
                  min={500}
                  max={25000}
                  step={500}
                  value={timeoutDraft}
                  onChange={(e) => setTimeoutDraft(e.target.value)}
                  onBlur={() => commitTimeoutDraft(timeoutDraft)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') {
                      commitTimeoutDraft(timeoutDraft);
                    }
                  }}
                  className="w-24 font-mono text-xs"
                />
              </div>

              <label className="inline-flex cursor-pointer items-center gap-2">
                <Checkbox
                  checked={draft.followRedirects}
                  onCheckedChange={(checked) => {
                    setDraft((prev) => ({ ...prev, followRedirects: checked }));
                    queuePreferencesPatch({ follow_redirects: checked }, true);
                  }}
                  data-testid="http-repeater-follow-redirects"
                />
                <span>{t('repeater.follow_redirects')}</span>
              </label>

              <label className="inline-flex cursor-pointer items-center gap-2">
                <Checkbox
                  checked={draft.insecureTls}
                  onCheckedChange={(checked) => {
                    setDraft((prev) => ({ ...prev, insecureTls: checked }));
                    queuePreferencesPatch({ insecure_tls: checked }, true);
                  }}
                  data-testid="http-repeater-insecure-tls"
                />
                <span>{t('repeater.insecure_tls')}</span>
              </label>
            </div>

            {/* Request tabs */}
            <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-border/70 pb-2">
              <SegmentedControl value={reqTab} onValueChange={(v) => setReqTab(v)} size="sm">
                <SegmentedControlItem value="params" data-testid="http-repeater-tab-params">
                  {t('repeater.tab_params')}
                  {enabledParamCount > 0 && (
                    <Badge variant="secondary" className="ml-1 px-1 py-0 font-mono text-3xs">
                      {enabledParamCount}
                    </Badge>
                  )}
                </SegmentedControlItem>
                <SegmentedControlItem value="headers" data-testid="http-repeater-tab-headers">
                  {t('repeater.tab_headers')}
                  {enabledHeaderCount > 0 && (
                    <Badge variant="secondary" className="ml-1 px-1 py-0 font-mono text-3xs">
                      {enabledHeaderCount}
                    </Badge>
                  )}
                </SegmentedControlItem>
                <SegmentedControlItem value="body" data-testid="http-repeater-tab-body">
                  {t('repeater.tab_body')}
                  {draft.bodyType !== 'none' && (
                    <Badge variant="secondary" className="ml-1 px-1 py-0 font-mono text-3xs">
                      {draft.bodyType}
                    </Badge>
                  )}
                </SegmentedControlItem>
                <SegmentedControlItem value="auth" data-testid="http-repeater-tab-auth">
                  {t('repeater.tab_auth')}
                  {draft.auth.type !== 'none' && (
                    <Badge variant="secondary" className="ml-1 px-1 py-0 font-mono text-3xs">
                      {draft.auth.type}
                    </Badge>
                  )}
                </SegmentedControlItem>
                <SegmentedControlItem value="raw" data-testid="http-repeater-tab-req-raw">
                  {t('repeater.tab_raw')}
                </SegmentedControlItem>
              </SegmentedControl>
            </div>

            {/* Tab: Query Params */}
            {reqTab === 'params' && (
              <div
                className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden"
                data-testid="http-repeater-params-panel"
              >
                <ScrollArea
                  orientation="both"
                  className="min-h-0 flex-1 rounded-md border border-border/70"
                  viewportClassName="pr-4 pb-4"
                >
                  <Table containerClassName="overflow-visible" className="table-fixed">
                    <TableHeader className="sticky top-0 z-10 bg-muted/95 backdrop-blur-xs">
                      <TableRow className="hover:bg-transparent">
                        <TableHead className="h-8 w-10 px-2 text-center [&:has([role=checkbox])]:pr-2">
                          <Checkbox
                            aria-label={t('repeater.toggle_all_rows')}
                            disabled={draft.queryParams.length === 0}
                            checked={
                              draft.queryParams.length > 0 &&
                              draft.queryParams.every((r) => r.enabled)
                            }
                            onCheckedChange={(checked) =>
                              updateQueryParams((rows) =>
                                rows.map((r) => ({ ...r, enabled: checked }))
                              )
                            }
                          />
                        </TableHead>
                        <TableHead className="h-8 w-[38%] text-2xs font-medium text-muted-foreground">
                          {t('repeater.col_key')}
                        </TableHead>
                        <TableHead className="h-8 text-2xs font-medium text-muted-foreground">
                          {t('repeater.col_value')}
                        </TableHead>
                        <TableHead className="h-8 w-10 px-2" />
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {draft.queryParams.length === 0 ? (
                        <TableRow className="hover:bg-transparent">
                          <TableCell
                            colSpan={4}
                            className="py-4 text-center text-xs whitespace-normal text-muted-foreground"
                          >
                            {t('repeater.params_empty')}
                          </TableCell>
                        </TableRow>
                      ) : (
                        draft.queryParams.map((row, idx) => (
                          <TableRow key={row.id || idx}>
                            <TableCell className="text-center [&:has([role=checkbox])]:pr-2">
                              <Checkbox
                                aria-label={t('repeater.toggle_row')}
                                checked={row.enabled}
                                onCheckedChange={(checked) =>
                                  updateQueryParams((rows) =>
                                    rows.map((r, i) => (i === idx ? { ...r, enabled: checked } : r))
                                  )
                                }
                                data-testid={`http-repeater-param-toggle-${idx}`}
                              />
                            </TableCell>
                            <TableCell>
                              <Input
                                size="sm"
                                value={row.key}
                                onChange={(e) =>
                                  updateQueryParams((rows) =>
                                    rows.map((r, i) =>
                                      i === idx ? { ...r, key: e.target.value } : r
                                    )
                                  )
                                }
                                aria-label={t('repeater.col_key')}
                                placeholder={t('repeater.param_key_placeholder')}
                                className="font-mono text-xs"
                                data-testid={`http-repeater-param-key-${idx}`}
                              />
                            </TableCell>
                            <TableCell>
                              <Input
                                size="sm"
                                value={row.value}
                                onChange={(e) =>
                                  updateQueryParams((rows) =>
                                    rows.map((r, i) =>
                                      i === idx ? { ...r, value: e.target.value } : r
                                    )
                                  )
                                }
                                aria-label={t('repeater.col_value')}
                                placeholder={t('repeater.param_value_placeholder')}
                                className="font-mono text-xs"
                                data-testid={`http-repeater-param-val-${idx}`}
                              />
                            </TableCell>
                            <TableCell className="text-center">
                              <Button
                                type="button"
                                variant="ghost"
                                size="icon-xs"
                                onClick={() =>
                                  updateQueryParams((rows) => rows.filter((_, i) => i !== idx))
                                }
                                aria-label={t('common.delete')}
                              >
                                <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
                              </Button>
                            </TableCell>
                          </TableRow>
                        ))
                      )}
                    </TableBody>
                  </Table>
                </ScrollArea>
                <div className="shrink-0">
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() =>
                      updateQueryParams((rows) => [
                        ...rows,
                        { id: nextRowId('qp'), key: '', value: '', enabled: true },
                      ])
                    }
                    data-testid="http-repeater-add-param-btn"
                  >
                    <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2} />
                    {t('repeater.add_param')}
                  </Button>
                </div>
              </div>
            )}

            {/* Tab: Headers */}
            {reqTab === 'headers' && (
              <div
                className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden"
                data-testid="http-repeater-headers-panel"
              >
                <ScrollArea
                  orientation="both"
                  className="min-h-0 flex-1 rounded-md border border-border/70"
                  viewportClassName="pr-4 pb-4"
                >
                  <Table containerClassName="overflow-visible" className="table-fixed">
                    <TableHeader className="sticky top-0 z-10 bg-muted/95 backdrop-blur-xs">
                      <TableRow className="hover:bg-transparent">
                        <TableHead className="h-8 w-10 px-2 text-center [&:has([role=checkbox])]:pr-2">
                          <Checkbox
                            aria-label={t('repeater.toggle_all_rows')}
                            disabled={draft.headers.length === 0}
                            checked={
                              draft.headers.length > 0 && draft.headers.every((r) => r.enabled)
                            }
                            onCheckedChange={(checked) =>
                              updateHeaders((rows) => rows.map((r) => ({ ...r, enabled: checked })))
                            }
                          />
                        </TableHead>
                        <TableHead className="h-8 w-[38%] text-2xs font-medium text-muted-foreground">
                          {t('repeater.col_header_name')}
                        </TableHead>
                        <TableHead className="h-8 text-2xs font-medium text-muted-foreground">
                          {t('repeater.col_header_value')}
                        </TableHead>
                        <TableHead className="h-8 w-10 px-2" />
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {draft.headers.length === 0 ? (
                        <TableRow className="hover:bg-transparent">
                          <TableCell
                            colSpan={4}
                            className="py-4 text-center text-xs whitespace-normal text-muted-foreground"
                          >
                            {t('repeater.headers_empty')}
                          </TableCell>
                        </TableRow>
                      ) : (
                        draft.headers.map((row, idx) => (
                          <TableRow key={row.id || idx}>
                            <TableCell className="text-center [&:has([role=checkbox])]:pr-2">
                              <Checkbox
                                aria-label={t('repeater.toggle_row')}
                                checked={row.enabled}
                                onCheckedChange={(checked) =>
                                  updateHeaders((rows) =>
                                    rows.map((r, i) => (i === idx ? { ...r, enabled: checked } : r))
                                  )
                                }
                              />
                            </TableCell>
                            <TableCell>
                              <Input
                                size="sm"
                                list="repeater-common-headers"
                                value={row.key}
                                onChange={(e) =>
                                  updateHeaders((rows) =>
                                    rows.map((r, i) =>
                                      i === idx ? { ...r, key: e.target.value } : r
                                    )
                                  )
                                }
                                aria-label={t('repeater.header_name_placeholder')}
                                placeholder={t('repeater.header_name_placeholder')}
                                className="font-mono text-xs"
                                data-testid={`http-repeater-header-key-${idx}`}
                              />
                            </TableCell>
                            <TableCell>
                              <Input
                                size="sm"
                                list={
                                  row.key.trim().toLowerCase() === 'content-type'
                                    ? 'repeater-common-content-types'
                                    : undefined
                                }
                                value={row.value}
                                onChange={(e) =>
                                  updateHeaders((rows) =>
                                    rows.map((r, i) =>
                                      i === idx ? { ...r, value: e.target.value } : r
                                    )
                                  )
                                }
                                aria-label={t('repeater.header_value_placeholder')}
                                placeholder={t('repeater.header_value_placeholder')}
                                className="font-mono text-xs"
                                data-testid={`http-repeater-header-val-${idx}`}
                              />
                            </TableCell>
                            <TableCell className="text-center">
                              <Button
                                type="button"
                                variant="ghost"
                                size="icon-xs"
                                onClick={() =>
                                  updateHeaders((rows) => rows.filter((_, i) => i !== idx))
                                }
                                aria-label={t('common.delete')}
                              >
                                <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
                              </Button>
                            </TableCell>
                          </TableRow>
                        ))
                      )}
                    </TableBody>
                  </Table>
                </ScrollArea>
                <div className="shrink-0">
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() =>
                      updateHeaders((rows) => [
                        ...rows,
                        { id: nextRowId('hdr'), key: '', value: '', enabled: true },
                      ])
                    }
                    data-testid="http-repeater-add-header-btn"
                  >
                    <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2} />
                    {t('repeater.add_header')}
                  </Button>
                </div>
              </div>
            )}

            {/* Tab: Body */}
            {reqTab === 'body' && (
              <div
                className="flex min-h-0 flex-1 flex-col gap-3 overflow-hidden"
                data-testid="http-repeater-body-panel"
              >
                <div className="flex shrink-0 flex-wrap items-center justify-between gap-2">
                  <SegmentedControl
                    value={draft.bodyType}
                    onValueChange={(v) => setDraft((prev) => ({ ...prev, bodyType: v }))}
                    size="sm"
                  >
                    <SegmentedControlItem value="none">
                      {t('repeater.body_none')}
                    </SegmentedControlItem>
                    <SegmentedControlItem value="json" data-testid="http-repeater-body-json">
                      JSON
                    </SegmentedControlItem>
                    <SegmentedControlItem
                      value="form_data"
                      data-testid="http-repeater-body-form-data"
                    >
                      Form-data
                    </SegmentedControlItem>
                    <SegmentedControlItem
                      value="urlencoded"
                      data-testid="http-repeater-body-urlencoded"
                    >
                      x-www-form-urlencoded
                    </SegmentedControlItem>
                    <SegmentedControlItem value="raw" data-testid="http-repeater-body-raw">
                      {t('repeater.body_raw')}
                    </SegmentedControlItem>
                    <SegmentedControlItem value="xml" data-testid="http-repeater-body-xml">
                      XML
                    </SegmentedControlItem>
                  </SegmentedControl>

                  {(draft.bodyType === 'json' || draft.bodyType === 'xml') && (
                    <div className="flex items-center gap-2">
                      {draft.bodyType === 'json' && jsonBodyStatus === 'invalid' && (
                        <Badge
                          variant="outline"
                          className="border-status-danger-border bg-status-danger-subtle text-2xs text-status-danger-fg"
                        >
                          {t('repeater.json_invalid')}
                        </Badge>
                      )}
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        onClick={handleFormatRequestBody}
                      >
                        {t('repeater.format_body')}
                      </Button>
                    </div>
                  )}
                </div>

                {draft.bodyType === 'none' && (
                  <ScrollArea className="min-h-0 flex-1">
                    <div className="rounded-md border border-dashed border-border/70 p-4 text-center text-xs text-muted-foreground">
                      {t('repeater.body_none_hint')}
                    </div>
                  </ScrollArea>
                )}

                {(draft.bodyType === 'json' ||
                  draft.bodyType === 'raw' ||
                  draft.bodyType === 'xml') && (
                  <Textarea
                    value={draft.bodyText}
                    onChange={(e) => setDraft((prev) => ({ ...prev, bodyText: e.target.value }))}
                    aria-label={t('repeater.body_label')}
                    placeholder={
                      draft.bodyType === 'json'
                        ? t('repeater.body_json_placeholder')
                        : draft.bodyType === 'xml'
                          ? t('repeater.body_xml_placeholder')
                          : t('repeater.body_raw_placeholder')
                    }
                    className="min-h-0 flex-1 resize-none font-mono text-xs"
                    data-testid="http-repeater-body-textarea"
                  />
                )}

                {draft.bodyType === 'urlencoded' && (
                  <div className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden">
                    <ScrollArea
                      orientation="both"
                      className="min-h-0 flex-1 rounded-md border border-border/70"
                      viewportClassName="pr-4 pb-4"
                    >
                      <Table containerClassName="overflow-visible" className="table-fixed">
                        <TableHeader className="sticky top-0 z-10 bg-muted/95 backdrop-blur-xs">
                          <TableRow className="hover:bg-transparent">
                            <TableHead className="h-8 w-10 px-2 text-center [&:has([role=checkbox])]:pr-2">
                              <Checkbox
                                aria-label={t('repeater.toggle_all_rows')}
                                disabled={draft.urlencoded.length === 0}
                                checked={
                                  draft.urlencoded.length > 0 &&
                                  draft.urlencoded.every((r) => r.enabled)
                                }
                                onCheckedChange={(checked) =>
                                  updateUrlEncoded((rows) =>
                                    rows.map((r) => ({ ...r, enabled: checked }))
                                  )
                                }
                              />
                            </TableHead>
                            <TableHead className="h-8 w-[38%] text-2xs font-medium text-muted-foreground">
                              {t('repeater.col_key')}
                            </TableHead>
                            <TableHead className="h-8 text-2xs font-medium text-muted-foreground">
                              {t('repeater.col_value')}
                            </TableHead>
                            <TableHead className="h-8 w-10 px-2" />
                          </TableRow>
                        </TableHeader>
                        <TableBody>
                          {draft.urlencoded.length === 0 ? (
                            <TableRow className="hover:bg-transparent">
                              <TableCell
                                colSpan={4}
                                className="py-4 text-center text-xs whitespace-normal text-muted-foreground"
                              >
                                {t('repeater.fields_empty')}
                              </TableCell>
                            </TableRow>
                          ) : (
                            draft.urlencoded.map((row, idx) => (
                              <TableRow key={row.id || idx}>
                                <TableCell className="text-center [&:has([role=checkbox])]:pr-2">
                                  <Checkbox
                                    aria-label={t('repeater.toggle_row')}
                                    checked={row.enabled}
                                    onCheckedChange={(checked) =>
                                      updateUrlEncoded((rows) =>
                                        rows.map((r, i) =>
                                          i === idx ? { ...r, enabled: checked } : r
                                        )
                                      )
                                    }
                                  />
                                </TableCell>
                                <TableCell>
                                  <Input
                                    size="sm"
                                    value={row.key}
                                    onChange={(e) =>
                                      updateUrlEncoded((rows) =>
                                        rows.map((r, i) =>
                                          i === idx ? { ...r, key: e.target.value } : r
                                        )
                                      )
                                    }
                                    aria-label={t('repeater.col_key')}
                                    placeholder={t('repeater.param_key_placeholder')}
                                    className="font-mono text-xs"
                                  />
                                </TableCell>
                                <TableCell>
                                  <Input
                                    size="sm"
                                    value={row.value}
                                    onChange={(e) =>
                                      updateUrlEncoded((rows) =>
                                        rows.map((r, i) =>
                                          i === idx ? { ...r, value: e.target.value } : r
                                        )
                                      )
                                    }
                                    aria-label={t('repeater.col_value')}
                                    placeholder={t('repeater.param_value_placeholder')}
                                    className="font-mono text-xs"
                                  />
                                </TableCell>
                                <TableCell className="text-center">
                                  <Button
                                    type="button"
                                    variant="ghost"
                                    size="icon-xs"
                                    onClick={() =>
                                      updateUrlEncoded((rows) => rows.filter((_, i) => i !== idx))
                                    }
                                    aria-label={t('common.delete')}
                                  >
                                    <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
                                  </Button>
                                </TableCell>
                              </TableRow>
                            ))
                          )}
                        </TableBody>
                      </Table>
                    </ScrollArea>
                    <div className="shrink-0">
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        onClick={() =>
                          updateUrlEncoded((rows) => [
                            ...rows,
                            { id: nextRowId('form'), key: '', value: '', enabled: true },
                          ])
                        }
                      >
                        <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2} />
                        {t('repeater.add_field')}
                      </Button>
                    </div>
                  </div>
                )}

                {draft.bodyType === 'form_data' && (
                  <div className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden">
                    <ScrollArea
                      orientation="both"
                      className="min-h-0 flex-1 rounded-md border border-border/70"
                      viewportClassName="pr-4 pb-4"
                    >
                      <Table containerClassName="overflow-visible" className="table-fixed">
                        <TableHeader className="sticky top-0 z-10 bg-muted/95 backdrop-blur-xs">
                          <TableRow className="hover:bg-transparent">
                            <TableHead className="h-8 w-10 px-2 text-center [&:has([role=checkbox])]:pr-2">
                              <Checkbox
                                aria-label={t('repeater.toggle_all_rows')}
                                disabled={draft.formData.length === 0}
                                checked={
                                  draft.formData.length > 0 &&
                                  draft.formData.every((r) => r.enabled)
                                }
                                onCheckedChange={(checked) =>
                                  updateFormData((rows) =>
                                    rows.map((r) => ({ ...r, enabled: checked }))
                                  )
                                }
                              />
                            </TableHead>
                            <TableHead className="h-8 w-[28%] text-2xs font-medium text-muted-foreground">
                              {t('repeater.col_key')}
                            </TableHead>
                            <TableHead className="h-8 w-28 text-2xs font-medium text-muted-foreground">
                              {t('repeater.col_type')}
                            </TableHead>
                            <TableHead className="h-8 text-2xs font-medium text-muted-foreground">
                              {t('repeater.col_value')}
                            </TableHead>
                            <TableHead className="h-8 w-10 px-2" />
                          </TableRow>
                        </TableHeader>
                        <TableBody>
                          {draft.formData.length === 0 ? (
                            <TableRow className="hover:bg-transparent">
                              <TableCell
                                colSpan={5}
                                className="py-4 text-center text-xs whitespace-normal text-muted-foreground"
                              >
                                {t('repeater.fields_empty')}
                              </TableCell>
                            </TableRow>
                          ) : (
                            draft.formData.map((row, idx) => {
                              const rowId = row.id || `fd-${idx}`;
                              return (
                                <TableRow key={rowId}>
                                  <TableCell className="text-center [&:has([role=checkbox])]:pr-2">
                                    <Checkbox
                                      aria-label={t('repeater.toggle_row')}
                                      checked={row.enabled}
                                      onCheckedChange={(checked) =>
                                        updateFormData((rows) =>
                                          rows.map((r, i) =>
                                            i === idx ? { ...r, enabled: checked } : r
                                          )
                                        )
                                      }
                                    />
                                  </TableCell>
                                  <TableCell>
                                    <Input
                                      size="sm"
                                      value={row.key}
                                      onChange={(e) =>
                                        updateFormData((rows) =>
                                          rows.map((r, i) =>
                                            i === idx ? { ...r, key: e.target.value } : r
                                          )
                                        )
                                      }
                                      aria-label={t('repeater.col_key')}
                                      placeholder={t('repeater.param_key_placeholder')}
                                      className="font-mono text-xs"
                                    />
                                  </TableCell>
                                  <TableCell>
                                    <NativeSelect
                                      size="sm"
                                      aria-label={t('repeater.col_type')}
                                      value={row.type}
                                      onChange={(e) =>
                                        updateFormData((rows) =>
                                          rows.map((r, i) =>
                                            i === idx
                                              ? { ...r, type: e.target.value as 'text' | 'file' }
                                              : r
                                          )
                                        )
                                      }
                                    >
                                      <NativeSelectOption value="text">
                                        {t('repeater.field_text')}
                                      </NativeSelectOption>
                                      <NativeSelectOption value="file">
                                        {t('repeater.field_file')}
                                      </NativeSelectOption>
                                    </NativeSelect>
                                  </TableCell>
                                  <TableCell>
                                    {row.type === 'file' ? (
                                      <div className="flex flex-wrap items-center gap-2">
                                        <Button
                                          type="button"
                                          variant="outline"
                                          size="xs"
                                          onClick={() =>
                                            multipartFileInputRefs.current.get(rowId)?.click()
                                          }
                                        >
                                          <HugeiconsIcon
                                            icon={Upload01Icon}
                                            strokeWidth={2}
                                            data-icon="inline-start"
                                          />
                                          {t('repeater.choose_file')}
                                        </Button>
                                        <input
                                          ref={(el) => {
                                            if (el) {
                                              multipartFileInputRefs.current.set(rowId, el);
                                            } else {
                                              multipartFileInputRefs.current.delete(rowId);
                                            }
                                          }}
                                          type="file"
                                          tabIndex={-1}
                                          aria-hidden="true"
                                          className="hidden"
                                          onChange={(e) => {
                                            const file = e.target.files?.[0];
                                            e.currentTarget.value = '';
                                            void handleFilePick(rowId, file);
                                          }}
                                        />
                                        {row.file_name ? (
                                          <span className="truncate font-mono text-xs text-foreground">
                                            {row.file_name}
                                            {row.file_size !== undefined
                                              ? ` (${formatByteSize(row.file_size)})`
                                              : ''}
                                          </span>
                                        ) : (
                                          <span className="text-xs text-muted-foreground">
                                            {t('repeater.no_file_selected')}
                                          </span>
                                        )}
                                      </div>
                                    ) : (
                                      <Input
                                        size="sm"
                                        value={row.value ?? ''}
                                        onChange={(e) =>
                                          updateFormData((rows) =>
                                            rows.map((r, i) =>
                                              i === idx ? { ...r, value: e.target.value } : r
                                            )
                                          )
                                        }
                                        aria-label={t('repeater.col_value')}
                                        placeholder={t('repeater.param_value_placeholder')}
                                        className="font-mono text-xs"
                                      />
                                    )}
                                  </TableCell>
                                  <TableCell className="text-center">
                                    <Button
                                      type="button"
                                      variant="ghost"
                                      size="icon-xs"
                                      onClick={() =>
                                        updateFormData((rows) => rows.filter((_, i) => i !== idx))
                                      }
                                      aria-label={t('common.delete')}
                                    >
                                      <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
                                    </Button>
                                  </TableCell>
                                </TableRow>
                              );
                            })
                          )}
                        </TableBody>
                      </Table>
                    </ScrollArea>
                    <div className="shrink-0">
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        onClick={() =>
                          updateFormData((rows) => [
                            ...rows,
                            {
                              id: nextRowId('fd'),
                              key: '',
                              type: 'text',
                              value: '',
                              enabled: true,
                            },
                          ])
                        }
                      >
                        <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2} />
                        {t('repeater.add_field')}
                      </Button>
                    </div>
                  </div>
                )}
              </div>
            )}

            {/* Tab: Auth */}
            {reqTab === 'auth' && (
              <div
                className="flex min-h-0 flex-1 flex-col gap-3 overflow-hidden"
                data-testid="http-repeater-auth-panel"
              >
                <div className="flex shrink-0 flex-wrap items-center justify-between gap-2">
                  <SegmentedControl
                    value={draft.auth.type}
                    onValueChange={(v) =>
                      setDraft((prev) => ({
                        ...prev,
                        auth: { ...prev.auth, type: v },
                      }))
                    }
                    size="sm"
                  >
                    <SegmentedControlItem value="none">
                      {t('repeater.auth_none')}
                    </SegmentedControlItem>
                    <SegmentedControlItem value="basic" data-testid="http-repeater-auth-basic">
                      {t('repeater.auth_basic')}
                    </SegmentedControlItem>
                    <SegmentedControlItem value="bearer" data-testid="http-repeater-auth-bearer">
                      {t('repeater.auth_bearer')}
                    </SegmentedControlItem>
                    <SegmentedControlItem value="api_key" data-testid="http-repeater-auth-apikey">
                      {t('repeater.auth_api_key')}
                    </SegmentedControlItem>
                  </SegmentedControl>
                </div>

                <ScrollArea className="min-h-0 flex-1" viewportClassName="pr-4">
                  {draft.auth.type === 'none' && (
                    <div className="rounded-md border border-dashed border-border/70 p-4 text-center text-xs text-muted-foreground">
                      {t('repeater.auth_none_hint')}
                    </div>
                  )}

                  {draft.auth.type === 'basic' && (
                    <div className="grid gap-3 sm:grid-cols-2">
                      <Field>
                        <FieldLabel htmlFor="repeater-basic-user">
                          {t('repeater.auth_username')}
                        </FieldLabel>
                        <Input
                          id="repeater-basic-user"
                          size="sm"
                          value={draft.auth.username ?? ''}
                          onChange={(e) =>
                            setDraft((prev) => ({
                              ...prev,
                              auth: { ...prev.auth, username: e.target.value },
                            }))
                          }
                          className="font-mono text-xs"
                        />
                      </Field>
                      <Field>
                        <FieldLabel htmlFor="repeater-basic-pass">
                          {t('repeater.auth_password')}
                        </FieldLabel>
                        <Input
                          id="repeater-basic-pass"
                          size="sm"
                          type="text"
                          value={draft.auth.password ?? ''}
                          onChange={(e) =>
                            setDraft((prev) => ({
                              ...prev,
                              auth: { ...prev.auth, password: e.target.value },
                            }))
                          }
                          className="font-mono text-xs"
                        />
                      </Field>
                    </div>
                  )}

                  {draft.auth.type === 'bearer' && (
                    <Field>
                      <FieldLabel htmlFor="repeater-bearer-token">
                        {t('repeater.auth_token')}
                      </FieldLabel>
                      <Input
                        id="repeater-bearer-token"
                        size="sm"
                        type="text"
                        value={draft.auth.token ?? ''}
                        onChange={(e) =>
                          setDraft((prev) => ({
                            ...prev,
                            auth: { ...prev.auth, token: e.target.value },
                          }))
                        }
                        placeholder={t('repeater.auth_token_placeholder')}
                        className="font-mono text-xs"
                      />
                    </Field>
                  )}

                  {draft.auth.type === 'api_key' && (
                    <div className="grid gap-3 sm:grid-cols-3">
                      <Field>
                        <FieldLabel htmlFor="repeater-apikey-key">
                          {t('repeater.col_key')}
                        </FieldLabel>
                        <Input
                          id="repeater-apikey-key"
                          size="sm"
                          value={draft.auth.key ?? ''}
                          onChange={(e) =>
                            setDraft((prev) => ({
                              ...prev,
                              auth: { ...prev.auth, key: e.target.value },
                            }))
                          }
                          placeholder="X-API-Key"
                          className="font-mono text-xs"
                        />
                      </Field>
                      <Field>
                        <FieldLabel htmlFor="repeater-apikey-val">
                          {t('repeater.col_value')}
                        </FieldLabel>
                        <Input
                          id="repeater-apikey-val"
                          size="sm"
                          type="text"
                          value={draft.auth.value ?? ''}
                          onChange={(e) =>
                            setDraft((prev) => ({
                              ...prev,
                              auth: { ...prev.auth, value: e.target.value },
                            }))
                          }
                          className="font-mono text-xs"
                        />
                      </Field>
                      <Field>
                        <FieldLabel htmlFor="repeater-apikey-in">
                          {t('repeater.auth_add_to')}
                        </FieldLabel>
                        <NativeSelect
                          id="repeater-apikey-in"
                          size="sm"
                          value={draft.auth.in ?? 'header'}
                          onChange={(e) =>
                            setDraft((prev) => ({
                              ...prev,
                              auth: { ...prev.auth, in: e.target.value as 'header' | 'query' },
                            }))
                          }
                          className="w-full"
                        >
                          <NativeSelectOption value="header">
                            {t('repeater.auth_in_header')}
                          </NativeSelectOption>
                          <NativeSelectOption value="query">
                            {t('repeater.auth_in_query')}
                          </NativeSelectOption>
                        </NativeSelect>
                      </Field>
                    </div>
                  )}
                </ScrollArea>
              </div>
            )}

            {/* Tab: Request Raw Preview */}
            {reqTab === 'raw' && (
              <div
                className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden"
                data-testid="http-repeater-req-raw-panel"
              >
                <div className="flex shrink-0 items-center justify-between gap-2">
                  <span className="text-xs text-muted-foreground">
                    {t('repeater.req_raw_preview_hint')}
                  </span>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    data-testid="http-repeater-req-raw-copy-btn"
                    onClick={() => handleCopyText(liveRawRequest)}
                  >
                    <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
                    {t('common.copy')}
                  </Button>
                </div>
                <ScrollArea
                  as="pre"
                  orientation="both"
                  className="min-h-0 flex-1 rounded-md border border-border/70 bg-muted/20"
                  viewportClassName="p-3 pr-4 pb-4 font-mono text-xs leading-relaxed whitespace-pre-wrap break-all"
                  padContent={false}
                >
                  {liveRawRequest}
                </ScrollArea>
              </div>
            )}
          </div>

          <TooltipLabel content={t('repeater.resize_split_title')} side="top" touchBehavior="none">
            <div
              role="separator"
              aria-label={t('repeater.resize_split_aria')}
              aria-orientation="horizontal"
              aria-valuemin={MIN_REPEATER_SPLIT_PCT}
              aria-valuemax={MAX_REPEATER_SPLIT_PCT}
              aria-valuenow={requestSplitPct}
              tabIndex={0}
              data-testid="http-repeater-split-handle"
              onPointerDown={handleSplitPointerDown}
              onDoubleClick={resetSplitPct}
              onKeyDown={(e) => {
                if (e.key === 'ArrowUp') {
                  e.preventDefault();
                  const next = clampRepeaterSplitPct(requestSplitPct - 4);
                  setRequestSplitPct(next);
                  persistSplitPct(next);
                } else if (e.key === 'ArrowDown') {
                  e.preventDefault();
                  const next = clampRepeaterSplitPct(requestSplitPct + 4);
                  setRequestSplitPct(next);
                  persistSplitPct(next);
                } else if (e.key === 'Home') {
                  e.preventDefault();
                  resetSplitPct();
                }
              }}
              className="group flex h-4 shrink-0 cursor-row-resize items-center justify-center outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
            >
              <span
                className={cn(
                  'h-1 w-12 rounded-full bg-border transition-colors group-hover:bg-primary/60',
                  resizingSplit && 'bg-primary'
                )}
              />
            </div>
          </TooltipLabel>

          <div
            className={cn(
              'flex min-h-0 flex-col gap-2 overflow-hidden',
              !error && 'rounded-2xl border border-border bg-card p-3'
            )}
            style={{ flex: `${100 - requestSplitPct} 1 0%` }}
            data-testid="http-repeater-response-panel"
          >
            {error ? (
              <ScrollArea className="min-h-0 flex-1" viewportClassName="pr-4">
                <ErrorFeedbackPanel
                  error={error}
                  showTechnicalDetails
                  onRetry={!offlineCachedMode ? () => void handleSend() : undefined}
                  retryDisabled={sending}
                  retrying={sending}
                  onDismiss={() => setErrorRaw(null)}
                />
              </ScrollArea>
            ) : sending && showSendSpinner ? (
              <ScrollArea
                orientation="both"
                className="min-h-0 flex-1"
                viewportClassName="flex items-center justify-center gap-2 py-8 text-xs text-muted-foreground"
                padContent={false}
              >
                <Spinner />
                <span>{t('repeater.sending')}</span>
              </ScrollArea>
            ) : historyHydrating ? (
              showHistoryResponseSkeleton ? (
                <div
                  className="flex min-h-0 flex-1 flex-col gap-3 p-1"
                  data-testid="http-repeater-response-skeleton"
                >
                  <div className="flex items-center gap-2 border-b border-border/70 pb-3">
                    <Skeleton className="h-5 w-20 rounded-md" />
                    <Skeleton className="h-5 w-16 rounded-md" />
                    <Skeleton className="h-5 w-16 rounded-md" />
                  </div>
                  <Skeleton className="h-6 w-48 rounded-md" />
                  <Skeleton className="min-h-0 flex-1 w-full rounded-lg" />
                </div>
              ) : (
                <div className="min-h-0 flex-1" />
              )
            ) : !response ? (
              <ScrollArea
                orientation="both"
                className="min-h-0 flex-1"
                viewportClassName="flex items-center justify-center"
                padContent={false}
              >
                <EmptyState
                  size="card"
                  icon={{ name: 'search', tone: 'neutral' }}
                  title={t('repeater.response_empty_title')}
                  description={t('repeater.response_empty_desc')}
                />
              </ScrollArea>
            ) : (
              <>
                {/* Response meta strip */}
                <div
                  className="flex shrink-0 flex-wrap items-center justify-between gap-3 border-b border-border/70 pb-3"
                  data-testid="http-repeater-response-meta"
                >
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge
                      variant="outline"
                      className={cn(
                        'font-mono text-xs font-semibold',
                        statusBadgeClass(response.status_code)
                      )}
                      data-testid="http-repeater-status-badge"
                    >
                      {response.status_code} {response.status_text}
                    </Badge>
                    <Badge variant="secondary" className="font-mono text-2xs">
                      {response.duration_ms} ms
                    </Badge>
                    <Badge variant="secondary" className="font-mono text-2xs">
                      {formatByteSize(response.body_size)}
                    </Badge>
                    {response.protocol && (
                      <Badge variant="outline" className="font-mono text-2xs">
                        {response.protocol}
                      </Badge>
                    )}
                    {response.backend && (
                      <Badge variant="outline" className="font-mono text-2xs">
                        {response.backend}
                      </Badge>
                    )}
                    {response.truncated && (
                      <Badge
                        variant="outline"
                        className="border-status-warn-border bg-status-warn-subtle text-2xs text-status-warn-fg"
                      >
                        {t('repeater.truncated')}
                      </Badge>
                    )}
                  </div>

                  <div className="flex items-center gap-2">
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      onClick={() => void handleSend()}
                      disabled={sending}
                    >
                      <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} />
                      {t('repeater.resend_btn')}
                    </Button>
                  </div>
                </div>

                {response.final_url && response.final_url !== response.url && (
                  <Alert className="shrink-0">
                    <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
                    <AlertDescription className="font-mono text-xs break-all">
                      {t('repeater.redirected_to', { url: response.final_url })}
                    </AlertDescription>
                  </Alert>
                )}

                {/* Response tabs + actions */}
                <div className="flex shrink-0 flex-wrap items-center justify-between gap-2">
                  <SegmentedControl value={respTab} onValueChange={(v) => setRespTab(v)} size="sm">
                    <SegmentedControlItem value="body" data-testid="http-repeater-resp-tab-body">
                      {t('repeater.resp_tab_body')}
                    </SegmentedControlItem>
                    <SegmentedControlItem
                      value="headers"
                      data-testid="http-repeater-resp-tab-headers"
                    >
                      {t('repeater.resp_tab_headers')}
                      <Badge variant="secondary" className="ml-1 px-1 py-0 font-mono text-3xs">
                        {response.headers.length}
                      </Badge>
                    </SegmentedControlItem>
                    <SegmentedControlItem value="raw" data-testid="http-repeater-resp-tab-raw">
                      {t('repeater.resp_tab_raw')}
                    </SegmentedControlItem>
                  </SegmentedControl>

                  {respTab === 'body' && !response.is_binary && (
                    <div className="flex flex-wrap items-center gap-2">
                      {responseFormat === 'json' && parsedResponseJson.ok && (
                        <SegmentedControl
                          value={bodyRenderMode}
                          onValueChange={(v) => setBodyRenderMode(v)}
                          size="sm"
                        >
                          <SegmentedControlItem
                            value="tree"
                            data-testid="http-repeater-body-mode-tree"
                          >
                            {t('repeater.view_tree')}
                          </SegmentedControlItem>
                          <SegmentedControlItem value="pretty">
                            {t('repeater.view_pretty')}
                          </SegmentedControlItem>
                          <SegmentedControlItem value="source">
                            {t('repeater.view_source')}
                          </SegmentedControlItem>
                        </SegmentedControl>
                      )}
                      {(responseFormat === 'xml' || responseFormat === 'html') && (
                        <SegmentedControl
                          value={bodyRenderMode === 'source' ? 'source' : 'pretty'}
                          onValueChange={(v) => setBodyRenderMode(v)}
                          size="sm"
                        >
                          <SegmentedControlItem value="pretty">
                            {t('repeater.view_formatted')}
                          </SegmentedControlItem>
                          <SegmentedControlItem value="source">
                            {t('repeater.view_source')}
                          </SegmentedControlItem>
                        </SegmentedControl>
                      )}
                      <div className="flex items-center gap-1">
                        <div className="relative">
                          <HugeiconsIcon
                            icon={Search01Icon}
                            size={12}
                            strokeWidth={2}
                            className="pointer-events-none absolute top-1/2 left-2 -translate-y-1/2 text-muted-foreground"
                          />
                          <Input
                            size="sm"
                            aria-label={t('repeater.resp_search_placeholder')}
                            value={respSearch}
                            onChange={(e) => {
                              setRespSearch(e.target.value);
                              setRespMatchIndex(0);
                            }}
                            onKeyDown={(e) => {
                              if (e.key === 'Enter' && respMatchCount > 0) {
                                e.preventDefault();
                                setRespMatchIndex((prev) =>
                                  e.shiftKey
                                    ? (prev - 1 + respMatchCount) % respMatchCount
                                    : (prev + 1) % respMatchCount
                                );
                              }
                            }}
                            placeholder={t('repeater.resp_search_placeholder')}
                            className={cn('w-40 pl-8 text-xs', respSearch && 'pr-8')}
                            data-testid="http-repeater-resp-search"
                          />
                          {respSearch && (
                            <button
                              type="button"
                              aria-label={t('common.clear')}
                              data-testid="http-repeater-resp-search-clear"
                              onClick={() => {
                                setRespSearch('');
                                setRespMatchIndex(0);
                                setRespMatchCount(0);
                              }}
                              className="absolute top-1/2 right-1 inline-flex size-5 -translate-y-1/2 cursor-pointer items-center justify-center rounded-sm text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
                            >
                              <HugeiconsIcon icon={Cancel01Icon} size={12} strokeWidth={2} />
                            </button>
                          )}
                        </div>
                        {respSearch.trim() && (
                          <>
                            <span
                              className="px-1 font-mono text-2xs tabular-nums text-muted-foreground"
                              data-testid="http-repeater-resp-search-count"
                            >
                              {respMatchCount > 0
                                ? t('common.match_counter', {
                                    current: Math.min(respMatchIndex + 1, respMatchCount),
                                    total: respMatchCount,
                                  })
                                : t('common.no_matches')}
                            </span>
                            <Button
                              type="button"
                              variant="outline"
                              size="icon-sm"
                              disabled={respMatchCount === 0}
                              aria-label={t('common.prev_match')}
                              data-testid="http-repeater-resp-search-prev"
                              onClick={() =>
                                setRespMatchIndex(
                                  (prev) => (prev - 1 + respMatchCount) % respMatchCount
                                )
                              }
                            >
                              <HugeiconsIcon icon={ArrowUp01Icon} strokeWidth={2} />
                            </Button>
                            <Button
                              type="button"
                              variant="outline"
                              size="icon-sm"
                              disabled={respMatchCount === 0}
                              aria-label={t('common.next_match')}
                              data-testid="http-repeater-resp-search-next"
                              onClick={() =>
                                setRespMatchIndex((prev) => (prev + 1) % respMatchCount)
                              }
                            >
                              <HugeiconsIcon icon={ArrowDown01Icon} strokeWidth={2} />
                            </Button>
                          </>
                        )}
                      </div>
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        data-testid="http-repeater-resp-body-copy-btn"
                        onClick={() => handleCopyText(response.body_text)}
                      >
                        <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
                        {t('common.copy')}
                      </Button>
                    </div>
                  )}
                </div>

                {/* Response Body */}
                {respTab === 'body' && (
                  <div
                    className="flex min-h-0 flex-1 flex-col overflow-hidden"
                    data-testid="http-repeater-resp-body"
                  >
                    {response.is_binary ? (
                      <div className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden">
                        <p className="shrink-0 text-xs text-muted-foreground">
                          {t('repeater.binary_body_hint', {
                            size: formatByteSize(response.body_size),
                          })}
                        </p>
                        <ScrollArea
                          as="pre"
                          orientation="both"
                          className="min-h-0 flex-1 rounded-md border border-border/70 bg-muted/20"
                          viewportClassName="p-3 pr-4 pb-4 font-mono text-xs"
                          padContent={false}
                        >
                          {response.body_hex || response.body_text}
                        </ScrollArea>
                      </div>
                    ) : responseFormat === 'json' &&
                      parsedResponseJson.ok &&
                      bodyRenderMode === 'tree' ? (
                      <JsonTreeView
                        data={parsedResponseJson.data}
                        searchQuery={respSearch}
                        activeMatchIndex={respMatchIndex}
                        onActiveMatchChange={setRespMatchIndex}
                        onMatchCountChange={setRespMatchCount}
                      />
                    ) : (
                      <MarkupCodeView
                        source={response.body_text}
                        mode={responseFormat}
                        pretty={bodyRenderMode !== 'source'}
                        searchQuery={respSearch}
                        activeMatchIndex={respMatchIndex}
                        onActiveMatchChange={setRespMatchIndex}
                        onMatchCountChange={setRespMatchCount}
                      />
                    )}
                  </div>
                )}

                {/* Response Headers */}
                {respTab === 'headers' && (
                  <div
                    className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden"
                    data-testid="http-repeater-resp-headers"
                  >
                    <div className="flex shrink-0 justify-end">
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        data-testid="http-repeater-resp-headers-copy-all-btn"
                        onClick={() => {
                          const text = response.headers
                            .map((h) => `${h.key}: ${h.value}`)
                            .join('\n');
                          handleCopyText(text);
                        }}
                      >
                        <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
                        {t('repeater.copy_all_headers')}
                      </Button>
                    </div>
                    <ScrollArea
                      orientation="both"
                      className="min-h-0 flex-1 rounded-md border border-border/70"
                      viewportClassName="pr-4 pb-4"
                    >
                      <Table containerClassName="overflow-visible" className="table-fixed">
                        <TableHeader className="sticky top-0 z-10 bg-muted/95 backdrop-blur-xs">
                          <TableRow className="hover:bg-transparent">
                            <TableHead className="h-8 w-[34%] text-2xs font-medium text-muted-foreground">
                              {t('repeater.col_header_name')}
                            </TableHead>
                            <TableHead className="h-8 text-2xs font-medium text-muted-foreground">
                              {t('repeater.col_header_value')}
                            </TableHead>
                            <TableHead className="h-8 w-10 px-2" />
                          </TableRow>
                        </TableHeader>
                        <TableBody className="select-text">
                          {response.headers.map((h, idx) => (
                            <TableRow key={`${h.key}-${idx}`}>
                              <TableCell className="font-mono text-xs font-medium whitespace-normal break-all text-primary/90">
                                {h.key}
                              </TableCell>
                              <TableCell className="font-mono text-xs whitespace-normal break-all">
                                {h.value}
                              </TableCell>
                              <TableCell className="text-center">
                                <Button
                                  type="button"
                                  variant="ghost"
                                  size="icon-xs"
                                  onClick={() => handleCopyText(`${h.key}: ${h.value}`)}
                                  aria-label={t('common.copy')}
                                >
                                  <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
                                </Button>
                              </TableCell>
                            </TableRow>
                          ))}
                        </TableBody>
                      </Table>
                    </ScrollArea>
                  </div>
                )}

                {/* Raw Request / Response View */}
                {respTab === 'raw' &&
                  (() => {
                    const hasDecodedView = Boolean(
                      response.decompressed && response.decoded_raw_response
                    );
                    const effectiveRawSide: RawSide =
                      rawSide === 'decoded_response' && !hasDecodedView ? 'response' : rawSide;
                    const activeRawText =
                      effectiveRawSide === 'decoded_response'
                        ? response.decoded_raw_response || response.raw_response
                        : effectiveRawSide === 'response'
                          ? response.raw_response
                          : response.raw_request;
                    return (
                      <div
                        className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden"
                        data-testid="http-repeater-resp-raw"
                      >
                        <div className="flex shrink-0 flex-wrap items-center justify-between gap-2">
                          <SegmentedControl
                            value={effectiveRawSide}
                            onValueChange={(v) => setRawSide(v)}
                            size="sm"
                          >
                            {hasDecodedView && (
                              <SegmentedControlItem
                                value="decoded_response"
                                data-testid="http-repeater-raw-decoded-response-btn"
                              >
                                {t('repeater.raw_response_decoded')}
                              </SegmentedControlItem>
                            )}
                            <SegmentedControlItem
                              value="response"
                              data-testid="http-repeater-raw-response-btn"
                            >
                              {hasDecodedView
                                ? t('repeater.raw_response_wire')
                                : t('repeater.raw_response')}
                            </SegmentedControlItem>
                            <SegmentedControlItem
                              value="request"
                              data-testid="http-repeater-raw-request-btn"
                            >
                              {t('repeater.raw_request')}
                            </SegmentedControlItem>
                          </SegmentedControl>

                          <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            data-testid="http-repeater-resp-raw-copy-btn"
                            onClick={() => handleCopyText(activeRawText)}
                          >
                            <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
                            {t('common.copy')}
                          </Button>
                        </div>
                        <ScrollArea
                          as="pre"
                          orientation="both"
                          className="min-h-0 flex-1 rounded-md border border-border/70 bg-muted/20"
                          viewportClassName="p-3 pr-4 pb-4 font-mono text-xs leading-relaxed whitespace-pre-wrap break-all"
                          padContent={false}
                        >
                          {activeRawText}
                        </ScrollArea>
                      </div>
                    );
                  })()}
              </>
            )}
          </div>
        </div>
      </div>

      <ImportRequestDialog
        open={importOpen}
        onOpenChange={setImportOpen}
        onImport={handleImportDraft}
      />
    </div>
  );
};
