export interface HostOsFields {
  os_family?: string;
  os_name?: string;
  os_version?: string;
  kernel_version?: string;
}

type WindowsClientFamily = '11' | '10' | '8.1' | '8' | '7' | 'vista' | 'xp';

interface ParsedWindowsVersion {
  major?: number;
  minor?: number;
  build?: number;
}

const WINDOWS_10_RELEASE_BY_BUILD: Record<number, string> = {
  10240: '1507',
  10586: '1511',
  14393: '1607',
  15063: '1703',
  16299: '1709',
  17134: '1803',
  17763: '1809',
  18362: '1903',
  18363: '1909',
  19041: '2004',
  19042: '20H2',
  19043: '21H1',
  19044: '21H2',
  19045: '22H2',
};

const WINDOWS_11_RELEASE_BY_BUILD: Record<number, string> = {
  22000: '21H2',
  22621: '22H2',
  22631: '23H2',
  26100: '24H2',
  26200: '25H2',
};

const WINDOWS_SERVER_PRODUCT_BY_BUILD: Record<number, string> = {
  3790: 'Windows Server 2003',
  6000: 'Windows Server 2008',
  6001: 'Windows Server 2008 SP1',
  6002: 'Windows Server 2008 SP2',
  7600: 'Windows Server 2008 R2',
  7601: 'Windows Server 2008 R2 SP1',
  9200: 'Windows Server 2012',
  9600: 'Windows Server 2012 R2',
  14393: 'Windows Server 2016',
  17763: 'Windows Server 2019',
  20348: 'Windows Server 2022',
  26100: 'Windows Server 2025',
};

// NoOne 主要连接服务端中间件，客户端与服务器共享的构建号在缺少显式产品名时默认按 Windows Server 展示。
const AMBIGUOUS_SERVER_BUILDS = new Set([
  3790, 6000, 6001, 6002, 7600, 7601, 9200, 9600, 14393, 17763, 26100,
]);

const WINDOWS_SERVER_NAME_PATTERN =
  /\bwindows\s+server(?:\s+(\d{4})(?:\s+(r2))?(?:\s+(sp\d))?)?\b/i;
const WINDOWS_CLIENT_NAME_PATTERN = /\bwindows\s+(11|10(?!\.\d)|8\.1|8|7|vista|xp)\b/i;

function isWindowsHost(host: HostOsFields): boolean {
  const family = host.os_family?.trim().toLowerCase();
  if (family) return family === 'windows' || family === 'win';
  const raw = [host.os_name, host.os_version, host.kernel_version].filter(Boolean).join(' ');
  return /windows|winnt/i.test(raw);
}

function parseVersionTuple(raw?: string): ParsedWindowsVersion {
  const text = raw?.trim() ?? '';
  if (!text) return {};
  const tuple = /(\d+)\.(\d+)(?:\.(\d+))?/.exec(text);
  const buildWord = /\bbuild\s+(\d+)\b/i.exec(text);
  const major = tuple ? Number(tuple[1]) : undefined;
  const minor = tuple ? Number(tuple[2]) : undefined;
  const tupleBuild = tuple?.[3] !== undefined ? Number(tuple[3]) : undefined;
  const wordBuild = buildWord ? Number(buildWord[1]) : undefined;
  return { major, minor, build: wordBuild ?? tupleBuild };
}

function parseDirectBuild(raw?: string): number | undefined {
  const text = raw?.trim() ?? '';
  if (!/^\d+$/.test(text)) return undefined;
  const value = Number(text);
  if (!Number.isSafeInteger(value) || value <= 0) return undefined;
  return value;
}

function parseWindowsVersion(host: HostOsFields): ParsedWindowsVersion {
  const kernel = parseVersionTuple(host.kernel_version);
  const osVersion = parseVersionTuple(host.os_version);
  const osName = parseVersionTuple(host.os_name);
  const build =
    parseDirectBuild(host.kernel_version) ?? kernel.build ?? osVersion.build ?? osName.build;
  const major = osVersion.major ?? kernel.major ?? osName.major;
  const minor = osVersion.minor ?? kernel.minor ?? osName.minor;
  return { major, minor, build };
}

function parseServerProductName(osName: string): string | null {
  const match = WINDOWS_SERVER_NAME_PATTERN.exec(osName);
  if (!match || !match[1]) return null;
  const release = match[2] ? ` ${match[2].toUpperCase()}` : '';
  const servicePack = match[3] ? ` ${match[3].toUpperCase()}` : '';
  return `Windows Server ${match[1]}${release}${servicePack}`;
}

function parseClientFamily(osName: string): WindowsClientFamily | null {
  const match = WINDOWS_CLIENT_NAME_PATTERN.exec(osName);
  if (!match) return null;
  return match[1].toLowerCase() as WindowsClientFamily;
}

function formatClientProduct(family: WindowsClientFamily, build?: number): string {
  if (family === '11') {
    const release = build !== undefined ? WINDOWS_11_RELEASE_BY_BUILD[build] : undefined;
    return release ? `Windows 11 ${release}` : 'Windows 11';
  }
  if (family === '10') {
    const release = build !== undefined ? WINDOWS_10_RELEASE_BY_BUILD[build] : undefined;
    return release ? `Windows 10 ${release}` : 'Windows 10';
  }
  if (family === '8.1') return 'Windows 8.1';
  if (family === '8') return 'Windows 8';
  if (family === '7') return build === 7601 ? 'Windows 7 SP1' : 'Windows 7';
  if (family === 'vista') {
    if (build === 6002) return 'Windows Vista SP2';
    if (build === 6001) return 'Windows Vista SP1';
    return 'Windows Vista';
  }
  return 'Windows XP';
}

function formatClientBuildProduct(build: number): string | null {
  const windows10Release = WINDOWS_10_RELEASE_BY_BUILD[build];
  if (windows10Release) return `Windows 10 ${windows10Release}`;
  const windows11Release = WINDOWS_11_RELEASE_BY_BUILD[build];
  if (windows11Release) return `Windows 11 ${windows11Release}`;
  if (build >= 22000 && build < 26100) return 'Windows 11';
  if (build >= 10000 && build < 22000) return 'Windows 10';
  return null;
}

function formatLegacyServerProduct(major?: number, minor?: number): string | null {
  if (major === undefined || minor === undefined) return null;
  if (major === 6 && minor === 3) return 'Windows Server 2012 R2';
  if (major === 6 && minor === 2) return 'Windows Server 2012';
  if (major === 6 && minor === 1) return 'Windows Server 2008 R2';
  if (major === 6 && minor === 0) return 'Windows Server 2008';
  if (major === 5 && minor === 2) return 'Windows Server 2003';
  if (major === 5 && minor === 1) return 'Windows XP';
  return null;
}

export function formatWindowsOsDisplayName(host: HostOsFields | null | undefined): string | null {
  if (!host || !isWindowsHost(host)) return null;
  const rawOsName = host.os_name?.trim() ?? '';
  const serverProduct = parseServerProductName(rawOsName);
  if (serverProduct) return serverProduct;
  const clientFamily = parseClientFamily(rawOsName);
  const { major, minor, build } = parseWindowsVersion(host);
  const serverByBuild = build !== undefined ? WINDOWS_SERVER_PRODUCT_BY_BUILD[build] : undefined;
  const ambiguousServerBuild = build !== undefined && AMBIGUOUS_SERVER_BUILDS.has(build);
  if (clientFamily) {
    if (serverByBuild && !ambiguousServerBuild) return serverByBuild;
    return formatClientProduct(clientFamily, build);
  }
  if (serverByBuild) return serverByBuild;
  if (build !== undefined) {
    const clientByBuild = formatClientBuildProduct(build);
    if (clientByBuild) return clientByBuild;
    return null;
  }
  return formatLegacyServerProduct(major, minor);
}
