import React, { useEffect, useMemo, useRef } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Alert02Icon, CheckmarkCircle02Icon } from '@hugeicons/core-free-icons';

import { AdvancedOptionsFields } from '@/components/site-config/AdvancedOptionsAccordion';
import { ConnectionTestFeedback } from '@/components/site-config/ConnectionTestBar';
import { keyValueRowsToRecord } from '@/components/site-config/KeyValueListEditor';
import type { SiteConfigController } from '@/components/site-config/useSiteConfigController';
import { Button } from '@/components/ui/button';
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { isTlsEndpointUrl } from '@/lib/endpointUrl';
import { useI18n } from '@/lib/i18n';
import { doesHeaderValueSatisfyGatePatch } from '@/lib/javaTrafficGate';
import { getRuntimeMeta } from '@/lib/runtimeMeta';

interface Props {
  controller: SiteConfigController;
  endpointInputRef?: React.RefObject<HTMLInputElement | null>;
  onOpenProxyPresetsSettings?: () => void;
}

export const StepConnectionTest: React.FC<Props> = ({
  controller: c,
  endpointInputRef,
  onOpenProxyPresetsSettings,
}) => {
  const { t } = useI18n();
  const runtimeMeta = getRuntimeMeta(c.runtime, t);

  const patch = c.script?.connection_patch;
  const hasConnectionPatch = Boolean(
    patch &&
    (Object.keys(patch.suggested_headers || {}).length > 0 ||
      Object.keys(patch.suggested_query_params || {}).length > 0)
  );

  const isGateSynced = useMemo(() => {
    if (!hasConnectionPatch || !patch) return false;
    const currentHeaders = keyValueRowsToRecord(c.headerRows);
    const currentHeadersLower = new Map<string, string>(
      Object.entries(currentHeaders).map(([k, v]) => [k.toLowerCase(), v])
    );
    for (const [k, v] of Object.entries(patch.suggested_headers || {})) {
      if (!doesHeaderValueSatisfyGatePatch(k, currentHeadersLower.get(k.toLowerCase()), v)) {
        return false;
      }
    }
    const currentQuery = keyValueRowsToRecord(c.queryParamRows);
    for (const [k, v] of Object.entries(patch.suggested_query_params || {})) {
      if (currentQuery[k] !== v) return false;
    }
    return true;
  }, [hasConnectionPatch, patch, c.headerRows, c.queryParamRows]);

  const testFeedbackRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (c.testState.status === 'idle') return;
    testFeedbackRef.current?.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
  }, [c.testState.status]);

  const showHttpsUnverifiedHint =
    !c.endpointError && isTlsEndpointUrl(c.endpoint) && !c.tlsVerify && !c.caCertPem.trim();

  return (
    <div className="flex flex-col gap-6" data-testid="wizard-panel-connect">
      <div className="flex flex-col gap-1">
        <h3 className="font-heading text-sm font-semibold text-foreground">
          <ZhHeadingText>{t('wizard.connect_heading')}</ZhHeadingText>
        </h3>
        <p className="text-xs text-muted-foreground">{t('wizard.connect_desc')}</p>
      </div>

      {hasConnectionPatch && isGateSynced && (
        <div
          className="flex items-center gap-2 rounded-md border border-status-ok/30 bg-status-ok/5 px-3 py-2 text-xs text-status-ok"
          data-testid="wizard-gate-synced-banner"
        >
          <HugeiconsIcon
            icon={CheckmarkCircle02Icon}
            strokeWidth={2}
            className="size-3.5 shrink-0"
          />
          <span>{t('wizard.gate_synced_ok')}</span>
        </div>
      )}

      <FieldGroup className="gap-3">
        <Field>
          <FieldLabel htmlFor="create-site-endpoint-input">{t('modal.endpoint')}</FieldLabel>
          <Input
            ref={endpointInputRef}
            id="create-site-endpoint-input"
            size="sm"
            className="font-mono"
            data-testid="create-site-endpoint"
            autoFocus
            aria-invalid={Boolean(c.endpointError) || undefined}
            aria-describedby={showHttpsUnverifiedHint ? 'wizard-https-unverified-hint' : undefined}
            value={c.endpoint}
            onChange={(e) => c.setEndpoint(e.target.value)}
            placeholder={runtimeMeta.endpointPlaceholder}
          />
          {c.endpointError ? (
            <FieldError data-testid="create-site-endpoint-error">{c.endpointError}</FieldError>
          ) : c.endpoint.trim() && c.testState.status === 'idle' ? (
            <FieldDescription>{t('wizard.endpoint_enter_hint')}</FieldDescription>
          ) : null}
          {showHttpsUnverifiedHint && (
            <div
              id="wizard-https-unverified-hint"
              className="mt-1 flex flex-wrap items-center justify-between gap-2 rounded-md border border-status-warn/40 bg-status-warn/10 px-3 py-2 text-[11px] text-status-warn"
              data-testid="wizard-https-unverified-hint"
            >
              <span className="flex items-center gap-2">
                <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="size-3.5 shrink-0" />
                <span>{t('wizard.https_tls_unverified_hint')}</span>
              </span>
              <Button
                type="button"
                size="xs"
                variant="outline"
                onClick={() => c.setTlsVerify(true)}
              >
                {t('wizard.https_enable_tls_verify')}
              </Button>
            </div>
          )}
        </Field>

        <AdvancedOptionsFields
          controller={c}
          onOpenProxyPresetsSettings={onOpenProxyPresetsSettings}
        />
      </FieldGroup>

      {c.testState.status !== 'idle' && (
        <div
          ref={testFeedbackRef}
          className={
            c.testState.status === 'ok'
              ? 'rounded-xl border border-status-ok/30 bg-status-ok/5 p-4'
              : c.testState.status === 'testing'
                ? 'rounded-xl border border-border bg-card p-4'
                : undefined
          }
        >
          <ConnectionTestFeedback state={c.testState} runtimeLabel={runtimeMeta.label} />
        </div>
      )}
    </div>
  );
};
