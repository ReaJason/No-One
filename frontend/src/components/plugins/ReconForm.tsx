import React, { useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Cancel01Icon, PlayIcon } from '@hugeicons/core-free-icons';

import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import {
  NativeSelect,
  NativeSelectOptGroup,
  NativeSelectOption,
} from '@/components/ui/native-select';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Spinner } from '@/components/ui/spinner';
import { Textarea } from '@/components/ui/textarea';
import { useI18n } from '@/lib/i18n';
import {
  MAX_DNS_BULK_CONCURRENCY,
  MAX_DNS_BULK_NAMES,
  MAX_DNS_TIMEOUT_MS,
  MAX_ICMP_TIMEOUT_MS,
  MAX_PROBE_TIMEOUT_MS,
  MAX_TCP_MAX_BYTES,
  MAX_TCP_PAYLOAD_BYTES,
  MAX_TCP_TIMEOUT_MS,
  MAX_UDP_MAX_BYTES,
  MAX_UDP_PAYLOAD_BYTES,
  MAX_UDP_TIMEOUT_MS,
  MIN_DNS_TIMEOUT_MS,
  MIN_ICMP_TIMEOUT_MS,
  MIN_PROBE_TIMEOUT_MS,
  MIN_TCP_MAX_BYTES,
  MIN_TCP_TIMEOUT_MS,
  MIN_UDP_MAX_BYTES,
  MIN_UDP_TIMEOUT_MS,
  PROBE_DEFAULTS,
  RECON_RESOLVER_MODES,
  RECON_RECORD_TYPES,
  buildDNSBulkRequest,
  buildDNSQueryRequest,
  buildHostPortProbeRequest,
  buildICMPProbeRequest,
  buildTCPProbeRequest,
  buildUDPProbeRequest,
  type HostProbeAction,
  type ReconBuildErrorCode,
} from '@/lib/recon';
import type {
  ReconAction,
  ReconDNSBulkRequest,
  ReconDNSQueryRequest,
  ReconHostPortRequest,
  ReconICMPProbeRequest,
  ReconTCPProbeRequest,
  ReconUDPProbeRequest,
} from '@/types';
import { RECON_ACTION_LABEL_KEY, RECON_BUILD_ERROR_KEY } from './reconUi';

const RECON_DNS_ACTIONS: readonly ReconAction[] = ['dns_bulk', 'dns_query'];
const RECON_NETWORK_ACTIONS: readonly ReconAction[] = ['tcp_probe', 'icmp_probe', 'udp_probe'];
const RECON_SERVICE_ACTIONS: readonly ReconAction[] = [
  'smb_probe',
  'netbios_probe',
  'oxid_probe',
  'ms17_probe',
];

export type ReconFormSubmitPayload =
  | { action: 'dns_bulk'; request: ReconDNSBulkRequest }
  | { action: 'dns_query'; request: ReconDNSQueryRequest }
  | { action: 'tcp_probe'; request: ReconTCPProbeRequest }
  | { action: 'icmp_probe'; request: ReconICMPProbeRequest }
  | { action: 'udp_probe'; request: ReconUDPProbeRequest }
  | { action: HostProbeAction; request: ReconHostPortRequest };

interface Props {
  disabled: boolean;
  executing: boolean;
  onExecute: (payload: ReconFormSubmitPayload) => void;
  onCancel?: () => void;
}

type UDPPayloadMode = 'none' | 'hex' | 'text';
type TCPPayloadMode = 'none' | 'hex' | 'text';

interface FormErrorState {
  code: ReconBuildErrorCode;
  detail?: string;
}

function isHostProbeAction(action: ReconAction): action is HostProbeAction {
  return action in PROBE_DEFAULTS;
}

export const ReconForm: React.FC<Props> = ({ disabled, executing, onExecute, onCancel }) => {
  const { t } = useI18n();
  const [action, setAction] = useState<ReconAction>('dns_bulk');
  const [formError, setFormError] = useState<FormErrorState | null>(null);
  const [targetHost, setTargetHost] = useState('127.0.0.1');

  const [bulkNamesText, setBulkNamesText] = useState('localhost');
  const [dnsName, setDnsName] = useState('localhost');
  const [recordType, setRecordType] = useState('A');
  const [resolverMode, setResolverMode] = useState('dns');
  const [server, setServer] = useState('');
  const [serverPort, setServerPort] = useState('53');
  const [dnsTimeoutMs, setDnsTimeoutMs] = useState('3000');
  const [concurrency, setConcurrency] = useState('8');

  const [tcpPort, setTcpPort] = useState('80');
  const [tcpPayloadMode, setTcpPayloadMode] = useState<TCPPayloadMode>('none');
  const [tcpPayloadHex, setTcpPayloadHex] = useState('');
  const [tcpPayloadText, setTcpPayloadText] = useState('');
  const [tcpReadResponse, setTcpReadResponse] = useState(true);
  const [tcpTimeoutMs, setTcpTimeoutMs] = useState('3000');
  const [tcpMaxBytes, setTcpMaxBytes] = useState('8192');

  const [icmpTimeoutMs, setIcmpTimeoutMs] = useState('3000');

  const [udpPort, setUdpPort] = useState('53');
  const [payloadMode, setPayloadMode] = useState<UDPPayloadMode>('none');
  const [payloadHex, setPayloadHex] = useState('');
  const [payloadText, setPayloadText] = useState('');
  const [expectResponse, setExpectResponse] = useState(true);
  const [udpTimeoutMs, setUdpTimeoutMs] = useState('1500');
  const [udpMaxBytes, setUdpMaxBytes] = useState('4096');

  const [probePort, setProbePort] = useState('');
  const [probeTimeoutMs, setProbeTimeoutMs] = useState('');

  function handleActionChange(next: ReconAction) {
    setAction(next);
    setFormError(null);
  }

  function handleResolverModeChange(next: string) {
    setResolverMode(next);
    if (next === 'system') {
      setServer('');
      setServerPort('');
    }
  }

  function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setFormError(null);

    if (action === 'dns_bulk') {
      const built = buildDNSBulkRequest({
        namesText: bulkNamesText,
        recordType,
        resolverMode,
        server,
        serverPort,
        timeoutMs: dnsTimeoutMs,
        concurrency,
      });
      if (!built.ok) {
        setFormError({ code: built.errorCode, detail: built.detail });
        return;
      }
      onExecute({ action: 'dns_bulk', request: built.request });
      return;
    }
    if (action === 'dns_query') {
      const built = buildDNSQueryRequest({
        name: dnsName,
        recordType,
        resolverMode,
        server,
        serverPort,
        timeoutMs: dnsTimeoutMs,
      });
      if (!built.ok) {
        setFormError({ code: built.errorCode, detail: built.detail });
        return;
      }
      onExecute({ action: 'dns_query', request: built.request });
      return;
    }
    if (action === 'tcp_probe') {
      const built = buildTCPProbeRequest({
        host: targetHost,
        port: tcpPort,
        payloadMode: tcpPayloadMode,
        payloadHex: tcpPayloadHex,
        payloadText: tcpPayloadText,
        readResponse: tcpReadResponse,
        timeoutMs: tcpTimeoutMs,
        maxBytes: tcpMaxBytes,
      });
      if (!built.ok) {
        setFormError({ code: built.errorCode, detail: built.detail });
        return;
      }
      onExecute({ action: 'tcp_probe', request: built.request });
      return;
    }
    if (action === 'icmp_probe') {
      const built = buildICMPProbeRequest({
        host: targetHost,
        timeoutMs: icmpTimeoutMs,
      });
      if (!built.ok) {
        setFormError({ code: built.errorCode, detail: built.detail });
        return;
      }
      onExecute({ action: 'icmp_probe', request: built.request });
      return;
    }
    if (action === 'udp_probe') {
      const built = buildUDPProbeRequest({
        host: targetHost,
        port: udpPort,
        payloadMode,
        payloadHex,
        payloadText,
        expectResponse,
        timeoutMs: udpTimeoutMs,
        maxBytes: udpMaxBytes,
      });
      if (!built.ok) {
        setFormError({ code: built.errorCode, detail: built.detail });
        return;
      }
      onExecute({ action: 'udp_probe', request: built.request });
      return;
    }
    if (isHostProbeAction(action)) {
      const built = buildHostPortProbeRequest(action, {
        host: targetHost,
        port: probePort,
        timeoutMs: probeTimeoutMs,
      });
      if (!built.ok) {
        setFormError({ code: built.errorCode, detail: built.detail });
        return;
      }
      onExecute({ action, request: built.request });
      return;
    }
    setFormError({ code: 'unknown_action' });
  }

  const canSubmit = !disabled && !executing;
  const hostDefaults = isHostProbeAction(action) ? PROBE_DEFAULTS[action] : null;

  return (
    <form
      onSubmit={handleSubmit}
      className="flex flex-col gap-4"
      data-testid="plugin-form-net.recon"
    >
      <FieldGroup>
        <Field>
          <FieldLabel htmlFor="recon-action">{t('plugins.recon_action')}</FieldLabel>
          <NativeSelect
            id="recon-action"
            size="sm"
            data-testid="plugin-recon-action"
            value={action}
            onChange={(e) => handleActionChange(e.target.value as ReconAction)}
            disabled={disabled || executing}
          >
            <NativeSelectOptGroup label={t('diag.cap_dns')}>
              {RECON_DNS_ACTIONS.map((item) => (
                <NativeSelectOption key={item} value={item}>
                  {t(RECON_ACTION_LABEL_KEY[item])}
                </NativeSelectOption>
              ))}
            </NativeSelectOptGroup>
            <NativeSelectOptGroup label={t('diag.cap_group_network')}>
              {RECON_NETWORK_ACTIONS.map((item) => (
                <NativeSelectOption key={item} value={item}>
                  {t(RECON_ACTION_LABEL_KEY[item])}
                </NativeSelectOption>
              ))}
            </NativeSelectOptGroup>
            <NativeSelectOptGroup label={t('portscan.cat_file_sharing')}>
              {RECON_SERVICE_ACTIONS.map((item) => (
                <NativeSelectOption key={item} value={item}>
                  {t(RECON_ACTION_LABEL_KEY[item])}
                </NativeSelectOption>
              ))}
            </NativeSelectOptGroup>
          </NativeSelect>
          <FieldDescription>{t('plugins.recon_action_hint')}</FieldDescription>
        </Field>

        {(action === 'dns_bulk' || action === 'dns_query') && (
          <>
            {action === 'dns_bulk' ? (
              <Field>
                <FieldLabel htmlFor="recon-dns-names">{t('plugins.recon_dns_names')}</FieldLabel>
                <Textarea
                  id="recon-dns-names"
                  className="min-h-16 font-mono text-xs"
                  data-testid="plugin-recon-dns-names"
                  value={bulkNamesText}
                  onChange={(e) => setBulkNamesText(e.target.value)}
                  placeholder={t('plugins.recon_dns_names_placeholder')}
                  disabled={disabled || executing}
                />
                <FieldDescription>
                  {t('plugins.recon_dns_names_hint', { max: MAX_DNS_BULK_NAMES })}
                </FieldDescription>
              </Field>
            ) : (
              <Field>
                <FieldLabel htmlFor="recon-dns-name">{t('plugins.recon_dns_name')}</FieldLabel>
                <Input
                  id="recon-dns-name"
                  size="sm"
                  className="font-mono"
                  data-testid="plugin-recon-dns-name"
                  value={dnsName}
                  onChange={(e) => setDnsName(e.target.value)}
                  placeholder={t('plugins.recon_dns_name_placeholder')}
                  disabled={disabled || executing}
                />
              </Field>
            )}

            <Field>
              <FieldLabel htmlFor="recon-resolver-mode">
                {t('plugins.recon_resolver_mode')}
              </FieldLabel>
              <NativeSelect
                id="recon-resolver-mode"
                size="sm"
                data-testid="plugin-recon-resolver-mode"
                value={resolverMode}
                onChange={(e) => handleResolverModeChange(e.target.value)}
                disabled={disabled || executing}
              >
                {RECON_RESOLVER_MODES.map((item) => (
                  <NativeSelectOption key={item} value={item}>
                    {t(`plugins.recon_resolver_mode_${item}`)}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
              <FieldDescription>{t('plugins.recon_resolver_mode_hint')}</FieldDescription>
            </Field>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
              <Field>
                <FieldLabel htmlFor="recon-record-type">
                  {t('plugins.recon_record_type')}
                </FieldLabel>
                <NativeSelect
                  id="recon-record-type"
                  size="sm"
                  data-testid="plugin-recon-record-type"
                  value={recordType}
                  onChange={(e) => setRecordType(e.target.value)}
                  disabled={disabled || executing}
                >
                  {RECON_RECORD_TYPES.map((item) => (
                    <NativeSelectOption key={item} value={item}>
                      {item}
                    </NativeSelectOption>
                  ))}
                </NativeSelect>
              </Field>
              <Field>
                <FieldLabel htmlFor="recon-server">{t('plugins.recon_server')}</FieldLabel>
                <Input
                  id="recon-server"
                  size="sm"
                  className="font-mono"
                  data-testid="plugin-recon-server"
                  value={server}
                  onChange={(e) => setServer(e.target.value)}
                  placeholder={t('plugins.recon_server_placeholder')}
                  disabled={disabled || executing || resolverMode === 'system'}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="recon-server-port">
                  {t('plugins.recon_server_port')}
                </FieldLabel>
                <Input
                  id="recon-server-port"
                  size="sm"
                  type="number"
                  min={1}
                  max={65535}
                  className="font-mono"
                  data-testid="plugin-recon-server-port"
                  value={serverPort}
                  onChange={(e) => setServerPort(e.target.value)}
                  disabled={disabled || executing || resolverMode === 'system'}
                />
              </Field>
            </div>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Field>
                <FieldLabel htmlFor="recon-dns-timeout">{t('plugins.recon_timeout_ms')}</FieldLabel>
                <Input
                  id="recon-dns-timeout"
                  size="sm"
                  type="number"
                  min={MIN_DNS_TIMEOUT_MS}
                  max={MAX_DNS_TIMEOUT_MS}
                  className="font-mono"
                  data-testid="plugin-recon-dns-timeout"
                  value={dnsTimeoutMs}
                  onChange={(e) => setDnsTimeoutMs(e.target.value)}
                  disabled={disabled || executing}
                />
                <FieldDescription>
                  {t('plugins.recon_dns_timeout_hint', {
                    min: MIN_DNS_TIMEOUT_MS,
                    max: MAX_DNS_TIMEOUT_MS,
                  })}
                </FieldDescription>
              </Field>
              {action === 'dns_bulk' && (
                <Field>
                  <FieldLabel htmlFor="recon-concurrency">
                    {t('plugins.recon_concurrency')}
                  </FieldLabel>
                  <Input
                    id="recon-concurrency"
                    size="sm"
                    type="number"
                    min={1}
                    max={MAX_DNS_BULK_CONCURRENCY}
                    className="font-mono"
                    data-testid="plugin-recon-concurrency"
                    value={concurrency}
                    onChange={(e) => setConcurrency(e.target.value)}
                    disabled={disabled || executing}
                  />
                  <FieldDescription>
                    {t('plugins.recon_concurrency_hint', { max: MAX_DNS_BULK_CONCURRENCY })}
                  </FieldDescription>
                </Field>
              )}
            </div>
          </>
        )}

        {action === 'udp_probe' && (
          <>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Field>
                <FieldLabel htmlFor="recon-host">{t('plugins.recon_host')}</FieldLabel>
                <Input
                  id="recon-host"
                  size="sm"
                  className="font-mono"
                  data-testid="plugin-recon-host"
                  value={targetHost}
                  onChange={(e) => setTargetHost(e.target.value)}
                  placeholder="127.0.0.1"
                  disabled={disabled || executing}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="recon-port">{t('plugins.recon_port')}</FieldLabel>
                <Input
                  id="recon-port"
                  size="sm"
                  type="number"
                  min={1}
                  max={65535}
                  className="font-mono"
                  data-testid="plugin-recon-port"
                  value={udpPort}
                  onChange={(e) => setUdpPort(e.target.value)}
                  disabled={disabled || executing}
                />
              </Field>
            </div>

            <Field>
              <FieldLabel>{t('plugins.recon_payload_mode')}</FieldLabel>
              <SegmentedControl
                size="sm"
                value={payloadMode}
                onValueChange={(v) => setPayloadMode(v)}
                data-testid="plugin-recon-payload-mode"
              >
                <SegmentedControlItem value="none" disabled={disabled || executing}>
                  {t('plugins.recon_payload_none')}
                </SegmentedControlItem>
                <SegmentedControlItem value="hex" disabled={disabled || executing}>
                  {t('plugins.recon_payload_hex')}
                </SegmentedControlItem>
                <SegmentedControlItem value="text" disabled={disabled || executing}>
                  {t('plugins.recon_payload_text')}
                </SegmentedControlItem>
              </SegmentedControl>
            </Field>

            {payloadMode === 'hex' && (
              <Field>
                <FieldLabel htmlFor="recon-payload-hex">
                  {t('plugins.recon_payload_hex_value')}
                </FieldLabel>
                <Textarea
                  id="recon-payload-hex"
                  className="min-h-16 font-mono text-xs"
                  data-testid="plugin-recon-payload-hex"
                  value={payloadHex}
                  onChange={(e) => setPayloadHex(e.target.value)}
                  placeholder="0000000000000000"
                  disabled={disabled || executing}
                />
                <FieldDescription>
                  {t('plugins.recon_payload_hint', { max: MAX_UDP_PAYLOAD_BYTES })}
                </FieldDescription>
              </Field>
            )}

            {payloadMode === 'text' && (
              <Field>
                <FieldLabel htmlFor="recon-payload-text">
                  {t('plugins.recon_payload_text_value')}
                </FieldLabel>
                <Textarea
                  id="recon-payload-text"
                  className="min-h-16 font-mono text-xs"
                  data-testid="plugin-recon-payload-text"
                  value={payloadText}
                  onChange={(e) => setPayloadText(e.target.value)}
                  disabled={disabled || executing}
                />
                <FieldDescription>
                  {t('plugins.recon_payload_hint', { max: MAX_UDP_PAYLOAD_BYTES })}
                </FieldDescription>
              </Field>
            )}

            <Field orientation="horizontal">
              <Checkbox
                id="recon-udp-expect-response"
                data-testid="plugin-recon-udp-expect-response"
                checked={expectResponse}
                onCheckedChange={(checked) => setExpectResponse(checked)}
                disabled={disabled || executing}
              />
              <FieldLabel htmlFor="recon-udp-expect-response" className="font-normal">
                {t('plugins.recon_expect_response')}
              </FieldLabel>
            </Field>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Field>
                <FieldLabel htmlFor="recon-udp-timeout">{t('plugins.recon_timeout_ms')}</FieldLabel>
                <Input
                  id="recon-udp-timeout"
                  size="sm"
                  type="number"
                  min={MIN_UDP_TIMEOUT_MS}
                  max={MAX_UDP_TIMEOUT_MS}
                  className="font-mono"
                  data-testid="plugin-recon-udp-timeout"
                  value={udpTimeoutMs}
                  onChange={(e) => setUdpTimeoutMs(e.target.value)}
                  disabled={disabled || executing}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="recon-udp-max-bytes">
                  {t('plugins.recon_max_bytes')}
                </FieldLabel>
                <Input
                  id="recon-udp-max-bytes"
                  size="sm"
                  type="number"
                  min={MIN_UDP_MAX_BYTES}
                  max={MAX_UDP_MAX_BYTES}
                  className="font-mono"
                  data-testid="plugin-recon-max-bytes"
                  value={udpMaxBytes}
                  onChange={(e) => setUdpMaxBytes(e.target.value)}
                  disabled={disabled || executing}
                />
                <FieldDescription>
                  {t('plugins.recon_range_hint', {
                    min: MIN_UDP_MAX_BYTES,
                    max: MAX_UDP_MAX_BYTES,
                  })}
                </FieldDescription>
              </Field>
            </div>
          </>
        )}

        {action === 'tcp_probe' && (
          <>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Field>
                <FieldLabel htmlFor="recon-tcp-host">{t('plugins.recon_host')}</FieldLabel>
                <Input
                  id="recon-tcp-host"
                  size="sm"
                  className="font-mono"
                  data-testid="plugin-recon-tcp-host"
                  value={targetHost}
                  onChange={(e) => setTargetHost(e.target.value)}
                  placeholder="127.0.0.1"
                  disabled={disabled || executing}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="recon-tcp-port">{t('plugins.recon_port')}</FieldLabel>
                <Input
                  id="recon-tcp-port"
                  size="sm"
                  type="number"
                  min={1}
                  max={65535}
                  className="font-mono"
                  data-testid="plugin-recon-tcp-port"
                  value={tcpPort}
                  onChange={(e) => setTcpPort(e.target.value)}
                  disabled={disabled || executing}
                />
              </Field>
            </div>

            <Field>
              <FieldLabel>{t('plugins.recon_payload_mode')}</FieldLabel>
              <SegmentedControl
                size="sm"
                value={tcpPayloadMode}
                onValueChange={(v) => setTcpPayloadMode(v)}
                data-testid="plugin-recon-tcp-payload-mode"
              >
                <SegmentedControlItem value="none" disabled={disabled || executing}>
                  {t('plugins.recon_payload_none')}
                </SegmentedControlItem>
                <SegmentedControlItem value="hex" disabled={disabled || executing}>
                  {t('plugins.recon_payload_hex')}
                </SegmentedControlItem>
                <SegmentedControlItem value="text" disabled={disabled || executing}>
                  {t('plugins.recon_payload_text')}
                </SegmentedControlItem>
              </SegmentedControl>
            </Field>

            {tcpPayloadMode === 'hex' && (
              <Field>
                <FieldLabel htmlFor="recon-tcp-payload-hex">
                  {t('plugins.recon_payload_hex_value')}
                </FieldLabel>
                <Textarea
                  id="recon-tcp-payload-hex"
                  className="min-h-16 font-mono text-xs"
                  data-testid="plugin-recon-tcp-payload-hex"
                  value={tcpPayloadHex}
                  onChange={(e) => setTcpPayloadHex(e.target.value)}
                  placeholder="0000000000000000"
                  disabled={disabled || executing}
                />
                <FieldDescription>
                  {t('plugins.recon_payload_hint', { max: MAX_TCP_PAYLOAD_BYTES })}
                </FieldDescription>
              </Field>
            )}

            {tcpPayloadMode === 'text' && (
              <Field>
                <FieldLabel htmlFor="recon-tcp-payload-text">
                  {t('plugins.recon_payload_text_value')}
                </FieldLabel>
                <Textarea
                  id="recon-tcp-payload-text"
                  className="min-h-16 font-mono text-xs"
                  data-testid="plugin-recon-tcp-payload-text"
                  value={tcpPayloadText}
                  onChange={(e) => setTcpPayloadText(e.target.value)}
                  disabled={disabled || executing}
                />
                <FieldDescription>
                  {t('plugins.recon_payload_hint', { max: MAX_TCP_PAYLOAD_BYTES })}
                </FieldDescription>
              </Field>
            )}

            <Field orientation="horizontal">
              <Checkbox
                id="recon-tcp-read-response"
                data-testid="plugin-recon-tcp-read-response"
                checked={tcpReadResponse}
                onCheckedChange={(checked) => setTcpReadResponse(checked)}
                disabled={disabled || executing}
              />
              <FieldLabel htmlFor="recon-tcp-read-response" className="font-normal">
                {t('plugins.recon_read_response')}
              </FieldLabel>
            </Field>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Field>
                <FieldLabel htmlFor="recon-tcp-timeout">{t('plugins.recon_timeout_ms')}</FieldLabel>
                <Input
                  id="recon-tcp-timeout"
                  size="sm"
                  type="number"
                  min={MIN_TCP_TIMEOUT_MS}
                  max={MAX_TCP_TIMEOUT_MS}
                  className="font-mono"
                  data-testid="plugin-recon-tcp-timeout"
                  value={tcpTimeoutMs}
                  onChange={(e) => setTcpTimeoutMs(e.target.value)}
                  disabled={disabled || executing}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="recon-tcp-max-bytes">
                  {t('plugins.recon_max_bytes')}
                </FieldLabel>
                <Input
                  id="recon-tcp-max-bytes"
                  size="sm"
                  type="number"
                  min={MIN_TCP_MAX_BYTES}
                  max={MAX_TCP_MAX_BYTES}
                  className="font-mono"
                  data-testid="plugin-recon-tcp-max-bytes"
                  value={tcpMaxBytes}
                  onChange={(e) => setTcpMaxBytes(e.target.value)}
                  disabled={disabled || executing}
                />
                <FieldDescription>
                  {t('plugins.recon_range_hint', {
                    min: MIN_TCP_MAX_BYTES,
                    max: MAX_TCP_MAX_BYTES,
                  })}
                </FieldDescription>
              </Field>
            </div>
          </>
        )}

        {action === 'icmp_probe' && (
          <>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Field>
                <FieldLabel htmlFor="recon-icmp-host">{t('plugins.recon_host')}</FieldLabel>
                <Input
                  id="recon-icmp-host"
                  size="sm"
                  className="font-mono"
                  data-testid="plugin-recon-icmp-host"
                  value={targetHost}
                  onChange={(e) => setTargetHost(e.target.value)}
                  placeholder="127.0.0.1"
                  disabled={disabled || executing}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="recon-icmp-timeout">
                  {t('plugins.recon_timeout_ms')}
                </FieldLabel>
                <Input
                  id="recon-icmp-timeout"
                  size="sm"
                  type="number"
                  min={MIN_ICMP_TIMEOUT_MS}
                  max={MAX_ICMP_TIMEOUT_MS}
                  className="font-mono"
                  data-testid="plugin-recon-icmp-timeout"
                  value={icmpTimeoutMs}
                  onChange={(e) => setIcmpTimeoutMs(e.target.value)}
                  disabled={disabled || executing}
                />
              </Field>
            </div>
            <FieldDescription>{t('plugins.recon_icmp_hint')}</FieldDescription>
          </>
        )}

        {hostDefaults && (
          <>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
              <Field>
                <FieldLabel htmlFor="recon-probe-host">{t('plugins.recon_host')}</FieldLabel>
                <Input
                  id="recon-probe-host"
                  size="sm"
                  className="font-mono"
                  data-testid="plugin-recon-host"
                  value={targetHost}
                  onChange={(e) => setTargetHost(e.target.value)}
                  placeholder="127.0.0.1"
                  disabled={disabled || executing}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="recon-probe-port">{t('plugins.recon_port')}</FieldLabel>
                <Input
                  id="recon-probe-port"
                  size="sm"
                  type="number"
                  min={1}
                  max={65535}
                  className="font-mono"
                  data-testid="plugin-recon-port"
                  value={probePort}
                  onChange={(e) => setProbePort(e.target.value)}
                  placeholder={String(hostDefaults.port)}
                  disabled={disabled || executing}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="recon-probe-timeout">
                  {t('plugins.recon_timeout_ms')}
                </FieldLabel>
                <Input
                  id="recon-probe-timeout"
                  size="sm"
                  type="number"
                  min={MIN_PROBE_TIMEOUT_MS}
                  max={MAX_PROBE_TIMEOUT_MS}
                  className="font-mono"
                  data-testid="plugin-recon-probe-timeout"
                  value={probeTimeoutMs}
                  onChange={(e) => setProbeTimeoutMs(e.target.value)}
                  placeholder={String(hostDefaults.timeoutMs)}
                  disabled={disabled || executing}
                />
              </Field>
            </div>
            <FieldDescription>
              {t('plugins.recon_probe_defaults_hint', {
                port: hostDefaults.port,
                timeout: hostDefaults.timeoutMs,
              })}
            </FieldDescription>
          </>
        )}

        {formError && (
          <Alert variant="destructive" data-testid="recon-form-error">
            <AlertDescription className="text-xs">
              {t(RECON_BUILD_ERROR_KEY[formError.code])}
              {formError.detail ? ` ${formError.detail}` : ''}
            </AlertDescription>
          </Alert>
        )}
      </FieldGroup>

      <div className="flex flex-wrap justify-end gap-2">
        {executing && onCancel && (
          <Button
            type="button"
            size="sm"
            variant="outline"
            data-testid="recon-cancel-btn"
            onClick={onCancel}
          >
            <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} data-icon="inline-start" />
            {t('common.cancel_request')}
          </Button>
        )}
        <Button type="submit" size="sm" disabled={!canSubmit} data-testid="plugin-execute-btn">
          {executing ? (
            <Spinner data-icon="inline-start" />
          ) : (
            <HugeiconsIcon icon={PlayIcon} strokeWidth={2} data-icon="inline-start" />
          )}
          {t('plugins.execute')}
        </Button>
      </div>
    </form>
  );
};
