import type { EndpointCapabilities, SiteHostOS } from '@/types';

import { formatWindowsOsDisplayName } from '../windowsVersion.ts';

export type SiteOsFamily = 'windows' | 'linux' | 'darwin' | 'bsd' | 'unix' | 'unknown';
export type SiteContainerKind = 'docker' | 'kubernetes' | 'container';

export interface SiteOsDisplay {
  detected: boolean;
  family: SiteOsFamily;
  label: string;
  tooltip?: string;
  isContainer: boolean;
  containerKind?: SiteContainerKind;
  containerLabel?: string;
}

interface SiteOsInput {
  host_os?: SiteHostOS | null;
  capabilities?: EndpointCapabilities | null;
}

function normalizeSiteOsFamily(osFamily?: string, osName?: string, pathSep?: string): SiteOsFamily {
  const fam = osFamily?.trim().toLowerCase() ?? '';
  if (fam === 'windows' || fam === 'win') return 'windows';
  if (fam === 'darwin' || fam === 'macos') return 'darwin';
  if (fam === 'linux') return 'linux';
  if (fam === 'bsd') return 'bsd';
  if (fam === 'unix') return 'unix';

  const name = osName?.trim().toLowerCase() ?? '';
  if (name) {
    if (
      name.includes('darwin') ||
      name.includes('mac os') ||
      name.includes('macos') ||
      name.includes('osx')
    ) {
      return 'darwin';
    }
    if (name.includes('win')) {
      return 'windows';
    }
    if (
      /linux|ubuntu|debian|centos|rhel|red\s*hat|alpine|fedora|suse|arch|rocky|alma|oracle|kali|amazon/i.test(
        name
      )
    ) {
      return 'linux';
    }
    if (name.includes('bsd')) {
      return 'bsd';
    }
    if (
      name.includes('unix') ||
      name.includes('sunos') ||
      name.includes('solaris') ||
      name.includes('aix')
    ) {
      return 'unix';
    }
  }

  const sep = pathSep?.trim() ?? '';
  if (sep === '\\') return 'windows';
  if (sep === '/') return 'unix';
  return 'unknown';
}

function stripBuildSuffix(raw?: string): string {
  const trimmed = raw?.trim() ?? '';
  if (!trimmed) return '';
  const hashIdx = trimmed.indexOf(' #');
  return hashIdx > 0 ? trimmed.slice(0, hashIdx).trim() : trimmed;
}

function formatWindowsFallback(
  rawOsName: string,
  osVersion: string,
  kernelVersion: string
): string {
  const ver = (osVersion || kernelVersion).trim();
  if (!rawOsName || /^(win(32|64|nt)?|windows[_\s-]*nt)$/i.test(rawOsName)) {
    return ver ? `Windows ${ver}` : 'Windows';
  }
  if (ver && !rawOsName.includes(ver)) {
    return `${rawOsName} ${ver}`;
  }
  return rawOsName;
}

function normalizeBsdName(name: string): string {
  const lower = name.toLowerCase();
  if (lower === 'freebsd') return 'FreeBSD';
  if (lower === 'openbsd') return 'OpenBSD';
  if (lower === 'netbsd') return 'NetBSD';
  if (lower === 'dragonfly') return 'DragonFly BSD';
  return name;
}

function formatNonWindowsLabel(
  family: SiteOsFamily,
  rawOsName: string,
  osVersion: string,
  kernelVersion: string
): string {
  const name = stripBuildSuffix(rawOsName);
  const ver = stripBuildSuffix(osVersion || kernelVersion);

  if (family === 'linux') {
    if (!name || /^linux$/i.test(name)) {
      return ver ? `Linux ${ver}` : 'Linux';
    }
    return name;
  }

  if (family === 'darwin') {
    if (!name) return ver ? `macOS ${ver}` : 'macOS';
    if (/^darwin$/i.test(name)) return ver ? `Darwin ${ver}` : 'macOS';
    if (/^(mac\s*os\s*x?|macos)$/i.test(name)) return ver ? `macOS ${ver}` : 'macOS';
    return ver && !name.includes(ver) ? `${name} ${ver}` : name;
  }

  if (family === 'bsd') {
    const normalized = normalizeBsdName(name || 'BSD');
    return ver && !normalized.includes(ver) ? `${normalized} ${ver}` : normalized;
  }

  if (family === 'unix') {
    if (!name || /^unix$/i.test(name)) {
      return ver ? `Unix ${ver}` : 'Unix';
    }
    return name;
  }

  if (name && ver && !name.includes(ver)) {
    return `${name} ${ver}`;
  }
  return name || ver;
}

function resolveContainerInfo(host?: SiteHostOS): {
  isContainer: boolean;
  containerKind?: SiteContainerKind;
  containerLabel?: string;
} {
  if (!host || (!host.is_container && !host.k8s_detected)) {
    return { isContainer: false };
  }
  const rt = host.container_runtime?.trim().toLowerCase() ?? '';
  if (host.k8s_detected || rt === 'kubernetes' || rt === 'k8s') {
    return { isContainer: true, containerKind: 'kubernetes', containerLabel: 'Kubernetes' };
  }
  if (rt === 'docker') {
    return { isContainer: true, containerKind: 'docker', containerLabel: 'Docker' };
  }
  if (rt === 'podman') {
    return { isContainer: true, containerKind: 'container', containerLabel: 'Podman' };
  }
  if (rt === 'containerd') {
    return { isContainer: true, containerKind: 'container', containerLabel: 'containerd' };
  }
  if (rt === 'lxc') {
    return { isContainer: true, containerKind: 'container', containerLabel: 'LXC' };
  }
  if (rt && rt !== 'container' && rt !== 'none' && rt !== 'unknown') {
    return {
      isContainer: true,
      containerKind: 'container',
      containerLabel: host.container_runtime?.trim(),
    };
  }
  return { isContainer: true, containerKind: 'container' };
}

function buildOsTooltip(
  label: string,
  rawOsName: string,
  osVersion: string,
  kernelVersion: string,
  arch: string,
  containerLabel?: string
): string | undefined {
  const parts: string[] = [label];
  const pushDistinct = (value?: string) => {
    const v = value?.trim() ?? '';
    if (!v || v.toLowerCase() === 'unknown') return;
    if (parts.some((p) => p === v || p.includes(v))) return;
    parts.push(v);
  };

  pushDistinct(containerLabel);
  pushDistinct(rawOsName);
  pushDistinct(kernelVersion || osVersion);
  pushDistinct(arch);

  return parts.length > 1 ? parts.join(' · ') : undefined;
}

export function resolveSiteOsDisplay(site: SiteOsInput): SiteOsDisplay {
  const host = site.host_os ?? undefined;
  const capRuntime = site.capabilities?.runtime;
  const capOs = capRuntime?.os?.trim() ?? '';
  const validCapOs = capOs && capOs.toLowerCase() !== 'unknown' ? capOs : '';

  const rawOsName = host?.os_name?.trim() || validCapOs;
  const osVersion = host?.os_version?.trim() ?? '';
  const kernelVersion = host?.kernel_version?.trim() ?? '';
  const rawFamily = host?.os_family?.trim() ?? '';
  const arch = host?.arch?.trim() || capRuntime?.arch?.trim() || '';
  const container = resolveContainerInfo(host);

  const hasInfo = Boolean(
    rawOsName || osVersion || kernelVersion || (rawFamily && rawFamily.toLowerCase() !== 'unknown')
  );
  if (!hasInfo) {
    return { detected: false, family: 'unknown', label: '', isContainer: false };
  }

  const family = normalizeSiteOsFamily(rawFamily, rawOsName, capRuntime?.path_sep);
  let label = '';
  if (family === 'windows') {
    label =
      formatWindowsOsDisplayName({
        os_family: 'windows',
        os_name: rawOsName,
        os_version: osVersion,
        kernel_version: kernelVersion,
      }) ?? formatWindowsFallback(rawOsName, osVersion, kernelVersion);
  } else {
    label = formatNonWindowsLabel(family, rawOsName, osVersion, kernelVersion);
  }

  if (!label) {
    return { detected: false, family: 'unknown', label: '', isContainer: false };
  }

  return {
    detected: true,
    family,
    label,
    tooltip: buildOsTooltip(
      label,
      rawOsName,
      osVersion,
      kernelVersion,
      arch,
      container.containerLabel
    ),
    ...container,
  };
}
