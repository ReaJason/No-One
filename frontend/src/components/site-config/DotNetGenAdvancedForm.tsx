import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { RefreshIcon, TestTube01Icon } from '@hugeicons/core-free-icons';

import { api } from '@/api';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Field, FieldDescription, FieldError, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Spinner } from '@/components/ui/spinner';
import { useI18n } from '@/lib/i18n';
import { formatCipherSuiteLabel } from '@/lib/siteProxy';
import type {
  DotNetComponent,
  DotNetContainer,
  DotNetGenCatalog,
  DotNetGenMode,
  DotNetGenOptions,
  DotNetGenTargetVersion,
  DotNetGenTemplateDefinition,
} from '@/types';

export function defaultDotNetOptions(mode: DotNetGenMode = 'builtin'): DotNetGenOptions {
  return {
    mode,
    container: 'iis_aspnet',
    component: 'http_module',
    target_version: 'net35',
    async: false,
    url_pattern: '/api/noone',
    route_pattern: '',
    http_methods: ['POST'],
    namespace: 'NoOne.Generated',
    class_name: '',
    assembly_name: '',
  };
}

function templateSupportsParameter(
  template: DotNetGenTemplateDefinition | null,
  paramName: string,
  container?: DotNetContainer,
  component?: DotNetComponent
): boolean {
  if (template && template.parameters.length > 0) {
    return template.parameters.some(
      (param) =>
        param.name === paramName &&
        (!param.applies_to ||
          param.applies_to.length === 0 ||
          param.applies_to.includes(template.component))
    );
  }
  switch (paramName) {
    case 'async':
      return component === 'http_handler';
    case 'action_name':
      return component === 'mvc_controller';
    case 'route_pattern':
      return (
        component === 'mvc_route' || component === 'mvc_controller' || component === 'endpoint'
      );
    case 'url_pattern':
      return !(
        container === 'aspnet_core' &&
        (component === 'endpoint' || component === 'mvc_controller')
      );
    case 'http_methods':
      return true;
    default:
      return true;
  }
}

function parseHTTPMethods(value: string): string[] {
  return value
    .split(/[,\s]+/)
    .map((item) => item.trim().toUpperCase())
    .filter(Boolean);
}

interface Props {
  dotnetGenMode: DotNetGenMode;
  dotnetOpts: DotNetGenOptions;
  isDirty: boolean;
  hasGenerated: boolean;
  scriptLoading: boolean;
  generateDisabled?: boolean;
  hideModeHeader?: boolean;
  onChangeMode: (mode: DotNetGenMode) => void;
  onChangeOpts: React.Dispatch<React.SetStateAction<DotNetGenOptions>>;
  onGenerate: () => void;
}

export const DotNetGenAdvancedForm: React.FC<Props> = ({
  dotnetGenMode,
  dotnetOpts,
  isDirty,
  hasGenerated,
  scriptLoading,
  generateDisabled = false,
  hideModeHeader = false,
  onChangeMode,
  onChangeOpts,
  onGenerate,
}) => {
  const { t } = useI18n();
  const [catalog, setCatalog] = useState<DotNetGenCatalog | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState(false);
  const [reloadNonce, setReloadNonce] = useState(0);

  const loadCatalog = useCallback(() => {
    setReloadNonce((value) => value + 1);
  }, []);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setLoadError(false);
    api
      .dotnetgenCatalog()
      .then((result) => {
        if (cancelled) return;
        setCatalog(result);
      })
      .catch(() => {
        if (!cancelled) setLoadError(true);
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [reloadNonce]);

  const selectedContainer = useMemo(
    () => catalog?.containers.find((item) => item.id === dotnetOpts.container) || null,
    [catalog, dotnetOpts.container]
  );
  const selectedTemplate = useMemo(
    () =>
      catalog?.templates.find(
        (item) => item.container === dotnetOpts.container && item.component === dotnetOpts.component
      ) || null,
    [catalog, dotnetOpts.component, dotnetOpts.container]
  );
  const selectedVersion = useMemo(
    () =>
      selectedTemplate?.target_versions.find(
        (item) => item.version === dotnetOpts.target_version
      ) || null,
    [dotnetOpts.target_version, selectedTemplate]
  );

  useEffect(() => {
    if (!catalog || dotnetGenMode !== 'advanced') return;
    const container = catalog.containers.find((item) => item.id === dotnetOpts.container);
    const nextContainer = container || catalog.containers[0];
    if (!nextContainer) return;
    const template =
      nextContainer.components.find((item) => item.component === dotnetOpts.component) ||
      nextContainer.components[0];
    if (!template) return;
    const version =
      template.target_versions.find((item) => item.version === dotnetOpts.target_version) ||
      template.target_versions.find((item) => item.default) ||
      template.target_versions[0];
    if (
      dotnetOpts.container === nextContainer.id &&
      dotnetOpts.component === template.component &&
      dotnetOpts.target_version === version?.version
    ) {
      return;
    }
    onChangeOpts((previous) => ({
      ...previous,
      mode: 'advanced',
      container: nextContainer.id,
      component: template.component,
      target_version: version?.version || previous.target_version,
    }));
  }, [
    catalog,
    dotnetGenMode,
    dotnetOpts.component,
    dotnetOpts.container,
    dotnetOpts.target_version,
    onChangeOpts,
  ]);

  const updateField = (
    field:
      | 'namespace'
      | 'class_name'
      | 'assembly_name'
      | 'url_pattern'
      | 'route_pattern'
      | 'action_name',
    value: string
  ) => {
    onChangeOpts((previous) => {
      const next = { ...previous, [field]: value };
      if (field === 'action_name' && !value.trim()) {
        delete next.action_name;
      }
      return next;
    });
  };

  const changeContainer = (container: DotNetContainer) => {
    const nextContainer = catalog?.containers.find((item) => item.id === container);
    const template = nextContainer?.components[0] || null;
    const version =
      template?.target_versions.find((item) => item.default) || template?.target_versions[0];
    onChangeOpts((previous) => {
      const next: DotNetGenOptions = {
        ...previous,
        mode: 'advanced',
        container,
        component: template?.component || previous.component,
        target_version: version?.version || previous.target_version,
        async: false,
      };
      if (
        !templateSupportsParameter(
          template,
          'action_name',
          container,
          template?.component || previous.component
        )
      ) {
        delete next.action_name;
      }
      return next;
    });
  };

  const changeComponent = (component: DotNetComponent) => {
    const template =
      selectedContainer?.components.find((item) => item.component === component) || null;
    const version =
      template?.target_versions.find((item) => item.default) || template?.target_versions[0];
    onChangeOpts((previous) => {
      const next: DotNetGenOptions = {
        ...previous,
        mode: 'advanced',
        component,
        target_version: version?.version || previous.target_version,
        async: templateSupportsParameter(template, 'async', dotnetOpts.container, component)
          ? previous.async
          : false,
      };
      if (!templateSupportsParameter(template, 'action_name', dotnetOpts.container, component)) {
        delete next.action_name;
      }
      return next;
    });
  };

  const versionLabel = (version: DotNetGenTargetVersion): string => {
    if (version.fallback) return t('gen.dotnet_version_fallback', { version: version.version });
    return t(`gen.dotnet_target_${version.version}`);
  };

  return (
    <div className="flex flex-col gap-3" data-testid="dotnetgen-form">
      {!hideModeHeader && (
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="text-xs font-semibold text-foreground">{t('gen.dotnet_mode')}</span>
          <SegmentedControl
            size="sm"
            value={dotnetGenMode}
            data-testid="dotnetgen-mode"
            onValueChange={(value) => onChangeMode(value)}
          >
            <SegmentedControlItem value="builtin" data-testid="dotnetgen-mode-builtin">
              {t('gen.dotnet_builtin')}
            </SegmentedControlItem>
            <SegmentedControlItem value="advanced" data-testid="dotnetgen-mode-advanced">
              {t('gen.dotnet_advanced')}
            </SegmentedControlItem>
          </SegmentedControl>
        </div>
      )}

      {dotnetGenMode === 'advanced' && (
        <>
          {loading ? (
            <div className="flex items-center gap-2 rounded-lg border border-border/70 bg-muted/20 px-3 py-4 text-xs text-muted-foreground">
              <Spinner />
              <span>{t('gen.dotnet_catalog_loading')}</span>
            </div>
          ) : loadError || !catalog ? (
            <div className="flex items-center justify-between gap-2 rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-3">
              <FieldError errors={[{ message: t('gen.dotnet_catalog_error') }]} />
              <Button type="button" size="xs" variant="outline" onClick={loadCatalog}>
                {t('common.retry')}
              </Button>
            </div>
          ) : (
            <>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                <Field>
                  <FieldLabel htmlFor="dotnetgen-container-select">
                    {t('gen.dotnet_container')}
                  </FieldLabel>
                  <NativeSelect
                    id="dotnetgen-container-select"
                    size="sm"
                    data-testid="dotnetgen-container-select"
                    value={dotnetOpts.container || ''}
                    onChange={(event) => changeContainer(event.target.value as DotNetContainer)}
                  >
                    {catalog.containers.map((container) => (
                      <NativeSelectOption key={container.id} value={container.id}>
                        {container.label}
                      </NativeSelectOption>
                    ))}
                  </NativeSelect>
                </Field>

                <Field>
                  <FieldLabel htmlFor="dotnetgen-component-select">
                    {t('gen.dotnet_component')}
                  </FieldLabel>
                  <NativeSelect
                    id="dotnetgen-component-select"
                    size="sm"
                    data-testid="dotnetgen-component-select"
                    value={dotnetOpts.component || ''}
                    onChange={(event) => changeComponent(event.target.value as DotNetComponent)}
                  >
                    {(selectedContainer?.components || []).map((template) => (
                      <NativeSelectOption key={template.id} value={template.component}>
                        {template.display_name}
                      </NativeSelectOption>
                    ))}
                  </NativeSelect>
                  {selectedTemplate && (
                    <FieldDescription>{selectedTemplate.description}</FieldDescription>
                  )}
                </Field>

                <Field>
                  <FieldLabel htmlFor="dotnetgen-target-version-select">
                    {t('gen.dotnet_target_version')}
                  </FieldLabel>
                  <NativeSelect
                    id="dotnetgen-target-version-select"
                    size="sm"
                    data-testid="dotnetgen-target-version-select"
                    value={dotnetOpts.target_version || ''}
                    onChange={(event) =>
                      onChangeOpts((previous) => ({
                        ...previous,
                        target_version: event.target.value as DotNetGenOptions['target_version'],
                      }))
                    }
                  >
                    {(selectedTemplate?.target_versions || []).map((version) => (
                      <NativeSelectOption key={version.version} value={version.version}>
                        {versionLabel(version)}
                      </NativeSelectOption>
                    ))}
                  </NativeSelect>
                </Field>
              </div>

              {selectedVersion && (
                <div className="flex flex-wrap items-center gap-2">
                  <Badge
                    variant={selectedVersion.fallback ? 'secondary' : 'default'}
                    data-testid="dotnetgen-tier-badge"
                  >
                    {t(`gen.tier_badge_${selectedVersion.target_tier}`)}
                  </Badge>
                  <Badge variant="outline">
                    {formatCipherSuiteLabel(selectedVersion.preferred_cipher_suite)}
                  </Badge>
                  <span className="text-caption text-muted-foreground">
                    {selectedVersion.connector_variant}
                  </span>
                  {selectedVersion.fallback && (
                    <Badge variant="destructive" data-testid="dotnetgen-fallback-badge">
                      {t('gen.dotnet_version_fallback_badge')}
                    </Badge>
                  )}
                </div>
              )}

              {selectedVersion?.fallback && (
                <FieldDescription data-testid="dotnetgen-fallback-hint">
                  {t('gen.dotnet_version_fallback_hint')}
                </FieldDescription>
              )}

              {selectedTemplate && (
                <div
                  className="grid grid-cols-1 gap-2 rounded-lg border border-border/70 bg-muted/20 p-3 text-caption"
                  data-testid="dotnetgen-template-metadata"
                >
                  <div className="flex flex-wrap items-center gap-1">
                    <span className="font-medium text-foreground">
                      {t('gen.dotnet_artifacts')}:
                    </span>
                    {selectedTemplate.artifacts.map((artifact) => (
                      <Badge key={artifact} variant="outline" className="font-mono">
                        {artifact}
                      </Badge>
                    ))}
                  </div>
                  <div className="flex flex-col gap-1">
                    <span className="font-medium text-foreground">
                      {t('gen.dotnet_deploy_template')}
                    </span>
                    <span className="text-muted-foreground">{catalog.deploy_guide_template}</span>
                  </div>
                  <div className="flex flex-col gap-1">
                    <span className="font-medium text-foreground">
                      {t('gen.dotnet_rollback_template')}
                    </span>
                    <span className="text-muted-foreground">{catalog.rollback_guide_template}</span>
                  </div>
                </div>
              )}

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                {templateSupportsParameter(
                  selectedTemplate,
                  'url_pattern',
                  dotnetOpts.container,
                  dotnetOpts.component
                ) && (
                  <Field>
                    <FieldLabel htmlFor="dotnetgen-url-pattern">
                      {t('gen.dotnet_url_pattern')}
                    </FieldLabel>
                    <Input
                      id="dotnetgen-url-pattern"
                      size="sm"
                      className="font-mono text-xs"
                      data-testid="dotnetgen-url-pattern"
                      value={dotnetOpts.url_pattern || ''}
                      onChange={(event) => updateField('url_pattern', event.target.value)}
                    />
                  </Field>
                )}
                {templateSupportsParameter(
                  selectedTemplate,
                  'route_pattern',
                  dotnetOpts.container,
                  dotnetOpts.component
                ) && (
                  <Field>
                    <FieldLabel htmlFor="dotnetgen-route-pattern">
                      {t('gen.dotnet_route_pattern')}
                    </FieldLabel>
                    <Input
                      id="dotnetgen-route-pattern"
                      size="sm"
                      className="font-mono text-xs"
                      data-testid="dotnetgen-route-pattern"
                      value={dotnetOpts.route_pattern || ''}
                      onChange={(event) => updateField('route_pattern', event.target.value)}
                    />
                  </Field>
                )}
                {templateSupportsParameter(
                  selectedTemplate,
                  'http_methods',
                  dotnetOpts.container,
                  dotnetOpts.component
                ) && (
                  <Field>
                    <FieldLabel htmlFor="dotnetgen-http-methods">
                      {t('gen.dotnet_http_methods')}
                    </FieldLabel>
                    <Input
                      id="dotnetgen-http-methods"
                      size="sm"
                      className="font-mono text-xs"
                      data-testid="dotnetgen-http-methods"
                      value={(dotnetOpts.http_methods || []).join(', ')}
                      onChange={(event) =>
                        onChangeOpts((previous) => ({
                          ...previous,
                          http_methods: parseHTTPMethods(event.target.value),
                        }))
                      }
                    />
                  </Field>
                )}
                {templateSupportsParameter(
                  selectedTemplate,
                  'action_name',
                  dotnetOpts.container,
                  dotnetOpts.component
                ) && (
                  <Field>
                    <FieldLabel htmlFor="dotnetgen-action-name">
                      {t('gen.dotnet_action_name')}
                    </FieldLabel>
                    <Input
                      id="dotnetgen-action-name"
                      size="sm"
                      className="font-mono text-xs"
                      data-testid="dotnetgen-action-name"
                      value={dotnetOpts.action_name || ''}
                      onChange={(event) => updateField('action_name', event.target.value)}
                    />
                  </Field>
                )}
                <Field>
                  <FieldLabel htmlFor="dotnetgen-namespace">{t('gen.dotnet_namespace')}</FieldLabel>
                  <Input
                    id="dotnetgen-namespace"
                    size="sm"
                    className="font-mono text-xs"
                    data-testid="dotnetgen-namespace"
                    value={dotnetOpts.namespace || ''}
                    onChange={(event) => updateField('namespace', event.target.value)}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="dotnetgen-class-name">
                    {t('gen.dotnet_class_name')}
                  </FieldLabel>
                  <Input
                    id="dotnetgen-class-name"
                    size="sm"
                    className="font-mono text-xs"
                    data-testid="dotnetgen-class-name"
                    value={dotnetOpts.class_name || ''}
                    onChange={(event) => updateField('class_name', event.target.value)}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="dotnetgen-assembly-name">
                    {t('gen.dotnet_assembly_name')}
                  </FieldLabel>
                  <Input
                    id="dotnetgen-assembly-name"
                    size="sm"
                    className="font-mono text-xs"
                    data-testid="dotnetgen-assembly-name"
                    value={dotnetOpts.assembly_name || ''}
                    onChange={(event) => updateField('assembly_name', event.target.value)}
                  />
                </Field>
              </div>

              {templateSupportsParameter(
                selectedTemplate,
                'async',
                dotnetOpts.container,
                dotnetOpts.component
              ) && (
                <div className="flex items-center gap-2">
                  <Checkbox
                    id="dotnetgen-async"
                    data-testid="dotnetgen-async"
                    checked={Boolean(dotnetOpts.async)}
                    onCheckedChange={(checked) =>
                      onChangeOpts((previous) => ({
                        ...previous,
                        async: checked,
                      }))
                    }
                  />
                  <label
                    htmlFor="dotnetgen-async"
                    className="cursor-pointer text-xs font-medium text-foreground"
                  >
                    {t('gen.dotnet_async_handler')}
                  </label>
                </div>
              )}

              <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border/70 bg-muted/20 px-3 py-2">
                <span className="text-caption text-muted-foreground">
                  {isDirty
                    ? hasGenerated
                      ? t('wizard.builtin_dirty_hint')
                      : t('gen.dotnet_advanced_pending')
                    : t('gen.dotnet_advanced_ready')}
                </span>
                <div className="flex items-center gap-2">
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    data-testid="dotnetgen-reset"
                    disabled={scriptLoading}
                    onClick={() =>
                      onChangeOpts({
                        ...defaultDotNetOptions('advanced'),
                        container: dotnetOpts.container,
                        component: dotnetOpts.component,
                        target_version: dotnetOpts.target_version,
                      })
                    }
                  >
                    {t('common.reset')}
                  </Button>
                  <Button
                    type="button"
                    size="sm"
                    data-testid="dotnetgen-generate-btn"
                    disabled={scriptLoading || generateDisabled}
                    onClick={onGenerate}
                  >
                    {scriptLoading ? (
                      <Spinner data-icon="inline-start" />
                    ) : (
                      <HugeiconsIcon
                        icon={hasGenerated ? RefreshIcon : TestTube01Icon}
                        strokeWidth={2}
                        data-icon="inline-start"
                      />
                    )}
                    {t('modal.javagen_generate')}
                  </Button>
                </div>
              </div>
            </>
          )}
        </>
      )}
    </div>
  );
};
