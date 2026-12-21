import React, { useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { PlayIcon } from '@hugeicons/core-free-icons';

import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Spinner } from '@/components/ui/spinner';
import { useI18n } from '@/lib/i18n';

export interface PluginFormSubmitPayload {
  args: Record<string, string>;
  timeoutMS?: number;
}

interface Props {
  disabled: boolean;
  executing: boolean;
  onExecute: (payload: PluginFormSubmitPayload) => void;
}

type ProbeProtocol = 'tcp' | 'udp' | 'icmp' | 'dns';
type PayloadMode = 'text' | 'hex';

export const EgressProbeForm: React.FC<Props> = ({ disabled, executing, onExecute }) => {
  const { t } = useI18n();
  const [protocol, setProtocol] = useState<ProbeProtocol>('tcp');
  const [host, setHost] = useState('127.0.0.1');
  const [port, setPort] = useState('80');
  const [timeoutMs, setTimeoutMs] = useState('3000');
  const [payloadMode, setPayloadMode] = useState<PayloadMode>('text');
  const [payloadText, setPayloadText] = useState('');
  const [readResponse, setReadResponse] = useState(false);
  const [dnsName, setDnsName] = useState('localhost');
  const [dnsQtype, setDnsQtype] = useState('A');
  const [dnsServer, setDnsServer] = useState('');
  const [dnsPort, setDnsPort] = useState('53');

  function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    const args: Record<string, string> = {
      protocol,
      timeout_ms: timeoutMs.trim() || '3000',
    };
    if (protocol === 'tcp') {
      args.host = host.trim();
      args.port = port.trim();
      if (payloadText.length > 0) {
        args[payloadMode === 'hex' ? 'payload_hex' : 'payload'] = payloadText;
      }
      if (readResponse) {
        args.read_response = '1';
      }
    } else if (protocol === 'udp') {
      args.host = host.trim();
      args.port = port.trim();
      if (payloadText.length > 0) {
        args[payloadMode === 'hex' ? 'payload_hex' : 'payload'] = payloadText;
      }
      if (readResponse) {
        args.expect_response = '1';
      }
    } else if (protocol === 'icmp') {
      args.host = host.trim();
    } else {
      args.name = dnsName.trim();
      args.qtype = dnsQtype;
      if (dnsServer.trim()) {
        args.server = dnsServer.trim();
        if (dnsPort.trim()) {
          args.port = dnsPort.trim();
        }
      }
    }
    onExecute({ args, timeoutMS: 20000 });
  }

  const canSubmit =
    !disabled &&
    !executing &&
    (protocol === 'dns'
      ? dnsName.trim().length > 0
      : protocol === 'icmp'
        ? host.trim().length > 0
        : host.trim().length > 0 && port.trim().length > 0);

  return (
    <form
      onSubmit={handleSubmit}
      className="flex flex-col gap-4"
      data-testid="plugin-form-net.egress_probe"
    >
      <FieldGroup>
        <Field>
          <FieldLabel>{t('plugins.ext_egress_protocol')}</FieldLabel>
          <SegmentedControl
            size="sm"
            value={protocol}
            onValueChange={(v) => setProtocol(v)}
            data-testid="plugin-egress-protocol"
          >
            <SegmentedControlItem value="tcp" data-testid="plugin-egress-proto-tcp">
              TCP
            </SegmentedControlItem>
            <SegmentedControlItem value="udp" data-testid="plugin-egress-proto-udp">
              UDP
            </SegmentedControlItem>
            <SegmentedControlItem value="icmp" data-testid="plugin-egress-proto-icmp">
              ICMP
            </SegmentedControlItem>
            <SegmentedControlItem value="dns" data-testid="plugin-egress-proto-dns">
              DNS
            </SegmentedControlItem>
          </SegmentedControl>
        </Field>

        {protocol !== 'dns' ? (
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
            <Field className={protocol === 'icmp' ? 'sm:col-span-2' : ''}>
              <FieldLabel htmlFor="egress-host">{t('plugins.ext_egress_host')}</FieldLabel>
              <Input
                id="egress-host"
                size="sm"
                className="font-mono"
                data-testid="plugin-egress-host"
                value={host}
                onChange={(e) => setHost(e.target.value)}
                placeholder="127.0.0.1"
                required
              />
            </Field>
            {protocol !== 'icmp' && (
              <Field>
                <FieldLabel htmlFor="egress-port">{t('plugins.ext_egress_port')}</FieldLabel>
                <Input
                  id="egress-port"
                  size="sm"
                  type="number"
                  min={1}
                  max={65535}
                  className="font-mono"
                  data-testid="plugin-egress-port"
                  value={port}
                  onChange={(e) => setPort(e.target.value)}
                  required
                />
              </Field>
            )}
            <Field>
              <FieldLabel htmlFor="egress-timeout">{t('plugins.ext_timeout_ms')}</FieldLabel>
              <Input
                id="egress-timeout"
                size="sm"
                type="number"
                min={100}
                max={15000}
                className="font-mono"
                data-testid="plugin-egress-timeout"
                value={timeoutMs}
                onChange={(e) => setTimeoutMs(e.target.value)}
              />
            </Field>
          </div>
        ) : (
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Field>
              <FieldLabel htmlFor="egress-dns-name">{t('plugins.ext_egress_dns_name')}</FieldLabel>
              <Input
                id="egress-dns-name"
                size="sm"
                className="font-mono"
                data-testid="plugin-egress-dns-name"
                value={dnsName}
                onChange={(e) => setDnsName(e.target.value)}
                placeholder="example.internal"
                required
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="egress-dns-qtype">
                {t('plugins.ext_egress_dns_qtype')}
              </FieldLabel>
              <NativeSelect
                id="egress-dns-qtype"
                size="sm"
                data-testid="plugin-egress-dns-qtype"
                value={dnsQtype}
                onChange={(e) => setDnsQtype(e.target.value)}
              >
                <NativeSelectOption value="A">A</NativeSelectOption>
                <NativeSelectOption value="AAAA">AAAA</NativeSelectOption>
                <NativeSelectOption value="CNAME">CNAME</NativeSelectOption>
                <NativeSelectOption value="MX">MX</NativeSelectOption>
                <NativeSelectOption value="TXT">TXT</NativeSelectOption>
                <NativeSelectOption value="NS">NS</NativeSelectOption>
                <NativeSelectOption value="PTR">PTR</NativeSelectOption>
              </NativeSelect>
            </Field>
            <Field>
              <FieldLabel htmlFor="egress-dns-server">
                {t('plugins.ext_egress_dns_server')}
              </FieldLabel>
              <Input
                id="egress-dns-server"
                size="sm"
                className="font-mono"
                data-testid="plugin-egress-dns-server"
                value={dnsServer}
                onChange={(e) => setDnsServer(e.target.value)}
                placeholder={t('plugins.ext_egress_dns_server_placeholder')}
              />
            </Field>
            <div className="grid grid-cols-2 gap-3">
              <Field>
                <FieldLabel htmlFor="egress-dns-port">{t('plugins.ext_egress_port')}</FieldLabel>
                <Input
                  id="egress-dns-port"
                  size="sm"
                  type="number"
                  min={1}
                  max={65535}
                  className="font-mono"
                  disabled={!dnsServer.trim()}
                  value={dnsPort}
                  onChange={(e) => setDnsPort(e.target.value)}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="egress-dns-timeout">{t('plugins.ext_timeout_ms')}</FieldLabel>
                <Input
                  id="egress-dns-timeout"
                  size="sm"
                  type="number"
                  min={100}
                  max={15000}
                  className="font-mono"
                  value={timeoutMs}
                  onChange={(e) => setTimeoutMs(e.target.value)}
                />
              </Field>
            </div>
          </div>
        )}

        {(protocol === 'tcp' || protocol === 'udp') && (
          <>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-[140px_minmax(0,1fr)]">
              <Field>
                <FieldLabel htmlFor="egress-payload-mode">
                  {t('plugins.ext_egress_payload_mode')}
                </FieldLabel>
                <NativeSelect
                  id="egress-payload-mode"
                  size="sm"
                  value={payloadMode}
                  onChange={(e) => setPayloadMode(e.target.value as PayloadMode)}
                >
                  <NativeSelectOption value="text">UTF-8</NativeSelectOption>
                  <NativeSelectOption value="hex">
                    {t('plugins.ext_encoding_hex')}
                  </NativeSelectOption>
                </NativeSelect>
              </Field>
              <Field>
                <FieldLabel htmlFor="egress-payload">{t('plugins.ext_egress_payload')}</FieldLabel>
                <Input
                  id="egress-payload"
                  size="sm"
                  className="font-mono"
                  data-testid="plugin-egress-payload"
                  value={payloadText}
                  onChange={(e) => setPayloadText(e.target.value)}
                  placeholder={
                    payloadMode === 'hex'
                      ? '48454c4c4f'
                      : t('plugins.ext_egress_payload_placeholder_text')
                  }
                />
              </Field>
            </div>
            <Field orientation="horizontal">
              <Checkbox
                id="egress-read-response"
                checked={readResponse}
                onCheckedChange={(checked) => setReadResponse(checked)}
              />
              <FieldLabel htmlFor="egress-read-response" className="font-normal">
                {t('plugins.ext_egress_read_response')}
              </FieldLabel>
            </Field>
          </>
        )}

        {protocol === 'icmp' && (
          <FieldDescription>{t('plugins.ext_egress_icmp_hint')}</FieldDescription>
        )}
      </FieldGroup>

      <div className="flex justify-end">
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
