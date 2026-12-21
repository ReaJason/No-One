import React, { useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  AlertCircleIcon,
  ArrowDown01Icon,
  ArrowRight01Icon,
  CheckmarkCircle02Icon,
  Copy01Icon,
  Folder01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { formatBytes } from '@/components/diagnostics/formatters';
import { extractParentDirectory, extractPluginResultOk } from '@/components/plugins/pluginCatalog';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { ScrollArea } from '@/components/ui/scroll-area';
import { pushToast } from '@/components/ui/toast';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import type { PluginExecResponse } from '@/types';

interface Props {
  response: PluginExecResponse;
  onOpenPathInFiles?: (dirPath: string) => void;
}

function parseNumericBytes(raw?: string): string {
  if (!raw) return '-';
  const num = Number(raw);
  if (!Number.isFinite(num) || num < 0) return raw;
  return formatBytes(num);
}

function KeyValueRow({
  label,
  value,
  mono = true,
  onCopy,
}: {
  label: string;
  value: string;
  mono?: boolean;
  onCopy?: () => void;
}) {
  const { t } = useI18n();
  return (
    <div className="flex items-start justify-between gap-3 border-b border-border/60 py-2 text-xs last:border-b-0">
      <span className="shrink-0 text-muted-foreground">{label}</span>
      <div className="flex min-w-0 items-center gap-2">
        <span
          className={cn(
            'min-w-0 break-all text-right text-foreground select-text',
            mono && 'font-mono text-[11px]'
          )}
        >
          {value || '-'}
        </span>
        {onCopy && value && (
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
}

export const PluginExecutionResultCard: React.FC<Props> = ({ response, onOpenPathInFiles }) => {
  const { t } = useI18n();
  const [rawOpen, setRawOpen] = useState(false);
  const data = response.result ?? {};
  const status = extractPluginResultOk(data);

  async function handleCopy(text: string) {
    if (await copyText(text)) {
      pushToast(t('common.copied'), 'success', 1800);
    }
  }

  function renderStructuredBody() {
    if (!status.ok) {
      return (
        <Alert variant="destructive" data-testid="plugin-result-error">
          <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
          <AlertDescription className="font-mono text-xs">
            {status.errorCode ? `[${status.errorCode}] ` : ''}
            {status.errorMessage || t('plugins.ext_result_failed')}
          </AlertDescription>
        </Alert>
      );
    }

    if (response.plugin_id === 'net.egress_probe') {
      const reachable = data.reachable === '1';
      return (
        <div className="flex flex-col gap-3">
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant={reachable ? 'default' : 'destructive'}>
              {reachable ? t('plugins.ext_egress_reachable') : t('plugins.ext_egress_unreachable')}
            </Badge>
            {data.protocol && (
              <Badge variant="outline" className="font-mono uppercase">
                {data.protocol}
              </Badge>
            )}
            {data.rtt_ms && (
              <span className="font-mono text-xs text-muted-foreground">{data.rtt_ms} ms</span>
            )}
          </div>
          <div className="flex flex-col">
            {data.host && <KeyValueRow label={t('plugins.ext_egress_host')} value={data.host} />}
            {data.port && <KeyValueRow label={t('plugins.ext_egress_port')} value={data.port} />}
            {data.name && (
              <KeyValueRow label={t('plugins.ext_egress_dns_name')} value={data.name} />
            )}
            {data.server && (
              <KeyValueRow label={t('plugins.ext_egress_dns_server')} value={data.server} />
            )}
            {data.answers && (
              <KeyValueRow
                label={t('plugins.ext_egress_answers')}
                value={data.answers}
                onCopy={() => void handleCopy(data.answers)}
              />
            )}
            {data.method && (
              <KeyValueRow label={t('plugins.ext_egress_method')} value={data.method} />
            )}
            {data.response && (
              <KeyValueRow
                label={t('plugins.ext_egress_response')}
                value={data.response}
                onCopy={() => void handleCopy(data.response)}
              />
            )}
            {data.detail && (
              <KeyValueRow label={t('plugins.ext_egress_detail')} value={data.detail} />
            )}
          </div>
        </div>
      );
    }

    if (response.plugin_id === 'java.memory_dump') {
      const dumpPath = data.path;
      return (
        <div className="flex flex-col gap-3">
          <div className="flex flex-col">
            {dumpPath && (
              <KeyValueRow
                label={t('plugins.ext_memdump_path')}
                value={dumpPath}
                onCopy={() => void handleCopy(dumpPath)}
              />
            )}
            {data.file_size && (
              <KeyValueRow
                label={t('plugins.ext_memdump_size')}
                value={parseNumericBytes(data.file_size)}
              />
            )}
            {data.sha256 && (
              <KeyValueRow
                label="SHA-256"
                value={data.sha256}
                onCopy={() => void handleCopy(data.sha256)}
              />
            )}
            {data.heap_used && (
              <KeyValueRow
                label={t('plugins.ext_memdump_heap_used')}
                value={parseNumericBytes(data.heap_used)}
              />
            )}
            {data.heap_committed && (
              <KeyValueRow
                label={t('plugins.ext_memdump_heap_committed')}
                value={parseNumericBytes(data.heap_committed)}
              />
            )}
            {data.heap_max && (
              <KeyValueRow
                label={t('plugins.ext_memdump_heap_max')}
                value={parseNumericBytes(data.heap_max)}
              />
            )}
            {data.non_heap_used && (
              <KeyValueRow
                label={t('plugins.ext_memdump_non_heap')}
                value={parseNumericBytes(data.non_heap_used)}
              />
            )}
            {data.jvm && <KeyValueRow label="JVM" value={data.jvm} />}
            {data.vm_name && <KeyValueRow label="VM" value={data.vm_name} />}
          </div>
          {dumpPath && onOpenPathInFiles && (
            <div className="flex justify-end">
              <Button
                type="button"
                size="xs"
                variant="outline"
                data-testid="plugin-memdump-open-files"
                onClick={() => onOpenPathInFiles(extractParentDirectory(dumpPath))}
              >
                <HugeiconsIcon icon={Folder01Icon} strokeWidth={2} data-icon="inline-start" />
                {t('plugins.ext_memdump_open_in_files')}
              </Button>
            </div>
          )}
        </div>
      );
    }

    if (response.plugin_id === 'java.shiro_key') {
      return (
        <div className="flex flex-col">
          {data.key_base64 && (
            <KeyValueRow
              label={t('plugins.ext_shiro_key_b64')}
              value={data.key_base64}
              onCopy={() => void handleCopy(data.key_base64)}
            />
          )}
          {data.key_hex && (
            <KeyValueRow
              label={t('plugins.ext_shiro_key_hex')}
              value={data.key_hex}
              onCopy={() => void handleCopy(data.key_hex)}
            />
          )}
          {data.key_length && (
            <KeyValueRow
              label={t('plugins.ext_shiro_key_len')}
              value={`${data.key_length} bytes`}
            />
          )}
          {data.encryption_key_hex && (
            <KeyValueRow
              label={t('plugins.ext_shiro_enc_key')}
              value={data.encryption_key_hex}
              onCopy={() => void handleCopy(data.encryption_key_hex)}
            />
          )}
          {data.decryption_key_hex && (
            <KeyValueRow
              label={t('plugins.ext_shiro_dec_key')}
              value={data.decryption_key_hex}
              onCopy={() => void handleCopy(data.decryption_key_hex)}
            />
          )}
          {data.manager_class && (
            <KeyValueRow label={t('plugins.ext_shiro_manager')} value={data.manager_class} />
          )}
          {data.key_source && (
            <KeyValueRow label={t('plugins.ext_shiro_source')} value={data.key_source} />
          )}
        </div>
      );
    }

    if (response.plugin_id === 'java.bytecode') {
      return (
        <div className="flex flex-col gap-3">
          <div className="flex flex-col">
            {data.class_name && (
              <KeyValueRow label={t('plugins.ext_bytecode_class')} value={data.class_name} />
            )}
            {data.method_signature && (
              <KeyValueRow label={t('plugins.ext_bytecode_method')} value={data.method_signature} />
            )}
            {data.result_type && (
              <KeyValueRow label={t('plugins.ext_bytecode_return_type')} value={data.result_type} />
            )}
          </div>
          {data.result !== undefined && (
            <div className="flex flex-col gap-1">
              <div className="flex items-center justify-between text-[11px] text-muted-foreground">
                <span>{t('plugins.ext_bytecode_output')}</span>
                <Button
                  type="button"
                  size="icon-xs"
                  variant="ghost"
                  aria-label={t('common.copy')}
                  onClick={() => void handleCopy(data.result)}
                >
                  <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
                </Button>
              </div>
              <ScrollArea
                as="pre"
                orientation="both"
                className="max-h-56 rounded-md bg-muted/40"
                viewportClassName="p-3 pr-4 pb-4 font-mono text-[11px] whitespace-pre-wrap break-all text-foreground"
                padContent={false}
              >
                {data.result || '(empty)'}
              </ScrollArea>
            </div>
          )}
        </div>
      );
    }

    return (
      <ScrollArea
        as="pre"
        orientation="both"
        className="max-h-60 rounded-md bg-muted/40"
        viewportClassName="p-3 pr-4 pb-4 font-mono text-[11px] leading-relaxed text-foreground"
        padContent={false}
      >
        {JSON.stringify(data, null, 2)}
      </ScrollArea>
    );
  }

  return (
    <div
      data-testid="plugin-exec-result-card"
      className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <HugeiconsIcon
            icon={status.ok ? CheckmarkCircle02Icon : AlertCircleIcon}
            strokeWidth={2}
            className={cn('size-4', status.ok ? 'text-status-ok' : 'text-destructive')}
          />
          <span className="text-xs font-semibold text-foreground">
            {t('plugins.ext_latest_result')}
          </span>
        </div>
        <div className="flex items-center gap-3 font-mono text-[11px] text-muted-foreground">
          <span>
            cache_hit={response.cache_hit ? '1' : '0'} · {response.duration_ms} ms
          </span>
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

      {renderStructuredBody()}

      {rawOpen && (
        <ScrollArea
          as="pre"
          orientation="both"
          className="max-h-60 rounded-md bg-muted/40"
          viewportClassName="p-3 pr-4 pb-4 font-mono text-[11px] leading-relaxed text-foreground"
          padContent={false}
        >
          {JSON.stringify(data, null, 2)}
        </ScrollArea>
      )}
    </div>
  );
};
