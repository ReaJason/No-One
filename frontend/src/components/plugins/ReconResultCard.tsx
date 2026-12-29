import React, { useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  AlertCircleIcon,
  ArrowDown01Icon,
  ArrowRight01Icon,
  CheckmarkCircle02Icon,
  Copy01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { ScrollArea } from '@/components/ui/scroll-area';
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
import type {
  DNSBulkItem,
  DNSBulkResult,
  DNSQueryResult,
  DNSRecord,
  ICMPProbeResult,
  MS17ProbeResult,
  NetBIOSProbeResult,
  OXIDProbeResult,
  SMBProbeResult,
  TCPProbeResult,
  UDPProbeResult,
} from '@/types';
import { RECON_ACTION_LABEL_KEY } from './reconUi';

export type ReconResultState =
  | { action: 'dns_bulk'; response: DNSBulkResult }
  | { action: 'dns_query'; response: DNSQueryResult }
  | { action: 'tcp_probe'; response: TCPProbeResult }
  | { action: 'icmp_probe'; response: ICMPProbeResult }
  | { action: 'udp_probe'; response: UDPProbeResult }
  | { action: 'smb_probe'; response: SMBProbeResult }
  | { action: 'netbios_probe'; response: NetBIOSProbeResult }
  | { action: 'oxid_probe'; response: OXIDProbeResult }
  | { action: 'ms17_probe'; response: MS17ProbeResult };

interface Props {
  state: ReconResultState;
}

const MS17_TRANSPORT_FAILURE_STATUSES = new Set([
  'refused',
  'timeout',
  'error',
  'dns_error',
  'unreachable',
  'connect_failed',
  'connection_refused',
  'network_error',
]);

function isMS17TransportFailure(result: MS17ProbeResult): boolean {
  const status = (result.status || '').trim().toLowerCase();
  if (MS17_TRANSPORT_FAILURE_STATUSES.has(status)) return true;
  return !result.smb1_negotiated && !result.pipe_probe_sent && Boolean(result.error_code);
}

export function resolveDNSBulkItemMetrics(item: DNSBulkItem): {
  rcode: number | undefined;
  addressCount: number | undefined;
} {
  const rcode =
    item.rcode !== undefined && item.rcode !== null
      ? item.rcode
      : item.rcode_name?.toUpperCase() === 'NOERROR' || item.status === 'ok'
        ? 0
        : undefined;
  const fallbackCount =
    item.addresses && item.addresses.length > 0
      ? item.addresses.length
      : item.answers && item.answers.length > 0
        ? item.answers.length
        : undefined;
  const addressCount =
    item.address_count !== undefined && item.address_count !== null
      ? item.address_count === 0 && fallbackCount !== undefined
        ? fallbackCount
        : item.address_count
      : fallbackCount;
  return { rcode, addressCount };
}

export function resolveDNSQueryAddressCount(result: DNSQueryResult): number | undefined {
  const fallbackCount =
    result.addresses && result.addresses.length > 0
      ? result.addresses.length
      : result.answers && result.answers.length > 0
        ? result.answers.length
        : undefined;
  if (result.address_count !== undefined && result.address_count !== null) {
    return result.address_count === 0 && fallbackCount !== undefined
      ? fallbackCount
      : result.address_count;
  }
  return fallbackCount;
}

function displayScalar(value: unknown, yes: string, no: string, empty: string): string {
  if (value === undefined || value === null || value === '') return empty;
  if (typeof value === 'boolean') return value ? yes : no;
  if (typeof value === 'object') return JSON.stringify(value) ?? empty;
  if (typeof value === 'symbol') return value.description ?? empty;
  if (typeof value === 'string') return value;
  if (typeof value === 'number' || typeof value === 'bigint') return value.toString();
  return empty;
}

const KeyValueRow: React.FC<{
  label: string;
  value: string;
  onCopy?: () => void;
}> = ({ label, value, onCopy }) => {
  const { t } = useI18n();
  return (
    <div className="flex items-start justify-between gap-3 border-b border-border/60 py-2 text-xs last:border-b-0">
      <span className="shrink-0 text-muted-foreground">{label}</span>
      <div className="flex min-w-0 items-center gap-2">
        <span className="min-w-0 break-all text-right font-mono text-2xs text-foreground select-text">
          {value}
        </span>
        {onCopy && (
          <Button
            type="button"
            size="icon-xs"
            variant="ghost"
            aria-label={t('common.copy')}
            onClick={onCopy}
          >
            <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
          </Button>
        )}
      </div>
    </div>
  );
};

const BlobBlock: React.FC<{
  label: string;
  value?: string;
  onCopy: (text: string) => void;
}> = ({ label, value, onCopy }) => {
  const { t } = useI18n();
  return (
    <div className="flex flex-col gap-1">
      <div className="flex items-center justify-between gap-2 text-2xs text-muted-foreground">
        <span>{label}</span>
        {value && (
          <Button
            type="button"
            size="icon-xs"
            variant="ghost"
            aria-label={t('common.copy')}
            onClick={() => onCopy(value)}
          >
            <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
          </Button>
        )}
      </div>
      <ScrollArea
        as="pre"
        orientation="both"
        className="max-h-48 rounded-md border border-border bg-muted/40"
        viewportClassName="p-3 pr-4 pb-4 font-mono text-2xs whitespace-pre-wrap break-all text-foreground"
        padContent={false}
      >
        {value || t('common.none')}
      </ScrollArea>
    </div>
  );
};

const StringList: React.FC<{ items?: string[] }> = ({ items }) => {
  const { t } = useI18n();
  if (!items || items.length === 0) {
    return <span className="text-2xs text-muted-foreground">{t('common.none')}</span>;
  }
  return (
    <div className="flex flex-col gap-1">
      {items.map((item, index) => (
        <code
          key={`${index}-${item}`}
          className="block break-all rounded-sm bg-muted/50 px-2 py-1 font-mono text-2xs text-foreground"
        >
          {item}
        </code>
      ))}
    </div>
  );
};

const RecordsTable: React.FC<{ records: DNSRecord[] }> = ({ records }) => {
  const { t } = useI18n();
  if (records.length === 0) {
    return <span className="text-2xs text-muted-foreground">{t('common.none')}</span>;
  }
  return (
    <ScrollArea
      orientation="both"
      className="max-h-56 rounded-md border border-border bg-background/40"
    >
      <Table containerClassName="overflow-visible" className="min-w-max text-2xs">
        <TableHeader className="bg-muted/40">
          <TableRow>
            <TableHead className="px-2 py-2">{t('plugins.recon_field_name')}</TableHead>
            <TableHead className="px-2 py-2">{t('plugins.recon_record_type')}</TableHead>
            <TableHead className="px-2 py-2">{t('plugins.recon_field_class')}</TableHead>
            <TableHead className="px-2 py-2">{t('plugins.recon_field_ttl')}</TableHead>
            <TableHead className="px-2 py-2">{t('plugins.recon_field_data')}</TableHead>
            <TableHead className="px-2 py-2">{t('plugins.recon_field_raw_hex')}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {records.map((record, index) => (
            <TableRow key={`${index}-${record.name}-${record.type}-${record.data}`}>
              <TableCell className="px-2 py-2 font-mono break-all text-foreground">
                {record.name}
              </TableCell>
              <TableCell className="px-2 py-2 font-mono text-foreground">{record.type}</TableCell>
              <TableCell className="px-2 py-2 font-mono text-foreground">
                {record.class || '-'}
              </TableCell>
              <TableCell className="px-2 py-2 font-mono tabular-nums text-foreground">
                {record.ttl}
              </TableCell>
              <TableCell className="max-w-80 px-2 py-2 font-mono whitespace-normal break-all text-foreground">
                {record.data}
              </TableCell>
              <TableCell className="max-w-80 px-2 py-2 font-mono whitespace-normal break-all text-foreground">
                {record.raw_hex || '-'}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </ScrollArea>
  );
};

const Section: React.FC<{ title?: string; children: React.ReactNode }> = ({ title, children }) => {
  return (
    <section className="flex flex-col gap-2 rounded-lg border border-border bg-muted/20 p-3">
      {title && <div className="text-xs font-semibold text-foreground">{title}</div>}
      {children}
    </section>
  );
};

export const ReconResultCard: React.FC<Props> = ({ state }) => {
  const { t } = useI18n();
  const [rawOpen, setRawOpen] = useState(false);
  const { action, response } = state;

  async function handleCopy(text: string) {
    const ok = await copyText(text);
    if (ok) {
      pushToast(t('common.copied'), 'success', 1800);
    } else {
      pushToast(t('common.copy_failed'), 'error');
    }
  }

  const scalar = (value: unknown) =>
    displayScalar(value, t('common.yes'), t('common.no'), t('common.none'));

  const errorRecord = response as { error_code?: string; error_message?: string };
  const hasError = Boolean(errorRecord.error_code || errorRecord.error_message);
  const rawJson = JSON.stringify(response, null, 2);

  function renderKV(label: string, value: unknown, options?: { copy?: boolean }) {
    const text = scalar(value);
    return (
      <KeyValueRow
        key={label}
        label={label}
        value={text}
        onCopy={
          options?.copy
            ? () => {
                void handleCopy(text);
              }
            : undefined
        }
      />
    );
  }

  function renderDNSQuery(result: DNSQueryResult) {
    return (
      <>
        <Section>
          <div className="flex flex-col">
            {renderKV(t('plugins.recon_field_query'), result.query)}
            {renderKV(t('plugins.recon_record_type'), result.record_type)}
            {renderKV(t('plugins.recon_field_resolver_mode'), result.resolver_mode)}
            {renderKV(t('plugins.recon_field_method'), result.method)}
            {renderKV(t('plugins.recon_server'), result.server)}
            {renderKV(t('plugins.recon_server_port'), result.server_port)}
            {renderKV(t('plugins.recon_field_status'), result.status)}
            {renderKV(t('plugins.recon_field_rcode'), result.rcode)}
            {renderKV(t('plugins.recon_field_rcode_name'), result.rcode_name)}
            {renderKV(t('plugins.recon_field_truncated'), result.truncated)}
            {renderKV(t('plugins.recon_field_address_count'), resolveDNSQueryAddressCount(result))}
            {renderKV(t('plugins.recon_field_duration'), `${result.duration_ms} ms`)}
          </div>
        </Section>
        <Section title={t('plugins.recon_section_answers')}>
          <RecordsTable records={result.answers} />
        </Section>
        <Section title={t('plugins.recon_field_addresses')}>
          <StringList items={result.addresses} />
        </Section>
        <Section title={t('plugins.recon_section_authorities')}>
          <RecordsTable records={result.authorities} />
        </Section>
        <Section title={t('plugins.recon_section_additionals')}>
          <RecordsTable records={result.additionals} />
        </Section>
        <BlobBlock
          label={t('plugins.recon_field_raw_response_hex')}
          value={result.raw_response_hex}
          onCopy={(text) => void handleCopy(text)}
        />
      </>
    );
  }

  function renderDNSBulk(result: DNSBulkResult) {
    return (
      <>
        <Section>
          <div className="flex flex-col">
            {renderKV(t('plugins.recon_record_type'), result.record_type)}
            {renderKV(t('plugins.recon_field_resolver_mode'), result.resolver_mode)}
            {renderKV(t('plugins.recon_field_method'), result.method)}
            {renderKV(t('plugins.recon_server'), result.server)}
            {renderKV(t('plugins.recon_server_port'), result.server_port)}
            {renderKV(t('plugins.recon_field_total'), result.total)}
            {renderKV(t('plugins.recon_field_resolved'), result.resolved)}
            {renderKV(t('plugins.recon_field_failed'), result.failed)}
            {renderKV(t('plugins.recon_field_duration'), `${result.duration_ms} ms`)}
          </div>
        </Section>
        <Section title={t('plugins.recon_section_results')}>
          <div className="flex flex-col gap-2">
            {result.results.map((item, index) => {
              const metrics = resolveDNSBulkItemMetrics(item);
              return (
                <div
                  key={`${index}-${item.name}`}
                  className="flex flex-col gap-2 rounded-md border border-border bg-background/50 p-3"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <code className="font-mono text-xs font-semibold break-all text-foreground">
                      {item.name}
                    </code>
                    <Badge
                      variant={item.status === 'ok' ? 'secondary' : 'outline'}
                      className="font-mono text-2xs"
                    >
                      {item.status}
                    </Badge>
                  </div>
                  <div className="flex flex-col">
                    {renderKV(t('plugins.recon_field_rcode'), metrics.rcode)}
                    {renderKV(t('plugins.recon_field_rcode_name'), item.rcode_name)}
                    {renderKV(t('plugins.recon_field_address_count'), metrics.addressCount)}
                    {renderKV(
                      t('plugins.recon_field_duration'),
                      item.duration_ms !== undefined ? `${item.duration_ms} ms` : undefined
                    )}
                    {renderKV(t('plugins.recon_field_error_code'), item.error_code)}
                    {renderKV(t('plugins.recon_field_error_message'), item.error_message)}
                  </div>
                  {item.addresses && item.addresses.length > 0 && (
                    <Section title={t('plugins.recon_field_addresses')}>
                      <StringList items={item.addresses} />
                    </Section>
                  )}
                  {item.answers && item.answers.length > 0 && (
                    <RecordsTable records={item.answers} />
                  )}
                </div>
              );
            })}
          </div>
        </Section>
      </>
    );
  }

  function renderUDP(result: UDPProbeResult) {
    return (
      <>
        <Section>
          <div className="flex flex-col">
            {renderKV(t('plugins.recon_host'), result.host)}
            {renderKV(t('plugins.recon_port'), result.port)}
            {renderKV(t('plugins.recon_field_status'), result.status)}
            {renderKV(t('plugins.recon_field_expect_response'), result.expect_response)}
            {renderKV(t('plugins.recon_field_response_received'), result.response_received)}
            {renderKV(t('plugins.recon_field_service'), result.service)}
            {renderKV(t('plugins.recon_field_source'), result.source)}
            {renderKV(t('plugins.recon_field_sent_bytes'), result.sent_bytes)}
            {result.sent_hex && (
              <KeyValueRow
                label={t('plugins.recon_field_sent_hex')}
                value={result.sent_hex}
                onCopy={() => void handleCopy(result.sent_hex || '')}
              />
            )}
            {renderKV(t('plugins.recon_field_response_bytes'), result.response_bytes)}
            {renderKV(t('plugins.recon_field_duration'), `${result.duration_ms} ms`)}
            {renderKV(t('plugins.recon_field_error_code'), result.error_code)}
            {renderKV(t('plugins.recon_field_error_message'), result.error_message)}
          </div>
        </Section>
        <BlobBlock
          label={t('plugins.recon_field_response_hex')}
          value={result.response_hex}
          onCopy={(text) => void handleCopy(text)}
        />
        <BlobBlock
          label={t('plugins.recon_field_response_base64')}
          value={result.response_base64}
          onCopy={(text) => void handleCopy(text)}
        />
        <BlobBlock
          label={t('plugins.recon_field_response_text')}
          value={result.response_text}
          onCopy={(text) => void handleCopy(text)}
        />
      </>
    );
  }

  function renderTCP(result: TCPProbeResult) {
    return (
      <>
        <Section>
          <div className="flex flex-col">
            {renderKV(t('plugins.recon_host'), result.host)}
            {renderKV(t('plugins.recon_port'), result.port)}
            {renderKV(t('plugins.recon_field_status'), result.status)}
            {renderKV(t('plugins.recon_field_reachable'), result.reachable)}
            {renderKV(t('plugins.recon_field_connected'), result.connected)}
            {renderKV(t('plugins.recon_field_latency'), `${result.latency_ms} ms`)}
            {renderKV(t('plugins.recon_field_local_address'), result.local_address)}
            {renderKV(t('plugins.recon_field_sent_bytes'), result.sent_bytes)}
            {renderKV(t('plugins.recon_field_read_response'), result.read_response)}
            {renderKV(t('plugins.recon_field_response_bytes'), result.response_bytes)}
            {renderKV(t('plugins.recon_field_response_truncated'), result.response_truncated)}
            {renderKV(t('plugins.recon_field_duration'), `${result.duration_ms} ms`)}
            {renderKV(t('plugins.recon_field_error_code'), result.error_code)}
            {renderKV(t('plugins.recon_field_error_message'), result.error_message)}
          </div>
        </Section>
        <BlobBlock
          label={t('plugins.recon_field_sent_hex')}
          value={result.sent_hex}
          onCopy={(text) => void handleCopy(text)}
        />
        <BlobBlock
          label={t('plugins.recon_field_response_hex')}
          value={result.response_hex}
          onCopy={(text) => void handleCopy(text)}
        />
        <BlobBlock
          label={t('plugins.recon_field_response_base64')}
          value={result.response_base64}
          onCopy={(text) => void handleCopy(text)}
        />
        <BlobBlock
          label={t('plugins.recon_field_response_text')}
          value={result.response_text}
          onCopy={(text) => void handleCopy(text)}
        />
      </>
    );
  }

  function renderICMP(result: ICMPProbeResult) {
    return (
      <>
        <Section>
          <div className="flex flex-col">
            {renderKV(t('plugins.recon_host'), result.host)}
            {renderKV(t('plugins.recon_field_status'), result.status)}
            {renderKV(t('plugins.recon_field_reachable'), result.reachable)}
            {renderKV(t('plugins.recon_field_method'), result.method)}
            {renderKV(t('plugins.recon_field_exit_code'), result.exit_code)}
            {renderKV(t('plugins.recon_field_latency'), `${result.latency_ms} ms`)}
            {renderKV(t('plugins.recon_field_output_truncated'), result.output_truncated)}
            {renderKV(t('plugins.recon_field_duration'), `${result.duration_ms} ms`)}
            {renderKV(t('plugins.recon_field_error_code'), result.error_code)}
            {renderKV(t('plugins.recon_field_error_message'), result.error_message)}
          </div>
        </Section>
        <BlobBlock
          label={t('plugins.recon_field_output')}
          value={result.output}
          onCopy={(text) => void handleCopy(text)}
        />
      </>
    );
  }

  function renderEvidence(evidence?: string[]) {
    if (!evidence) return null;
    return (
      <Section title={t('plugins.recon_section_evidence')}>
        <StringList items={evidence} />
      </Section>
    );
  }

  function renderSMB(result: SMBProbeResult) {
    return (
      <>
        <Section>
          <div className="flex flex-col">
            {renderKV(t('plugins.recon_host'), result.host)}
            {renderKV(t('plugins.recon_port'), result.port)}
            {renderKV(t('plugins.recon_field_status'), result.status)}
            {renderKV(t('plugins.recon_field_smb_version'), result.smb_version)}
            {renderKV(t('plugins.recon_field_dialect'), result.dialect)}
            {renderKV(t('plugins.recon_field_dialect_id'), result.dialect_id)}
            {renderKV(t('plugins.recon_field_smb_status'), result.smb_status)}
            {renderKV(t('plugins.recon_field_smb_status_hex'), result.smb_status_hex)}
            {renderKV(t('plugins.recon_field_signing_enabled'), result.signing_enabled)}
            {renderKV(t('plugins.recon_field_signing_required'), result.signing_required)}
            {renderKV(t('plugins.recon_field_server_guid'), result.server_guid)}
            {renderKV(t('plugins.recon_field_capabilities'), result.capabilities)}
            {renderKV(t('plugins.recon_field_max_transact_size'), result.max_transact_size)}
            {renderKV(t('plugins.recon_field_max_read_size'), result.max_read_size)}
            {renderKV(t('plugins.recon_field_max_write_size'), result.max_write_size)}
            {renderKV(t('plugins.recon_field_server_time'), result.server_time)}
            {renderKV(t('plugins.recon_field_duration'), `${result.duration_ms} ms`)}
            {renderKV(t('plugins.recon_field_error_code'), result.error_code)}
            {renderKV(t('plugins.recon_field_error_message'), result.error_message)}
          </div>
        </Section>
        {renderEvidence(result.evidence)}
        <BlobBlock
          label={t('plugins.recon_field_security_blob_hex')}
          value={result.security_blob_hex}
          onCopy={(text) => void handleCopy(text)}
        />
        <BlobBlock
          label={t('plugins.recon_field_request_hex')}
          value={result.request_hex}
          onCopy={(text) => void handleCopy(text)}
        />
        <BlobBlock
          label={t('plugins.recon_field_response_hex')}
          value={result.response_hex}
          onCopy={(text) => void handleCopy(text)}
        />
      </>
    );
  }

  function renderNetBIOS(result: NetBIOSProbeResult) {
    return (
      <>
        <Section>
          <div className="flex flex-col">
            {renderKV(t('plugins.recon_host'), result.host)}
            {renderKV(t('plugins.recon_port'), result.port)}
            {renderKV(t('plugins.recon_field_status'), result.status)}
            {renderKV(t('plugins.recon_field_transaction_id'), result.transaction_id)}
            {renderKV(t('plugins.recon_field_flags'), result.flags)}
            {renderKV(t('plugins.recon_field_name_count'), result.name_count)}
            {renderKV(t('plugins.recon_field_netbios_name'), result.netbios_name)}
            {renderKV(t('plugins.recon_field_workgroup'), result.workgroup)}
            {renderKV(t('plugins.recon_field_mac_address'), result.mac_address)}
            {renderKV(t('plugins.recon_field_source_ip'), result.source_ip)}
            {renderKV(t('plugins.recon_field_duration'), `${result.duration_ms} ms`)}
            {renderKV(t('plugins.recon_field_error_code'), result.error_code)}
            {renderKV(t('plugins.recon_field_error_message'), result.error_message)}
          </div>
        </Section>
        <Section title={t('plugins.recon_section_names')}>
          {!result.names || result.names.length === 0 ? (
            <span className="text-2xs text-muted-foreground">{t('common.none')}</span>
          ) : (
            <ScrollArea
              orientation="both"
              className="max-h-56 rounded-md border border-border bg-background/40"
            >
              <Table containerClassName="overflow-visible" className="min-w-max text-2xs">
                <TableHeader className="bg-muted/40">
                  <TableRow>
                    <TableHead className="px-2 py-2">{t('plugins.recon_field_name')}</TableHead>
                    <TableHead className="px-2 py-2">{t('plugins.recon_field_suffix')}</TableHead>
                    <TableHead className="px-2 py-2">{t('plugins.recon_field_flags')}</TableHead>
                    <TableHead className="px-2 py-2">{t('plugins.recon_field_group')}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {result.names.map((item, index) => (
                    <TableRow key={`${index}-${item.name}-${item.suffix}`}>
                      <TableCell className="px-2 py-2 font-mono break-all text-foreground">
                        {item.name}
                      </TableCell>
                      <TableCell className="px-2 py-2 font-mono tabular-nums text-foreground">
                        {item.suffix}
                      </TableCell>
                      <TableCell className="px-2 py-2 font-mono tabular-nums text-foreground">
                        {item.flags}
                      </TableCell>
                      <TableCell className="px-2 py-2 font-mono text-foreground">
                        {item.group ? t('common.yes') : t('common.no')}
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </ScrollArea>
          )}
        </Section>
        <Section title={t('plugins.recon_section_statistics')}>
          {!result.statistics || result.statistics.length === 0 ? (
            <span className="text-2xs text-muted-foreground">{t('common.none')}</span>
          ) : (
            <code className="block break-all font-mono text-2xs text-foreground">
              {result.statistics.join(', ')}
            </code>
          )}
        </Section>
        {renderEvidence(result.evidence)}
        <BlobBlock
          label={t('plugins.recon_field_request_hex')}
          value={result.request_hex}
          onCopy={(text) => void handleCopy(text)}
        />
        <BlobBlock
          label={t('plugins.recon_field_response_hex')}
          value={result.response_hex}
          onCopy={(text) => void handleCopy(text)}
        />
      </>
    );
  }

  function renderOXID(result: OXIDProbeResult) {
    return (
      <>
        <Section>
          <div className="flex flex-col">
            {renderKV(t('plugins.recon_host'), result.host)}
            {renderKV(t('plugins.recon_port'), result.port)}
            {renderKV(t('plugins.recon_field_status'), result.status)}
            {renderKV(t('plugins.recon_field_endpoint'), result.endpoint)}
            {renderKV(t('plugins.recon_field_interface_uuid'), result.interface_uuid)}
            {renderKV(t('plugins.recon_field_interface_version'), result.interface_version)}
            {renderKV(t('plugins.recon_field_binding_ack_result'), result.binding_ack_result)}
            {renderKV(t('plugins.recon_field_binding_ack_reason'), result.binding_ack_reason)}
            {renderKV(t('plugins.recon_field_server_alive'), result.server_alive)}
            {renderKV(t('plugins.recon_field_duration'), `${result.duration_ms} ms`)}
            {renderKV(t('plugins.recon_field_error_code'), result.error_code)}
            {renderKV(t('plugins.recon_field_error_message'), result.error_message)}
          </div>
        </Section>
        <Section title={t('plugins.recon_section_bindings')}>
          {!result.bindings || result.bindings.length === 0 ? (
            <span className="text-2xs text-muted-foreground">{t('common.none')}</span>
          ) : (
            <ScrollArea
              orientation="both"
              className="max-h-56 rounded-md border border-border bg-background/40"
            >
              <Table containerClassName="overflow-visible" className="min-w-max text-2xs">
                <TableHeader className="bg-muted/40">
                  <TableRow>
                    <TableHead className="px-2 py-2">{t('plugins.recon_field_protocol')}</TableHead>
                    <TableHead className="px-2 py-2">
                      {t('plugins.recon_field_network_address')}
                    </TableHead>
                    <TableHead className="px-2 py-2">{t('plugins.recon_port')}</TableHead>
                    <TableHead className="px-2 py-2">
                      {t('plugins.recon_field_annotation')}
                    </TableHead>
                    <TableHead className="px-2 py-2">
                      {t('plugins.recon_field_raw_tower')}
                    </TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {result.bindings.map((binding, index) => (
                    <TableRow
                      key={`${index}-${binding.protocol}-${binding.network_address}-${binding.port}`}
                    >
                      <TableCell className="px-2 py-2 font-mono text-foreground">
                        {scalar(binding.protocol)}
                      </TableCell>
                      <TableCell className="px-2 py-2 font-mono break-all text-foreground">
                        {scalar(binding.network_address)}
                      </TableCell>
                      <TableCell className="px-2 py-2 font-mono tabular-nums text-foreground">
                        {scalar(binding.port)}
                      </TableCell>
                      <TableCell className="px-2 py-2 font-mono break-all text-foreground">
                        {scalar(binding.annotation)}
                      </TableCell>
                      <TableCell className="px-2 py-2 font-mono break-all text-foreground">
                        {scalar(binding.raw_tower)}
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </ScrollArea>
          )}
        </Section>
        <Section title={t('plugins.recon_section_security_bindings')}>
          <StringList items={result.security_bindings} />
        </Section>
        {renderEvidence(result.evidence)}
        <BlobBlock
          label={t('plugins.recon_field_request_hex')}
          value={result.request_hex}
          onCopy={(text) => void handleCopy(text)}
        />
        <BlobBlock
          label={t('plugins.recon_field_response_hex')}
          value={result.response_hex}
          onCopy={(text) => void handleCopy(text)}
        />
      </>
    );
  }

  function renderMS17(result: MS17ProbeResult) {
    const notTested = result.vulnerable == null || isMS17TransportFailure(result);
    const vulnerableDisplay = notTested ? t('recon.ms17_not_tested') : scalar(result.vulnerable);
    const hasNtStatus =
      result.nt_status != null || Boolean(result.nt_status_hex) || Boolean(result.nt_status_name);

    return (
      <>
        <Section>
          <div className="flex flex-col">
            {renderKV(t('plugins.recon_host'), result.host)}
            {renderKV(t('plugins.recon_port'), result.port)}
            {renderKV(t('plugins.recon_field_status'), result.status)}
            <KeyValueRow label={t('plugins.recon_field_vulnerable')} value={vulnerableDisplay} />
            {renderKV(t('plugins.recon_field_access_denied'), result.access_denied)}
            {hasNtStatus &&
              result.nt_status != null &&
              renderKV(t('plugins.recon_field_nt_status'), result.nt_status)}
            {hasNtStatus &&
              result.nt_status_hex &&
              renderKV(t('plugins.recon_field_nt_status_hex'), result.nt_status_hex)}
            {hasNtStatus &&
              result.nt_status_name &&
              renderKV(t('plugins.recon_field_nt_status_name'), result.nt_status_name)}
            {renderKV(t('plugins.recon_field_smb1_negotiated'), result.smb1_negotiated)}
            {renderKV(t('plugins.recon_field_session_setup'), result.session_setup)}
            {renderKV(t('plugins.recon_field_tree_connect'), result.tree_connect)}
            {renderKV(t('plugins.recon_field_pipe_probe_sent'), result.pipe_probe_sent)}
            {renderKV(t('plugins.recon_field_duration'), `${result.duration_ms} ms`)}
            {renderKV(t('plugins.recon_field_error_code'), result.error_code)}
            {renderKV(t('plugins.recon_field_error_message'), result.error_message)}
          </div>
        </Section>
        <Section title={t('plugins.recon_section_frames')}>
          {!result.frames || result.frames.length === 0 ? (
            <span className="text-2xs text-muted-foreground">{t('common.none')}</span>
          ) : (
            <div className="flex flex-col gap-2">
              {result.frames.map((frame, index) => (
                <div
                  key={`${index}-${frame.step}`}
                  className="flex flex-col gap-2 rounded-md border border-border bg-background/50 p-3"
                >
                  <div className="flex flex-col">
                    {renderKV(t('plugins.recon_field_step'), frame.step)}
                    {renderKV(t('plugins.recon_field_status'), frame.status)}
                    {renderKV(t('plugins.recon_field_status_hex'), frame.status_hex)}
                    {renderKV(t('plugins.recon_field_detail'), frame.detail)}
                  </div>
                  <BlobBlock
                    label={t('plugins.recon_field_request_hex')}
                    value={frame.request_hex}
                    onCopy={(text) => void handleCopy(text)}
                  />
                  <BlobBlock
                    label={t('plugins.recon_field_response_hex')}
                    value={frame.response_hex}
                    onCopy={(text) => void handleCopy(text)}
                  />
                </div>
              ))}
            </div>
          )}
        </Section>
        {renderEvidence(result.evidence)}
        <BlobBlock
          label={t('plugins.recon_field_request_hex')}
          value={result.request_hex}
          onCopy={(text) => void handleCopy(text)}
        />
        <BlobBlock
          label={t('plugins.recon_field_response_hex')}
          value={result.response_hex}
          onCopy={(text) => void handleCopy(text)}
        />
      </>
    );
  }

  function renderBody() {
    switch (state.action) {
      case 'dns_bulk':
        return renderDNSBulk(state.response);
      case 'dns_query':
        return renderDNSQuery(state.response);
      case 'tcp_probe':
        return renderTCP(state.response);
      case 'icmp_probe':
        return renderICMP(state.response);
      case 'udp_probe':
        return renderUDP(state.response);
      case 'smb_probe':
        return renderSMB(state.response);
      case 'netbios_probe':
        return renderNetBIOS(state.response);
      case 'oxid_probe':
        return renderOXID(state.response);
      case 'ms17_probe':
        return renderMS17(state.response);
    }
  }

  const backend = (response as { backend?: string }).backend;
  const durationMs = (response as { duration_ms?: number }).duration_ms;
  const showVulnerableBadge =
    action === 'ms17_probe' &&
    state.response.vulnerable === true &&
    !isMS17TransportFailure(state.response);

  return (
    <div
      data-testid="recon-result-card"
      className="flex flex-col gap-3 rounded-3xl border border-border bg-card p-4"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <HugeiconsIcon
            icon={hasError ? AlertCircleIcon : CheckmarkCircle02Icon}
            strokeWidth={2}
            className={cn('size-4', hasError ? 'text-destructive' : 'text-status-ok')}
          />
          <span className="text-xs font-semibold text-foreground">
            {t('plugins.ext_latest_result')}
          </span>
          <Badge variant="outline" className="text-2xs">
            {t(RECON_ACTION_LABEL_KEY[action])}
          </Badge>
          {showVulnerableBadge && (
            <Badge variant="destructive" className="text-2xs">
              {t('plugins.recon_field_vulnerable')}
            </Badge>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-2 font-mono text-2xs text-muted-foreground">
          {backend && <span>{backend}</span>}
          {durationMs !== undefined && <span>{`${durationMs} ms`}</span>}
          <Button
            type="button"
            size="icon-xs"
            variant="ghost"
            aria-label={t('plugins.recon_copy_json')}
            onClick={() => void handleCopy(rawJson)}
          >
            <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
          </Button>
          <button
            type="button"
            className="inline-flex items-center gap-1 text-muted-foreground hover:text-foreground"
            onClick={() => setRawOpen((v) => !v)}
          >
            <HugeiconsIcon
              icon={rawOpen ? ArrowDown01Icon : ArrowRight01Icon}
              strokeWidth={2}
              className="size-3"
            />
            JSON
          </button>
        </div>
      </div>

      {hasError && (
        <Alert variant="destructive" data-testid="recon-result-error">
          <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
          <AlertDescription className="font-mono text-xs">
            {errorRecord.error_code ? `[${errorRecord.error_code}] ` : ''}
            {errorRecord.error_message || t('plugins.recon_failed')}
          </AlertDescription>
        </Alert>
      )}

      {renderBody()}

      {rawOpen && (
        <ScrollArea
          as="pre"
          orientation="both"
          className="max-h-60 rounded-md bg-muted/40"
          viewportClassName="p-3 pr-4 pb-4 font-mono text-2xs leading-relaxed text-foreground"
          padContent={false}
        >
          {rawJson}
        </ScrollArea>
      )}
    </div>
  );
};
