import React, { useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { EyeIcon, ViewOffSlashIcon } from '@hugeicons/core-free-icons';

import {
  KeyValueListEditor,
  type KeyValuePreset,
} from '@/components/site-config/KeyValueListEditor';
import { TlsOptionsSection } from '@/components/site-config/TlsOptionsSection';
import type { SiteConfigController } from '@/components/site-config/useSiteConfigController';
import { Button } from '@/components/ui/button';
import { Field, FieldDescription, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { TooltipLabel } from '@/components/ui/tooltip';
import { useI18n } from '@/lib/i18n';

export const HEADER_PRESETS: KeyValuePreset[] = [
  {
    label: '+ User-Agent',
    name: 'User-Agent',
    value: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36',
  },
  { label: '+ Authorization', name: 'Authorization', value: 'Bearer ' },
  { label: '+ Cookie', name: 'Cookie', value: '' },
];

interface Props {
  controller: SiteConfigController;
}

export const AdvancedOptionsFields: React.FC<Props> = ({ controller: c }) => {
  const { t } = useI18n();
  const [revealProxyAuth, setRevealProxyAuth] = useState(false);
  const proxyHasInlineAuth = c.proxyUrl.includes('@');

  return (
    <div className="flex flex-col gap-3" data-testid="advanced-options-content">
      <Field>
        <FieldLabel htmlFor="create-site-proxy-input">{t('modal.proxy')}</FieldLabel>
        <div className="relative flex items-center">
          <Input
            id="create-site-proxy-input"
            type={proxyHasInlineAuth && !revealProxyAuth ? 'password' : 'text'}
            className={proxyHasInlineAuth ? 'pr-8 font-mono' : 'font-mono'}
            data-testid="create-site-proxy"
            value={c.proxyUrl}
            onChange={(e) => {
              const next = e.target.value;
              c.setProxyUrl(next);
              if (!next.includes('@')) {
                setRevealProxyAuth(false);
              }
            }}
            placeholder={t('modal.proxy_placeholder')}
          />
          {proxyHasInlineAuth && (
            <TooltipLabel
              content={revealProxyAuth ? t('modal.hide_secret') : t('modal.reveal_secret')}
            >
              <Button
                type="button"
                size="icon-xs"
                variant="ghost"
                className="absolute right-1"
                data-testid="toggle-proxy-visibility-btn"
                aria-label={revealProxyAuth ? t('modal.hide_secret') : t('modal.reveal_secret')}
                onClick={() => setRevealProxyAuth((v) => !v)}
              >
                <HugeiconsIcon
                  icon={revealProxyAuth ? ViewOffSlashIcon : EyeIcon}
                  strokeWidth={2}
                  className="size-3.5"
                />
              </Button>
            </TooltipLabel>
          )}
        </div>
        {c.isEdit && c.localSite?.proxy_has_auth && (
          <FieldDescription>{t('modal.proxy_auth_stored')}</FieldDescription>
        )}
      </Field>

      <TlsOptionsSection
        expanded={c.showAdvancedTLS}
        onToggleExpanded={() => c.setShowAdvancedTLS((v) => !v)}
        tlsVerify={c.tlsVerify}
        onChangeTlsVerify={c.setTlsVerify}
        caCertPem={c.caCertPem}
        onChangeCaCertPem={c.setCaCertPem}
      />

      <KeyValueListEditor
        title={t('modal.custom_headers')}
        expanded={c.showCustomHeaders}
        onToggleExpanded={() => c.setShowCustomHeaders((v) => !v)}
        rows={c.headerRows}
        presets={HEADER_PRESETS}
        onAddPreset={(presetName, presetValue) => {
          c.setShowCustomHeaders(true);
          c.setHeaderRows((prev) => {
            if (prev.some((r) => r.name.trim().toLowerCase() === presetName.toLowerCase())) {
              return prev;
            }
            return [...prev, { id: c.nextRowId(), name: presetName, value: presetValue }];
          });
        }}
        onAddRow={() => {
          c.setShowCustomHeaders(true);
          c.setHeaderRows((prev) => [...prev, { id: c.nextRowId(), name: '', value: '' }]);
        }}
        onUpdateRow={(id, field, val) =>
          c.setHeaderRows((prev) => prev.map((r) => (r.id === id ? { ...r, [field]: val } : r)))
        }
        onRemoveRow={(id) => c.setHeaderRows((prev) => prev.filter((r) => r.id !== id))}
        emptyTitle={t('empty.kv_headers')}
        helperNote={t('modal.headers_secret_hint')}
        namePlaceholder={t('modal.header_name_placeholder')}
        valuePlaceholder={t('modal.header_value_placeholder')}
        removeAriaLabel={t('common.delete')}
        toggleTestId="toggle-custom-headers-btn"
        editorTestId="custom-headers-editor"
        addTestId="add-custom-header-btn"
        rowNameTestIdPrefix="custom-header-name"
        rowValueTestIdPrefix="custom-header-value"
        rowRemoveTestIdPrefix="remove-custom-header"
        caseInsensitiveKeys
      />

      <KeyValueListEditor
        title={t('modal.custom_query_params')}
        expanded={c.showCustomQueryParams}
        onToggleExpanded={() => c.setShowCustomQueryParams((v) => !v)}
        rows={c.queryParamRows}
        onAddRow={() => {
          c.setShowCustomQueryParams(true);
          c.setQueryParamRows((prev) => [...prev, { id: c.nextRowId(), name: '', value: '' }]);
        }}
        onUpdateRow={(id, field, val) =>
          c.setQueryParamRows((prev) => prev.map((r) => (r.id === id ? { ...r, [field]: val } : r)))
        }
        onRemoveRow={(id) => c.setQueryParamRows((prev) => prev.filter((r) => r.id !== id))}
        emptyTitle={t('empty.kv_query')}
        namePlaceholder={t('modal.query_name_placeholder')}
        valuePlaceholder={t('modal.query_value_placeholder')}
        nameAriaLabel={t('modal.query_name_placeholder')}
        valueAriaLabel={t('modal.query_value_placeholder')}
        removeAriaLabel={t('common.delete')}
        toggleTestId="toggle-custom-query-params-btn"
        editorTestId="custom-query-params-editor"
        editorId="custom-query-params-editor"
        addTestId="add-custom-query-param-btn"
        rowNameTestIdPrefix="custom-query-param-name"
        rowValueTestIdPrefix="custom-query-param-value"
        rowRemoveTestIdPrefix="remove-custom-query-param"
      />
    </div>
  );
};
