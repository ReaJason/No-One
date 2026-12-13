import type { I18nKey, TranslateFn } from '@/lib/i18n';
import type { RuntimeType, ScriptProfile } from '@/types';

export interface RuntimeMeta {
  id: RuntimeType;
  label: string;
  fullLabel: string;
  optionLabel: string;
  sidebarLabel: string;
  scriptFilename: string;
  namePlaceholder: string;
  endpointPlaceholder: string;
}

interface RuntimeStaticMeta {
  id: RuntimeType;
  labelKey: I18nKey;
  fullLabelKey: I18nKey;
  optionLabelKey: I18nKey;
  sidebarLabelKey: I18nKey;
  namePlaceholderKey: I18nKey;
  scriptFilename: string;
  endpointPlaceholder: string;
}

const RUNTIME_STATIC_META: Record<RuntimeType, RuntimeStaticMeta> = {
  java: {
    id: 'java',
    labelKey: 'runtime.java.label',
    fullLabelKey: 'runtime.java.full_label',
    optionLabelKey: 'runtime.java.option_label',
    sidebarLabelKey: 'runtime.java.sidebar_label',
    namePlaceholderKey: 'runtime.java.name_placeholder',
    scriptFilename: 'noone.jsp',
    endpointPlaceholder: 'http://127.0.0.1:8080/noone.jsp',
  },
  dotnet: {
    id: 'dotnet',
    labelKey: 'runtime.dotnet.label',
    fullLabelKey: 'runtime.dotnet.full_label',
    optionLabelKey: 'runtime.dotnet.option_label',
    sidebarLabelKey: 'runtime.dotnet.sidebar_label',
    namePlaceholderKey: 'runtime.dotnet.name_placeholder',
    scriptFilename: 'NoOneMiddleware.cs',
    endpointPlaceholder: 'https://127.0.0.1:5001/',
  },
  nodejs: {
    id: 'nodejs',
    labelKey: 'runtime.nodejs.label',
    fullLabelKey: 'runtime.nodejs.full_label',
    optionLabelKey: 'runtime.nodejs.option_label',
    sidebarLabelKey: 'runtime.nodejs.sidebar_label',
    namePlaceholderKey: 'runtime.nodejs.name_placeholder',
    scriptFilename: 'noone-middleware.js',
    endpointPlaceholder: 'http://127.0.0.1:3000/',
  },
  php: {
    id: 'php',
    labelKey: 'runtime.php.label',
    fullLabelKey: 'runtime.php.full_label',
    optionLabelKey: 'runtime.php.option_label',
    sidebarLabelKey: 'runtime.php.sidebar_label',
    namePlaceholderKey: 'runtime.php.name_placeholder',
    scriptFilename: 'noone.php',
    endpointPlaceholder: 'http://127.0.0.1:28081/noone.php',
  },
  asp: {
    id: 'asp',
    labelKey: 'runtime.asp.label',
    fullLabelKey: 'runtime.asp.full_label',
    optionLabelKey: 'runtime.asp.option_label',
    sidebarLabelKey: 'runtime.asp.sidebar_label',
    namePlaceholderKey: 'runtime.asp.name_placeholder',
    scriptFilename: 'noone.asp',
    endpointPlaceholder: 'http://127.0.0.1/noone.asp',
  },
};

export function getRuntimeMeta(runtime: RuntimeType, t: TranslateFn): RuntimeMeta {
  const meta = RUNTIME_STATIC_META[runtime];
  return {
    id: meta.id,
    label: t(meta.labelKey),
    fullLabel: t(meta.fullLabelKey),
    optionLabel: t(meta.optionLabelKey),
    sidebarLabel: t(meta.sidebarLabelKey),
    namePlaceholder: t(meta.namePlaceholderKey),
    scriptFilename: meta.scriptFilename,
    endpointPlaceholder: meta.endpointPlaceholder,
  };
}

export const RUNTIME_ORDER: RuntimeType[] = ['java', 'dotnet', 'nodejs', 'php', 'asp'];
export const DEFAULT_RUNTIME: RuntimeType = RUNTIME_ORDER[0];

// Mirrors internal/scriptgen.ProfilesForRuntime so users can select a deployment profile before generating.
export const BUILTIN_PROFILES_BY_RUNTIME: Record<RuntimeType, ScriptProfile[]> = {
  java: [{ id: 'jsp', label: 'Tomcat JSP (noone.jsp)', filename: 'noone.jsp' }],
  php: [
    { id: 'standalone', label: 'Single PHP Entry (noone.php)', filename: 'noone.php' },
    {
      id: 'prepend',
      label: 'Silent auto_prepend_file Hook (noone-prepend.php)',
      filename: 'noone-prepend.php',
    },
  ],
  dotnet: [
    {
      id: 'aspnet-core',
      label: 'ASP.NET Core 8+ Middleware (NoOneMiddleware.cs)',
      filename: 'NoOneMiddleware.cs',
    },
    { id: 'iis-ashx', label: 'IIS ASP.NET Handler (noone.ashx)', filename: 'noone.ashx' },
  ],
  nodejs: [
    {
      id: 'cjs',
      label: 'CommonJS Middleware (noone-middleware.js)',
      filename: 'noone-middleware.js',
    },
    {
      id: 'esm',
      label: 'ES Module Middleware (noone-middleware.mjs)',
      filename: 'noone-middleware.mjs',
    },
  ],
  asp: [{ id: 'standalone', label: 'IIS Classic ASP JScript (noone.asp)', filename: 'noone.asp' }],
};

export function getBuiltinProfiles(runtime: RuntimeType): ScriptProfile[] {
  return BUILTIN_PROFILES_BY_RUNTIME[runtime] || [];
}

export function getDefaultBuiltinProfileId(runtime: RuntimeType): string {
  return BUILTIN_PROFILES_BY_RUNTIME[runtime]?.[0]?.id || '';
}
