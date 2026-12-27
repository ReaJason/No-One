import React, { useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Copy01Icon, PlayIcon, Search01Icon } from '@hugeicons/core-free-icons';

import { api, classifyError, formatErrorMessage } from '@/api';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Field, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Spinner } from '@/components/ui/spinner';
import { Switch } from '@/components/ui/switch';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { pushToast } from '@/components/ui/toast';
import { copyText } from '@/lib/clipboard';
import { useI18n, type I18nKey } from '@/lib/i18n';
import type {
  JavaExecEnvelope,
  JavaRedisExecData,
  JavaRedisHandle,
  JavaSecretItem,
  JavaSecretsScanCategory,
  JavaSecretsScanData,
} from '@/types';

const SECRET_CATEGORIES: Array<{ id: JavaSecretsScanCategory; labelKey: I18nKey }> = [
  { id: 'env', labelKey: 'je.secrets_cat_env' },
  { id: 'config_center', labelKey: 'je.secrets_cat_config_center' },
  { id: 'jwt', labelKey: 'je.secrets_cat_jwt' },
  { id: 'session', labelKey: 'je.secrets_cat_session' },
  { id: 'cloud_aksk', labelKey: 'je.secrets_cat_cloud_aksk' },
  { id: 'redis', labelKey: 'je.secrets_cat_redis' },
];

const QUICK_REDIS_COMMANDS = ['INFO', 'DBSIZE', 'KEYS *', 'CONFIG GET requirepass'];

function parseBoolFlag(value: unknown): boolean {
  return value === true || value === 'true' || value === '1';
}

function parseSafeInt(value: unknown, fallback: number): number {
  if (typeof value === 'number' && Number.isFinite(value)) {
    return Math.trunc(value);
  }
  if (typeof value === 'string') {
    const trimmed = value.trim();
    if (/^-?\d+$/.test(trimmed)) {
      const parsed = Number.parseInt(trimmed, 10);
      if (Number.isFinite(parsed)) return parsed;
    }
  }
  return fallback;
}

function scalarToString(value: unknown): string {
  if (value === undefined || value === null) return '';
  if (typeof value === 'string') return value;
  if (typeof value === 'number' || typeof value === 'boolean' || typeof value === 'bigint') {
    return String(value);
  }
  try {
    return JSON.stringify(value);
  } catch {
    return '';
  }
}

function formatKeyValueMapLines(obj: unknown): string {
  if (!obj || typeof obj !== 'object' || Array.isArray(obj)) return '';
  return Object.entries(obj as Record<string, unknown>)
    .map(([k, v]) => `${k}=${scalarToString(v)}`)
    .join('\n');
}

interface NormalizedSecretRow {
  category: string;
  keyLabel: string;
  valueLabel: string;
  sourceLabel: string;
  searchText: string;
}

function normalizeSecretRow(item: JavaSecretItem): NormalizedSecretRow {
  const category = item.category || 'secret';
  const str = scalarToString;

  let keyLabel = '';
  let valueLabel = '';
  let sourceLabel = '';

  switch (category) {
    case 'env': {
      keyLabel = str(item.key) || str(item.property_source) || str(item.source) || 'env';
      valueLabel = str(item.value);
      sourceLabel = [str(item.source), str(item.property_source), str(item.context)]
        .filter(Boolean)
        .join(' · ');
      break;
    }
    case 'config_center': {
      keyLabel =
        [
          str(item.provider),
          str(item.data_id) || str(item.property_source) || str(item.app_id) || str(item.name),
          str(item.group),
          str(item.namespace),
        ]
          .filter(Boolean)
          .join(' / ') ||
        str(item.key) ||
        'config_center';
      const entriesLines = formatKeyValueMapLines(item.entries);
      const metaLines = [
        str(item.content),
        entriesLines,
        str(item.server_addr) ? `server_addr=${str(item.server_addr)}` : '',
        str(item.uri) ? `uri=${str(item.uri)}` : '',
        str(item.host) ? `host=${str(item.host)}${str(item.port) ? `:${str(item.port)}` : ''}` : '',
        str(item.username) ? `username=${str(item.username)}` : '',
        str(item.password) ? `password=${str(item.password)}` : '',
        str(item.token) ? `token=${str(item.token)}` : '',
        str(item.acl_token) ? `acl_token=${str(item.acl_token)}` : '',
        str(item.access_key) ? `access_key=${str(item.access_key)}` : '',
        str(item.secret_key) ? `secret_key=${str(item.secret_key)}` : '',
        str(item.value),
      ]
        .filter(Boolean)
        .join('\n');
      valueLabel = metaLines;
      sourceLabel = [
        str(item.provider),
        str(item.source),
        str(item.object_path) || str(item.context),
      ]
        .filter(Boolean)
        .join(' · ');
      break;
    }
    case 'jwt': {
      keyLabel =
        [
          str(item.kind),
          str(item.key) ||
            str(item.token_name) ||
            str(item.client_id) ||
            str(item.algorithm) ||
            str(item.source),
        ]
          .filter(Boolean)
          .join(' · ') || 'jwt';
      const secretParts: string[] = [];
      const mainSecret = str(item.secret);
      if (mainSecret) secretParts.push(mainSecret);
      if (str(item.client_secret) && str(item.client_secret) !== mainSecret) {
        secretParts.push(`client_secret=${str(item.client_secret)}`);
      }
      if (str(item.key_utf8) && str(item.key_utf8) !== mainSecret) {
        secretParts.push(`utf8=${str(item.key_utf8)}`);
      }
      if (str(item.key_base64) && str(item.key_base64) !== mainSecret) {
        secretParts.push(`base64=${str(item.key_base64)}`);
      }
      if (str(item.key_hex)) {
        secretParts.push(`hex=${str(item.key_hex)}`);
      }
      valueLabel = secretParts.join('\n');
      sourceLabel = [str(item.source), str(item.object_path) || str(item.context)]
        .filter(Boolean)
        .join(' · ');
      break;
    }
    case 'session': {
      keyLabel =
        [
          str(item.session_id) ? `sid=${str(item.session_id)}` : '',
          str(item.principal) ? `principal=${str(item.principal)}` : '',
          str(item.host) ? `host=${str(item.host)}` : '',
        ]
          .filter(Boolean)
          .join(' · ') || 'session';
      const attrLines = formatKeyValueMapLines(item.attributes);
      const fallbackSessionMeta = [
        str(item.valid) ? `valid=${str(item.valid)}` : '',
        str(item.creation_time) ? `created=${str(item.creation_time)}` : '',
        str(item.last_accessed_time || item.last_access_time)
          ? `last_access=${str(item.last_accessed_time || item.last_access_time)}`
          : '',
      ]
        .filter(Boolean)
        .join(' · ');
      valueLabel = attrLines || fallbackSessionMeta;
      sourceLabel = [str(item.provider), str(item.source)].filter(Boolean).join(' · ');
      break;
    }
    case 'cloud_aksk': {
      keyLabel =
        [str(item.provider), str(item.key) || str(item.access_key), str(item.endpoint)]
          .filter(Boolean)
          .join(' · ') || 'cloud_aksk';
      valueLabel =
        str(item.value) ||
        [
          str(item.access_key) ? `AK=${str(item.access_key)}` : '',
          str(item.secret_key) ? `SK=${str(item.secret_key)}` : '',
          str(item.session_token) ? `STS=${str(item.session_token)}` : '',
        ]
          .filter(Boolean)
          .join('\n');
      sourceLabel = [str(item.provider), str(item.source), str(item.object_path)]
        .filter(Boolean)
        .join(' · ');
      break;
    }
    case 'redis': {
      const endpoint =
        str(item.host) || str(item.url)
          ? `${str(item.host) || str(item.url)}${str(item.port) ? `:${str(item.port)}` : ''}`
          : '';
      const dbStr =
        item.database !== undefined && item.database !== null && str(item.database) !== ''
          ? `db=${str(item.database)}`
          : '';
      keyLabel =
        [str(item.redis_handle_id) || str(item.bean_name), endpoint, dbStr]
          .filter(Boolean)
          .join(' · ') || 'redis';
      const propLines = formatKeyValueMapLines(item.properties);
      valueLabel = [
        str(item.password) ? `password=${str(item.password)}` : '',
        str(item.username) ? `username=${str(item.username)}` : '',
        str(item.url) ? `url=${str(item.url)}` : '',
        item.ssl !== undefined ? `ssl=${String(parseBoolFlag(item.ssl))}` : '',
        propLines,
      ]
        .filter(Boolean)
        .join('\n');
      sourceLabel = [
        str(item.client_type) || str(item.source),
        str(item.bean_name),
        str(item.object_path) || str(item.context),
      ]
        .filter(Boolean)
        .join(' · ');
      break;
    }
    default: {
      keyLabel = str(item.key) || str(item.bean_name) || category;
      valueLabel = str(item.value) || formatKeyValueMapLines(item);
      sourceLabel = [str(item.provider), str(item.source)].filter(Boolean).join(' · ');
    }
  }

  let rawJson = '';
  try {
    rawJson = JSON.stringify(item);
  } catch {
    rawJson = '';
  }

  const searchText = [category, keyLabel, valueLabel, sourceLabel, str(item.raw_value), rawJson]
    .filter(Boolean)
    .join('\n')
    .toLowerCase();

  return {
    category,
    keyLabel,
    valueLabel,
    sourceLabel,
    searchText,
  };
}

function parseRedisCommandLine(raw: string): { command: string; args: string[] } | null {
  const tokens: string[] = [];
  let current = '';
  let quote: '"' | "'" | null = null;
  for (let i = 0; i < raw.length; i += 1) {
    const ch = raw[i];
    if (quote) {
      if (ch === '\\' && i + 1 < raw.length) {
        current += raw[i + 1];
        i += 1;
      } else if (ch === quote) {
        quote = null;
      } else {
        current += ch;
      }
      continue;
    }
    if (ch === '"' || ch === "'") {
      quote = ch;
      continue;
    }
    if (/\s/.test(ch)) {
      if (current.length > 0) {
        tokens.push(current);
        current = '';
      }
      continue;
    }
    current += ch;
  }
  if (current.length > 0) {
    tokens.push(current);
  }
  if (tokens.length === 0) return null;
  return { command: tokens[0], args: tokens.slice(1) };
}

interface Props {
  siteId: string;
  offlineCachedMode: boolean;
  onEnvelope: (env: JavaExecEnvelope) => void;
  onError: (msg: string | null) => void;
  onAfterRun?: () => void;
}

export const JavaExecSecretsPanel: React.FC<Props> = ({
  siteId,
  offlineCachedMode,
  onEnvelope,
  onError,
  onAfterRun,
}) => {
  const { t, locale } = useI18n();
  const [selectedCategories, setSelectedCategories] = useState<JavaSecretsScanCategory[]>(() =>
    SECRET_CATEGORIES.map((c) => c.id)
  );
  const [scanning, setScanning] = useState(false);
  const [scanData, setScanData] = useState<JavaSecretsScanData | null>(null);
  const [searchFilter, setSearchFilter] = useState('');

  // Redis console state (plaintext credentials by policy)
  const [selectedHandleId, setSelectedHandleId] = useState('');
  const [redisHost, setRedisHost] = useState('127.0.0.1');
  const [redisPort, setRedisPort] = useState('6379');
  const [redisUsername, setRedisUsername] = useState('');
  const [redisPassword, setRedisPassword] = useState('');
  const [redisDb, setRedisDb] = useState('0');
  const [redisSsl, setRedisSsl] = useState(false);
  const [redisMode, setRedisMode] = useState<'readonly' | 'exec'>('readonly');
  const [redisCmdLine, setRedisCmdLine] = useState('INFO');
  const [redisRunning, setRedisRunning] = useState(false);
  const [redisResult, setRedisResult] = useState<JavaRedisExecData | null>(null);
  const [redisDurationMs, setRedisDurationMs] = useState<number | null>(null);

  const mountedRef = useRef(true);
  const siteEpochRef = useRef(0);
  const scanAbortRef = useRef<AbortController | null>(null);
  const redisAbortRef = useRef<AbortController | null>(null);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      scanAbortRef.current?.abort();
      redisAbortRef.current?.abort();
    };
  }, []);

  useEffect(() => {
    siteEpochRef.current += 1;
    scanAbortRef.current?.abort();
    redisAbortRef.current?.abort();
    setScanning(false);
    setScanData(null);
    setSearchFilter('');
    setSelectedHandleId('');
    setRedisHost('127.0.0.1');
    setRedisPort('6379');
    setRedisUsername('');
    setRedisPassword('');
    setRedisDb('0');
    setRedisSsl(false);
    setRedisRunning(false);
    setRedisResult(null);
    setRedisDurationMs(null);
    return () => {
      scanAbortRef.current?.abort();
      redisAbortRef.current?.abort();
    };
  }, [siteId]);

  const controlsDisabled = offlineCachedMode;

  const toggleCategory = (cat: JavaSecretsScanCategory, checked: boolean) => {
    setSelectedCategories((prev) => {
      if (checked) {
        return prev.includes(cat) ? prev : [...prev, cat];
      }
      return prev.filter((item) => item !== cat);
    });
  };

  const applyRedisHandle = (handle: JavaRedisHandle) => {
    setSelectedHandleId(handle.redis_handle_id || '');
    if (handle.host) setRedisHost(handle.host);
    const parsedPort = parseSafeInt(handle.port, 0);
    if (parsedPort > 0) setRedisPort(String(parsedPort));
    if (handle.username !== undefined) setRedisUsername(handle.username || '');
    if (handle.password !== undefined) setRedisPassword(handle.password || '');
    if (handle.database !== undefined) {
      setRedisDb(String(Math.max(0, parseSafeInt(handle.database, 0))));
    }
    setRedisSsl(parseBoolFlag(handle.ssl));
  };

  const handleScanSecrets = async () => {
    if (controlsDisabled || scanning || selectedCategories.length === 0) return;
    scanAbortRef.current?.abort();
    const ctrl = new AbortController();
    scanAbortRef.current = ctrl;
    const epoch = siteEpochRef.current;
    setScanning(true);
    onError(null);
    try {
      const env = await api.harvestJavaExecSecrets(
        siteId,
        {
          categories: selectedCategories,
          max_items: 500,
        },
        ctrl.signal
      );
      if (!mountedRef.current || ctrl.signal.aborted || epoch !== siteEpochRef.current) return;
      onEnvelope(env);
      if (env.status === 'ok' && env.data) {
        setScanData(env.data);
        const handles = env.data.redis_handles ?? [];
        if (handles.length > 0 && !selectedHandleId) {
          applyRedisHandle(handles[0]);
        }
      } else if (env.error_message) {
        onError(env.error_message);
      }
      onAfterRun?.();
    } catch (err) {
      if (mountedRef.current && !ctrl.signal.aborted && epoch === siteEpochRef.current) {
        onError(formatErrorMessage(classifyError(err, locale), locale));
      }
    } finally {
      if (mountedRef.current && !ctrl.signal.aborted && epoch === siteEpochRef.current) {
        setScanning(false);
      }
    }
  };

  const handleExecRedis = async () => {
    if (controlsDisabled || redisRunning) return;
    const parsed = parseRedisCommandLine(redisCmdLine.trim());
    if (!parsed) {
      onError(t('je.redis_empty_cmd'));
      return;
    }
    redisAbortRef.current?.abort();
    const ctrl = new AbortController();
    redisAbortRef.current = ctrl;
    const epoch = siteEpochRef.current;
    setRedisRunning(true);
    onError(null);
    try {
      const portNum = parseSafeInt(redisPort, 0);
      const dbNum = parseSafeInt(redisDb, 0);
      const trimmedHandleId = selectedHandleId.trim();
      const payload = {
        redis_handle_id: trimmedHandleId || undefined,
        host: trimmedHandleId ? undefined : redisHost.trim() || undefined,
        port: !trimmedHandleId && portNum > 0 ? portNum : undefined,
        username: !trimmedHandleId && redisUsername.trim() ? redisUsername.trim() : undefined,
        password: !trimmedHandleId && redisPassword ? redisPassword : undefined,
        database: dbNum >= 0 ? dbNum : undefined,
        ssl: !trimmedHandleId ? redisSsl : undefined,
        command: parsed.command,
        args: parsed.args,
      };
      const env =
        redisMode === 'readonly'
          ? await api.inspectJavaExecRedis(siteId, payload, ctrl.signal)
          : await api.execJavaExecRedis(siteId, payload, ctrl.signal);
      if (!mountedRef.current || ctrl.signal.aborted || epoch !== siteEpochRef.current) return;
      onEnvelope(env);
      setRedisResult(env.data ?? null);
      setRedisDurationMs(typeof env.duration_ms === 'number' ? env.duration_ms : null);
      if (env.status === 'error' && env.error_message) {
        onError(env.error_message);
      }
      onAfterRun?.();
    } catch (err) {
      if (mountedRef.current && !ctrl.signal.aborted && epoch === siteEpochRef.current) {
        onError(formatErrorMessage(classifyError(err, locale), locale));
      }
    } finally {
      if (mountedRef.current && !ctrl.signal.aborted && epoch === siteEpochRef.current) {
        setRedisRunning(false);
      }
    }
  };

  const handleCopy = async (text: string) => {
    if (!text) return;
    if (await copyText(text)) {
      pushToast(t('je.copied_output'), 'success', 1600);
    }
  };

  const secretItems = useMemo<JavaSecretItem[]>(() => scanData?.items ?? [], [scanData?.items]);
  const redisHandles = useMemo<JavaRedisHandle[]>(
    () => scanData?.redis_handles ?? [],
    [scanData?.redis_handles]
  );

  const normalizedSecrets = useMemo(
    () =>
      secretItems.map((item) => ({
        item,
        normalized: normalizeSecretRow(item),
      })),
    [secretItems]
  );

  const filteredSecrets = useMemo(() => {
    if (selectedCategories.length === 0) {
      return [];
    }
    const needle = searchFilter.trim().toLowerCase();
    return normalizedSecrets.filter(({ item, normalized }) => {
      if (
        item.category &&
        SECRET_CATEGORIES.some((c) => c.id === item.category) &&
        !selectedCategories.includes(item.category as JavaSecretsScanCategory)
      ) {
        return false;
      }
      if (!needle) return true;
      return normalized.searchText.includes(needle);
    });
  }, [normalizedSecrets, searchFilter, selectedCategories]);

  const redisReplyText = useMemo(() => {
    if (!redisResult) return '';
    if (typeof redisResult.reply_text === 'string' && redisResult.reply_text.length > 0) {
      return redisResult.reply_text;
    }
    if (typeof redisResult.reply === 'string') {
      return redisResult.reply;
    }
    return JSON.stringify(redisResult.reply ?? redisResult, null, 2);
  }, [redisResult]);

  return (
    <div className="flex flex-col gap-3" data-testid="java-exec-secrets-panel">
      {/* Section 1: JVM Memory Secrets Harvester */}
      <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div className="flex flex-col gap-1">
            <h3 className="text-sm font-semibold text-foreground">{t('je.secrets_title')}</h3>
            <p className="text-xs text-muted-foreground">{t('je.secrets_desc')}</p>
          </div>
          <Button
            type="button"
            size="sm"
            disabled={controlsDisabled || scanning || selectedCategories.length === 0}
            onClick={() => void handleScanSecrets()}
            data-testid="java-exec-secrets-scan-btn"
          >
            {scanning ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <HugeiconsIcon icon={Search01Icon} strokeWidth={2} data-icon="inline-start" />
            )}
            <span>{scanning ? t('je.secrets_scanning') : t('je.secrets_scan_btn')}</span>
          </Button>
        </div>

        <div className="flex flex-wrap items-center gap-3">
          {SECRET_CATEGORIES.map((cat) => {
            const checked = selectedCategories.includes(cat.id);
            return (
              <label
                key={cat.id}
                className="flex cursor-pointer items-center gap-2 text-xs text-foreground"
              >
                <Checkbox
                  checked={checked}
                  disabled={controlsDisabled || scanning}
                  onCheckedChange={(next) => toggleCategory(cat.id, next)}
                  data-testid={`java-exec-secrets-cat-${cat.id}`}
                />
                <span>{t(cat.labelKey)}</span>
              </label>
            );
          })}
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2">
          <Input
            size="sm"
            className="max-w-sm"
            value={searchFilter}
            onChange={(e) => setSearchFilter(e.target.value)}
            aria-label={t('je.secrets_filter_ph')}
            placeholder={t('je.secrets_filter_ph')}
            data-testid="java-exec-secrets-filter-input"
          />
          {scanData && (
            <div className="flex flex-wrap items-center gap-2">
              <Badge variant="secondary" className="font-mono text-2xs">
                <span>{t('je.secrets_count_badge', { count: filteredSecrets.length })}</span>
              </Badge>
              {scanData.truncated && (
                <Badge variant="warning" className="text-2xs">
                  <span>{t('je.secrets_truncated')}</span>
                </Badge>
              )}
            </div>
          )}
        </div>

        {!scanData ? (
          <p className="text-xs text-muted-foreground">{t('je.secrets_empty')}</p>
        ) : filteredSecrets.length === 0 ? (
          <p className="text-xs text-muted-foreground">{t('je.secrets_no_matches')}</p>
        ) : (
          <ScrollArea
            orientation="both"
            className="max-h-96 rounded-md border border-border bg-background"
            viewportClassName="pe-4 pb-4"
          >
            <Table
              fixedLayout
              containerClassName="overflow-visible"
              className="min-w-[44rem] table-fixed"
            >
              <TableHeader>
                <TableRow>
                  <TableHead className="w-28">{t('je.secrets_col_category')}</TableHead>
                  <TableHead className="w-[26%]">{t('je.secrets_col_key')}</TableHead>
                  <TableHead>{t('je.secrets_col_value')}</TableHead>
                  <TableHead className="w-52">{t('je.secrets_col_source')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {filteredSecrets.map(({ item, normalized }, idx) => (
                  <TableRow
                    key={`${normalized.category}-${normalized.keyLabel}-${idx}`}
                    data-testid={`java-exec-secret-row-${idx}`}
                  >
                    <TableCell className="align-top">
                      <Badge variant="outline" className="font-mono text-3xs">
                        <span>{normalized.category}</span>
                      </Badge>
                    </TableCell>
                    <TableCell className="align-top font-mono text-xs break-all text-foreground">
                      {normalized.keyLabel}
                    </TableCell>
                    <TableCell className="align-top">
                      <div className="flex flex-col gap-1">
                        <div className="flex items-start justify-between gap-2">
                          <span className="min-w-0 flex-1 whitespace-pre-wrap font-mono text-xs break-all text-foreground">
                            {normalized.valueLabel || '-'}
                          </span>
                          {normalized.valueLabel && (
                            <Button
                              type="button"
                              size="icon-xs"
                              variant="ghost"
                              className="shrink-0"
                              aria-label={t('je.copy_output')}
                              onClick={() => void handleCopy(normalized.valueLabel)}
                            >
                              <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
                            </Button>
                          )}
                        </div>
                        {item.decrypted_via && (
                          <Badge variant="success" className="w-fit font-mono text-3xs">
                            <span>
                              {t('db.inspector_decrypted_via', { method: item.decrypted_via })}
                            </span>
                          </Badge>
                        )}
                        {item.raw_value && (
                          <span className="font-mono text-3xs break-all text-muted-foreground">
                            {t('je.secrets_raw_value', { raw: item.raw_value })}
                          </span>
                        )}
                      </div>
                    </TableCell>
                    <TableCell className="align-top font-mono text-2xs break-all text-muted-foreground">
                      {normalized.sourceLabel || '-'}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </ScrollArea>
        )}
      </section>

      {/* Section 2: Target-Side Redis Console */}
      <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div className="flex flex-col gap-1">
            <h3 className="text-sm font-semibold text-foreground">{t('je.redis_title')}</h3>
            <p className="text-xs text-muted-foreground">{t('je.redis_desc')}</p>
          </div>
          <SegmentedControl
            size="sm"
            value={redisMode}
            disabled={controlsDisabled || redisRunning}
            onValueChange={(next) => setRedisMode(next === 'exec' ? 'exec' : 'readonly')}
            data-testid="java-exec-redis-mode-control"
          >
            <SegmentedControlItem value="readonly">
              {t('je.redis_mode_readonly')}
            </SegmentedControlItem>
            <SegmentedControlItem value="exec">{t('je.redis_mode_exec')}</SegmentedControlItem>
          </SegmentedControl>
        </div>

        {redisHandles.length > 0 && (
          <div className="flex flex-col gap-2">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-xs font-medium text-foreground">
                {t('je.redis_handles_title', { count: redisHandles.length })}
              </span>
              {selectedHandleId && (
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  onClick={() => setSelectedHandleId('')}
                >
                  {t('je.redis_handle_manual')}
                </Button>
              )}
            </div>
            <div className="flex flex-wrap gap-2">
              {redisHandles.map((handle) => {
                const active = selectedHandleId === handle.redis_handle_id;
                const displayPort = parseSafeInt(handle.port, 6379);
                const displayDb = Math.max(0, parseSafeInt(handle.database, 0));
                const displaySsl = parseBoolFlag(handle.ssl);
                return (
                  <button
                    key={handle.redis_handle_id}
                    type="button"
                    disabled={controlsDisabled}
                    onClick={() => applyRedisHandle(handle)}
                    data-testid={`java-exec-redis-handle-${handle.redis_handle_id}`}
                    className={`flex flex-col gap-1 rounded-md border px-3 py-2 text-left text-xs transition-colors ${
                      active
                        ? 'border-primary bg-primary/10 text-foreground'
                        : 'border-border bg-muted/30 text-foreground hover:bg-muted/60'
                    }`}
                  >
                    <div className="flex items-center gap-2 font-mono font-semibold">
                      <span>{handle.bean_name || handle.redis_handle_id}</span>
                      {handle.client_type && (
                        <Badge variant="outline" className="text-3xs">
                          <span>{handle.client_type}</span>
                        </Badge>
                      )}
                      {displaySsl && (
                        <Badge variant="info" className="text-3xs">
                          <span>{t('je.redis_ssl_label')}</span>
                        </Badge>
                      )}
                    </div>
                    <div className="font-mono text-2xs text-muted-foreground">
                      {`${handle.host || '127.0.0.1'}:${displayPort} · db=${displayDb}${
                        handle.password ? ` · password=${handle.password}` : ''
                      }`}
                    </div>
                  </button>
                );
              })}
            </div>
          </div>
        )}

        {!selectedHandleId && (
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-6">
            <Field className="sm:col-span-2">
              <FieldLabel htmlFor="je-redis-host">{t('je.redis_host_ph')}</FieldLabel>
              <Input
                id="je-redis-host"
                size="sm"
                className="font-mono"
                value={redisHost}
                onChange={(e) => setRedisHost(e.target.value)}
                placeholder={t('je.redis_host_ph')}
                disabled={controlsDisabled || redisRunning}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="je-redis-port">{t('je.redis_port_ph')}</FieldLabel>
              <Input
                id="je-redis-port"
                size="sm"
                className="font-mono"
                value={redisPort}
                onChange={(e) => setRedisPort(e.target.value)}
                placeholder={t('je.redis_port_ph')}
                disabled={controlsDisabled || redisRunning}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="je-redis-user">{t('je.redis_username_ph')}</FieldLabel>
              <Input
                id="je-redis-user"
                size="sm"
                className="font-mono"
                value={redisUsername}
                onChange={(e) => setRedisUsername(e.target.value)}
                placeholder={t('je.redis_username_ph')}
                disabled={controlsDisabled || redisRunning}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="je-redis-pass">{t('je.redis_password_ph')}</FieldLabel>
              <Input
                id="je-redis-pass"
                type="text"
                size="sm"
                className="font-mono"
                value={redisPassword}
                onChange={(e) => setRedisPassword(e.target.value)}
                placeholder={t('je.redis_password_ph')}
                disabled={controlsDisabled || redisRunning}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="je-redis-db">{t('je.redis_db_ph')}</FieldLabel>
              <div className="flex items-center gap-2">
                <Input
                  id="je-redis-db"
                  size="sm"
                  className="font-mono"
                  value={redisDb}
                  onChange={(e) => setRedisDb(e.target.value)}
                  placeholder={t('je.redis_db_ph')}
                  disabled={controlsDisabled || redisRunning}
                />
                <label className="flex shrink-0 items-center gap-1 text-2xs text-muted-foreground">
                  <Switch
                    checked={redisSsl}
                    onCheckedChange={setRedisSsl}
                    disabled={controlsDisabled || redisRunning}
                  />
                  <span>{t('je.redis_ssl_label')}</span>
                </label>
              </div>
            </Field>
          </div>
        )}

        <div className="flex flex-col gap-2">
          <div className="flex flex-wrap items-end gap-2">
            <Field className="min-w-0 flex-1">
              <FieldLabel htmlFor="je-redis-cmd">{t('je.redis_cmd_label')}</FieldLabel>
              <Input
                id="je-redis-cmd"
                size="sm"
                className="font-mono"
                value={redisCmdLine}
                onChange={(e) => setRedisCmdLine(e.target.value)}
                placeholder={t('je.redis_cmd_ph')}
                disabled={controlsDisabled || redisRunning}
                data-testid="java-exec-redis-cmd-input"
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    e.preventDefault();
                    void handleExecRedis();
                  }
                }}
              />
            </Field>
            <Button
              type="button"
              size="sm"
              disabled={controlsDisabled || redisRunning}
              onClick={() => void handleExecRedis()}
              data-testid="java-exec-redis-run-btn"
            >
              {redisRunning ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <HugeiconsIcon icon={PlayIcon} strokeWidth={2} data-icon="inline-start" />
              )}
              <span>{redisRunning ? t('je.redis_running') : t('je.redis_run_btn')}</span>
            </Button>
          </div>

          <div className="flex flex-wrap items-center gap-2 text-2xs">
            <span className="text-muted-foreground">{t('je.redis_quick_cmds')}</span>
            {QUICK_REDIS_COMMANDS.map((cmd) => (
              <Button
                key={cmd}
                type="button"
                size="xs"
                variant="outline"
                disabled={controlsDisabled || redisRunning}
                onClick={() => setRedisCmdLine(cmd)}
              >
                <span className="font-mono">{cmd}</span>
              </Button>
            ))}
          </div>
        </div>

        {redisResult && (
          <div
            className="flex flex-col gap-2 rounded-md border border-border bg-muted/30 p-3"
            data-testid="java-exec-redis-result"
          >
            <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-semibold text-foreground">{t('je.redis_result_title')}</span>
                {redisResult.execution_mode && (
                  <Badge variant="outline" className="font-mono text-3xs">
                    <span>{redisResult.execution_mode}</span>
                  </Badge>
                )}
                {redisResult.reply_type && (
                  <Badge variant="secondary" className="font-mono text-3xs">
                    <span>{redisResult.reply_type}</span>
                  </Badge>
                )}
                {redisDurationMs !== null && (
                  <span className="font-mono text-2xs text-muted-foreground">
                    {`${redisDurationMs} ms`}
                  </span>
                )}
              </div>
              <Button
                type="button"
                size="xs"
                variant="ghost"
                onClick={() => void handleCopy(redisReplyText)}
              >
                <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                <span>{t('je.copy_output')}</span>
              </Button>
            </div>
            <ScrollArea
              variant="compact"
              className="max-h-72 rounded-md border border-border bg-background"
              viewportClassName="p-2"
            >
              <pre className="whitespace-pre-wrap break-all font-mono text-xs text-foreground">
                {redisReplyText}
              </pre>
            </ScrollArea>
          </div>
        )}
      </section>
    </div>
  );
};
