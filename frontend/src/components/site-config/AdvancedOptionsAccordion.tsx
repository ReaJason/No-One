import React from 'react';

import {
  KeyValueListEditor,
  type KeyValuePreset,
} from '@/components/site-config/KeyValueListEditor';
import { SiteProxyField } from '@/components/SiteProxyField';
import { RelayBindingSection } from '@/components/site-config/RelayBindingSection';
import { TlsOptionsSection } from '@/components/site-config/TlsOptionsSection';
import type { SiteConfigController } from '@/components/site-config/useSiteConfigController';
import { useI18n } from '@/lib/i18n';
import { generateRandomBrowserUA } from '@/lib/tlsFingerprint';
import { effectiveTrafficProtocol, trafficProtocolForEndpoint } from '@/lib/traffic/trafficProfile';

export const HEADER_PRESETS: KeyValuePreset[] = [
  {
    label: '+ User-Agent',
    name: 'User-Agent',
    value: '',
  },
  { label: '+ Authorization', name: 'Authorization', value: 'Bearer ' },
  { label: '+ Cookie', name: 'Cookie', value: '' },
];

interface Props {
  controller: SiteConfigController;
  onOpenProxyPresetsSettings?: () => void;
}

export const AdvancedOptionsFields: React.FC<Props> = ({
  controller: c,
  onOpenProxyPresetsSettings,
}) => {
  const { t } = useI18n();
  const selectedProfile =
    c.parsedTrafficProfile ||
    c.trafficProfiles.find((p) => p.id === c.selectedTrafficProfileID) ||
    null;
  const isDubboMode =
    trafficProtocolForEndpoint(c.endpoint) === 'dubbo' ||
    (!c.endpoint.trim() && effectiveTrafficProtocol(selectedProfile) === 'dubbo');

  return (
    <div className="flex flex-col gap-3" data-testid="advanced-options-content">
      <SiteProxyField
        inputId="create-site-proxy-input"
        currentSiteId={c.localSite?.id || null}
        allSites={c.allSites}
        maxHopDepth={c.maxHopDepth}
        proxyMode={c.proxyMode}
        proxyUrl={c.proxyUrl}
        proxySiteId={c.proxySiteId}
        onChangeProxyMode={c.setProxyMode}
        onChangeProxyUrl={c.setProxyUrl}
        onChangeProxySiteId={c.setProxySiteId}
        onManagePresets={onOpenProxyPresetsSettings}
      />

      {!isDubboMode && (
        <TlsOptionsSection
          expanded={c.showAdvancedTLS}
          onToggleExpanded={() => c.setShowAdvancedTLS((v) => !v)}
          tlsVerify={c.tlsVerify}
          onChangeTlsVerify={c.setTlsVerify}
          caCertPem={c.caCertPem}
          onChangeCaCertPem={c.setCaCertPem}
          tlsFingerprint={c.tlsFingerprint}
          onChangeTlsFingerprint={c.setTlsFingerprint}
          tlsJa3={c.tlsJa3}
          onChangeTlsJa3={c.setTlsJa3}
        />
      )}

      <KeyValueListEditor
        title={t('modal.custom_headers')}
        expanded={c.showCustomHeaders}
        onToggleExpanded={() => c.setShowCustomHeaders((v) => !v)}
        rows={c.headerRows}
        presets={HEADER_PRESETS}
        onAddPreset={(presetName, presetValue) => {
          const resolvedValue =
            presetName.toLowerCase() === 'user-agent'
              ? generateRandomBrowserUA(
                  c.tlsFingerprint || c.parsedTrafficProfile?.tls_fingerprint || 'random'
                )
              : presetValue;
          c.setShowCustomHeaders(true);
          c.setHeaderRows((prev) => {
            if (prev.some((r) => r.name.trim().toLowerCase() === presetName.toLowerCase())) {
              return prev;
            }
            return [...prev, { id: c.nextRowId(), name: presetName, value: resolvedValue }];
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
        namePlaceholder={t('modal.header_name_placeholder')}
        valuePlaceholder={t('modal.header_value_placeholder')}
        nameAriaLabel={t('modal.header_name_placeholder')}
        valueAriaLabel={t('modal.header_value_placeholder')}
        removeAriaLabel={t('common.delete')}
        toggleTestId="toggle-custom-headers-btn"
        editorTestId="custom-headers-editor"
        editorId="custom-headers-editor"
        addTestId="add-custom-header-btn"
        rowNameTestIdPrefix="custom-header-name"
        rowValueTestIdPrefix="custom-header-value"
        rowRemoveTestIdPrefix="remove-custom-header"
        caseInsensitiveKeys
      />

      {!isDubboMode && (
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
            c.setQueryParamRows((prev) =>
              prev.map((r) => (r.id === id ? { ...r, [field]: val } : r))
            )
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
      )}

      {!isDubboMode && (
        <RelayBindingSection
          idPrefix="create-site"
          pipelines={c.relayPipelines}
          selectedPipelineId={c.relayPipelineId}
          relayVars={c.relayVars}
          onSelectPipeline={c.handleSelectRelayPipeline}
          onChangeRelayVar={c.handleChangeRelayVar}
        />
      )}
    </div>
  );
};
