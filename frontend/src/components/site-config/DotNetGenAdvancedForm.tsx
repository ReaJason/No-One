import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowDown01Icon,
  ArrowRight01Icon,
  CheckmarkCircle02Icon,
  PackageIcon,
  RefreshIcon,
  ShuffleIcon,
  TestTube01Icon,
} from '@hugeicons/core-free-icons';

import { api } from '@/api';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Field, FieldDescription, FieldError, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { RadioGroup, RadioOption } from '@/components/ui/radio-group';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Separator } from '@/components/ui/separator';
import { Spinner } from '@/components/ui/spinner';
import { useI18n } from '@/lib/i18n';
import { formatCipherSuiteLabel } from '@/lib/site/siteProxy';
import type {
  DotNetComponent,
  DotNetContainer,
  DotNetGenCatalog,
  DotNetGenMode,
  DotNetGenOptions,
  DotNetGenPackerDefinition,
  DotNetGenTargetVersion,
  DotNetPacker,
} from '@/types';

const DEFAULT_PATH = '/api/noone';
const DEFAULT_VPP_PATH = '/api/noone.ashx';

function isRouteComponent(component?: DotNetComponent): boolean {
  return component === 'mvc_route' || component === 'mvc_controller' || component === 'endpoint';
}

function defaultPathForComponent(component?: DotNetComponent): string {
  return component === 'virtual_path_provider' ? DEFAULT_VPP_PATH : DEFAULT_PATH;
}

function defaultClassPlaceholder(component?: DotNetComponent): string {
  switch (component) {
    case 'http_module':
      return 'NoOneHttpModule';
    case 'http_handler':
      return 'NoOneHandler';
    case 'mvc_route':
      return 'NoOneMvcRoute';
    case 'mvc_controller':
      return 'NoOneMvcController';
    case 'mvc_filter':
      return 'NoOneMvcFilter';
    case 'virtual_path_provider':
      return 'NoOneVirtualPathProvider';
    case 'middleware':
      return 'NoOneMiddleware';
    case 'endpoint':
      return 'NoOneEndpointDataSource';
    case 'startup_filter':
      return 'NoOneStartupFilter';
    default:
      return 'NoOneConnectorComponent';
  }
}

export function defaultDotNetOptions(mode: DotNetGenMode = 'builtin'): DotNetGenOptions {
  return {
    mode,
    container: 'iis_aspnet',
    component: 'http_module',
    target_version: 'net35',
    packer: 'aspx',
    async: false,
    url_pattern: DEFAULT_PATH,
  };
}

function defaultPackerForContainer(container?: DotNetContainer): DotNetPacker {
  return container === 'aspnet_core' ? 'cs' : 'aspx';
}

function countCustomizedBuildOptions(dotnetOpts: DotNetGenOptions, autoClassName: boolean): number {
  const checks = [
    !autoClassName || Boolean(dotnetOpts.namespace?.trim() || dotnetOpts.class_name?.trim()),
    dotnetOpts.component === 'mvc_controller' && Boolean(dotnetOpts.action_name?.trim()),
    dotnetOpts.component === 'http_handler' && Boolean(dotnetOpts.async),
  ];
  return checks.filter(Boolean).length;
}

const RequiredMark: React.FC = () => (
  <span aria-hidden="true" className="ml-1 text-destructive">
    *
  </span>
);

const DotNetGenBuildOptionsSection: React.FC<{
  dotnetOpts: DotNetGenOptions;
  onChangeOpts: React.Dispatch<React.SetStateAction<DotNetGenOptions>>;
}> = ({ dotnetOpts, onChangeOpts }) => {
  const { t } = useI18n();
  const hasCustomIdentity = Boolean(dotnetOpts.namespace?.trim() || dotnetOpts.class_name?.trim());
  const [autoClassName, setAutoClassName] = useState(() => !hasCustomIdentity);
  const [draftIdentity, setDraftIdentity] = useState<{ namespace?: string; class_name?: string }>(
    {}
  );
  const customizedCount = countCustomizedBuildOptions(dotnetOpts, autoClassName);
  const [open, setOpen] = useState(() => customizedCount > 0);

  useEffect(() => {
    if (hasCustomIdentity) {
      setAutoClassName(false);
    }
  }, [hasCustomIdentity]);

  useEffect(() => {
    if (customizedCount > 0) {
      setOpen(true);
    }
  }, [customizedCount]);

  return (
    <div className="overflow-hidden rounded-xl border border-border/80 bg-muted/15">
      <button
        type="button"
        data-testid="dotnetgen-build-options-toggle"
        aria-expanded={open}
        onClick={() => setOpen((value) => !value)}
        className="flex w-full cursor-pointer items-center justify-between gap-2 px-3 py-2 text-left text-xs font-medium text-foreground transition-colors hover:bg-muted/40"
      >
        <span className="flex min-w-0 items-center gap-2">
          <HugeiconsIcon
            icon={open ? ArrowDown01Icon : ArrowRight01Icon}
            strokeWidth={2}
            className="size-4 shrink-0 text-muted-foreground"
          />
          <span>{t('modal.javagen_build_options')}</span>
        </span>
        <span
          className={
            customizedCount > 0
              ? 'rounded-sm bg-primary/10 px-2 py-1 font-mono text-3xs text-primary'
              : 'font-mono text-3xs text-muted-foreground'
          }
          data-testid="dotnetgen-build-options-badge"
        >
          {customizedCount > 0
            ? t('modal.javagen_build_options_custom', { count: customizedCount })
            : t('modal.javagen_build_options_default')}
        </span>
      </button>

      {open && (
        <div
          className="flex flex-col gap-3 border-t border-border/70 px-4 py-3"
          data-testid="dotnetgen-build-options-content"
        >
          <div className="flex flex-col gap-3">
            <div className="flex items-center gap-2">
              <Checkbox
                id="dotnetgen-auto-class-name"
                data-testid="dotnetgen-auto-class-name-switch"
                checked={autoClassName}
                onCheckedChange={(checked) => {
                  setAutoClassName(checked);
                  if (checked) {
                    setDraftIdentity({
                      namespace: dotnetOpts.namespace,
                      class_name: dotnetOpts.class_name,
                    });
                    onChangeOpts((previous) => {
                      const next = { ...previous };
                      delete next.namespace;
                      delete next.class_name;
                      delete next.assembly_name;
                      return next;
                    });
                  } else if (draftIdentity.namespace || draftIdentity.class_name) {
                    onChangeOpts((previous) => ({
                      ...previous,
                      namespace: draftIdentity.namespace || previous.namespace,
                      class_name: draftIdentity.class_name || previous.class_name,
                    }));
                  }
                }}
              />
              <label
                htmlFor="dotnetgen-auto-class-name"
                className="flex cursor-pointer items-center gap-2 text-xs font-medium text-foreground select-none"
              >
                <HugeiconsIcon
                  icon={ShuffleIcon}
                  strokeWidth={2}
                  className="size-4 shrink-0 text-muted-foreground"
                />
                <span>{t('modal.javagen_auto_class_name')}</span>
              </label>
            </div>

            {!autoClassName && (
              <div className="grid grid-cols-1 gap-3 pl-6 sm:grid-cols-2">
                <Field>
                  <FieldLabel htmlFor="dotnetgen-namespace">{t('gen.dotnet_namespace')}</FieldLabel>
                  <Input
                    id="dotnetgen-namespace"
                    size="sm"
                    className="font-mono text-xs"
                    data-testid="dotnetgen-namespace"
                    value={dotnetOpts.namespace || ''}
                    placeholder="NoOne.Generated"
                    onChange={(event) =>
                      onChangeOpts((previous) => {
                        const value = event.target.value;
                        const next = { ...previous };
                        if (value) next.namespace = value;
                        else delete next.namespace;
                        return next;
                      })
                    }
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
                    placeholder={defaultClassPlaceholder(dotnetOpts.component)}
                    onChange={(event) =>
                      onChangeOpts((previous) => {
                        const value = event.target.value;
                        const next = { ...previous };
                        if (value) next.class_name = value;
                        else delete next.class_name;
                        return next;
                      })
                    }
                  />
                </Field>
              </div>
            )}
          </div>

          {dotnetOpts.component === 'mvc_controller' && (
            <Field>
              <FieldLabel htmlFor="dotnetgen-action-name">{t('gen.dotnet_action_name')}</FieldLabel>
              <Input
                id="dotnetgen-action-name"
                size="sm"
                className="font-mono text-xs"
                data-testid="dotnetgen-action-name"
                value={dotnetOpts.action_name || ''}
                placeholder={t('gen.dotnet_action_name_placeholder')}
                onChange={(event) =>
                  onChangeOpts((previous) => {
                    const value = event.target.value;
                    const next = { ...previous };
                    if (value.trim()) next.action_name = value;
                    else delete next.action_name;
                    return next;
                  })
                }
              />
            </Field>
          )}

          {dotnetOpts.component === 'http_handler' && (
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
                className="cursor-pointer text-xs font-medium text-foreground select-none"
              >
                {t('gen.dotnet_async_handler')}
              </label>
            </div>
          )}
        </div>
      )}
    </div>
  );
};

interface Props {
  dotnetGenMode: DotNetGenMode;
  dotnetOpts: DotNetGenOptions;
  isDirty: boolean;
  hasGenerated: boolean;
  scriptLoading: boolean;
  generateDisabled?: boolean;
  hideModeHeader?: boolean;
  hideGenerateAction?: boolean;
  onCatalogReadyChange?: (ready: boolean) => void;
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
  hideGenerateAction = false,
  onCatalogReadyChange,
  onChangeMode,
  onChangeOpts,
  onGenerate,
}) => {
  const { t } = useI18n();
  const [catalog, setCatalog] = useState<DotNetGenCatalog | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState(false);
  const [reloadNonce, setReloadNonce] = useState(0);
  const catalogReady = Boolean(catalog && !loading && !loadError);

  useEffect(() => {
    onCatalogReadyChange?.(catalogReady);
  }, [catalogReady, onCatalogReadyChange]);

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
  const availablePackers = useMemo<DotNetGenPackerDefinition[]>(
    () => selectedTemplate?.packers || [],
    [selectedTemplate]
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
    const packer =
      template.packers.find((item) => item.id === dotnetOpts.packer)?.id ||
      template.default_packer ||
      defaultPackerForContainer(nextContainer.id);
    if (
      dotnetOpts.container === nextContainer.id &&
      dotnetOpts.component === template.component &&
      dotnetOpts.target_version === version?.version &&
      dotnetOpts.packer === packer
    ) {
      return;
    }
    onChangeOpts((previous) => ({
      ...previous,
      mode: 'advanced',
      container: nextContainer.id,
      component: template.component,
      target_version: version?.version || previous.target_version,
      packer,
    }));
  }, [
    catalog,
    dotnetGenMode,
    dotnetOpts.component,
    dotnetOpts.container,
    dotnetOpts.packer,
    dotnetOpts.target_version,
    onChangeOpts,
  ]);

  const applyComponentPath = (
    previous: DotNetGenOptions,
    nextComponent: DotNetComponent
  ): Pick<DotNetGenOptions, 'url_pattern' | 'route_pattern'> => {
    const existingPath = isRouteComponent(previous.component)
      ? previous.route_pattern
      : previous.url_pattern;
    const isDefaultPath =
      !existingPath || existingPath === DEFAULT_PATH || existingPath === DEFAULT_VPP_PATH;
    const resolved = isDefaultPath ? defaultPathForComponent(nextComponent) : existingPath;
    if (isRouteComponent(nextComponent)) {
      return { route_pattern: resolved, url_pattern: undefined };
    }
    return { url_pattern: resolved, route_pattern: undefined };
  };

  const changeContainer = (container: DotNetContainer) => {
    const nextContainer = catalog?.containers.find((item) => item.id === container);
    const template = nextContainer?.components[0] || null;
    const nextComponent = template?.component || dotnetOpts.component || 'http_module';
    const version =
      template?.target_versions.find((item) => item.default) || template?.target_versions[0];
    const nextPacker = template?.default_packer || defaultPackerForContainer(container);
    onChangeOpts((previous) => {
      const pathPatch = applyComponentPath(previous, nextComponent);
      const next: DotNetGenOptions = {
        ...previous,
        mode: 'advanced',
        container,
        component: nextComponent,
        target_version: version?.version || previous.target_version,
        packer: nextPacker,
        async: false,
        ...pathPatch,
      };
      if (nextComponent !== 'mvc_controller') {
        delete next.action_name;
      }
      if (pathPatch.route_pattern === undefined) delete next.route_pattern;
      if (pathPatch.url_pattern === undefined) delete next.url_pattern;
      return next;
    });
  };

  const changeComponent = (component: DotNetComponent) => {
    const template =
      selectedContainer?.components.find((item) => item.component === component) || null;
    const version =
      template?.target_versions.find((item) => item.default) || template?.target_versions[0];
    const nextPacker =
      template?.packers.find((item) => item.id === dotnetOpts.packer)?.id ||
      template?.default_packer ||
      defaultPackerForContainer(dotnetOpts.container);
    onChangeOpts((previous) => {
      const pathPatch = applyComponentPath(previous, component);
      const next: DotNetGenOptions = {
        ...previous,
        mode: 'advanced',
        component,
        target_version: version?.version || previous.target_version,
        packer: nextPacker,
        async: component === 'http_handler' ? previous.async : false,
        ...pathPatch,
      };
      if (component !== 'mvc_controller') {
        delete next.action_name;
      }
      if (pathPatch.route_pattern === undefined) delete next.route_pattern;
      if (pathPatch.url_pattern === undefined) delete next.url_pattern;
      return next;
    });
  };

  const versionLabel = (version: DotNetGenTargetVersion): string => {
    if (version.fallback) return t('gen.dotnet_version_fallback', { version: version.version });
    return t(`gen.dotnet_target_${version.version}`);
  };

  const componentLabel = (component: DotNetComponent, fallbackLabel: string): string => {
    const key = `gen.dotnet_comp_${component}` as Parameters<typeof t>[0];
    const translated = t(key);
    return translated === key ? fallbackLabel : translated;
  };

  const packerLabel = (packer: DotNetPacker): string => {
    if (packer === 'aspx') return t('gen.dotnet_packer_aspx');
    if (packer === 'ashx') return t('gen.dotnet_packer_ashx');
    return t('gen.dotnet_packer_cs');
  };

  const packerDescription = (packer: DotNetPacker): string => {
    if (packer === 'aspx') return t('gen.dotnet_packer_aspx_desc');
    if (packer === 'ashx') return t('gen.dotnet_packer_ashx_desc');
    return dotnetOpts.container === 'aspnet_core'
      ? t('gen.dotnet_packer_cs_core_desc')
      : t('gen.dotnet_packer_cs_iis_desc');
  };

  const useRouteField = isRouteComponent(dotnetOpts.component);

  return (
    <div className="flex flex-col gap-3" data-testid="dotnetgen-form">
      {!hideModeHeader && (
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span id="dotnetgen-mode-label" className="text-xs font-semibold text-foreground">
            {t('gen.dotnet_mode')}
          </span>
          <SegmentedControl
            size="sm"
            aria-labelledby="dotnetgen-mode-label"
            value={dotnetGenMode}
            data-testid="dotnetgen-mode"
            onValueChange={(value) => onChangeMode(value === 'advanced' ? 'advanced' : 'builtin')}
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
            <div className="flex flex-col gap-3">
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field>
                  <FieldLabel htmlFor="dotnetgen-container-select">
                    <span>
                      {t('gen.dotnet_container')}
                      <RequiredMark />
                    </span>
                  </FieldLabel>
                  <NativeSelect
                    id="dotnetgen-container-select"
                    size="sm"
                    className="w-full"
                    aria-required="true"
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
                    <span>
                      {t('gen.dotnet_component')}
                      <RequiredMark />
                    </span>
                  </FieldLabel>
                  <NativeSelect
                    id="dotnetgen-component-select"
                    size="sm"
                    className="w-full"
                    aria-required="true"
                    data-testid="dotnetgen-component-select"
                    value={dotnetOpts.component || ''}
                    onChange={(event) => changeComponent(event.target.value as DotNetComponent)}
                  >
                    {(selectedContainer?.components || []).map((template) => (
                      <NativeSelectOption key={template.id} value={template.component}>
                        {componentLabel(template.component, template.display_name)}
                      </NativeSelectOption>
                    ))}
                  </NativeSelect>
                </Field>

                <Field>
                  <FieldLabel htmlFor="dotnetgen-target-version-select">
                    {t('gen.dotnet_target_version')}
                  </FieldLabel>
                  <NativeSelect
                    id="dotnetgen-target-version-select"
                    size="sm"
                    className="w-full"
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

                {useRouteField ? (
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
                      placeholder={DEFAULT_PATH}
                      onChange={(event) =>
                        onChangeOpts((previous) => {
                          const next = { ...previous, route_pattern: event.target.value };
                          delete next.url_pattern;
                          return next;
                        })
                      }
                    />
                  </Field>
                ) : (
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
                      placeholder={defaultPathForComponent(dotnetOpts.component)}
                      onChange={(event) =>
                        onChangeOpts((previous) => {
                          const next = { ...previous, url_pattern: event.target.value };
                          delete next.route_pattern;
                          return next;
                        })
                      }
                    />
                  </Field>
                )}
              </div>

              {selectedVersion?.fallback && (
                <FieldDescription data-testid="dotnetgen-fallback-hint">
                  {t('gen.dotnet_version_fallback_hint')}
                </FieldDescription>
              )}

              <Separator />

              <DotNetGenBuildOptionsSection dotnetOpts={dotnetOpts} onChangeOpts={onChangeOpts} />

              <Separator />

              <div className="flex flex-col gap-3" data-testid="dotnetgen-packaging-section">
                <div className="flex items-center gap-2 text-xs font-semibold text-foreground">
                  <HugeiconsIcon
                    icon={PackageIcon}
                    strokeWidth={2}
                    className="size-4 shrink-0 text-muted-foreground"
                  />
                  <span>{t('modal.javagen_section_packaging')}</span>
                </div>
                <RadioGroup
                  data-testid="dotnetgen-packer"
                  value={dotnetOpts.packer || defaultPackerForContainer(dotnetOpts.container)}
                  onValueChange={(value) =>
                    onChangeOpts((previous) => ({
                      ...previous,
                      packer: value,
                    }))
                  }
                  className={
                    availablePackers.length > 1
                      ? 'grid grid-cols-1 gap-2 sm:grid-cols-3'
                      : 'grid grid-cols-1 gap-2'
                  }
                >
                  {availablePackers.map((packer) => (
                    <RadioOption
                      key={packer.id}
                      value={packer.id}
                      variant="compact-card"
                      testId={`dotnetgen-packer-${packer.id}`}
                      label={packerLabel(packer.id)}
                      description={packerDescription(packer.id)}
                    />
                  ))}
                </RadioGroup>
              </div>

              {(!hideGenerateAction || selectedVersion) && (
                <div className="flex flex-col gap-2">
                  {!hideGenerateAction && isDirty && hasGenerated && (
                    <span className="text-2xs text-status-warn" data-testid="dotnetgen-dirty-hint">
                      {t('modal.javagen_dirty_hint')}
                    </span>
                  )}
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex flex-wrap items-center gap-2">
                      {selectedVersion && (
                        <>
                          <Badge
                            variant={selectedVersion.fallback ? 'secondary' : 'default'}
                            data-testid="dotnetgen-tier-badge"
                          >
                            {t(`gen.tier_badge_${selectedVersion.target_tier}`)}
                          </Badge>
                          <Badge variant="outline">
                            {formatCipherSuiteLabel(selectedVersion.preferred_cipher_suite)}
                          </Badge>
                          {selectedVersion.fallback && (
                            <Badge variant="destructive" data-testid="dotnetgen-fallback-badge">
                              {t('gen.dotnet_version_fallback_badge')}
                            </Badge>
                          )}
                        </>
                      )}
                    </div>
                    {!hideGenerateAction && (
                      <Button
                        type="button"
                        size="sm"
                        variant={isDirty ? 'default' : 'outline'}
                        data-testid="dotnetgen-generate-btn"
                        data-dirty={isDirty ? 'true' : 'false'}
                        disabled={scriptLoading || generateDisabled}
                        onClick={onGenerate}
                      >
                        {scriptLoading ? (
                          <Spinner data-icon="inline-start" />
                        ) : !isDirty && hasGenerated ? (
                          <HugeiconsIcon
                            icon={CheckmarkCircle02Icon}
                            strokeWidth={2}
                            data-icon="inline-start"
                            className="text-status-ok"
                          />
                        ) : hasGenerated ? (
                          <HugeiconsIcon
                            icon={RefreshIcon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                        ) : (
                          <HugeiconsIcon
                            icon={TestTube01Icon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                        )}
                        {!hasGenerated
                          ? t('modal.javagen_generate')
                          : isDirty
                            ? t('modal.javagen_regenerate')
                            : t('modal.javagen_generated')}
                      </Button>
                    )}
                  </div>
                </div>
              )}
            </div>
          )}
        </>
      )}
    </div>
  );
};
