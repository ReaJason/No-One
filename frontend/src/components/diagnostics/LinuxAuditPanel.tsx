import React, { useCallback, useEffect, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  Copy01Icon,
  PlayIcon,
  RefreshIcon,
  Shield01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, formatErrorHint } from '@/api';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Field, FieldLabel } from '@/components/ui/field';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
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
import { useI18n } from '@/lib/i18n';
import { formatLocalDateTime } from '@/lib/time';
import type { LinuxAuditAction, LinuxAuditHistoryEntry, LinuxAuditReport } from '@/types';

interface Props {
  siteId: string;
  offlineCachedMode?: boolean;
  isLinuxTarget: boolean;
}

const AUDIT_ACTIONS: LinuxAuditAction[] = [
  'all',
  'capabilities',
  'mounts',
  'suid_sudo',
  'k8s_rbac',
  'cloud_imds',
];

function riskBadgeVariant(
  risk?: string
): 'destructive' | 'default' | 'secondary' | 'outline' | 'info' {
  switch ((risk || '').toLowerCase()) {
    case 'critical':
    case 'high':
      return 'destructive';
    case 'medium':
      return 'default';
    case 'low':
      return 'secondary';
    default:
      return 'outline';
  }
}

function resolveReportFromHistory(
  entry: LinuxAuditHistoryEntry | undefined
): LinuxAuditReport | null {
  if (!entry) return null;
  if (entry.report) return entry.report;
  if (entry.raw_json) {
    try {
      return JSON.parse(entry.raw_json) as LinuxAuditReport;
    } catch {
      return null;
    }
  }
  return null;
}

export const LinuxAuditPanel: React.FC<Props> = ({
  siteId,
  offlineCachedMode = false,
  isLinuxTarget,
}) => {
  const { t, locale } = useI18n();
  const [action, setAction] = useState<LinuxAuditAction>('all');
  const [probeK8sApi, setProbeK8sApi] = useState(true);
  const [probeImds, setProbeImds] = useState(true);
  const [running, setRunning] = useState(false);
  const [loadingHistory, setLoadingHistory] = useState(false);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [report, setReport] = useState<LinuxAuditReport | null>(null);
  const [history, setHistory] = useState<LinuxAuditHistoryEntry[]>([]);
  const [selectedHistoryId, setSelectedHistoryId] = useState('');
  const mountedRef = useRef(true);
  const siteGenRef = useRef(0);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      siteGenRef.current += 1;
    };
  }, []);

  const loadHistory = useCallback(
    async (signal?: AbortSignal) => {
      const gen = siteGenRef.current;
      setLoadingHistory(true);
      try {
        const res = await api.listLinuxAuditHistory(siteId, 20, signal);
        if (signal?.aborted || !mountedRef.current || siteGenRef.current !== gen) return;
        const entries = res.entries ?? [];
        setHistory(entries);
        if (entries.length > 0) {
          const first = entries[0];
          setSelectedHistoryId(first.id);
          const resolved = resolveReportFromHistory(first);
          if (resolved) setReport(resolved);
        }
      } catch {
        // ignore absent history in offline or pre-audit state
      } finally {
        if (!signal?.aborted && mountedRef.current && siteGenRef.current === gen) {
          setLoadingHistory(false);
        }
      }
    },
    [siteId]
  );

  useEffect(() => {
    siteGenRef.current += 1;
    setRunning(false);
    setLoadingHistory(false);
    setReport(null);
    setHistory([]);
    setSelectedHistoryId('');
    setErrorMsg(null);
    const ctrl = new AbortController();
    void loadHistory(ctrl.signal);
    return () => {
      siteGenRef.current += 1;
      ctrl.abort();
    };
  }, [siteId, loadHistory]);

  const handleRunAudit = async () => {
    if (offlineCachedMode || running) return;
    const gen = siteGenRef.current;
    setRunning(true);
    setErrorMsg(null);
    try {
      const res = await api.runLinuxAudit(siteId, {
        action,
        probe_k8s_api: probeK8sApi,
        probe_imds: probeImds,
      });
      if (!mountedRef.current || siteGenRef.current !== gen) return;
      setReport(res);
      await loadHistory();
      if (!mountedRef.current || siteGenRef.current !== gen) return;
      pushToast(t('diag.linux_audit_toast_done'), 'success');
    } catch (err) {
      if (!mountedRef.current || siteGenRef.current !== gen) return;
      setErrorMsg(formatErrorHint(err, locale));
    } finally {
      if (mountedRef.current && siteGenRef.current === gen) {
        setRunning(false);
      }
    }
  };

  const handleCopy = async (value: string) => {
    if (!value) return;
    const ok = await copyText(value);
    if (ok) pushToast(t('common.copied'), 'success', 1600);
  };

  const summary = report?.summary;
  const caps = report?.capabilities;
  const mounts = report?.mounts;
  const suidSudo = report?.suid_sudo;
  const k8s = report?.k8s_rbac;
  const imdsList = report?.cloud_imds ?? [];
  const findings = report?.findings ?? [];

  return (
    <div className="flex flex-col gap-4 pt-3" data-testid="linux-audit-panel">
      {!isLinuxTarget && (
        <Alert variant="warning">
          <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
          <AlertDescription>{t('diag.linux_audit_non_linux_notice')}</AlertDescription>
        </Alert>
      )}

      {/* Control Strip */}
      <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-col gap-1">
            <div className="flex items-center gap-2">
              <HugeiconsIcon icon={Shield01Icon} strokeWidth={2} className="size-4 text-primary" />
              <span className="text-sm font-semibold text-foreground">
                {t('diag.linux_audit_title')}
              </span>
            </div>
            <p className="text-xs text-muted-foreground">{t('diag.linux_audit_desc')}</p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={loadingHistory}
              onClick={() => void loadHistory()}
            >
              <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
              <span>{t('common.refresh')}</span>
            </Button>
            <Button
              type="button"
              size="sm"
              data-testid="linux-audit-run-btn"
              disabled={offlineCachedMode || running}
              onClick={() => void handleRunAudit()}
            >
              {running ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <HugeiconsIcon icon={PlayIcon} strokeWidth={2} data-icon="inline-start" />
              )}
              <span>{running ? t('diag.linux_audit_running') : t('diag.linux_audit_run_btn')}</span>
            </Button>
          </div>
        </div>

        <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
          <Field>
            <FieldLabel htmlFor="linux-audit-action">
              {t('diag.linux_audit_action_label')}
            </FieldLabel>
            <NativeSelect
              id="linux-audit-action"
              size="sm"
              className="w-full font-mono"
              data-testid="linux-audit-action-select"
              disabled={offlineCachedMode || running}
              value={action}
              onChange={(e) => setAction(e.target.value as LinuxAuditAction)}
            >
              {AUDIT_ACTIONS.map((act) => (
                <NativeSelectOption key={act} value={act}>
                  {t(`diag.linux_audit_act_${act}`)}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </Field>

          <Field>
            <FieldLabel htmlFor="linux-audit-history">
              {t('diag.linux_audit_history_label')}
            </FieldLabel>
            <NativeSelect
              id="linux-audit-history"
              size="sm"
              className="w-full font-mono"
              data-testid="linux-audit-history-select"
              disabled={history.length === 0}
              value={selectedHistoryId}
              onChange={(e) => {
                const id = e.target.value;
                setSelectedHistoryId(id);
                const found = history.find((item) => item.id === id);
                const resolved = resolveReportFromHistory(found);
                if (resolved) setReport(resolved);
              }}
            >
              {history.length === 0 ? (
                <NativeSelectOption value="">
                  {t('diag.linux_audit_history_empty')}
                </NativeSelectOption>
              ) : (
                history.map((item) => (
                  <NativeSelectOption key={item.id} value={item.id}>
                    {`${formatLocalDateTime(item.created_at)} · ${item.action} (${item.summary?.overall_risk || '-'})`}
                  </NativeSelectOption>
                ))
              )}
            </NativeSelect>
          </Field>

          <div className="flex flex-col justify-end gap-2">
            <Field orientation="horizontal">
              <Switch
                id="linux-audit-probe-k8s"
                checked={probeK8sApi}
                onCheckedChange={setProbeK8sApi}
                disabled={offlineCachedMode || running}
                data-testid="linux-audit-probe-k8s"
              />
              <FieldLabel htmlFor="linux-audit-probe-k8s" className="font-normal">
                {t('diag.linux_audit_probe_k8s')}
              </FieldLabel>
            </Field>
            <Field orientation="horizontal">
              <Switch
                id="linux-audit-probe-imds"
                checked={probeImds}
                onCheckedChange={setProbeImds}
                disabled={offlineCachedMode || running}
                data-testid="linux-audit-probe-imds"
              />
              <FieldLabel htmlFor="linux-audit-probe-imds" className="font-normal">
                {t('diag.linux_audit_probe_imds')}
              </FieldLabel>
            </Field>
          </div>
        </div>
      </section>

      {errorMsg && (
        <Alert variant="destructive" data-testid="linux-audit-error">
          <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
          <AlertDescription>{errorMsg}</AlertDescription>
        </Alert>
      )}

      {!report && !running && (
        <div className="rounded-xl border border-dashed border-border bg-card p-6 text-center text-xs text-muted-foreground">
          {t('diag.linux_audit_empty')}
        </div>
      )}

      {report && summary && (
        <div className="flex flex-col gap-4" data-testid="linux-audit-report">
          {/* Summary Strip */}
          <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-2">
                <Badge
                  variant={riskBadgeVariant(summary.overall_risk)}
                  data-testid="linux-audit-risk-badge"
                >
                  <span>
                    {t('diag.linux_audit_risk_badge', {
                      risk: summary.overall_risk.toUpperCase(),
                      score: String(summary.risk_score),
                    })}
                  </span>
                </Badge>
                <Badge variant="outline">
                  <span>
                    {t('diag.linux_audit_findings_count', {
                      count: String(summary.finding_count),
                    })}
                  </span>
                </Badge>
                {summary.is_container && (
                  <Badge variant="info">
                    <span>{summary.container_runtime || t('diag.linux_audit_container')}</span>
                  </Badge>
                )}
                {summary.k8s_detected && (
                  <Badge variant="secondary">
                    <span>{t('diag.linux_audit_k8s_badge')}</span>
                  </Badge>
                )}
              </div>
              <span className="font-mono text-2xs tabular-nums text-muted-foreground">
                {report.duration_ms} ms
              </span>
            </div>

            {summary.escape_vectors && summary.escape_vectors.length > 0 && (
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-2xs font-medium text-muted-foreground">
                  {t('diag.linux_audit_escape_vectors')}:
                </span>
                {summary.escape_vectors.map((vec) => (
                  <Badge key={vec} variant="destructive" className="font-mono text-2xs">
                    <span>{vec}</span>
                  </Badge>
                ))}
              </div>
            )}

            {findings.length > 0 && (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>{t('diag.linux_audit_col_severity')}</TableHead>
                    <TableHead>{t('diag.linux_audit_col_category')}</TableHead>
                    <TableHead>{t('diag.linux_audit_col_finding')}</TableHead>
                    <TableHead>{t('diag.linux_audit_col_evidence')}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {findings.map((f) => (
                    <TableRow key={f.id}>
                      <TableCell>
                        <Badge
                          variant={riskBadgeVariant(f.severity)}
                          className="font-mono text-3xs"
                        >
                          <span>{f.severity}</span>
                        </Badge>
                      </TableCell>
                      <TableCell className="font-mono text-2xs">{f.category}</TableCell>
                      <TableCell className="text-xs">
                        <div className="font-medium text-foreground">{f.title}</div>
                        <div className="text-2xs text-muted-foreground">{f.description}</div>
                      </TableCell>
                      <TableCell className="font-mono text-2xs break-all select-text">
                        {f.evidence || f.target || '-'}
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )}
          </section>

          {/* Capabilities Decode Matrix */}
          {caps && (
            <section
              data-testid="linux-audit-capabilities"
              className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4"
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-xs font-semibold text-foreground">
                  {t('diag.linux_audit_caps_title')}
                </span>
                <div className="flex flex-wrap items-center gap-2 font-mono text-2xs text-muted-foreground">
                  {caps.uid !== undefined && <span>{`UID=${caps.uid}`}</span>}
                  {caps.euid !== undefined && <span>{`EUID=${caps.euid}`}</span>}
                  {caps.no_new_privs !== undefined && (
                    <span>{`NoNewPrivs=${caps.no_new_privs}`}</span>
                  )}
                  {caps.seccomp !== undefined && <span>{`Seccomp=${caps.seccomp}`}</span>}
                  {caps.lsm_current && <span>{`LSM=${caps.lsm_current}`}</span>}
                </div>
              </div>

              {(caps.high_risk_caps?.length ?? 0) > 0 && (
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-2xs font-medium text-destructive">
                    {t('diag.linux_audit_high_risk_caps')}:
                  </span>
                  {caps.high_risk_caps!.map((cap) => (
                    <Badge key={cap} variant="destructive" className="font-mono text-3xs">
                      <span>{cap}</span>
                    </Badge>
                  ))}
                </div>
              )}

              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>{t('diag.linux_audit_cap_set')}</TableHead>
                    <TableHead>{t('diag.linux_audit_cap_hex')}</TableHead>
                    <TableHead>{t('diag.linux_audit_cap_decoded')}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {(
                    [
                      ['CapEff', caps.cap_eff_hex, caps.cap_eff],
                      ['CapPrm', caps.cap_prm_hex, caps.cap_prm],
                      ['CapInh', caps.cap_inh_hex, caps.cap_inh],
                      ['CapBnd', caps.cap_bnd_hex, caps.cap_bnd],
                      ['CapAmb', caps.cap_amb_hex, caps.cap_amb],
                    ] as const
                  ).map(([label, hexVal, items]) => (
                    <TableRow key={label}>
                      <TableCell className="font-mono text-xs font-semibold">{label}</TableCell>
                      <TableCell className="font-mono text-2xs">{hexVal || '-'}</TableCell>
                      <TableCell>
                        <div className="flex flex-wrap gap-1">
                          {items && items.length > 0 ? (
                            items.map((capName) => {
                              const isRisk = caps.high_risk_caps?.includes(capName);
                              return (
                                <Badge
                                  key={capName}
                                  variant={isRisk ? 'destructive' : 'outline'}
                                  className="font-mono text-3xs"
                                >
                                  <span>{capName}</span>
                                </Badge>
                              );
                            })
                          ) : (
                            <span className="text-2xs text-muted-foreground">-</span>
                          )}
                        </div>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </section>
          )}

          {/* Mount Escapes & Container Sockets */}
          {mounts && (
            <section
              data-testid="linux-audit-mounts"
              className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4"
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-xs font-semibold text-foreground">
                  {t('diag.linux_audit_mounts_title')}
                </span>
                <div className="flex items-center gap-2">
                  {mounts.privileged_container && (
                    <Badge variant="destructive">
                      <span>{t('diag.linux_audit_privileged_container')}</span>
                    </Badge>
                  )}
                  <Badge variant="outline" className="font-mono text-2xs">
                    <span>
                      {t('diag.linux_audit_dev_nodes', {
                        count: String(mounts.dev_node_count ?? 0),
                      })}
                    </span>
                  </Badge>
                </div>
              </div>

              {(mounts.sockets?.length ?? 0) > 0 && (
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>{t('diag.linux_audit_socket_path')}</TableHead>
                      <TableHead>{t('diag.linux_audit_socket_kind')}</TableHead>
                      <TableHead>{t('diag.linux_audit_socket_perms')}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {mounts.sockets!.map((sock) => (
                      <TableRow key={sock.path}>
                        <TableCell className="font-mono text-2xs break-all select-text">
                          {sock.path}
                        </TableCell>
                        <TableCell className="font-mono text-2xs">{sock.kind || '-'}</TableCell>
                        <TableCell>
                          <div className="flex flex-wrap gap-1">
                            <Badge
                              variant={sock.exists ? 'default' : 'outline'}
                              className="text-3xs"
                            >
                              <span>{sock.exists ? t('common.yes') : t('common.no')}</span>
                            </Badge>
                            {sock.readable && (
                              <Badge variant="secondary" className="text-3xs">
                                <span>R</span>
                              </Badge>
                            )}
                            {sock.writable && (
                              <Badge variant="destructive" className="text-3xs">
                                <span>W</span>
                              </Badge>
                            )}
                          </div>
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              )}

              {(mounts.sensitive_mounts?.length ?? 0) > 0 && (
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>{t('diag.linux_audit_mount_point')}</TableHead>
                      <TableHead>{t('diag.linux_audit_mount_source')}</TableHead>
                      <TableHead>{t('diag.linux_audit_mount_fs')}</TableHead>
                      <TableHead>{t('diag.linux_audit_mount_reason')}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {mounts.sensitive_mounts!.map((m, idx) => (
                      <TableRow key={`${m.mount_point}-${idx}`}>
                        <TableCell className="font-mono text-2xs break-all">
                          {m.mount_point}
                        </TableCell>
                        <TableCell className="font-mono text-2xs break-all">
                          {m.mount_source || m.root}
                        </TableCell>
                        <TableCell className="font-mono text-2xs">
                          {m.fs_type}
                          {m.writable ? ' (rw)' : ''}
                        </TableCell>
                        <TableCell className="text-2xs">{m.reason || '-'}</TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              )}
            </section>
          )}

          {/* SUID / Sudoers / Cron */}
          {suidSudo && (
            <section
              data-testid="linux-audit-suid-sudo"
              className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4"
            >
              <span className="text-xs font-semibold text-foreground">
                {t('diag.linux_audit_suid_sudo_title')}
              </span>

              {(suidSudo.risky_sudo_rules?.length ?? 0) > 0 && (
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>{t('diag.linux_audit_sudo_source')}</TableHead>
                      <TableHead>{t('diag.linux_audit_sudo_rule')}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {suidSudo.risky_sudo_rules!.map((rule, idx) => (
                      <TableRow key={`${rule.source}-${idx}`}>
                        <TableCell className="font-mono text-2xs">{rule.source}</TableCell>
                        <TableCell className="font-mono text-2xs break-all select-text">
                          {rule.raw_line}
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              )}

              {((suidSudo.gtfobins?.length ?? 0) > 0 || (suidSudo.suid_files?.length ?? 0) > 0) && (
                <div className="flex flex-wrap gap-1">
                  {(suidSudo.gtfobins?.length
                    ? suidSudo.gtfobins
                    : (suidSudo.suid_files ?? [])
                  ).map((bin) => (
                    <Badge
                      key={bin.path}
                      variant={bin.gtfobin ? 'destructive' : 'outline'}
                      className="font-mono text-3xs"
                    >
                      <span>
                        {bin.path}
                        {bin.mode_octal ? ` (${bin.mode_octal})` : ''}
                      </span>
                    </Badge>
                  ))}
                </div>
              )}

              {suidSudo.sudoers_raw && (
                <div className="flex flex-col gap-1">
                  <span className="text-2xs font-medium text-muted-foreground">/etc/sudoers</span>
                  <ScrollArea
                    variant="compact"
                    className="max-h-40 rounded-md border border-border bg-muted/30"
                    viewportClassName="p-2"
                  >
                    <pre className="whitespace-pre-wrap break-all font-mono text-2xs select-text">
                      {suidSudo.sudoers_raw}
                    </pre>
                  </ScrollArea>
                </div>
              )}

              {suidSudo.ld_so_preload && (
                <div className="flex flex-col gap-1">
                  <span className="text-2xs font-medium text-muted-foreground">
                    /etc/ld.so.preload
                  </span>
                  <pre className="whitespace-pre-wrap break-all rounded-md border border-border bg-muted/30 p-2 font-mono text-2xs select-text">
                    {suidSudo.ld_so_preload}
                  </pre>
                </div>
              )}
            </section>
          )}

          {/* K8s RBAC & Plaintext SA Token */}
          {k8s && k8s.detected && (
            <section
              data-testid="linux-audit-k8s"
              className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4"
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-xs font-semibold text-foreground">
                  {t('diag.linux_audit_k8s_title')}
                </span>
                <div className="flex flex-wrap items-center gap-2">
                  {k8s.namespace && (
                    <Badge variant="outline" className="font-mono text-3xs">
                      <span>ns: {k8s.namespace}</span>
                    </Badge>
                  )}
                  <Badge variant={k8s.api_reachable ? 'default' : 'secondary'} className="text-3xs">
                    <span>
                      {k8s.api_reachable
                        ? `${k8s.api_host || 'api'}:${k8s.api_port || '443'}`
                        : t('diag.linux_audit_unreachable')}
                    </span>
                  </Badge>
                </div>
              </div>

              {k8s.token && (
                <div className="flex flex-col gap-1">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-2xs font-medium text-muted-foreground">
                      {t('diag.linux_audit_k8s_token')}
                    </span>
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      onClick={() => void handleCopy(k8s.token || '')}
                    >
                      <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                      <span>{t('common.copy')}</span>
                    </Button>
                  </div>
                  <ScrollArea
                    variant="compact"
                    className="max-h-28 rounded-md border border-border bg-muted/30"
                    viewportClassName="p-2"
                  >
                    <pre
                      data-testid="linux-audit-k8s-token"
                      className="whitespace-pre-wrap break-all font-mono text-2xs select-text"
                    >
                      {k8s.token}
                    </pre>
                  </ScrollArea>
                </div>
              )}

              {k8s.ca_crt && (
                <div className="flex flex-col gap-1">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-2xs font-medium text-muted-foreground">ca.crt</span>
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      onClick={() => void handleCopy(k8s.ca_crt || '')}
                    >
                      <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                      <span>{t('common.copy')}</span>
                    </Button>
                  </div>
                  <ScrollArea
                    variant="compact"
                    className="max-h-28 rounded-md border border-border bg-muted/30"
                    viewportClassName="p-2"
                  >
                    <pre className="whitespace-pre-wrap break-all font-mono text-2xs select-text">
                      {k8s.ca_crt}
                    </pre>
                  </ScrollArea>
                </div>
              )}

              {(k8s.access_checks?.length ?? 0) > 0 && (
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>{t('diag.linux_audit_k8s_verb')}</TableHead>
                      <TableHead>{t('diag.linux_audit_k8s_resource')}</TableHead>
                      <TableHead>{t('diag.linux_audit_k8s_allowed')}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {k8s.access_checks!.map((chk, idx) => (
                      <TableRow key={`${chk.verb}-${chk.resource}-${idx}`}>
                        <TableCell className="font-mono text-2xs">{chk.verb}</TableCell>
                        <TableCell className="font-mono text-2xs">
                          {chk.resource}
                          {chk.subresource ? `/${chk.subresource}` : ''}
                        </TableCell>
                        <TableCell>
                          <Badge
                            variant={chk.allowed ? 'destructive' : 'outline'}
                            className="text-3xs"
                          >
                            <span>{chk.allowed ? t('common.yes') : t('common.no')}</span>
                          </Badge>
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              )}
            </section>
          )}

          {/* Cloud IMDS Plaintext Credentials (zero redaction) */}
          {imdsList.length > 0 && (
            <section
              data-testid="linux-audit-imds"
              className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4"
            >
              <span className="text-xs font-semibold text-foreground">
                {t('diag.linux_audit_imds_title')}
              </span>
              {imdsList.map((imds, idx) => (
                <div
                  key={`${imds.provider}-${idx}`}
                  data-testid={`linux-audit-imds-card-${imds.provider}`}
                  className={cn(
                    'flex flex-col gap-2 rounded-lg border p-3 text-xs',
                    imds.access_key_id || imds.secret_access_key
                      ? 'border-destructive/40 bg-destructive/5'
                      : 'border-border bg-muted/20'
                  )}
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="font-mono font-semibold text-foreground">
                        {imds.provider}
                      </span>
                      {imds.version && (
                        <Badge variant="outline" className="font-mono text-3xs">
                          <span>{imds.version}</span>
                        </Badge>
                      )}
                      <Badge
                        variant={imds.reachable ? 'default' : 'secondary'}
                        className="text-3xs"
                      >
                        <span>
                          {imds.reachable
                            ? t('diag.linux_audit_reachable')
                            : t('diag.linux_audit_unreachable')}
                        </span>
                      </Badge>
                    </div>
                    {imds.iam_role && (
                      <span className="font-mono text-2xs text-muted-foreground">
                        {imds.iam_role}
                      </span>
                    )}
                  </div>

                  {imds.access_key_id && (
                    <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border/60 bg-background px-2 py-1 font-mono text-2xs">
                      <span className="text-muted-foreground">AccessKeyId:</span>
                      <span className="break-all select-text text-foreground">
                        {imds.access_key_id}
                      </span>
                    </div>
                  )}
                  {imds.secret_access_key && (
                    <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border/60 bg-background px-2 py-1 font-mono text-2xs">
                      <span className="text-muted-foreground">SecretAccessKey:</span>
                      <span className="break-all select-text text-foreground">
                        {imds.secret_access_key}
                      </span>
                    </div>
                  )}
                  {imds.session_token && (
                    <div className="flex flex-col gap-1 rounded-md border border-border/60 bg-background p-2 font-mono text-2xs">
                      <span className="text-muted-foreground">SessionToken:</span>
                      <pre className="whitespace-pre-wrap break-all select-text text-foreground">
                        {imds.session_token}
                      </pre>
                    </div>
                  )}
                  {imds.imdsv2_token && (
                    <div className="flex flex-col gap-1 rounded-md border border-border/60 bg-background p-2 font-mono text-2xs">
                      <span className="text-muted-foreground">
                        {t('diag.linux_audit_imdsv2_token')}
                      </span>
                      <pre className="whitespace-pre-wrap break-all select-text text-foreground">
                        {imds.imdsv2_token}
                      </pre>
                    </div>
                  )}
                  {imds.user_data && (
                    <div className="flex flex-col gap-1 rounded-md border border-border/60 bg-background p-2 font-mono text-2xs">
                      <span className="text-muted-foreground">UserData:</span>
                      <pre className="whitespace-pre-wrap break-all select-text text-foreground">
                        {imds.user_data}
                      </pre>
                    </div>
                  )}
                  {imds.credentials_json && (
                    <ScrollArea
                      variant="compact"
                      className="max-h-36 rounded-md border border-border bg-background"
                      viewportClassName="p-2"
                    >
                      <pre className="whitespace-pre-wrap break-all font-mono text-3xs select-text text-foreground">
                        {imds.credentials_json}
                      </pre>
                    </ScrollArea>
                  )}
                </div>
              ))}
            </section>
          )}
        </div>
      )}
    </div>
  );
};
