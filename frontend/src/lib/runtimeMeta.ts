import type { I18nKey, TranslateFn } from '@/lib/i18n';
import type { RuntimeType, ScriptProfile } from '@/types';

export interface RuntimeMeta {
  id: RuntimeType;
  label: string;
  optionLabel: string;
  versionHint: string;
  scriptFilename: string;
  namePlaceholder: string;
  endpointPlaceholder: string;
}

interface RuntimeStaticMeta {
  id: RuntimeType;
  labelKey: I18nKey;
  optionLabelKey: I18nKey;
  versionHintKey: I18nKey;
  namePlaceholderKey: I18nKey;
  scriptFilename: string;
  endpointPlaceholder: string;
}

const RUNTIME_STATIC_META: Record<RuntimeType, RuntimeStaticMeta> = {
  java: {
    id: 'java',
    labelKey: 'runtime.java.label',
    optionLabelKey: 'runtime.java.option_label',
    versionHintKey: 'runtime.java.version_hint',
    namePlaceholderKey: 'runtime.java.name_placeholder',
    scriptFilename: 'noone.jsp',
    endpointPlaceholder: 'http://127.0.0.1:8080/noone.jsp',
  },
  dotnet: {
    id: 'dotnet',
    labelKey: 'runtime.dotnet.label',
    optionLabelKey: 'runtime.dotnet.option_label',
    versionHintKey: 'runtime.dotnet.version_hint',
    namePlaceholderKey: 'runtime.dotnet.name_placeholder',
    scriptFilename: 'NoOneMiddleware.cs',
    endpointPlaceholder: 'https://127.0.0.1:5001/',
  },
  nodejs: {
    id: 'nodejs',
    labelKey: 'runtime.nodejs.label',
    optionLabelKey: 'runtime.nodejs.option_label',
    versionHintKey: 'runtime.nodejs.version_hint',
    namePlaceholderKey: 'runtime.nodejs.name_placeholder',
    scriptFilename: 'noone-middleware.js',
    endpointPlaceholder: 'http://127.0.0.1:3000/',
  },
  php: {
    id: 'php',
    labelKey: 'runtime.php.label',
    optionLabelKey: 'runtime.php.option_label',
    versionHintKey: 'runtime.php.version_hint',
    namePlaceholderKey: 'runtime.php.name_placeholder',
    scriptFilename: 'noone.php',
    endpointPlaceholder: 'http://127.0.0.1:28081/noone.php',
  },
  asp: {
    id: 'asp',
    labelKey: 'runtime.asp.label',
    optionLabelKey: 'runtime.asp.option_label',
    versionHintKey: 'runtime.asp.version_hint',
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
    optionLabel: t(meta.optionLabelKey),
    versionHint: t(meta.versionHintKey),
    namePlaceholder: t(meta.namePlaceholderKey),
    scriptFilename: meta.scriptFilename,
    endpointPlaceholder: meta.endpointPlaceholder,
  };
}

export const RUNTIME_ORDER: RuntimeType[] = ['java', 'dotnet', 'nodejs', 'php', 'asp'];
export const DEFAULT_RUNTIME: RuntimeType = RUNTIME_ORDER[0];

// Mirrors internal/scriptgen.ProfilesForRuntime so users can select a deployment profile before generating.
export const BUILTIN_PROFILES_BY_RUNTIME: Record<RuntimeType, ScriptProfile[]> = {
  java: [
    { id: 'jsp', label: 'JSP (noone.jsp)', filename: 'noone.jsp' },
    { id: 'jspx', label: 'JSPX (noone.jspx)', filename: 'noone.jspx' },
  ],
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
      id: 'iis-aspx',
      label: 'IIS ASP.NET Web Forms Page (noone.aspx)',
      filename: 'noone.aspx',
    },
    {
      id: 'aspnet-core',
      label: 'ASP.NET Core 8+ Middleware (NoOneMiddleware.cs)',
      filename: 'NoOneMiddleware.cs',
    },
    { id: 'iis-ashx', label: 'IIS ASP.NET Handler (noone.ashx)', filename: 'noone.ashx' },
    {
      id: 'iis-asmx',
      label: 'IIS ASP.NET SOAP Service (noone.asmx)',
      filename: 'noone.asmx',
    },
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
