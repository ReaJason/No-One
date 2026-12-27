import type {
  JavaComponent,
  JavaContainer,
  JavaGenOptions,
  JavaGenProbeMethod,
  JavaGenProbeOptions,
} from '@/types';

export const JAVA_PROBE_HEADER_NAME_PATTERN = /^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/;

type JavaProbeValidationErrorKey =
  | 'modal.javagen_probe_unsupported'
  | 'modal.javagen_probe_resp_header_name_invalid';

export function isJavaProbeHeaderNameValid(value: string | undefined): boolean {
  const trimmed = (value ?? '').trim();
  return trimmed === '' || JAVA_PROBE_HEADER_NAME_PATTERN.test(trimmed);
}

export function isJavaProbeUnsupported(
  container: JavaContainer,
  component: JavaComponent
): boolean {
  return (
    container === 'spring_webflux' ||
    container === 'spring_cloud_gateway' ||
    container === 'xxljob' ||
    container === 'dubbo' ||
    container === 'grpc' ||
    container === 'quartz' ||
    component === 'xxljob_netty_handler' ||
    component === 'xxljob_job_handler' ||
    component.includes('agent')
  );
}

export function defaultJavaProbe(): JavaGenProbeOptions {
  return { enabled: false, method: 'ResponseBody', resp_header_name: '' };
}

export function normalizeJavaProbeState(
  probe: JavaGenProbeOptions | undefined
): JavaGenProbeOptions {
  const method: JavaGenProbeMethod =
    probe?.method === 'ResponseHeader' ? 'ResponseHeader' : 'ResponseBody';
  return {
    enabled: Boolean(probe?.enabled),
    method,
    resp_header_name: typeof probe?.resp_header_name === 'string' ? probe.resp_header_name : '',
  };
}

export function normalizeJavaOptionsForState(opts: JavaGenOptions): JavaGenOptions {
  return { ...opts, probe: normalizeJavaProbeState(opts.probe) };
}

export function normalizeJavaProbeForRequest(
  probe: JavaGenProbeOptions | undefined
): JavaGenProbeOptions | undefined {
  if (!probe?.enabled) return undefined;
  const method: JavaGenProbeMethod =
    probe.method === 'ResponseHeader' ? 'ResponseHeader' : 'ResponseBody';
  if (method !== 'ResponseHeader') return { enabled: true, method };
  const headerName = (probe.resp_header_name ?? '').trim();
  return headerName
    ? { enabled: true, method, resp_header_name: headerName }
    : { enabled: true, method };
}

export function normalizeJavaOptionsForRequest(opts: JavaGenOptions): JavaGenOptions {
  const { probe: _probe, ...rest } = opts;
  const probe = normalizeJavaProbeForRequest(opts.probe);
  return probe ? { ...rest, probe } : rest;
}

export function javaProbeValidationErrorKey(
  opts: Pick<JavaGenOptions, 'probe' | 'container' | 'component'>
): JavaProbeValidationErrorKey | null {
  const probe = opts.probe;
  if (!probe?.enabled) return null;
  if (isJavaProbeUnsupported(opts.container, opts.component)) {
    return 'modal.javagen_probe_unsupported';
  }
  if (probe.method === 'ResponseHeader' && !isJavaProbeHeaderNameValid(probe.resp_header_name)) {
    return 'modal.javagen_probe_resp_header_name_invalid';
  }
  return null;
}
