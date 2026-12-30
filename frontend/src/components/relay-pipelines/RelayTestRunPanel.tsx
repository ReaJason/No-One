import React, { useEffect, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  AlertCircleIcon,
  Cancel01Icon,
  CheckmarkCircle02Icon,
  PlayIcon,
} from '@hugeicons/core-free-icons';

import { api, formatErrorHint } from '@/api';
import {
  filterRelayVarsForSubmit,
  RELAY_HTTP_METHODS,
  resolveRelayInputVars,
} from '@/components/relay-pipelines/relayPipelineUtils';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Field, FieldDescription, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { Spinner } from '@/components/ui/spinner';
import { Textarea } from '@/components/ui/textarea';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { useI18n } from '@/lib/i18n';
import type { RelayPipelineSpec, RelayRequestMutation, RelayTestRunResult, Site } from '@/types';

interface Props {
  pipeline: RelayPipelineSpec;
  sites: Site[];
  disabled?: boolean;
  onClose: () => void;
}

function renderKeyValueMap(title: string, map?: Record<string, string>) {
  const entries = Object.entries(map || {});
  if (entries.length === 0) return null;
  return (
    <div className="flex flex-col gap-1">
      <span className="text-2xs font-medium text-muted-foreground">{title}</span>
      <div className="flex flex-col gap-1 rounded-md border border-border/60 bg-background/60 p-2 font-mono text-2xs">
        {entries.map(([k, v]) => (
          <div key={k} className="flex flex-wrap gap-2 break-all">
            <span className="font-semibold text-foreground">{k}:</span>
            <span className="text-muted-foreground">{v}</span>
          </div>
        ))}
      </div>
    </div>
  );
}

function hasAnyMutation(m?: RelayRequestMutation): boolean {
  if (!m) return false;
  return (
    Object.keys(m.headers || {}).length > 0 ||
    Object.keys(m.query || {}).length > 0 ||
    Object.keys(m.cookies || {}).length > 0 ||
    Object.keys(m.form_fields || {}).length > 0 ||
    Object.keys(m.placeholders || {}).length > 0
  );
}

export const RelayTestRunPanel: React.FC<Props> = ({
  pipeline,
  sites,
  disabled = false,
  onClose,
}) => {
  const { t } = useI18n();
  const [selectedSiteId, setSelectedSiteId] = useState('');
  const [endpoint, setEndpoint] = useState('');
  const [sampleMethod, setSampleMethod] = useState('POST');
  const [sampleBody, setSampleBody] = useState('');
  const [relayVars, setRelayVars] = useState<Record<string, string>>(() =>
    resolveRelayInputVars(pipeline.inputs)
  );
  const [running, setRunning] = useState(false);
  const [runError, setRunError] = useState('');
  const [result, setResult] = useState<RelayTestRunResult | null>(null);
  const showSpinner = useDelayedLoading(running);

  useEffect(() => {
    setRelayVars((prev) => resolveRelayInputVars(pipeline.inputs, prev));
  }, [pipeline.id, pipeline.inputs]);

  function handleSelectSite(siteId: string) {
    setSelectedSiteId(siteId);
    const site = sites.find((item) => item.id === siteId);
    if (!site) return;
    if (site.endpoint) setEndpoint(site.endpoint);
    if (site.relay_vars) {
      setRelayVars(resolveRelayInputVars(pipeline.inputs, site.relay_vars));
    }
  }

  async function handleRunTest() {
    if (!selectedSiteId && !endpoint.trim()) {
      setRunError(t('relay.test_need_target'));
      return;
    }
    setRunning(true);
    setRunError('');
    setResult(null);
    try {
      const vars = filterRelayVarsForSubmit(pipeline.inputs, relayVars);
      const res = await api.testRelayPipeline({
        pipeline,
        ...(selectedSiteId ? { site_id: selectedSiteId } : {}),
        ...(endpoint.trim() ? { endpoint: endpoint.trim() } : {}),
        ...(Object.keys(vars).length > 0 ? { relay_vars: vars } : {}),
        sample_method: sampleMethod,
        ...(sampleBody ? { sample_body: sampleBody } : {}),
      });
      setResult(res.result);
    } catch (err) {
      setRunError(formatErrorHint(err));
    } finally {
      setRunning(false);
    }
  }

  return (
    <section
      className="flex flex-col gap-3 rounded-xl border border-primary/40 bg-card p-4"
      data-testid="relay-test-panel"
    >
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/60 pb-2">
        <div className="flex items-center gap-2">
          <HugeiconsIcon icon={PlayIcon} strokeWidth={2} className="size-4 text-primary" />
          <h4 className="text-xs font-semibold text-foreground">{t('relay.test_panel_title')}</h4>
        </div>
        <Button
          type="button"
          size="icon-sm"
          variant="ghost"
          aria-label={t('common.close')}
          onClick={onClose}
        >
          <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} />
        </Button>
      </div>

      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <Field>
          <FieldLabel htmlFor="relay-test-site-select">{t('relay.test_site_label')}</FieldLabel>
          <NativeSelect
            id="relay-test-site-select"
            size="sm"
            className="w-full"
            data-testid="relay-test-site-select"
            value={selectedSiteId}
            onChange={(e) => handleSelectSite(e.target.value)}
          >
            <NativeSelectOption value="">{t('relay.test_site_none')}</NativeSelectOption>
            {sites.map((site) => (
              <NativeSelectOption key={site.id} value={site.id}>
                {site.name} ({site.endpoint || site.id})
              </NativeSelectOption>
            ))}
          </NativeSelect>
        </Field>

        <Field>
          <FieldLabel htmlFor="relay-test-endpoint-input">
            {t('relay.test_endpoint_label')}
          </FieldLabel>
          <Input
            id="relay-test-endpoint-input"
            size="sm"
            className="font-mono text-xs"
            data-testid="relay-test-endpoint-input"
            placeholder="https://target.example/app"
            value={endpoint}
            onChange={(e) => setEndpoint(e.target.value)}
          />
        </Field>
      </div>

      {(pipeline.inputs?.length || 0) > 0 && (
        <div className="flex flex-col gap-2 rounded-lg border border-border/60 bg-muted/20 p-3">
          <span className="text-2xs font-semibold text-foreground">
            {t('relay.test_inputs_title')}
          </span>
          <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
            {(pipeline.inputs || []).map((field) => (
              <Field key={field.key}>
                <FieldLabel htmlFor={`relay-test-var-${field.key}`}>
                  {field.label || field.key}
                  {field.required ? ' *' : ''}
                </FieldLabel>
                <Input
                  id={`relay-test-var-${field.key}`}
                  size="sm"
                  className="font-mono text-xs"
                  data-testid={`relay-test-var-${field.key}`}
                  placeholder={field.placeholder || field.default_value || ''}
                  value={relayVars[field.key] ?? ''}
                  onChange={(e) =>
                    setRelayVars((prev) => ({ ...prev, [field.key]: e.target.value }))
                  }
                />
                {field.description && <FieldDescription>{field.description}</FieldDescription>}
              </Field>
            ))}
          </div>
        </div>
      )}

      <div className="grid grid-cols-1 gap-3 sm:grid-cols-[140px_minmax(0,1fr)]">
        <Field>
          <FieldLabel htmlFor="relay-test-method-select">
            {t('relay.test_sample_method')}
          </FieldLabel>
          <NativeSelect
            id="relay-test-method-select"
            size="sm"
            className="w-full"
            value={sampleMethod}
            onChange={(e) => setSampleMethod(e.target.value)}
          >
            {RELAY_HTTP_METHODS.map((m) => (
              <NativeSelectOption key={m} value={m}>
                {m}
              </NativeSelectOption>
            ))}
          </NativeSelect>
        </Field>
        <Field>
          <FieldLabel htmlFor="relay-test-sample-body">{t('relay.test_sample_body')}</FieldLabel>
          <Textarea
            id="relay-test-sample-body"
            className="min-h-12 font-mono text-xs"
            value={sampleBody}
            onChange={(e) => setSampleBody(e.target.value)}
          />
        </Field>
      </div>

      <div className="flex items-center justify-end gap-2">
        <Button
          type="button"
          size="sm"
          data-testid="relay-test-run-btn"
          disabled={disabled || running}
          onClick={() => void handleRunTest()}
        >
          {showSpinner ? (
            <Spinner data-icon="inline-start" />
          ) : (
            <HugeiconsIcon icon={PlayIcon} strokeWidth={2} data-icon="inline-start" />
          )}
          {running ? t('relay.test_running') : t('relay.test_run_btn')}
        </Button>
      </div>

      {runError && (
        <Alert variant="destructive">
          <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
          <AlertDescription>{runError}</AlertDescription>
        </Alert>
      )}

      {result && (
        <div
          className="flex flex-col gap-3 rounded-lg border border-border bg-muted/20 p-4"
          data-testid="relay-test-result"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              {result.ok ? (
                <Badge variant="success">
                  <HugeiconsIcon icon={CheckmarkCircle02Icon} strokeWidth={2} />
                  {t('relay.test_status_ok')}
                </Badge>
              ) : (
                <Badge variant="destructive">
                  <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                  {t('relay.test_status_failed')}
                </Badge>
              )}
              <span className="font-mono text-2xs tabular-nums text-muted-foreground">
                {result.duration_ms} ms
              </span>
            </div>
            <span className="font-mono text-2xs tabular-nums text-muted-foreground">
              {t('relay.test_steps_count', { count: result.steps?.length || 0 })}
            </span>
          </div>

          {result.error && (
            <Alert variant="destructive">
              <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
              <AlertDescription className="font-mono text-xs">{result.error}</AlertDescription>
            </Alert>
          )}

          {(result.steps || []).length > 0 && (
            <div className="flex flex-col gap-2">
              <span className="text-2xs font-semibold text-foreground">
                {t('relay.test_trace_title')}
              </span>
              {result.steps.map((step, idx) => (
                <div
                  key={`${step.step_id}-${idx}`}
                  className="flex flex-col gap-2 rounded-md border border-border/70 bg-card p-3"
                  data-testid={`relay-trace-step-${idx}`}
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex flex-wrap items-center gap-2">
                      <Badge variant="outline" className="font-mono text-2xs">
                        {step.phase}
                      </Badge>
                      <span className="font-mono text-xs font-semibold text-foreground">
                        {step.step_name || step.step_id}
                      </span>
                      <Badge variant="secondary" className="font-mono text-2xs">
                        {step.step_type}
                      </Badge>
                      {step.skipped && <Badge variant="warning">{t('relay.trace_skipped')}</Badge>}
                      {step.error && <Badge variant="destructive">{t('relay.trace_error')}</Badge>}
                    </div>
                    <span className="font-mono text-2xs tabular-nums text-muted-foreground">
                      {step.duration_ms} ms
                    </span>
                  </div>

                  {(step.http_method || step.http_url || step.http_status) && (
                    <div className="flex flex-wrap items-center gap-2 font-mono text-2xs text-muted-foreground">
                      {step.http_method && (
                        <span className="font-semibold text-foreground">{step.http_method}</span>
                      )}
                      {step.http_status ? (
                        <Badge variant={step.http_status < 400 ? 'success' : 'warning'}>
                          HTTP {step.http_status}
                        </Badge>
                      ) : null}
                      {step.http_url && <span className="break-all">{step.http_url}</span>}
                    </div>
                  )}

                  {renderKeyValueMap(t('relay.trace_outputs'), step.outputs)}

                  {step.error && (
                    <p className="font-mono text-2xs text-destructive">{step.error}</p>
                  )}
                </div>
              ))}
            </div>
          )}

          {hasAnyMutation(result.mutation) && (
            <div className="flex flex-col gap-2">
              <span className="text-2xs font-semibold text-foreground">
                {t('relay.test_mutation_title')}
              </span>
              {renderKeyValueMap(t('relay.mutation_headers'), result.mutation.headers)}
              {renderKeyValueMap(t('relay.mutation_query'), result.mutation.query)}
              {renderKeyValueMap(t('relay.mutation_cookies'), result.mutation.cookies)}
              {renderKeyValueMap(t('relay.mutation_form_fields'), result.mutation.form_fields)}
              {renderKeyValueMap(t('relay.mutation_placeholders'), result.mutation.placeholders)}
            </div>
          )}

          {renderKeyValueMap(t('relay.test_session_vars'), result.session_vars)}
          {renderKeyValueMap(t('relay.test_vars'), result.vars)}
        </div>
      )}
    </section>
  );
};
