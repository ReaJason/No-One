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
import { DesktopScreenshotResult } from '@/components/plugins/DesktopScreenshotResult';
import { extractParentDirectory, extractPluginResultOk } from '@/components/plugins/pluginCatalog';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { ScrollArea } from '@/components/ui/scroll-area';
import { pushToast } from '@/components/ui/toast';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import type { PluginExecResponse } from '@/types';

interface Props {
  response: PluginExecResponse;
  siteId: string;
  compact?: boolean;
  onOpenPathInFiles?: (dirPath: string) => void;
}

export function parseNumericBytes(raw?: string): string {
  if (!raw) return '-';
  const num = Number(raw);
  if (!Number.isFinite(num) || num < 0) return raw;
  return formatBytes(num);
}

export function KeyValueRow({
  label,
  value,
  mono = true,
  hideIfEmpty = false,
  onCopy,
}: {
  label: string;
  value?: string;
  mono?: boolean;
  hideIfEmpty?: boolean;
  onCopy?: () => void;
}) {
  const { t } = useI18n();
  if (hideIfEmpty && (value === undefined || value === '')) return null;
  return (
    <div className="flex items-start justify-between gap-3 border-b border-border/60 py-2 text-xs last:border-b-0">
      <span className="shrink-0 text-muted-foreground">{label}</span>
      <div className="flex min-w-0 items-center gap-2">
        <span
          className={cn(
            'min-w-0 break-all text-right text-foreground select-text',
            mono && 'font-mono text-2xs'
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

interface DotNetConfigAuditDoc {
  runtime?: {
    language?: string;
    version?: string;
    framework?: string;
    os?: string;
    arch?: string;
    host_kind?: string;
    process_name?: string;
    process_id?: number;
    base_directory?: string;
    app_domain?: string;
  };
  aspnetcore_config?: {
    available?: boolean;
    service_provider_type?: string;
    services_total?: number;
    services?: Array<{
      service_type?: string;
      implementation_type?: string;
      lifetime?: string;
    }>;
    configuration_available?: boolean;
    providers?: Array<{
      index?: number;
      type?: string;
      path?: string;
      prefix?: string;
      optional?: boolean;
      reload_on_change?: boolean;
    }>;
    entry_count?: number;
    entries?: Array<{
      key?: string;
      value?: string;
      provider?: string;
    }>;
    raw_overrides?: Array<{
      key?: string;
      provider?: string;
      value?: string;
    }>;
  };
  protected_config?: {
    config_path?: string;
    config_exists?: boolean;
    web_config_skipped?: string;
    default_provider?: string;
    providers?: Array<{
      name?: string;
      type?: string;
      key_container_name?: string;
      use_machine_container?: string;
      csp_provider_name?: string;
      use_oaep?: string;
    }>;
    protected_sections?: Array<{
      section_path?: string;
      is_protected?: boolean;
      protection_provider?: string;
      raw_encrypted_xml?: string;
      decrypted_xml?: string;
      source?: string;
      decrypt_error?: string;
    }>;
    connection_strings?: Record<string, string>;
    app_settings?: Record<string, string>;
    rsa_containers?: Array<{
      container_name?: string;
      use_machine_store?: boolean;
      exists?: boolean;
      accessible?: boolean;
      exportable?: boolean;
      unique_container_name?: string;
      key_size?: number;
      provider_name?: string;
      error?: string;
    }>;
    machine_keys_dir?: string;
    machine_keys_readable?: boolean;
    machine_keys_skipped?: string;
  };
  machine_key?: {
    present?: boolean;
    validation_key?: string;
    decryption_key?: string;
    validation?: string;
    decryption?: string;
    compatibility_mode?: string;
    enable_view_state_mac?: string;
    view_state_encryption_mode?: string;
    validate_request?: string;
    autogen_validation_key_hex?: string;
    autogen_decryption_key_hex?: string;
    autogen_registry_keys?: Array<{
      registry_path?: string;
      name?: string;
      raw_hex?: string;
    }>;
    source?: string;
  };
  data_protection?: {
    available?: boolean;
    key_manager_type?: string;
    auto_generate_keys?: boolean;
    new_key_lifetime_days?: number;
    xml_repository_type?: string;
    xml_repository_location?: string;
    xml_encryptor_type?: string;
    key_files_skipped?: string;
    keys?: Array<{
      key_id?: string;
      creation_date?: string;
      activation_date?: string;
      expiration_date?: string;
      is_revoked?: boolean;
      encryption_algorithm?: string;
      validation_algorithm?: string;
      master_key_base64?: string;
      master_key_hex?: string;
      descriptor_xml?: string;
    }>;
    key_files?: Array<{
      filename?: string;
      path?: string;
      xml?: string;
    }>;
  };
  iis_config?: {
    app_pool_id?: string;
    app_pool_config?: string;
    website_site_name?: string;
    aspnetcore_environment?: string;
    aspnetcore_urls?: string;
    process_name?: string;
    skipped_reason?: string;
    global_config_path?: string;
    global_config_readable?: boolean;
    global_config_skipped?: string;
    global_config_error?: string;
    application_pools?: Array<{
      name?: string;
      managed_runtime_version?: string;
      managed_pipeline_mode?: string;
      identity_type?: string;
      user_name?: string;
      password?: string;
    }>;
    sites?: Array<{
      name?: string;
      id?: string;
      bindings?: Array<{
        protocol?: string;
        binding_information?: string;
      }>;
      applications?: Array<{
        path?: string;
        application_pool?: string;
        virtual_directories?: Array<{
          path?: string;
          physical_path?: string;
          user_name?: string;
          password?: string;
        }>;
      }>;
    }>;
  };
  cloud_k8s?: {
    kubernetes?: {
      detected?: boolean;
      service_host?: string;
      service_port?: string;
      container_detected?: boolean;
      namespace?: string;
      token?: string;
      ca_cert_present?: boolean;
      sa_token_skipped?: string;
    };
    cloud?: {
      provider?: string;
      imdsv1_open?: boolean;
      imdsv2_token?: string;
      iam_role?: string;
      iam_credentials_json?: string;
      instance_metadata?: string;
    };
  };
  warnings?: string[];
  truncated?: boolean;
  elapsed_ms?: number;
}

function AuditSectionCard({
  title,
  testId,
  children,
}: {
  title: string;
  testId: string;
  children: React.ReactNode;
}) {
  return (
    <div
      data-testid={testId}
      className="flex flex-col gap-2 rounded-lg border border-border/70 bg-muted/20 p-3"
    >
      <div className="text-xs font-semibold text-foreground">{title}</div>
      {children}
    </div>
  );
}

function CodeBlockWithCopy({
  label,
  value,
  onCopy,
}: {
  label: string;
  value: string;
  onCopy: (text: string) => void;
}) {
  const { t } = useI18n();
  return (
    <div className="flex flex-col gap-1">
      <div className="flex items-center justify-between gap-2 text-2xs text-muted-foreground">
        <span className="font-mono">{label}</span>
        <Button
          type="button"
          size="icon-xs"
          variant="ghost"
          aria-label={t('common.copy')}
          onClick={() => onCopy(value)}
        >
          <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
        </Button>
      </div>
      <ScrollArea
        as="pre"
        orientation="both"
        className="max-h-48 rounded-md bg-muted/40"
        viewportClassName="p-3 pr-4 pb-4 font-mono text-2xs whitespace-pre-wrap break-all text-foreground select-text"
        padContent={false}
      >
        {value}
      </ScrollArea>
    </div>
  );
}

function DotNetConfigAuditResult({
  data,
  onCopy,
}: {
  data: Record<string, string>;
  onCopy: (text: string) => void;
}) {
  const { t } = useI18n();
  let doc: DotNetConfigAuditDoc | null = null;
  if (data.d) {
    try {
      doc = JSON.parse(data.d) as DotNetConfigAuditDoc;
    } catch {
      doc = null;
    }
  }

  if (!doc) {
    return (
      <div className="flex flex-col gap-2">
        <KeyValueRow label={t('plugins.ext_action')} value={data.action} hideIfEmpty />
        <KeyValueRow
          label={t('plugins.ext_dotnet_audit_host_kind')}
          value={data.host_kind}
          hideIfEmpty
        />
        <KeyValueRow
          label={t('plugins.ext_dotnet_audit_framework')}
          value={data.framework}
          hideIfEmpty
        />
        {data.d && <CodeBlockWithCopy label="d" value={data.d} onCopy={onCopy} />}
      </div>
    );
  }

  const rt = doc.runtime;
  const asp = doc.aspnetcore_config;
  const prot = doc.protected_config;
  const mk = doc.machine_key;
  const dp = doc.data_protection;
  const iis = doc.iis_config;
  const ck = doc.cloud_k8s;
  const warnings = doc.warnings ?? [];

  const connEntries = Object.entries(prot?.connection_strings ?? {});
  const appSettingEntries = Object.entries(prot?.app_settings ?? {});

  return (
    <div className="flex flex-col gap-3" data-testid="dotnet-config-audit-result">
      {(doc.truncated || data.truncated === '1') && (
        <Alert>
          <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
          <AlertDescription className="text-xs">
            {t('plugins.ext_dotnet_audit_truncated')}
          </AlertDescription>
        </Alert>
      )}

      {rt && (
        <AuditSectionCard
          title={t('plugins.ext_dotnet_audit_section_runtime')}
          testId="dotnet-audit-runtime"
        >
          <div className="flex flex-col">
            <KeyValueRow label={t('plugins.ext_action')} value={data.action} hideIfEmpty />
            <KeyValueRow
              label={t('plugins.ext_dotnet_audit_host_kind')}
              value={rt.host_kind}
              hideIfEmpty
            />
            <KeyValueRow
              label={t('plugins.ext_dotnet_audit_framework')}
              value={rt.framework}
              hideIfEmpty
            />
            <KeyValueRow
              label="OS / Arch"
              value={[rt.os, rt.arch].filter(Boolean).join(' / ')}
              hideIfEmpty
            />
            <KeyValueRow
              label={t('plugins.ext_dotnet_audit_process')}
              value={
                rt.process_name
                  ? `${rt.process_name}${rt.process_id ? ` (PID ${rt.process_id})` : ''}`
                  : undefined
              }
              hideIfEmpty
            />
            <KeyValueRow
              label={t('plugins.ext_dotnet_audit_base_dir')}
              value={rt.base_directory}
              hideIfEmpty
              onCopy={rt.base_directory ? () => onCopy(rt.base_directory ?? '') : undefined}
            />
            <KeyValueRow label="AppDomain" value={rt.app_domain} hideIfEmpty />
          </div>
        </AuditSectionCard>
      )}

      {asp && (
        <AuditSectionCard
          title={t('plugins.ext_dotnet_audit_section_aspnetcore')}
          testId="dotnet-audit-aspnetcore"
        >
          <div className="flex flex-col">
            <KeyValueRow
              label={t('plugins.ext_dotnet_audit_available')}
              value={asp.available ? t('common.yes') : t('common.no')}
            />
            <KeyValueRow label="IServiceProvider" value={asp.service_provider_type} hideIfEmpty />
            <KeyValueRow
              label={t('plugins.ext_dotnet_audit_services_total')}
              value={asp.services_total !== undefined ? String(asp.services_total) : undefined}
              hideIfEmpty
            />
            <KeyValueRow
              label={t('plugins.ext_dotnet_audit_config_entries')}
              value={asp.entry_count !== undefined ? String(asp.entry_count) : undefined}
              hideIfEmpty
            />
          </div>
          {(asp.providers?.length ?? 0) > 0 && (
            <div className="flex flex-col gap-1">
              <span className="text-2xs font-medium text-muted-foreground">
                {t('plugins.ext_dotnet_audit_providers')} ({asp.providers!.length})
              </span>
              <div className="flex flex-col">
                {asp.providers!.map((prov, idx) => (
                  <KeyValueRow
                    key={`${prov.type}-${idx}`}
                    label={`#${prov.index ?? idx} ${prov.type ?? ''}`}
                    value={[prov.path, prov.prefix ? `prefix=${prov.prefix}` : '']
                      .filter(Boolean)
                      .join(' · ')}
                  />
                ))}
              </div>
            </div>
          )}
          {(asp.entries?.length ?? 0) > 0 && (
            <div className="flex flex-col gap-1">
              <div className="flex items-center justify-between gap-2">
                <span className="text-2xs font-medium text-muted-foreground">
                  {t('plugins.ext_dotnet_audit_icfg_values')} ({asp.entries!.length})
                </span>
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  onClick={() =>
                    onCopy(asp.entries!.map((e) => `${e.key ?? ''}=${e.value ?? ''}`).join('\n'))
                  }
                >
                  <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                  {t('common.copy')}
                </Button>
              </div>
              <ScrollArea className="max-h-56 rounded-md border border-border/50 bg-background/60">
                <div className="flex flex-col px-3">
                  {asp.entries!.map((entry, idx) => (
                    <KeyValueRow
                      key={`${entry.key}-${idx}`}
                      label={
                        entry.provider
                          ? `${entry.key ?? ''} (${entry.provider})`
                          : (entry.key ?? '')
                      }
                      value={entry.value ?? ''}
                      onCopy={() => onCopy(entry.value ?? '')}
                    />
                  ))}
                </div>
              </ScrollArea>
            </div>
          )}
          {(asp.services?.length ?? 0) > 0 && (
            <div className="flex flex-col gap-1">
              <span className="text-2xs font-medium text-muted-foreground">
                {t('plugins.ext_dotnet_audit_services_list')} ({asp.services!.length}
                {asp.services_total && asp.services_total > asp.services!.length
                  ? ` / ${asp.services_total}`
                  : ''}
                )
              </span>
              <ScrollArea className="max-h-44 rounded-md border border-border/50 bg-background/60">
                <div className="flex flex-col px-3">
                  {asp.services!.map((svc, idx) => (
                    <KeyValueRow
                      key={`${svc.service_type}-${idx}`}
                      label={`${svc.lifetime ?? ''} · ${svc.service_type ?? ''}`}
                      value={svc.implementation_type ?? ''}
                    />
                  ))}
                </div>
              </ScrollArea>
            </div>
          )}
        </AuditSectionCard>
      )}

      {prot && (
        <AuditSectionCard
          title={t('plugins.ext_dotnet_audit_section_protected_config')}
          testId="dotnet-audit-protected-config"
        >
          <div className="flex flex-col">
            <KeyValueRow
              label={t('plugins.ext_dotnet_audit_config_path')}
              value={prot.config_path}
              hideIfEmpty
              onCopy={prot.config_path ? () => onCopy(prot.config_path ?? '') : undefined}
            />
            <KeyValueRow
              label={t('plugins.ext_dotnet_audit_default_provider')}
              value={prot.default_provider}
              hideIfEmpty
            />
            <KeyValueRow
              label={t('plugins.ext_dotnet_audit_skipped')}
              value={prot.web_config_skipped}
              hideIfEmpty
            />
            <KeyValueRow
              label="MachineKeys"
              value={
                prot.machine_keys_dir
                  ? `${prot.machine_keys_dir} (${prot.machine_keys_readable ? 'readable' : prot.machine_keys_skipped || 'not readable'})`
                  : undefined
              }
              hideIfEmpty
            />
          </div>
          {(prot.protected_sections?.length ?? 0) > 0 &&
            prot.protected_sections!.map((sec, idx) => (
              <div
                key={`${sec.section_path}-${idx}`}
                className="flex flex-col gap-2 rounded-md border border-border/50 bg-background/60 p-3"
              >
                <KeyValueRow
                  label={sec.section_path ?? 'section'}
                  value={[sec.protection_provider, sec.source].filter(Boolean).join(' · ')}
                />
                {sec.decrypt_error && (
                  <KeyValueRow
                    label={t('plugins.ext_dotnet_audit_error')}
                    value={sec.decrypt_error}
                  />
                )}
                {sec.decrypted_xml && (
                  <CodeBlockWithCopy
                    label={t('plugins.ext_dotnet_audit_decrypted_xml')}
                    value={sec.decrypted_xml}
                    onCopy={onCopy}
                  />
                )}
              </div>
            ))}
          {connEntries.length > 0 && (
            <div className="flex flex-col gap-1">
              <span className="text-2xs font-medium text-muted-foreground">
                {t('plugins.ext_dotnet_audit_conn_strings')} ({connEntries.length})
              </span>
              <div className="flex flex-col rounded-md border border-border/50 bg-background/60 px-3">
                {connEntries.map(([name, val]) => (
                  <KeyValueRow key={name} label={name} value={val} onCopy={() => onCopy(val)} />
                ))}
              </div>
            </div>
          )}
          {appSettingEntries.length > 0 && (
            <div className="flex flex-col gap-1">
              <span className="text-2xs font-medium text-muted-foreground">
                {t('plugins.ext_dotnet_audit_app_settings')} ({appSettingEntries.length})
              </span>
              <div className="flex flex-col rounded-md border border-border/50 bg-background/60 px-3">
                {appSettingEntries.map(([k, val]) => (
                  <KeyValueRow key={k} label={k} value={val} onCopy={() => onCopy(val)} />
                ))}
              </div>
            </div>
          )}
          {(prot.rsa_containers?.length ?? 0) > 0 && (
            <div className="flex flex-col gap-1">
              <span className="text-2xs font-medium text-muted-foreground">
                {t('plugins.ext_dotnet_audit_rsa_containers')}
              </span>
              <div className="flex flex-col rounded-md border border-border/50 bg-background/60 px-3">
                {prot.rsa_containers!.map((c, idx) => (
                  <KeyValueRow
                    key={`${c.container_name}-${idx}`}
                    label={`${c.container_name ?? ''} (${c.use_machine_store ? 'Machine' : 'User'})`}
                    value={
                      c.accessible
                        ? `accessible · exportable=${c.exportable ? '1' : '0'} · ${c.key_size ?? 0}b${c.unique_container_name ? ` · ${c.unique_container_name}` : ''}`
                        : c.error || 'inaccessible'
                    }
                    onCopy={
                      c.unique_container_name
                        ? () => onCopy(c.unique_container_name ?? '')
                        : undefined
                    }
                  />
                ))}
              </div>
            </div>
          )}
        </AuditSectionCard>
      )}

      {mk && (
        <AuditSectionCard
          title={t('plugins.ext_dotnet_audit_section_machine_key')}
          testId="dotnet-audit-machine-key"
        >
          <div className="flex flex-col">
            <KeyValueRow
              label={t('plugins.ext_dotnet_audit_present')}
              value={mk.present ? t('common.yes') : t('common.no')}
            />
            <KeyValueRow
              label={t('plugins.ext_dotnet_audit_source')}
              value={mk.source}
              hideIfEmpty
            />
            <KeyValueRow
              label="validationKey"
              value={mk.validation_key}
              hideIfEmpty
              onCopy={mk.validation_key ? () => onCopy(mk.validation_key ?? '') : undefined}
            />
            <KeyValueRow
              label="decryptionKey"
              value={mk.decryption_key}
              hideIfEmpty
              onCopy={mk.decryption_key ? () => onCopy(mk.decryption_key ?? '') : undefined}
            />
            <KeyValueRow
              label="validation / decryption"
              value={[mk.validation, mk.decryption].filter(Boolean).join(' / ')}
              hideIfEmpty
            />
            <KeyValueRow label="compatibilityMode" value={mk.compatibility_mode} hideIfEmpty />
            <KeyValueRow label="enableViewStateMac" value={mk.enable_view_state_mac} hideIfEmpty />
            <KeyValueRow
              label="viewStateEncryptionMode"
              value={mk.view_state_encryption_mode}
              hideIfEmpty
            />
            <KeyValueRow label="validateRequest" value={mk.validate_request} hideIfEmpty />
            <KeyValueRow
              label="autogen validationKey (hex)"
              value={mk.autogen_validation_key_hex}
              hideIfEmpty
              onCopy={
                mk.autogen_validation_key_hex
                  ? () => onCopy(mk.autogen_validation_key_hex ?? '')
                  : undefined
              }
            />
            <KeyValueRow
              label="autogen decryptionKey (hex)"
              value={mk.autogen_decryption_key_hex}
              hideIfEmpty
              onCopy={
                mk.autogen_decryption_key_hex
                  ? () => onCopy(mk.autogen_decryption_key_hex ?? '')
                  : undefined
              }
            />
          </div>
          {(mk.autogen_registry_keys?.length ?? 0) > 0 && (
            <div className="flex flex-col rounded-md border border-border/50 bg-background/60 px-3">
              {mk.autogen_registry_keys!.map((rk, idx) => (
                <KeyValueRow
                  key={`${rk.name}-${idx}`}
                  label={`${rk.registry_path ?? ''}\\${rk.name ?? ''}`}
                  value={rk.raw_hex ?? ''}
                  onCopy={rk.raw_hex ? () => onCopy(rk.raw_hex ?? '') : undefined}
                />
              ))}
            </div>
          )}
        </AuditSectionCard>
      )}

      {dp && (
        <AuditSectionCard
          title={t('plugins.ext_dotnet_audit_section_data_protection')}
          testId="dotnet-audit-data-protection"
        >
          <div className="flex flex-col">
            <KeyValueRow
              label={t('plugins.ext_dotnet_audit_available')}
              value={dp.available ? t('common.yes') : t('common.no')}
            />
            <KeyValueRow label="IKeyManager" value={dp.key_manager_type} hideIfEmpty />
            <KeyValueRow label="XmlRepository" value={dp.xml_repository_type} hideIfEmpty />
            <KeyValueRow
              label={t('plugins.ext_dotnet_audit_keyring_location')}
              value={dp.xml_repository_location}
              hideIfEmpty
              onCopy={
                dp.xml_repository_location
                  ? () => onCopy(dp.xml_repository_location ?? '')
                  : undefined
              }
            />
            <KeyValueRow label="XmlEncryptor" value={dp.xml_encryptor_type} hideIfEmpty />
            <KeyValueRow
              label={t('plugins.ext_dotnet_audit_skipped')}
              value={dp.key_files_skipped}
              hideIfEmpty
            />
          </div>
          {(dp.keys?.length ?? 0) > 0 &&
            dp.keys!.map((k, idx) => (
              <div
                key={`${k.key_id}-${idx}`}
                className="flex flex-col gap-2 rounded-md border border-border/50 bg-background/60 p-3"
              >
                <KeyValueRow
                  label="KeyId"
                  value={k.key_id}
                  onCopy={k.key_id ? () => onCopy(k.key_id ?? '') : undefined}
                />
                <KeyValueRow
                  label={t('plugins.ext_dotnet_audit_algorithms')}
                  value={[k.encryption_algorithm, k.validation_algorithm]
                    .filter(Boolean)
                    .join(' / ')}
                  hideIfEmpty
                />
                <KeyValueRow
                  label={t('plugins.ext_dotnet_audit_key_lifecycle')}
                  value={`${k.creation_date ?? ''} -> ${k.expiration_date ?? ''}${k.is_revoked ? ' [REVOKED]' : ''}`}
                />
                <KeyValueRow
                  label="MasterKey (Base64)"
                  value={k.master_key_base64}
                  hideIfEmpty
                  onCopy={k.master_key_base64 ? () => onCopy(k.master_key_base64 ?? '') : undefined}
                />
                <KeyValueRow
                  label="MasterKey (Hex)"
                  value={k.master_key_hex}
                  hideIfEmpty
                  onCopy={k.master_key_hex ? () => onCopy(k.master_key_hex ?? '') : undefined}
                />
                {k.descriptor_xml && (
                  <CodeBlockWithCopy
                    label="Descriptor XML"
                    value={k.descriptor_xml}
                    onCopy={onCopy}
                  />
                )}
              </div>
            ))}
          {(dp.key_files?.length ?? 0) > 0 &&
            dp.key_files!.map((kf, idx) => (
              <CodeBlockWithCopy
                key={`${kf.filename}-${idx}`}
                label={kf.path || kf.filename || 'key.xml'}
                value={kf.xml ?? ''}
                onCopy={onCopy}
              />
            ))}
        </AuditSectionCard>
      )}

      {iis && (
        <AuditSectionCard
          title={t('plugins.ext_dotnet_audit_section_iis')}
          testId="dotnet-audit-iis"
        >
          <div className="flex flex-col">
            <KeyValueRow label="APP_POOL_ID" value={iis.app_pool_id} hideIfEmpty />
            <KeyValueRow
              label="APP_POOL_CONFIG"
              value={iis.app_pool_config}
              hideIfEmpty
              onCopy={iis.app_pool_config ? () => onCopy(iis.app_pool_config ?? '') : undefined}
            />
            <KeyValueRow label="WEBSITE_SITE_NAME" value={iis.website_site_name} hideIfEmpty />
            <KeyValueRow
              label="ASPNETCORE_ENVIRONMENT"
              value={iis.aspnetcore_environment}
              hideIfEmpty
            />
            <KeyValueRow label="ASPNETCORE_URLS" value={iis.aspnetcore_urls} hideIfEmpty />
            <KeyValueRow
              label={t('plugins.ext_dotnet_audit_skipped')}
              value={iis.skipped_reason}
              hideIfEmpty
            />
            <KeyValueRow
              label="applicationHost.config"
              value={
                iis.global_config_path
                  ? `${iis.global_config_path} (${iis.global_config_readable ? 'readable' : iis.global_config_skipped || iis.global_config_error || 'not readable'})`
                  : undefined
              }
              hideIfEmpty
            />
          </div>
          {(iis.application_pools?.length ?? 0) > 0 && (
            <div className="flex flex-col gap-1">
              <span className="text-2xs font-medium text-muted-foreground">
                {t('plugins.ext_dotnet_audit_app_pools')} ({iis.application_pools!.length})
              </span>
              {iis.application_pools!.map((pool, idx) => (
                <div
                  key={`${pool.name}-${idx}`}
                  className="flex flex-col rounded-md border border-border/50 bg-background/60 px-3"
                >
                  <KeyValueRow
                    label={pool.name ?? 'pool'}
                    value={[
                      pool.managed_runtime_version,
                      pool.managed_pipeline_mode,
                      pool.identity_type,
                    ]
                      .filter(Boolean)
                      .join(' · ')}
                  />
                  <KeyValueRow
                    label={t('plugins.ext_dotnet_audit_username')}
                    value={pool.user_name}
                    hideIfEmpty
                    onCopy={pool.user_name ? () => onCopy(pool.user_name ?? '') : undefined}
                  />
                  <KeyValueRow
                    label={t('plugins.ext_dotnet_audit_password')}
                    value={pool.password}
                    hideIfEmpty
                    onCopy={pool.password ? () => onCopy(pool.password ?? '') : undefined}
                  />
                </div>
              ))}
            </div>
          )}
          {(iis.sites?.length ?? 0) > 0 && (
            <div className="flex flex-col gap-1">
              <span className="text-2xs font-medium text-muted-foreground">
                {t('plugins.ext_dotnet_audit_iis_sites')} ({iis.sites!.length})
              </span>
              {iis.sites!.map((s, idx) => (
                <div
                  key={`${s.name}-${idx}`}
                  className="flex flex-col rounded-md border border-border/50 bg-background/60 px-3"
                >
                  <KeyValueRow
                    label={`${s.name ?? ''} (id=${s.id ?? ''})`}
                    value={(s.bindings ?? [])
                      .map((b) => `${b.protocol ?? ''}:${b.binding_information ?? ''}`)
                      .join(', ')}
                  />
                  {(s.applications ?? []).map((appItem, appIdx) => (
                    <React.Fragment key={`${appItem.path}-${appIdx}`}>
                      <KeyValueRow
                        label={`app ${appItem.path ?? '/'} (${appItem.application_pool ?? ''})`}
                        value={(appItem.virtual_directories ?? [])
                          .map((vd) => `${vd.path ?? '/'} -> ${vd.physical_path ?? ''}`)
                          .join('; ')}
                      />
                      {(appItem.virtual_directories ?? []).map((vd, vdIdx) => (
                        <React.Fragment key={`${vd.path}-${vdIdx}`}>
                          <KeyValueRow
                            label={`vdir ${vd.path ?? '/'} user`}
                            value={vd.user_name}
                            hideIfEmpty
                            onCopy={vd.user_name ? () => onCopy(vd.user_name ?? '') : undefined}
                          />
                          <KeyValueRow
                            label={`vdir ${vd.path ?? '/'} password`}
                            value={vd.password}
                            hideIfEmpty
                            onCopy={vd.password ? () => onCopy(vd.password ?? '') : undefined}
                          />
                        </React.Fragment>
                      ))}
                    </React.Fragment>
                  ))}
                </div>
              ))}
            </div>
          )}
        </AuditSectionCard>
      )}

      {ck && (
        <AuditSectionCard
          title={t('plugins.ext_dotnet_audit_section_cloud_k8s')}
          testId="dotnet-audit-cloud-k8s"
        >
          {ck.kubernetes && (
            <div className="flex flex-col">
              <KeyValueRow
                label="Kubernetes"
                value={ck.kubernetes.detected ? t('common.yes') : t('common.no')}
              />
              <KeyValueRow
                label={t('plugins.ext_dotnet_audit_container_detected')}
                value={ck.kubernetes.container_detected ? t('common.yes') : t('common.no')}
              />
              <KeyValueRow
                label="K8s API"
                value={
                  ck.kubernetes.service_host
                    ? `${ck.kubernetes.service_host}:${ck.kubernetes.service_port ?? ''}`
                    : undefined
                }
                hideIfEmpty
              />
              <KeyValueRow
                label="Namespace"
                value={ck.kubernetes.namespace}
                hideIfEmpty
                onCopy={
                  ck.kubernetes.namespace ? () => onCopy(ck.kubernetes?.namespace ?? '') : undefined
                }
              />
              <KeyValueRow
                label={t('plugins.ext_dotnet_audit_skipped')}
                value={ck.kubernetes.sa_token_skipped}
                hideIfEmpty
              />
              {ck.kubernetes.token && (
                <CodeBlockWithCopy
                  label="ServiceAccount Token"
                  value={ck.kubernetes.token}
                  onCopy={onCopy}
                />
              )}
            </div>
          )}
          {ck.cloud && (
            <div className="flex flex-col gap-2">
              <KeyValueRow
                label={t('plugins.ext_dotnet_audit_cloud_provider')}
                value={ck.cloud.provider || '-'}
              />
              <KeyValueRow
                label="IMDSv1 Open"
                value={
                  ck.cloud.provider === 'aws'
                    ? ck.cloud.imdsv1_open
                      ? t('common.yes')
                      : t('common.no')
                    : undefined
                }
                hideIfEmpty
              />
              <KeyValueRow label="IAM Role" value={ck.cloud.iam_role} hideIfEmpty />
              <KeyValueRow
                label="IMDSv2 Token"
                value={ck.cloud.imdsv2_token}
                hideIfEmpty
                onCopy={
                  ck.cloud.imdsv2_token ? () => onCopy(ck.cloud?.imdsv2_token ?? '') : undefined
                }
              />
              {ck.cloud.iam_credentials_json && (
                <CodeBlockWithCopy
                  label="IAM Credentials"
                  value={ck.cloud.iam_credentials_json}
                  onCopy={onCopy}
                />
              )}
              {ck.cloud.instance_metadata && (
                <CodeBlockWithCopy
                  label="Instance Metadata"
                  value={ck.cloud.instance_metadata}
                  onCopy={onCopy}
                />
              )}
            </div>
          )}
        </AuditSectionCard>
      )}

      {warnings.length > 0 && (
        <AuditSectionCard
          title={t('plugins.ext_dotnet_audit_section_warnings')}
          testId="dotnet-audit-warnings"
        >
          <ul className="flex list-disc flex-col gap-1 ps-4 font-mono text-2xs text-muted-foreground">
            {warnings.map((w, idx) => (
              <li key={idx}>{w}</li>
            ))}
          </ul>
        </AuditSectionCard>
      )}
    </div>
  );
}

export const PluginExecutionResultCard: React.FC<Props> = ({
  response,
  siteId,
  compact = false,
  onOpenPathInFiles,
}) => {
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
    if (response.plugin_id === 'desktop.screenshot') {
      return (
        <DesktopScreenshotResult
          response={response}
          siteId={siteId}
          onOpenPathInFiles={onOpenPathInFiles}
        />
      );
    }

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

    if (response.plugin_id === 'dotnet.config_audit') {
      return <DotNetConfigAuditResult data={data} onCopy={(text) => void handleCopy(text)} />;
    }

    if (response.plugin_id === 'java.memory_dump') {
      const dumpPath = data.path;
      const isHistogram =
        data.z === 'g' ||
        data.z === 'raw' ||
        Boolean(data.d) ||
        Boolean(data.classes) ||
        Boolean(data.entries) ||
        Boolean(data.rows);
      let histogramSummary =
        data.z === 'g'
          ? t('plugins.ext_memdump_histogram_compressed')
          : t('plugins.ext_memdump_histogram_ready');
      if (data.z === 'raw' && data.d) {
        try {
          const parsed = JSON.parse(data.d) as {
            matched_classes?: number;
            returned_classes?: number;
            total_instances?: number;
          };
          if (typeof parsed.returned_classes === 'number') {
            histogramSummary = `${t('plugins.ext_memdump_histogram_ready')} (${parsed.returned_classes} / ${parsed.matched_classes ?? parsed.returned_classes})`;
          }
        } catch {
          // keep default summary
        }
      }
      return (
        <div className="flex flex-col gap-3">
          <div className="flex flex-col">
            {isHistogram && (
              <KeyValueRow
                label={t('plugins.schema.memdump_action_histogram')}
                value={histogramSummary}
              />
            )}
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
              <div className="flex items-center justify-between text-2xs text-muted-foreground">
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
                viewportClassName="p-3 pr-4 pb-4 font-mono text-2xs whitespace-pre-wrap break-all text-foreground"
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
        viewportClassName="p-3 pr-4 pb-4 font-mono text-2xs leading-relaxed text-foreground"
        padContent={false}
      >
        {JSON.stringify(data, null, 2)}
      </ScrollArea>
    );
  }

  return (
    <div
      data-testid="plugin-exec-result-card"
      className={cn(
        'flex flex-col border border-border bg-card',
        compact ? 'gap-2 rounded-xl p-3' : 'gap-3 rounded-2xl p-4'
      )}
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
        <div className="flex items-center gap-3 font-mono text-2xs text-muted-foreground">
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
          viewportClassName="p-3 pr-4 pb-4 font-mono text-2xs leading-relaxed text-foreground"
          padContent={false}
        >
          {JSON.stringify(data, null, 2)}
        </ScrollArea>
      )}
    </div>
  );
};
