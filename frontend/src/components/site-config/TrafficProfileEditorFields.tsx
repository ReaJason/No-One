import React, { useEffect, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Add01Icon,
  AlertCircleIcon,
  ArrowDown01Icon,
  ArrowRight01Icon,
  Copy01Icon,
  Delete02Icon,
  RefreshIcon,
} from '@hugeicons/core-free-icons';

import { EmptyState } from '@/components/empty/EmptyState';
import { Button } from '@/components/ui/button';
import { Field, FieldDescription, FieldError, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Textarea } from '@/components/ui/textarea';
import { pushToast } from '@/components/ui/toast';
import { ja3ErrorMessage } from '@/components/site-config/TlsOptionsSection';
import { TrafficCustomizerPanel } from '@/components/site-config/TrafficCustomizerPanel';
import {
  KeyValueListEditor,
  keyValueRowsToRecord,
  recordToKeyValueRows,
  type KeyValueRow,
} from '@/components/site-config/KeyValueListEditor';
import { DisabledTooltipWrapper } from '@/components/ui/tooltip';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import {
  JA3_BROWSER_TEMPLATES,
  TLS_FINGERPRINT_PRESETS,
  validateJA3Input,
  type JA3ValidationCode,
} from '@/lib/tlsFingerprint';
import {
  formatRawHttpRequest,
  formatRawHttpResponse,
  parseRawHttpRequestToProfile,
  parseRawHttpResponseToProfile,
  type RawHttpRequestError,
  type RawHttpResponseError,
} from '@/lib/traffic/trafficHttpCodec';
import {
  DUBBO_MATCH_LOCATIONS,
  MATCH_LOCATIONS,
  MATCH_OPS,
  REQUEST_CARRIERS,
  REQUEST_METHODS,
  RESPONSE_CARRIERS,
  TRAFFIC_ENCODINGS,
  WS_MATCH_LOCATIONS,
  WS_REQUEST_CARRIERS,
  WS_RESPONSE_CARRIERS,
  carrierNeedsFieldName,
  effectiveTrafficProtocol,
  formatTrafficByteLimit,
  isBodyCarrier,
  isEncodingAllowedForCarrier,
  isJsonProfile,
  isNonBodyCarrier,
  isRequestCarrierAllowed,
  sanitizeTrafficProfile,
  shortContractHash,
} from '@/lib/traffic/trafficProfile';
import type {
  TrafficCarrierType,
  TrafficMatchLocation,
  TrafficMatchOp,
  TrafficMatchRule,
  TrafficProfile,
  TrafficProfilePreview,
  TrafficProfileProtocol,
} from '@/types';

interface Props {
  profile: TrafficProfile | undefined;
  rawJSON: string;
  jsonError: string;
  mode: 'structured' | 'json';
  protocolMode?: TrafficProfileProtocol;
  readOnly?: boolean;
  muteDefaultGateWarning?: boolean;
  preview: TrafficProfilePreview | null;
  previewSample?: string;
  onChangePreviewSample?: (next: string) => void;
  onChangeMode: (nextMode: 'structured' | 'json') => void;
  onChangeProfile: (next: TrafficProfile) => void;
  onChangeRawJSON: (raw: string) => void;
  onResetToLastValidJSON: () => void;
  onRequestPreview?: () => void;
  onRequestClone?: () => void;
  onRawHttpValidityChange?: (hasError: boolean) => void;
}

function deriveTemplateAnchors(template: string): { left: string; right: string } | null {
  const parts = template.split('{{payload}}');
  if (parts.length !== 2) return null;
  let left = parts[0];
  let right = parts[1];
  const lastClose = left.lastIndexOf('}}');
  if (lastClose >= 0) left = left.slice(lastClose + 2);
  const nextOpen = right.indexOf('{{');
  if (nextOpen >= 0) right = right.slice(0, nextOpen);
  return { left, right };
}

function validateTemplateCarrier(
  template: string | undefined,
  leftAnchor: string | undefined,
  rightAnchor: string | undefined
): { templateErr: boolean; leftErr: boolean; rightErr: boolean } {
  const raw = template || '';
  const derived = deriveTemplateAnchors(raw);
  if (!derived) {
    return { templateErr: true, leftErr: false, rightErr: false };
  }
  const left = leftAnchor || '';
  const right = rightAnchor || '';
  const leftErr = left.includes('{{') || (left !== '' && !derived.left.endsWith(left));
  const rightErr = right.includes('{{') || (right !== '' && !derived.right.startsWith(right));
  return { templateErr: false, leftErr, rightErr };
}

function updateTemplateWithAnchorSync(
  carrier: TrafficProfile['request']['carrier'],
  nextTemplate: string
): TrafficProfile['request']['carrier'] {
  const prevDerived = deriveTemplateAnchors(carrier.template || '');
  const nextDerived = deriveTemplateAnchors(nextTemplate);
  let nextLeft = carrier.left_anchor || '';
  let nextRight = carrier.right_anchor || '';
  if (nextDerived) {
    if (!nextLeft || (prevDerived && nextLeft === prevDerived.left)) {
      nextLeft = nextDerived.left;
    }
    if (!nextRight || (prevDerived && nextRight === prevDerived.right)) {
      nextRight = nextDerived.right;
    }
  }
  return {
    ...carrier,
    template: nextTemplate,
    left_anchor: nextLeft,
    right_anchor: nextRight,
  };
}

export const TrafficProfileEditorFields: React.FC<Props> = ({
  profile,
  rawJSON,
  jsonError,
  mode,
  protocolMode,
  readOnly = false,
  muteDefaultGateWarning = false,
  preview,
  previewSample,
  onChangePreviewSample,
  onChangeMode,
  onChangeProfile,
  onChangeRawJSON,
  onResetToLastValidJSON,
  onRequestPreview,
  onRequestClone,
  onRawHttpValidityChange,
}) => {
  const { t } = useI18n();
  const [showFallback, setShowFallback] = useState(false);
  const [httpTab, setHttpTab] = useState<'edit' | 'preview'>(preview ? 'preview' : 'edit');
  const [reqHttpText, setReqHttpText] = useState(() =>
    profile ? formatRawHttpRequest(profile) : ''
  );
  const [respHttpText, setRespHttpText] = useState(() =>
    profile ? formatRawHttpResponse(profile) : ''
  );
  const [reqHttpErr, setReqHttpErr] = useState<RawHttpRequestError | null>(null);
  const [respHttpErr, setRespHttpErr] = useState<RawHttpResponseError | null>(null);
  const [statusCodeDraft, setStatusCodeDraft] = useState(() =>
    profile ? String(profile.response.status_code || 200) : '200'
  );
  const [fallbackStatusDraft, setFallbackStatusDraft] = useState(() =>
    profile ? String(profile.response.fallback_status ?? 200) : '200'
  );
  const reqFocusedRef = useRef(false);
  const respFocusedRef = useRef(false);
  const statusCodeFocusedRef = useRef(false);
  const statusCodeProfileIdRef = useRef<string | undefined>(profile?.id);
  const fallbackStatusFocusedRef = useRef(false);
  const fallbackStatusProfileIdRef = useRef<string | undefined>(profile?.id);
  const matchRuleKeySeqRef = useRef(0);
  const reqTextareaRef = useRef<HTMLTextAreaElement | null>(null);
  const respTextareaRef = useRef<HTMLTextAreaElement | null>(null);
  const previewBoxRef = useRef<HTMLDivElement | null>(null);
  const prevPreviewRef = useRef<TrafficProfilePreview | null>(preview);
  const [matchRuleKeys, setMatchRuleKeys] = useState<string[]>(() =>
    (profile?.request.match || []).map(() => `tp-match-rule-${++matchRuleKeySeqRef.current}`)
  );
  const logicalHeaderIdRef = useRef(1);
  const logicalHeaderProfileIdRef = useRef(profile?.id);
  const lastLogicalHeadersRef = useRef(JSON.stringify(profile?.request.headers || {}));
  const [logicalHeaderRows, setLogicalHeaderRows] = useState<KeyValueRow[]>(() =>
    recordToKeyValueRows(profile?.request.headers, () => logicalHeaderIdRef.current++)
  );
  const [logicalHeadersOpen, setLogicalHeadersOpen] = useState(true);
  const effectiveProtocol: TrafficProfileProtocol =
    protocolMode || effectiveTrafficProtocol(profile);
  const isWSMode = effectiveProtocol === 'ws';
  const isDubboMode = effectiveProtocol === 'dubbo';
  const prevDubboModeRef = useRef(isDubboMode);
  const matchRuleCount = profile?.request.match?.length ?? 0;
  const currentStatusCode = profile ? String(profile.response.status_code || 200) : '200';
  const currentFallbackStatus = profile ? String(profile.response.fallback_status ?? 200) : '200';
  const hasDubboHeaderRowError =
    isDubboMode &&
    mode === 'structured' &&
    logicalHeaderRows.some((row) => row.name.trim() === '' && row.value.trim() !== '');

  useEffect(() => {
    if (!profile) {
      setReqHttpText('');
      setRespHttpText('');
      setReqHttpErr(null);
      setRespHttpErr(null);
      return;
    }
    if (!reqFocusedRef.current) {
      setReqHttpText(formatRawHttpRequest(profile));
      setReqHttpErr(null);
    }
    if (!respFocusedRef.current) {
      setRespHttpText(formatRawHttpResponse(profile));
      setRespHttpErr(null);
    }
  }, [profile]);

  useEffect(() => {
    const prev = prevPreviewRef.current;
    prevPreviewRef.current = preview;
    if (preview && !prev) {
      setHttpTab('preview');
      previewBoxRef.current?.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
    } else if (!preview && prev) {
      setHttpTab('edit');
    }
  }, [preview]);

  useEffect(() => {
    const profileChanged = statusCodeProfileIdRef.current !== profile?.id;
    statusCodeProfileIdRef.current = profile?.id;
    if (!profileChanged && statusCodeFocusedRef.current) return;
    setStatusCodeDraft(currentStatusCode);
  }, [profile?.id, currentStatusCode]);

  useEffect(() => {
    const profileChanged = fallbackStatusProfileIdRef.current !== profile?.id;
    fallbackStatusProfileIdRef.current = profile?.id;
    if (!profileChanged && fallbackStatusFocusedRef.current) return;
    setFallbackStatusDraft(currentFallbackStatus);
  }, [profile?.id, currentFallbackStatus]);

  useEffect(() => {
    setMatchRuleKeys((keys) => {
      if (keys.length === matchRuleCount) return keys;
      if (keys.length > matchRuleCount) return keys.slice(0, matchRuleCount);
      const added = Array.from(
        { length: matchRuleCount - keys.length },
        () => `tp-match-rule-${++matchRuleKeySeqRef.current}`
      );
      return [...keys, ...added];
    });
  }, [matchRuleCount]);

  useEffect(() => {
    const prevDubboMode = prevDubboModeRef.current;
    prevDubboModeRef.current = isDubboMode;
    const profileChanged = logicalHeaderProfileIdRef.current !== profile?.id;
    logicalHeaderProfileIdRef.current = profile?.id;
    const serialized = JSON.stringify(profile?.request.headers || {});
    const leftDubboMode = prevDubboMode && !isDubboMode;
    if (!profileChanged && !leftDubboMode && serialized === lastLogicalHeadersRef.current) return;
    lastLogicalHeadersRef.current = serialized;
    setLogicalHeaderRows(
      recordToKeyValueRows(profile?.request.headers, () => logicalHeaderIdRef.current++)
    );
  }, [isDubboMode, profile?.id, profile?.request.headers]);

  useEffect(() => {
    onRawHttpValidityChange?.(Boolean(reqHttpErr || respHttpErr || hasDubboHeaderRowError));
  }, [reqHttpErr, respHttpErr, hasDubboHeaderRowError, onRawHttpValidityChange]);

  useEffect(() => {
    if (!isDubboMode) return;
    reqFocusedRef.current = false;
    respFocusedRef.current = false;
    setReqHttpErr(null);
    setRespHttpErr(null);
  }, [isDubboMode]);

  useEffect(() => {
    return () => {
      onRawHttpValidityChange?.(false);
    };
  }, [onRawHttpValidityChange]);

  function reqErrorText(code: RawHttpRequestError): string {
    switch (code) {
      case 'invalid_request_line':
        return t('tp.burp_err_invalid_request_line');
      case 'invalid_method':
        return t('tp.burp_err_invalid_method');
      case 'missing_payload':
        return t('tp.burp_err_missing_payload');
      case 'multiple_payloads':
        return t('tp.burp_err_multiple_payloads');
      case 'get_body_not_allowed':
        return t('tp.burp_err_get_body');
      case 'partial_field_payload':
        return t('tp.burp_err_partial_field_payload');
    }
  }

  function respErrorText(code: RawHttpResponseError): string {
    switch (code) {
      case 'invalid_status_line':
        return t('tp.burp_err_invalid_status_line');
      case 'missing_payload':
        return t('tp.burp_err_missing_payload');
      case 'multiple_payloads':
        return t('tp.burp_err_multiple_payloads');
      case 'partial_field_payload':
        return t('tp.burp_err_partial_field_payload');
    }
  }

  function handleChangeRawHttpRequest(nextText: string) {
    setReqHttpText(nextText);
    if (!profile || readOnly) return;
    const res = parseRawHttpRequestToProfile(nextText, profile);
    if (!res.ok) {
      setReqHttpErr(res.error);
      return;
    }
    setReqHttpErr(null);
    onChangeProfile(res.profile);
  }

  function handleChangeRawHttpResponse(nextText: string) {
    setRespHttpText(nextText);
    if (!profile || readOnly) return;
    const res = parseRawHttpResponseToProfile(nextText, profile);
    if (!res.ok) {
      setRespHttpErr(res.error);
      return;
    }
    setRespHttpErr(null);
    onChangeProfile(res.profile);
  }

  function insertPayloadToken(side: 'request' | 'response') {
    if (!profile || readOnly) return;
    const el = side === 'request' ? reqTextareaRef.current : respTextareaRef.current;
    const current = side === 'request' ? reqHttpText : respHttpText;
    const start = el?.selectionStart ?? current.length;
    const end = el?.selectionEnd ?? start;
    const nextText = `${current.slice(0, start)}{{payload}}${current.slice(end)}`;
    if (side === 'request') {
      handleChangeRawHttpRequest(nextText);
    } else {
      handleChangeRawHttpResponse(nextText);
    }
    window.requestAnimationFrame(() => {
      if (!el) return;
      el.focus();
      const caret = start + '{{payload}}'.length;
      el.setSelectionRange(caret, caret);
    });
  }

  const availableRequestCarriers = isWSMode ? WS_REQUEST_CARRIERS : REQUEST_CARRIERS;
  const availableResponseCarriers = isWSMode ? WS_RESPONSE_CARRIERS : RESPONSE_CARRIERS;
  const availableMatchLocations = isDubboMode
    ? DUBBO_MATCH_LOCATIONS
    : isWSMode
      ? WS_MATCH_LOCATIONS
      : MATCH_LOCATIONS;

  const reqCarrierType = profile?.request.carrier.type || 'raw_body';
  const respCarrierType = profile?.response.carrier.type || 'raw_body';
  const reqMethod = isWSMode ? 'POST' : profile?.request.method || 'POST';
  const matchRules = profile?.request.match || [];

  function updateStructured(updater: (current: TrafficProfile) => TrafficProfile) {
    if (!profile || readOnly) return;
    onChangeProfile(sanitizeTrafficProfile(updater(profile)));
  }

  function handleStatusCodeChange(raw: string) {
    setStatusCodeDraft(raw);
    if (!profile || readOnly) return;
    const trimmed = raw.trim();
    if (!/^\d+$/.test(trimmed)) return;
    const parsed = Number.parseInt(trimmed, 10);
    if (parsed < 100 || parsed > 599) return;
    updateStructured((current) => ({
      ...current,
      response: { ...current.response, status_code: parsed },
    }));
  }

  function handleStatusCodeBlur() {
    statusCodeFocusedRef.current = false;
    if (!profile) {
      setStatusCodeDraft('200');
      return;
    }
    const current = profile.response.status_code || 200;
    const trimmed = statusCodeDraft.trim();
    const parsed = /^\d+$/.test(trimmed) ? Number.parseInt(trimmed, 10) : Number.NaN;
    if (!Number.isFinite(parsed)) {
      setStatusCodeDraft(String(current));
      return;
    }
    const clamped = Math.min(599, Math.max(100, parsed));
    if (clamped !== current) {
      updateStructured((cur) => ({
        ...cur,
        response: { ...cur.response, status_code: clamped },
      }));
    }
    setStatusCodeDraft(String(clamped));
  }

  function handleFallbackStatusChange(raw: string) {
    setFallbackStatusDraft(raw);
    if (!profile || readOnly) return;
    const trimmed = raw.trim();
    if (!/^\d+$/.test(trimmed)) return;
    const parsed = Number.parseInt(trimmed, 10);
    if (parsed < 100 || parsed > 599) return;
    updateStructured((current) => ({
      ...current,
      response: { ...current.response, fallback_status: parsed },
    }));
  }

  function handleFallbackStatusBlur() {
    fallbackStatusFocusedRef.current = false;
    if (!profile) {
      setFallbackStatusDraft('200');
      return;
    }
    const current = profile.response.fallback_status ?? 200;
    const trimmed = fallbackStatusDraft.trim();
    const parsed = /^\d+$/.test(trimmed) ? Number.parseInt(trimmed, 10) : Number.NaN;
    if (!Number.isFinite(parsed)) {
      setFallbackStatusDraft(String(current));
      return;
    }
    const clamped = Math.min(599, Math.max(100, parsed));
    if (clamped !== current) {
      updateStructured((cur) => ({
        ...cur,
        response: { ...cur.response, fallback_status: clamped },
      }));
    }
    setFallbackStatusDraft(String(clamped));
  }

  function commitLogicalHeaderRows(next: KeyValueRow[]) {
    setLogicalHeaderRows(next);
    const headers = keyValueRowsToRecord(next);
    const normalized = Object.keys(headers).length > 0 ? headers : undefined;
    lastLogicalHeadersRef.current = JSON.stringify(normalized || {});
    updateStructured((cur) => ({
      ...cur,
      request: { ...cur.request, headers: normalized },
    }));
  }

  function addLogicalHeaderRow() {
    commitLogicalHeaderRows([
      ...logicalHeaderRows,
      { id: logicalHeaderIdRef.current++, name: '', value: '' },
    ]);
  }

  function updateLogicalHeaderRow(id: number, field: 'name' | 'value', value: string) {
    commitLogicalHeaderRows(
      logicalHeaderRows.map((row) => (row.id === id ? { ...row, [field]: value } : row))
    );
  }

  function removeLogicalHeaderRow(id: number) {
    commitLogicalHeaderRows(logicalHeaderRows.filter((row) => row.id !== id));
  }

  function updateMatchRule(index: number, patch: Partial<TrafficMatchRule>) {
    updateStructured((current) => {
      const rules = [...(current.request.match || [])];
      const prevRule = rules[index];
      const nextRule = { ...prevRule, ...patch };
      rules[index] = nextRule;
      const nextHeaders = { ...current.request.headers };
      if (prevRule?.location === 'header' && prevRule.name.trim()) {
        const prevKey = Object.keys(nextHeaders).find(
          (k) => k.toLowerCase() === prevRule.name.trim().toLowerCase()
        );
        if (
          prevKey &&
          (nextRule.location !== 'header' ||
            prevRule.name.trim().toLowerCase() !== nextRule.name.trim().toLowerCase()) &&
          nextHeaders[prevKey] === (prevRule.value ?? '')
        ) {
          delete nextHeaders[prevKey];
        }
      }
      if (
        nextRule.location === 'header' &&
        nextRule.name.trim() &&
        nextRule.op !== 'exists' &&
        (nextRule.value ?? '').trim() !== '' &&
        !(
          current.request.carrier.type === 'header' &&
          (current.request.carrier.field_name?.trim() || '').toLowerCase() ===
            nextRule.name.trim().toLowerCase()
        )
      ) {
        const existingKey = Object.keys(nextHeaders).find(
          (k) => k.toLowerCase() === nextRule.name.trim().toLowerCase()
        );
        if (existingKey && existingKey !== nextRule.name.trim()) {
          delete nextHeaders[existingKey];
        }
        nextHeaders[nextRule.name.trim()] = nextRule.value ?? '';
      }
      return {
        ...current,
        request: {
          ...current.request,
          headers: Object.keys(nextHeaders).length > 0 ? nextHeaders : undefined,
          match: rules,
        },
      };
    });
  }

  function addMatchRule() {
    setMatchRuleKeys((keys) => [...keys, `tp-match-rule-${++matchRuleKeySeqRef.current}`]);
    updateStructured((current) => ({
      ...current,
      request: {
        ...current.request,
        match: [
          ...(current.request.match || []),
          { location: 'header', name: 'X-Gate', op: 'exact', value: '' },
        ],
      },
    }));
  }

  function removeMatchRule(index: number) {
    setMatchRuleKeys((keys) => keys.filter((_, idx) => idx !== index));
    updateStructured((current) => {
      const removed = (current.request.match || [])[index];
      const nextHeaders = { ...current.request.headers };
      if (removed?.location === 'header' && removed.name.trim()) {
        const matchedKey = Object.keys(nextHeaders).find(
          (k) => k.toLowerCase() === removed.name.trim().toLowerCase()
        );
        if (matchedKey && nextHeaders[matchedKey] === (removed.value ?? '')) {
          delete nextHeaders[matchedKey];
        }
      }
      return {
        ...current,
        request: {
          ...current.request,
          headers: Object.keys(nextHeaders).length > 0 ? nextHeaders : undefined,
          match: (current.request.match || []).filter((_, idx) => idx !== index),
        },
      };
    });
  }

  const hasNonBodyGate = matchRules.some((rule) =>
    ['header', 'query', 'cookie', 'path'].includes(rule.location)
  );
  const showJsonBadge = isJsonProfile(profile);
  const profileFP = (profile?.tls_fingerprint || '').trim().toLowerCase();
  const profileJA3Err: JA3ValidationCode =
    profileFP === 'custom' ? validateJA3Input(profile?.tls_ja3 || '') : null;

  function presetLabel(val: string, fallback: string): string {
    if (val === '') return t('modal.tls_fp_random');
    if (val === 'random') return t('modal.tls_fp_random');
    if (val === 'randomized') return t('modal.tls_fp_randomized');
    if (val === 'custom') return t('modal.tls_fp_custom');
    return fallback;
  }

  return (
    <div className="flex flex-col gap-3">
      {profile && (
        <section
          className="flex flex-col overflow-hidden rounded-xl border border-border bg-card"
          data-testid="tp-burp-workbench"
        >
          <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/70 bg-muted/25 px-3 py-2">
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-xs font-semibold text-foreground">
                {isDubboMode ? t('tp.dubbo_workbench_title') : t('tp.burp_title')}
              </span>
              {!isDubboMode && (
                <SegmentedControl
                  size="sm"
                  value={httpTab}
                  onValueChange={(next) => {
                    const target = next === 'preview' ? 'preview' : 'edit';
                    setHttpTab(target);
                    if (target === 'preview' && !preview && onRequestPreview) {
                      onRequestPreview();
                    }
                  }}
                >
                  <SegmentedControlItem value="edit" data-testid="tp-http-tab-edit">
                    {t('tp.burp_tab_edit')}
                  </SegmentedControlItem>
                  <SegmentedControlItem value="preview" data-testid="tp-http-tab-preview">
                    {t('tp.burp_tab_preview')}
                  </SegmentedControlItem>
                </SegmentedControl>
              )}
            </div>
            <div className="flex items-center gap-1">
              {isDubboMode && onRequestPreview && (
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  data-testid="tp-dubbo-preview-btn"
                  onClick={onRequestPreview}
                >
                  {t('tp.preview_wire')}
                </Button>
              )}
              {readOnly && onRequestClone && (
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  data-testid="tp-burp-clone-btn"
                  onClick={onRequestClone}
                >
                  <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                  {t('tp.burp_clone_to_edit')}
                </Button>
              )}
            </div>
          </div>

          <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/50 bg-muted/10 px-3 py-2">
            <p className="min-w-[min(100%,24rem)] flex-1 text-2xs text-muted-foreground">
              {isDubboMode ? t('tp.dubbo_workbench_hint') : t('tp.burp_hint')}
            </p>
            {onChangePreviewSample && (
              <div className="flex max-w-full min-w-0 flex-wrap items-center gap-2">
                <label
                  htmlFor="tp-preview-sample"
                  className="text-2xs whitespace-nowrap text-muted-foreground"
                >
                  {t('tp.preview_sample_label')}
                </label>
                <Input
                  id="tp-preview-sample"
                  size="sm"
                  data-testid="tp-preview-sample"
                  className="w-44 max-w-full bg-background text-xs"
                  value={previewSample ?? ''}
                  onChange={(event) => onChangePreviewSample(event.target.value)}
                  placeholder={t('tp.preview_sample_placeholder')}
                />
              </div>
            )}
          </div>

          {!isDubboMode && httpTab === 'edit' ? (
            <div className="grid grid-cols-1 divide-y divide-border/70 lg:grid-cols-2 lg:divide-x lg:divide-y-0">
              <div className="flex min-w-0 flex-col gap-2 p-3" data-testid="tp-http-request-pane">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <span className="text-2xs font-semibold text-foreground">
                      {t('tp.burp_req_pane')}
                    </span>
                    <span className="rounded-sm bg-primary/10 px-2 py-0 font-mono text-3xs font-medium text-primary">
                      {isWSMode ? 'WS' : reqMethod}
                    </span>
                    <span className="font-mono text-3xs text-muted-foreground">
                      {reqCarrierType}
                    </span>
                  </div>
                  <div className="flex items-center gap-1">
                    {!readOnly && (
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        data-testid="tp-insert-req-payload-btn"
                        onClick={() => insertPayloadToken('request')}
                      >
                        {t('tp.burp_insert_payload')}
                      </Button>
                    )}
                    <Button
                      type="button"
                      size="icon-xs"
                      variant="ghost"
                      aria-label={t('common.copy')}
                      onClick={() => {
                        void copyText(reqHttpText).then((ok) => {
                          if (ok) {
                            pushToast(
                              t('common.copied_item', { label: t('tp.burp_req_pane') }),
                              'success'
                            );
                          }
                        });
                      }}
                    >
                      <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-4" />
                    </Button>
                  </div>
                </div>
                <Field data-invalid={Boolean(reqHttpErr) || undefined}>
                  <Textarea
                    ref={reqTextareaRef}
                    data-testid="tp-http-request-editor"
                    aria-label={t('tp.burp_req_pane')}
                    aria-invalid={Boolean(reqHttpErr) || undefined}
                    aria-describedby={reqHttpErr ? 'tp-http-request-error' : undefined}
                    readOnly={readOnly}
                    spellCheck={false}
                    className="min-h-48 bg-muted/15 font-mono text-xs leading-relaxed"
                    value={reqHttpText}
                    onFocus={() => {
                      reqFocusedRef.current = true;
                    }}
                    onBlur={() => {
                      reqFocusedRef.current = false;
                      if (!reqHttpErr && profile) {
                        setReqHttpText(formatRawHttpRequest(profile));
                      }
                    }}
                    onChange={(e) => handleChangeRawHttpRequest(e.target.value)}
                  />
                  {reqHttpErr && (
                    <FieldError id="tp-http-request-error" data-testid="tp-http-request-error">
                      {reqErrorText(reqHttpErr)}
                    </FieldError>
                  )}
                </Field>
              </div>

              <div className="flex min-w-0 flex-col gap-2 p-3" data-testid="tp-http-response-pane">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <span className="text-2xs font-semibold text-foreground">
                      {t('tp.burp_resp_pane')}
                    </span>
                    <span className="rounded-sm bg-status-ok/15 px-2 py-0 font-mono text-3xs font-medium text-status-ok">
                      {isWSMode ? '101' : profile.response.status_code || 200}
                    </span>
                    <span className="font-mono text-3xs text-muted-foreground">
                      {respCarrierType}
                    </span>
                  </div>
                  <div className="flex items-center gap-1">
                    {!readOnly && (
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        data-testid="tp-insert-resp-payload-btn"
                        onClick={() => insertPayloadToken('response')}
                      >
                        {t('tp.burp_insert_payload')}
                      </Button>
                    )}
                    <Button
                      type="button"
                      size="icon-xs"
                      variant="ghost"
                      aria-label={t('common.copy')}
                      onClick={() => {
                        void copyText(respHttpText).then((ok) => {
                          if (ok) {
                            pushToast(
                              t('common.copied_item', { label: t('tp.burp_resp_pane') }),
                              'success'
                            );
                          }
                        });
                      }}
                    >
                      <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-4" />
                    </Button>
                  </div>
                </div>
                <Field data-invalid={Boolean(respHttpErr) || undefined}>
                  <Textarea
                    ref={respTextareaRef}
                    data-testid="tp-http-response-editor"
                    aria-label={t('tp.burp_resp_pane')}
                    aria-invalid={Boolean(respHttpErr) || undefined}
                    aria-describedby={respHttpErr ? 'tp-http-response-error' : undefined}
                    readOnly={readOnly}
                    spellCheck={false}
                    className="min-h-48 bg-muted/15 font-mono text-xs leading-relaxed"
                    value={respHttpText}
                    onFocus={() => {
                      respFocusedRef.current = true;
                    }}
                    onBlur={() => {
                      respFocusedRef.current = false;
                      if (!respHttpErr && profile) {
                        setRespHttpText(formatRawHttpResponse(profile));
                      }
                    }}
                    onChange={(e) => handleChangeRawHttpResponse(e.target.value)}
                  />
                  {respHttpErr && (
                    <FieldError id="tp-http-response-error" data-testid="tp-http-response-error">
                      {respErrorText(respHttpErr)}
                    </FieldError>
                  )}
                </Field>
              </div>
            </div>
          ) : preview ? (
            <div
              ref={previewBoxRef}
              tabIndex={-1}
              className="flex flex-col outline-none"
              data-testid="traffic-profile-preview-box"
            >
              <div className="flex flex-wrap items-center gap-2 border-b border-border/60 bg-muted/10 px-3 py-2 font-mono text-3xs text-muted-foreground">
                <span className="font-semibold text-foreground">{t('tp.preview_run_result')}</span>
                <span className="text-foreground">
                  {t('tp.script_hash_label')} {shortContractHash(preview.contract_hash)}
                </span>
                <span>
                  · {t('tp.preview_req_cap')}{' '}
                  {formatTrafficByteLimit(preview.max_encoded_request_bytes)}
                </span>
                <span>
                  · {t('tp.preview_resp_cap')}{' '}
                  {formatTrafficByteLimit(preview.max_encoded_response_bytes)}
                </span>
                {showJsonBadge && (
                  <span
                    className={
                      preview.json_valid
                        ? 'rounded-sm bg-status-ok/15 px-2 py-0 text-status-ok'
                        : 'rounded-sm bg-destructive/15 px-2 py-0 text-destructive'
                    }
                    data-testid="traffic-preview-json-badge"
                  >
                    {preview.json_valid ? t('tp.preview_json_valid') : t('tp.preview_json_invalid')}
                  </span>
                )}
              </div>
              <div className="grid grid-cols-1 divide-y divide-border/70 lg:grid-cols-2 lg:divide-x lg:divide-y-0">
                <div className="flex min-w-0 flex-col gap-2 p-3">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-2xs font-semibold text-foreground">
                      {isDubboMode ? t('tp.dubbo_preview_request') : t('tp.burp_req_pane')}
                    </span>
                    <Button
                      type="button"
                      size="icon-xs"
                      variant="ghost"
                      aria-label={t('common.copy')}
                      onClick={() => {
                        void copyText(preview.request_text).then((ok) => {
                          if (ok) {
                            pushToast(
                              t('common.copied_item', {
                                label: isDubboMode
                                  ? t('tp.dubbo_preview_request')
                                  : t('tp.burp_req_pane'),
                              }),
                              'success'
                            );
                          }
                        });
                      }}
                    >
                      <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-4" />
                    </Button>
                  </div>
                  <ScrollArea
                    as="pre"
                    orientation="both"
                    className="max-h-60 rounded-md border border-border/60 bg-muted/15"
                    viewportClassName="p-3 pr-4 pb-4 font-mono text-xs leading-relaxed text-foreground"
                    viewportProps={{ 'data-testid': 'traffic-preview-request' }}
                    padContent={false}
                  >
                    {preview.request_text}
                  </ScrollArea>
                </div>
                <div className="flex min-w-0 flex-col gap-2 p-3">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-2xs font-semibold text-foreground">
                      {isDubboMode ? t('tp.dubbo_preview_response') : t('tp.burp_resp_pane')}
                    </span>
                    <Button
                      type="button"
                      size="icon-xs"
                      variant="ghost"
                      aria-label={t('common.copy')}
                      onClick={() => {
                        void copyText(preview.response_text).then((ok) => {
                          if (ok) {
                            pushToast(
                              t('common.copied_item', {
                                label: isDubboMode
                                  ? t('tp.dubbo_preview_response')
                                  : t('tp.burp_resp_pane'),
                              }),
                              'success'
                            );
                          }
                        });
                      }}
                    >
                      <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-4" />
                    </Button>
                  </div>
                  <ScrollArea
                    as="pre"
                    orientation="both"
                    className="max-h-60 rounded-md border border-border/60 bg-muted/15"
                    viewportClassName="p-3 pr-4 pb-4 font-mono text-xs leading-relaxed text-foreground"
                    viewportProps={{ 'data-testid': 'traffic-preview-response' }}
                    padContent={false}
                  >
                    {preview.response_text}
                  </ScrollArea>
                </div>
              </div>
            </div>
          ) : (
            <div className="p-3">
              <EmptyState
                size="row"
                title={isDubboMode ? t('tp.dubbo_preview_empty_title') : t('tp.task_trial_run')}
                description={isDubboMode ? t('tp.dubbo_preview_empty_desc') : undefined}
                actions={
                  onRequestPreview
                    ? [
                        {
                          label: t('tp.task_trial_run'),
                          onClick: onRequestPreview,
                          variant: 'secondary',
                        },
                      ]
                    : undefined
                }
              />
            </div>
          )}
        </section>
      )}

      {profile && mode === 'structured' && (
        <TrafficCustomizerPanel
          profile={profile}
          readOnly={readOnly}
          onChangeProfile={(next) => updateStructured(() => next)}
        />
      )}

      <div className="flex flex-wrap items-center justify-between gap-2 text-2xs text-muted-foreground">
        <div className="flex items-center gap-2">
          <span id="tp-edit-mode-label">{t('tp.mode_label')}</span>
          <SegmentedControl
            size="sm"
            aria-labelledby="tp-edit-mode-label"
            value={mode}
            onValueChange={(next) => {
              if (next === 'structured' && mode === 'json' && jsonError) return;
              onChangeMode(next === 'json' ? 'json' : 'structured');
            }}
          >
            <DisabledTooltipWrapper
              reason={mode === 'json' && jsonError ? t('tp.json_fix_before_switch') : undefined}
            >
              <SegmentedControlItem
                value="structured"
                data-testid="traffic-profile-mode-structured"
                disabled={mode === 'json' && Boolean(jsonError)}
              >
                {t('tp.mode_structured')}
              </SegmentedControlItem>
            </DisabledTooltipWrapper>
            <SegmentedControlItem value="json" data-testid="traffic-profile-mode-json">
              {t('tp.mode_json')}
            </SegmentedControlItem>
          </SegmentedControl>
        </div>
        {profile && (
          <span className="font-mono text-3xs text-muted-foreground">
            {isDubboMode
              ? t('tp.dubbo_card_summary')
              : `${isWSMode ? 'WS' : profile.request.method} · ${profile.request.carrier.type} (${profile.request.encoding}) → ${profile.response.carrier.type} (${profile.response.encoding})`}
          </span>
        )}
      </div>

      {mode === 'structured' && profile ? (
        <div className="flex flex-col gap-3">
          {isWSMode && (
            <div
              className="rounded-xl border border-primary/25 bg-primary/5 px-3 py-2 text-2xs leading-relaxed text-muted-foreground"
              data-testid="tp-ws-mode-notice"
            >
              {t('tp.ws_mode_notice')}
            </div>
          )}
          {isDubboMode && (
            <div
              className="rounded-xl border border-primary/25 bg-primary/5 px-3 py-2 text-2xs leading-relaxed text-muted-foreground"
              data-testid="tp-dubbo-mode-notice"
            >
              {t('tp.dubbo_mode_notice')}
            </div>
          )}

          {!isDubboMode && (
            <>
              {/* Request Spec */}
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                {!isWSMode && (
                  <Field>
                    <FieldLabel id="tp-req-method-label">{t('tp.req_method')}</FieldLabel>
                    <SegmentedControl
                      size="sm"
                      aria-labelledby="tp-req-method-label"
                      data-testid="tp-req-method"
                      disabled={readOnly}
                      value={reqMethod}
                      onValueChange={(next) =>
                        updateStructured((cur) => ({
                          ...cur,
                          request: {
                            ...cur.request,
                            method: next,
                          },
                        }))
                      }
                    >
                      {REQUEST_METHODS.map((m) => (
                        <SegmentedControlItem
                          key={m}
                          value={m}
                          data-testid={`tp-req-method-${m}`}
                          className="font-mono"
                        >
                          {m}
                        </SegmentedControlItem>
                      ))}
                    </SegmentedControl>
                  </Field>
                )}

                <Field>
                  <FieldLabel htmlFor="tp-req-carrier-select">
                    {isWSMode ? t('tp.ws_bootstrap_req_carrier') : t('tp.req_carrier')}
                  </FieldLabel>
                  <NativeSelect
                    id="tp-req-carrier-select"
                    size="sm"
                    className="w-full"
                    data-testid="tp-req-carrier"
                    disabled={readOnly}
                    value={reqCarrierType}
                    onChange={(e) =>
                      updateStructured((cur) => ({
                        ...cur,
                        request: {
                          ...cur.request,
                          carrier: {
                            ...cur.request.carrier,
                            type: e.target.value as TrafficCarrierType,
                          },
                        },
                      }))
                    }
                  >
                    {availableRequestCarriers.map((carrier) => (
                      <NativeSelectOption
                        key={carrier}
                        value={carrier}
                        disabled={!isWSMode && !isRequestCarrierAllowed(reqMethod, carrier)}
                      >
                        {carrier}
                      </NativeSelectOption>
                    ))}
                  </NativeSelect>
                  {!isWSMode && reqMethod === 'GET' && (
                    <FieldDescription>{t('tp.req_carrier_get_hint')}</FieldDescription>
                  )}
                </Field>

                <Field>
                  <FieldLabel id="tp-req-encoding-label">{t('tp.req_encoding')}</FieldLabel>
                  <SegmentedControl
                    size="sm"
                    aria-labelledby="tp-req-encoding-label"
                    data-testid="tp-req-encoding"
                    disabled={readOnly}
                    value={profile.request.encoding}
                    onValueChange={(next) =>
                      updateStructured((cur) => ({
                        ...cur,
                        request: {
                          ...cur.request,
                          encoding: next,
                        },
                      }))
                    }
                  >
                    {TRAFFIC_ENCODINGS.map((enc) => {
                      const allowed = isEncodingAllowedForCarrier(reqCarrierType, enc);
                      return (
                        <DisabledTooltipWrapper
                          key={enc}
                          reason={
                            !allowed
                              ? t('tp.encoding_disabled_for_carrier', { carrier: reqCarrierType })
                              : undefined
                          }
                        >
                          <SegmentedControlItem
                            value={enc}
                            data-testid={`tp-req-encoding-${enc}`}
                            disabled={readOnly || !allowed}
                            className="font-mono"
                          >
                            {enc}
                          </SegmentedControlItem>
                        </DisabledTooltipWrapper>
                      );
                    })}
                  </SegmentedControl>
                </Field>

                <Field>
                  <FieldLabel htmlFor="tp-req-content-type">{t('tp.req_content_type')}</FieldLabel>
                  <Input
                    id="tp-req-content-type"
                    size="sm"
                    data-testid="tp-req-content-type"
                    className="font-mono text-xs"
                    disabled={readOnly}
                    value={profile.request.content_type || ''}
                    onChange={(e) =>
                      updateStructured((cur) => ({
                        ...cur,
                        request: { ...cur.request, content_type: e.target.value },
                      }))
                    }
                    placeholder="application/json"
                  />
                </Field>

                {carrierNeedsFieldName(reqCarrierType) && (
                  <Field>
                    <FieldLabel htmlFor="tp-req-field-name">{t('tp.req_field_name')}</FieldLabel>
                    <Input
                      id="tp-req-field-name"
                      size="sm"
                      data-testid="tp-req-field-name"
                      className="font-mono text-xs"
                      disabled={readOnly}
                      value={profile.request.carrier.field_name || ''}
                      onChange={(e) =>
                        updateStructured((cur) => ({
                          ...cur,
                          request: {
                            ...cur.request,
                            carrier: { ...cur.request.carrier, field_name: e.target.value },
                          },
                        }))
                      }
                    />
                  </Field>
                )}

                {reqCarrierType === 'multipart_field' && (
                  <Field>
                    <FieldLabel htmlFor="tp-req-file-name">{t('tp.req_file_name')}</FieldLabel>
                    <Input
                      id="tp-req-file-name"
                      size="sm"
                      data-testid="tp-req-file-name"
                      className="font-mono text-xs"
                      disabled={readOnly}
                      value={profile.request.carrier.file_name || ''}
                      onChange={(e) =>
                        updateStructured((cur) => ({
                          ...cur,
                          request: {
                            ...cur.request,
                            carrier: { ...cur.request.carrier, file_name: e.target.value },
                          },
                        }))
                      }
                      placeholder="blob.bin"
                    />
                  </Field>
                )}
              </div>

              {reqCarrierType === 'template' &&
                (() => {
                  const reqTplCheck = validateTemplateCarrier(
                    profile.request.carrier.template,
                    profile.request.carrier.left_anchor,
                    profile.request.carrier.right_anchor
                  );
                  return (
                    <div className="flex flex-col gap-2 rounded-xl border border-border/60 bg-background/50 p-2">
                      <Field>
                        <FieldLabel htmlFor="tp-req-template">{t('tp.req_template')}</FieldLabel>
                        <Textarea
                          id="tp-req-template"
                          data-testid="tp-req-template"
                          className="min-h-16 font-mono text-2xs"
                          disabled={readOnly}
                          aria-invalid={reqTplCheck.templateErr || undefined}
                          value={profile.request.carrier.template || ''}
                          onChange={(e) =>
                            updateStructured((cur) => ({
                              ...cur,
                              request: {
                                ...cur.request,
                                carrier: updateTemplateWithAnchorSync(
                                  cur.request.carrier,
                                  e.target.value
                                ),
                              },
                            }))
                          }
                          placeholder='{"payload":"{{payload}}"}'
                        />
                        {reqTplCheck.templateErr ? (
                          <FieldError>{t('tp.template_placeholder_error')}</FieldError>
                        ) : (
                          <span className="text-3xs text-muted-foreground">
                            {t('tp.template_hint')}
                          </span>
                        )}
                      </Field>
                      <div className="grid grid-cols-2 gap-2">
                        <Field>
                          <FieldLabel htmlFor="tp-req-left-anchor">
                            {t('tp.left_anchor')}
                          </FieldLabel>
                          <Input
                            id="tp-req-left-anchor"
                            size="sm"
                            data-testid="tp-req-left-anchor"
                            className="font-mono text-2xs"
                            disabled={readOnly}
                            aria-invalid={reqTplCheck.leftErr || undefined}
                            value={profile.request.carrier.left_anchor || ''}
                            onChange={(e) =>
                              updateStructured((cur) => ({
                                ...cur,
                                request: {
                                  ...cur.request,
                                  carrier: { ...cur.request.carrier, left_anchor: e.target.value },
                                },
                              }))
                            }
                          />
                          {reqTplCheck.leftErr && (
                            <FieldError>{t('tp.anchor_mismatch_error')}</FieldError>
                          )}
                        </Field>
                        <Field>
                          <FieldLabel htmlFor="tp-req-right-anchor">
                            {t('tp.right_anchor')}
                          </FieldLabel>
                          <Input
                            id="tp-req-right-anchor"
                            size="sm"
                            data-testid="tp-req-right-anchor"
                            className="font-mono text-2xs"
                            disabled={readOnly}
                            aria-invalid={reqTplCheck.rightErr || undefined}
                            value={profile.request.carrier.right_anchor || ''}
                            onChange={(e) =>
                              updateStructured((cur) => ({
                                ...cur,
                                request: {
                                  ...cur.request,
                                  carrier: { ...cur.request.carrier, right_anchor: e.target.value },
                                },
                              }))
                            }
                          />
                          {reqTplCheck.rightErr && (
                            <FieldError>{t('tp.anchor_mismatch_error')}</FieldError>
                          )}
                        </Field>
                      </div>
                    </div>
                  );
                })()}
            </>
          )}

          {!isDubboMode && (
            <>
              {/* Response Spec */}
              <div className="grid grid-cols-1 gap-3 border-t border-border/50 pt-2 sm:grid-cols-2">
                <Field>
                  <FieldLabel id="tp-resp-carrier-label">{t('tp.resp_carrier')}</FieldLabel>
                  <SegmentedControl
                    size="sm"
                    aria-labelledby="tp-resp-carrier-label"
                    data-testid="tp-resp-carrier"
                    disabled={readOnly}
                    value={respCarrierType}
                    onValueChange={(next) =>
                      updateStructured((cur) => ({
                        ...cur,
                        response: {
                          ...cur.response,
                          carrier: {
                            ...cur.response.carrier,
                            type: next,
                          },
                        },
                      }))
                    }
                  >
                    {availableResponseCarriers.map((carrier) => (
                      <SegmentedControlItem
                        key={carrier}
                        value={carrier}
                        data-testid={`tp-resp-carrier-${carrier}`}
                        className="font-mono"
                      >
                        {carrier}
                      </SegmentedControlItem>
                    ))}
                  </SegmentedControl>
                </Field>

                <Field>
                  <FieldLabel id="tp-resp-encoding-label">{t('tp.resp_encoding')}</FieldLabel>
                  <SegmentedControl
                    size="sm"
                    aria-labelledby="tp-resp-encoding-label"
                    data-testid="tp-resp-encoding"
                    disabled={readOnly}
                    value={profile.response.encoding}
                    onValueChange={(next) =>
                      updateStructured((cur) => ({
                        ...cur,
                        response: {
                          ...cur.response,
                          encoding: next,
                        },
                      }))
                    }
                  >
                    {TRAFFIC_ENCODINGS.map((enc) => {
                      const allowed = isEncodingAllowedForCarrier(respCarrierType, enc);
                      return (
                        <DisabledTooltipWrapper
                          key={enc}
                          reason={
                            !allowed
                              ? t('tp.encoding_disabled_for_carrier', { carrier: respCarrierType })
                              : undefined
                          }
                        >
                          <SegmentedControlItem
                            value={enc}
                            data-testid={`tp-resp-encoding-${enc}`}
                            disabled={readOnly || !allowed}
                            className="font-mono"
                          >
                            {enc}
                          </SegmentedControlItem>
                        </DisabledTooltipWrapper>
                      );
                    })}
                  </SegmentedControl>
                </Field>

                <Field>
                  <FieldLabel htmlFor="tp-resp-content-type">
                    {t('tp.resp_content_type')}
                  </FieldLabel>
                  <Input
                    id="tp-resp-content-type"
                    size="sm"
                    data-testid="tp-resp-content-type"
                    className="font-mono text-xs"
                    disabled={readOnly}
                    value={profile.response.content_type || ''}
                    onChange={(e) =>
                      updateStructured((cur) => ({
                        ...cur,
                        response: { ...cur.response, content_type: e.target.value },
                      }))
                    }
                  />
                </Field>

                <Field>
                  <FieldLabel htmlFor="tp-resp-status-code">{t('tp.resp_status_code')}</FieldLabel>
                  <Input
                    id="tp-resp-status-code"
                    size="sm"
                    data-testid="tp-resp-status-code"
                    type="number"
                    min={100}
                    max={599}
                    disabled={readOnly}
                    value={statusCodeDraft}
                    onFocus={() => {
                      statusCodeFocusedRef.current = true;
                    }}
                    onBlur={handleStatusCodeBlur}
                    onChange={(e) => handleStatusCodeChange(e.target.value)}
                  />
                </Field>

                {carrierNeedsFieldName(respCarrierType) && (
                  <Field className="col-span-2">
                    <FieldLabel htmlFor="tp-resp-field-name">{t('tp.resp_field_name')}</FieldLabel>
                    <Input
                      id="tp-resp-field-name"
                      size="sm"
                      data-testid="tp-resp-field-name"
                      className="font-mono text-xs"
                      disabled={readOnly}
                      value={profile.response.carrier.field_name || ''}
                      onChange={(e) =>
                        updateStructured((cur) => ({
                          ...cur,
                          response: {
                            ...cur.response,
                            carrier: { ...cur.response.carrier, field_name: e.target.value },
                          },
                        }))
                      }
                    />
                  </Field>
                )}
              </div>

              {respCarrierType === 'template' &&
                (() => {
                  const respTplCheck = validateTemplateCarrier(
                    profile.response.carrier.template,
                    profile.response.carrier.left_anchor,
                    profile.response.carrier.right_anchor
                  );
                  return (
                    <div className="flex flex-col gap-2 rounded-xl border border-border/60 bg-background/50 p-2">
                      <Field>
                        <FieldLabel htmlFor="tp-resp-template">{t('tp.resp_template')}</FieldLabel>
                        <Textarea
                          id="tp-resp-template"
                          data-testid="tp-resp-template"
                          className="min-h-16 font-mono text-2xs"
                          disabled={readOnly}
                          aria-invalid={respTplCheck.templateErr || undefined}
                          value={profile.response.carrier.template || ''}
                          onChange={(e) =>
                            updateStructured((cur) => ({
                              ...cur,
                              response: {
                                ...cur.response,
                                carrier: updateTemplateWithAnchorSync(
                                  cur.response.carrier,
                                  e.target.value
                                ),
                              },
                            }))
                          }
                          placeholder='{"result":"{{payload}}"}'
                        />
                        {respTplCheck.templateErr ? (
                          <FieldError>{t('tp.template_placeholder_error')}</FieldError>
                        ) : (
                          <span className="text-3xs text-muted-foreground">
                            {t('tp.template_hint')}
                          </span>
                        )}
                      </Field>
                      <div className="grid grid-cols-2 gap-2">
                        <Field>
                          <FieldLabel htmlFor="tp-resp-left-anchor">
                            {t('tp.left_anchor')}
                          </FieldLabel>
                          <Input
                            id="tp-resp-left-anchor"
                            size="sm"
                            data-testid="tp-resp-left-anchor"
                            className="font-mono text-2xs"
                            disabled={readOnly}
                            aria-invalid={respTplCheck.leftErr || undefined}
                            value={profile.response.carrier.left_anchor || ''}
                            onChange={(e) =>
                              updateStructured((cur) => ({
                                ...cur,
                                response: {
                                  ...cur.response,
                                  carrier: { ...cur.response.carrier, left_anchor: e.target.value },
                                },
                              }))
                            }
                          />
                          {respTplCheck.leftErr && (
                            <FieldError>{t('tp.anchor_mismatch_error')}</FieldError>
                          )}
                        </Field>
                        <Field>
                          <FieldLabel htmlFor="tp-resp-right-anchor">
                            {t('tp.right_anchor')}
                          </FieldLabel>
                          <Input
                            id="tp-resp-right-anchor"
                            size="sm"
                            data-testid="tp-resp-right-anchor"
                            className="font-mono text-2xs"
                            disabled={readOnly}
                            aria-invalid={respTplCheck.rightErr || undefined}
                            value={profile.response.carrier.right_anchor || ''}
                            onChange={(e) =>
                              updateStructured((cur) => ({
                                ...cur,
                                response: {
                                  ...cur.response,
                                  carrier: {
                                    ...cur.response.carrier,
                                    right_anchor: e.target.value,
                                  },
                                },
                              }))
                            }
                          />
                          {respTplCheck.rightErr && (
                            <FieldError>{t('tp.anchor_mismatch_error')}</FieldError>
                          )}
                        </Field>
                      </div>
                    </div>
                  );
                })()}
            </>
          )}

          {isDubboMode && (
            <KeyValueListEditor
              title={t('tp.dubbo_logical_headers')}
              expanded={logicalHeadersOpen}
              onToggleExpanded={() => setLogicalHeadersOpen((v) => !v)}
              readOnly={readOnly}
              rows={logicalHeaderRows}
              onAddRow={addLogicalHeaderRow}
              onUpdateRow={updateLogicalHeaderRow}
              onRemoveRow={removeLogicalHeaderRow}
              emptyTitle={t('tp.dubbo_logical_headers_empty')}
              helperNote={t('tp.dubbo_logical_headers_hint')}
              namePlaceholder={t('tp.dubbo_logical_headers_name')}
              valuePlaceholder={t('tp.dubbo_logical_headers_value')}
              nameAriaLabel={t('tp.dubbo_logical_headers_name')}
              valueAriaLabel={t('tp.dubbo_logical_headers_value')}
              removeAriaLabel={t('common.delete')}
              toggleTestId="tp-dubbo-logical-headers-toggle"
              editorTestId="tp-dubbo-logical-headers-editor"
              editorId="tp-dubbo-logical-headers-editor"
              addTestId="tp-dubbo-logical-headers-add"
              rowNameTestIdPrefix="tp-dubbo-logical-header-name"
              rowValueTestIdPrefix="tp-dubbo-logical-header-value"
              rowRemoveTestIdPrefix="tp-dubbo-logical-header-remove"
              caseInsensitiveKeys
            />
          )}

          {/* Entry Gate Rules (Match Rules) */}
          <div className="flex flex-col gap-2 border-t border-border/50 pt-2">
            <div className="flex items-center justify-between gap-2">
              <span className="text-2xs font-medium text-foreground">{t('tp.match_rules')}</span>
              {!readOnly && (
                <button
                  type="button"
                  data-testid="tp-add-match-rule-btn"
                  className="inline-flex items-center gap-1 text-2xs text-primary hover:underline"
                  onClick={addMatchRule}
                >
                  <HugeiconsIcon icon={Add01Icon} strokeWidth={2} className="size-3" />
                  {t('tp.match_add')}
                </button>
              )}
            </div>
            {matchRules.length === 0 ? (
              <EmptyState size="row" className="px-0" title={t('tp.match_empty')} />
            ) : (
              <div className="flex flex-col gap-2" data-testid="tp-match-rules-list">
                <div className="grid grid-cols-12 items-center gap-1 px-1 text-3xs font-medium text-muted-foreground">
                  <span className="col-span-3">{t('tp.match_location')}</span>
                  <span className="col-span-3">{t('tp.match_name')}</span>
                  <span className="col-span-2">{t('tp.match_op')}</span>
                  <span className="col-span-3">{t('tp.match_value')}</span>
                </div>
                {matchRules.map((rule, idx) => (
                  <div
                    key={matchRuleKeys[idx] ?? `tp-match-rule-fallback-${idx}`}
                    className="grid grid-cols-12 items-center gap-1"
                  >
                    <NativeSelect
                      size="sm"
                      className="col-span-3 w-full text-2xs"
                      aria-label={t('tp.match_location')}
                      disabled={readOnly}
                      value={rule.location}
                      onChange={(e) =>
                        updateMatchRule(idx, { location: e.target.value as TrafficMatchLocation })
                      }
                    >
                      {availableMatchLocations.map((loc) => (
                        <NativeSelectOption key={loc} value={loc}>
                          {loc}
                        </NativeSelectOption>
                      ))}
                    </NativeSelect>
                    <Input
                      size="sm"
                      className="col-span-3 font-mono text-2xs"
                      aria-label={t('tp.match_name')}
                      placeholder={t('tp.match_name')}
                      disabled={
                        readOnly || rule.location === 'path' || rule.location === 'content_type'
                      }
                      value={rule.name || ''}
                      onChange={(e) => updateMatchRule(idx, { name: e.target.value })}
                    />
                    <NativeSelect
                      size="sm"
                      className="col-span-2 w-full text-2xs"
                      aria-label={t('tp.match_op')}
                      disabled={readOnly}
                      value={rule.op}
                      onChange={(e) =>
                        updateMatchRule(idx, { op: e.target.value as TrafficMatchOp })
                      }
                    >
                      {MATCH_OPS.map((op) => (
                        <NativeSelectOption key={op} value={op}>
                          {op}
                        </NativeSelectOption>
                      ))}
                    </NativeSelect>
                    <Input
                      size="sm"
                      className="col-span-3 font-mono text-2xs"
                      aria-label={t('tp.match_value')}
                      placeholder={t('tp.match_value')}
                      disabled={readOnly || rule.op === 'exists'}
                      value={rule.value || ''}
                      onChange={(e) => updateMatchRule(idx, { value: e.target.value })}
                    />
                    {!readOnly && (
                      <Button
                        type="button"
                        size="icon-xs"
                        variant="ghost"
                        className="col-span-1 justify-self-end"
                        aria-label={t('common.delete')}
                        onClick={() => removeMatchRule(idx)}
                      >
                        <HugeiconsIcon
                          icon={Delete02Icon}
                          strokeWidth={2}
                          className="size-4 text-muted-foreground"
                        />
                      </Button>
                    )}
                  </div>
                ))}
              </div>
            )}
          </div>

          {/* Collapsible Fallback Response */}
          {!isDubboMode && (
            <div className="flex flex-col gap-2 border-t border-border/50 pt-2">
              <button
                type="button"
                data-testid="tp-toggle-fallback-btn"
                aria-expanded={showFallback}
                className="flex cursor-pointer items-center justify-between text-left text-2xs font-medium text-muted-foreground transition-colors hover:text-foreground"
                onClick={() => setShowFallback((v) => !v)}
              >
                <span className="flex items-center gap-2">
                  <HugeiconsIcon
                    icon={showFallback ? ArrowDown01Icon : ArrowRight01Icon}
                    strokeWidth={2}
                    className="size-3 shrink-0"
                  />
                  <span>{t('tp.fallback_section')}</span>
                </span>
                <span className="font-mono text-3xs">
                  {profile.response.fallback_status ?? 200}
                </span>
              </button>
              {showFallback && (
                <div className="grid grid-cols-2 gap-2" data-testid="tp-fallback-editor">
                  <Field>
                    <FieldLabel htmlFor="tp-fallback-status">{t('tp.fallback_status')}</FieldLabel>
                    <Input
                      id="tp-fallback-status"
                      size="sm"
                      type="number"
                      min={100}
                      max={599}
                      disabled={readOnly}
                      value={fallbackStatusDraft}
                      onFocus={() => {
                        fallbackStatusFocusedRef.current = true;
                      }}
                      onBlur={handleFallbackStatusBlur}
                      onChange={(e) => handleFallbackStatusChange(e.target.value)}
                    />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="tp-fallback-content-type">
                      {t('tp.fallback_content_type')}
                    </FieldLabel>
                    <Input
                      id="tp-fallback-content-type"
                      size="sm"
                      className="font-mono text-xs"
                      disabled={readOnly}
                      value={profile.response.fallback_content_type || ''}
                      onChange={(e) =>
                        updateStructured((cur) => ({
                          ...cur,
                          response: { ...cur.response, fallback_content_type: e.target.value },
                        }))
                      }
                      placeholder="application/json"
                    />
                  </Field>
                  <Field className="col-span-2">
                    <FieldLabel htmlFor="tp-fallback-body">{t('tp.fallback_body')}</FieldLabel>
                    <Textarea
                      id="tp-fallback-body"
                      className="min-h-16 font-mono text-2xs"
                      disabled={readOnly}
                      value={profile.response.fallback_body || ''}
                      onChange={(e) =>
                        updateStructured((cur) => ({
                          ...cur,
                          response: { ...cur.response, fallback_body: e.target.value },
                        }))
                      }
                      placeholder='{"status":"ok"}'
                    />
                  </Field>
                </div>
              )}
            </div>
          )}
        </div>
      ) : (
        <div className="flex flex-col gap-1">
          <Textarea
            className="min-h-48 font-mono text-2xs"
            aria-label={t('tp.raw_json_label')}
            data-testid="traffic-profile-editor"
            aria-invalid={Boolean(jsonError) || undefined}
            aria-describedby={jsonError ? 'traffic-profile-json-error' : undefined}
            readOnly={readOnly}
            value={rawJSON}
            onChange={(e) => onChangeRawJSON(e.target.value)}
            placeholder='{"request":{"method":"POST","carrier":{"type":"raw_body"},"encoding":"raw"},"response":{"status_code":200,"content_type":"application/octet-stream","carrier":{"type":"raw_body"},"encoding":"raw"}}'
          />
          {jsonError && (
            <div
              id="traffic-profile-json-error"
              role="alert"
              className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-2xs text-destructive"
              data-testid="traffic-profile-json-error"
            >
              <span className="flex min-w-0 flex-1 items-start gap-2">
                <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} className="size-4 shrink-0" />
                <span className="break-words">
                  {t('tp.json_error_title')}: {jsonError}
                </span>
              </span>
              {!readOnly && (
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  data-testid="traffic-profile-json-reset-btn"
                  onClick={onResetToLastValidJSON}
                >
                  <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                  {t('tp.json_reset_last_valid')}
                </Button>
              )}
            </div>
          )}
        </div>
      )}

      {/* Client TLS / JA3 override (excluded from ContractHash) */}
      {profile && !isDubboMode && (
        <section
          className="flex flex-col gap-2 rounded-lg border border-border/70 bg-muted/20 p-3"
          data-testid="tp-tls-fp-section"
        >
          <div className="flex flex-col gap-1">
            <span className="text-2xs font-semibold text-foreground">{t('tp.tls_fp_section')}</span>
            <p className="text-2xs text-muted-foreground">{t('tp.tls_fp_hint')}</p>
          </div>
          <Field>
            <FieldLabel htmlFor="tp-tls-fp-select">{t('modal.tls_fp_label')}</FieldLabel>
            <NativeSelect
              id="tp-tls-fp-select"
              size="sm"
              className="w-full"
              data-testid="tp-tls-fingerprint"
              disabled={readOnly}
              value={profile.tls_fingerprint || ''}
              onChange={(e) => {
                const next = e.target.value;
                updateStructured((cur) => ({
                  ...cur,
                  tls_fingerprint: next,
                  ...(next !== 'custom' ? { tls_ja3: '' } : {}),
                }));
              }}
            >
              {TLS_FINGERPRINT_PRESETS.filter((p) => p.value !== '').map((preset) => (
                <NativeSelectOption key={preset.value} value={preset.value}>
                  {presetLabel(preset.value, preset.label)}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </Field>
          {profileFP === 'custom' && (
            <Field>
              <div className="flex flex-wrap items-center justify-between gap-2">
                <FieldLabel htmlFor="tp-tls-ja3-input">{t('modal.tls_ja3_label')}</FieldLabel>
                {!readOnly && (
                  <div className="flex flex-wrap items-center gap-1">
                    {JA3_BROWSER_TEMPLATES.map((tpl) => (
                      <Button
                        key={tpl.id}
                        type="button"
                        size="xs"
                        variant="outline"
                        data-testid={`tp-tls-ja3-tpl-${tpl.id}`}
                        onClick={() =>
                          updateStructured((cur) => ({
                            ...cur,
                            tls_fingerprint: 'custom',
                            tls_ja3: tpl.ja3,
                          }))
                        }
                      >
                        {tpl.label}
                      </Button>
                    ))}
                  </div>
                )}
              </div>
              <Textarea
                id="tp-tls-ja3-input"
                className="min-h-16 font-mono text-2xs"
                data-testid="tp-tls-ja3"
                disabled={readOnly}
                aria-invalid={Boolean(profileJA3Err) || undefined}
                value={profile.tls_ja3 || ''}
                onChange={(e) =>
                  updateStructured((cur) => ({
                    ...cur,
                    tls_ja3: e.target.value,
                  }))
                }
                placeholder={t('modal.tls_ja3_placeholder')}
              />
              {profileJA3Err && (
                <FieldError data-testid="tp-tls-ja3-error">
                  {ja3ErrorMessage(profileJA3Err, t)}
                </FieldError>
              )}
            </Field>
          )}
        </section>
      )}

      {!isDubboMode && (
        <div className="flex flex-col gap-1 text-2xs text-muted-foreground">
          {isNonBodyCarrier(reqCarrierType) && (
            <span className="text-status-warn">{t('tp.non_body_warning')}</span>
          )}
          {isBodyCarrier(reqCarrierType) && !hasNonBodyGate && (
            <span className={muteDefaultGateWarning ? 'text-muted-foreground' : 'text-status-warn'}>
              {t('tp.body_gate_warning')}
            </span>
          )}
        </div>
      )}
    </div>
  );
};
