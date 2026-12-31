import React, { useEffect, useMemo, useState } from 'react';
import { HugeiconsIcon, type IconSvgElement } from '@hugeicons/react';
import {
  ArrowDown01Icon,
  ArrowRight01Icon,
  CheckmarkCircle02Icon,
  GhostIcon,
  InformationCircleIcon,
  MessageSquareReplyIcon,
  PackageIcon,
  RefreshIcon,
  ShuffleIcon,
  TestTube01Icon,
} from '@hugeicons/core-free-icons';

import { PackerSelector } from '@/components/site-config/PackerSelector';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Field, FieldDescription, FieldError, FieldLabel, FieldTitle } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { RadioGroup, RadioOption } from '@/components/ui/radio-group';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Separator } from '@/components/ui/separator';
import { Spinner } from '@/components/ui/spinner';
import {
  DisabledTooltipWrapper,
  TooltipGroup,
  TooltipLabel,
  TruncatedTooltip,
} from '@/components/ui/tooltip';
import { useI18n } from '@/lib/i18n';
import {
  defaultJavaProbe,
  isJavaProbeHeaderNameValid,
  isJavaProbeUnsupported,
  javaProbeValidationErrorKey,
  normalizeJavaProbeState,
} from '@/lib/java/javaProbe';
import { isNativeDubboComponent } from '@/lib/traffic/trafficProfile';
import type {
  JavaComponent,
  JavaContainer,
  JavaGenServer,
  JavaGenOptions,
  JavaPackerCategory,
  TrafficMatchRule,
} from '@/types';

const JAVA_COMPONENTS_BY_CONTAINER: Record<string, { id: JavaComponent; labelKey: string }[]> = {
  tomcat: [
    { id: 'filter', labelKey: 'modal.javagen_component_filter' },
    { id: 'jakarta_filter', labelKey: 'modal.javagen_component_jakarta_filter' },
    { id: 'valve', labelKey: 'modal.javagen_component_valve' },
    { id: 'jakarta_valve', labelKey: 'modal.javagen_component_jakarta_valve' },
    { id: 'proxy_valve', labelKey: 'modal.javagen_component_proxy_valve' },
    { id: 'jakarta_proxy_valve', labelKey: 'modal.javagen_component_jakarta_proxy_valve' },
    { id: 'listener', labelKey: 'modal.javagen_component_listener' },
    { id: 'jakarta_listener', labelKey: 'modal.javagen_component_jakarta_listener' },
    { id: 'servlet', labelKey: 'modal.javagen_component_servlet' },
    { id: 'jakarta_servlet', labelKey: 'modal.javagen_component_jakarta_servlet' },
    { id: 'upgrade', labelKey: 'modal.javagen_component_upgrade' },
    { id: 'agent_filter_chain', labelKey: 'modal.javagen_component_agent_filter_chain' },
    {
      id: 'catalina_agent_context_valve',
      labelKey: 'modal.javagen_component_agent_context_valve',
    },
    { id: 'websocket', labelKey: 'modal.javagen_component_websocket' },
    { id: 'jakarta_websocket', labelKey: 'modal.javagen_component_jakarta_websocket' },
    { id: 'raw_websocket', labelKey: 'modal.javagen_component_raw_websocket' },
    { id: 'jakarta_raw_websocket', labelKey: 'modal.javagen_component_jakarta_raw_websocket' },
  ],
  spring_mvc: [
    { id: 'spring_interceptor', labelKey: 'modal.javagen_component_interceptor' },
    { id: 'spring_jakarta_interceptor', labelKey: 'modal.javagen_component_jakarta_interceptor' },
    { id: 'spring_controller', labelKey: 'modal.javagen_component_controller' },
    { id: 'spring_jakarta_controller', labelKey: 'modal.javagen_component_jakarta_controller' },
    {
      id: 'spring_agent_framework_servlet',
      labelKey: 'modal.javagen_component_agent_framework_servlet',
    },
  ],
  spring_webflux: [
    { id: 'spring_webflux_filter', labelKey: 'modal.javagen_component_web_filter' },
    { id: 'spring_webflux_netty_handler', labelKey: 'modal.javagen_component_netty_handler' },
    {
      id: 'spring_webflux_handler_method',
      labelKey: 'modal.javagen_component_handler_method',
    },
    {
      id: 'spring_webflux_handler_function',
      labelKey: 'modal.javagen_component_handler_function',
    },
    { id: 'scg_global_filter', labelKey: 'modal.javagen_component_scg_global_filter' },
  ],
  spring_cloud_gateway: [
    { id: 'scg_global_filter', labelKey: 'modal.javagen_component_scg_global_filter' },
  ],
  jetty: [
    { id: 'filter', labelKey: 'modal.javagen_component_filter' },
    { id: 'jakarta_filter', labelKey: 'modal.javagen_component_jakarta_filter' },
    { id: 'listener', labelKey: 'modal.javagen_component_listener' },
    { id: 'jakarta_listener', labelKey: 'modal.javagen_component_jakarta_listener' },
    { id: 'servlet', labelKey: 'modal.javagen_component_servlet' },
    { id: 'jakarta_servlet', labelKey: 'modal.javagen_component_jakarta_servlet' },
    { id: 'customizer', labelKey: 'modal.javagen_component_customizer' },
    { id: 'handler', labelKey: 'modal.javagen_component_handler' },
    { id: 'jakarta_handler', labelKey: 'modal.javagen_component_jakarta_handler' },
    { id: 'jetty_agent_handler', labelKey: 'modal.javagen_component_agent_handler' },
    { id: 'websocket', labelKey: 'modal.javagen_component_websocket' },
    { id: 'jakarta_websocket', labelKey: 'modal.javagen_component_jakarta_websocket' },
    { id: 'raw_websocket', labelKey: 'modal.javagen_component_raw_websocket' },
    { id: 'jakarta_raw_websocket', labelKey: 'modal.javagen_component_jakarta_raw_websocket' },
  ],
  undertow: [
    { id: 'filter', labelKey: 'modal.javagen_component_filter' },
    { id: 'jakarta_filter', labelKey: 'modal.javagen_component_jakarta_filter' },
    { id: 'listener', labelKey: 'modal.javagen_component_listener' },
    { id: 'jakarta_listener', labelKey: 'modal.javagen_component_jakarta_listener' },
    { id: 'servlet', labelKey: 'modal.javagen_component_servlet' },
    { id: 'jakarta_servlet', labelKey: 'modal.javagen_component_jakarta_servlet' },
    {
      id: 'undertow_agent_servlet_handler',
      labelKey: 'modal.javagen_component_agent_servlet_handler',
    },
    { id: 'websocket', labelKey: 'modal.javagen_component_websocket' },
    { id: 'jakarta_websocket', labelKey: 'modal.javagen_component_jakarta_websocket' },
    { id: 'raw_websocket', labelKey: 'modal.javagen_component_raw_websocket' },
    { id: 'jakarta_raw_websocket', labelKey: 'modal.javagen_component_jakarta_raw_websocket' },
  ],
  weblogic: [
    { id: 'listener', labelKey: 'modal.javagen_component_listener' },
    { id: 'jakarta_listener', labelKey: 'modal.javagen_component_jakarta_listener' },
    { id: 'filter', labelKey: 'modal.javagen_component_filter' },
    { id: 'jakarta_filter', labelKey: 'modal.javagen_component_jakarta_filter' },
    { id: 'servlet', labelKey: 'modal.javagen_component_servlet' },
    { id: 'jakarta_servlet', labelKey: 'modal.javagen_component_jakarta_servlet' },
    {
      id: 'weblogic_agent_servlet_context',
      labelKey: 'modal.javagen_component_weblogic_agent_servlet_context',
    },
    { id: 'websocket', labelKey: 'modal.javagen_component_websocket' },
    { id: 'jakarta_websocket', labelKey: 'modal.javagen_component_jakarta_websocket' },
    { id: 'raw_websocket', labelKey: 'modal.javagen_component_raw_websocket' },
    { id: 'jakarta_raw_websocket', labelKey: 'modal.javagen_component_jakarta_raw_websocket' },
  ],
  websphere: [
    { id: 'listener', labelKey: 'modal.javagen_component_listener' },
    { id: 'filter', labelKey: 'modal.javagen_component_filter' },
    { id: 'servlet', labelKey: 'modal.javagen_component_servlet' },
    {
      id: 'was_agent_filter_manager',
      labelKey: 'modal.javagen_component_was_agent_filter_manager',
    },
    { id: 'websocket', labelKey: 'modal.javagen_component_websocket' },
    { id: 'jakarta_websocket', labelKey: 'modal.javagen_component_jakarta_websocket' },
    { id: 'raw_websocket', labelKey: 'modal.javagen_component_raw_websocket' },
  ],
  xxljob: [
    { id: 'xxljob_netty_handler', labelKey: 'modal.javagen_component_netty_handler' },
    { id: 'xxljob_job_handler', labelKey: 'modal.javagen_component_xxljob_job_handler' },
  ],
  dubbo: [
    { id: 'dubbo_filter', labelKey: 'modal.javagen_component_dubbo_filter' },
    {
      id: 'dubbo_exporter',
      labelKey: 'modal.javagen_component_dubbo_exporter',
    },
    {
      id: 'dubbo_service',
      labelKey: 'modal.javagen_component_dubbo_service',
    },
    { id: 'triple_service', labelKey: 'modal.javagen_component_triple_service' },
  ],
  grpc: [
    { id: 'grpc_interceptor', labelKey: 'modal.javagen_component_grpc_interceptor' },
    { id: 'grpc_service', labelKey: 'modal.javagen_component_grpc_service' },
  ],
  quartz: [{ id: 'quartz_job', labelKey: 'modal.javagen_component_quartz_job' }],
};

const JAVA_CONTAINER_LABELS: Record<string, string> = {
  tomcat: 'Tomcat',
  spring_mvc: 'Spring MVC',
  spring_webflux: 'Spring WebFlux',
  spring_cloud_gateway: 'Spring Cloud Gateway',
  jetty: 'Jetty',
  undertow: 'Undertow',
  weblogic: 'WebLogic',
  websphere: 'WebSphere',
  xxljob: 'XXL-JOB',
  dubbo: 'Apache Dubbo',
  grpc: 'gRPC',
  quartz: 'Quartz',
};

const JAVA_CONTAINER_OPTIONS = Object.keys(JAVA_COMPONENTS_BY_CONTAINER).map((value) => ({
  value,
  label: JAVA_CONTAINER_LABELS[value] || value,
}));

function serverContainerId(name: string): JavaContainer {
  const normalized = name
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '_');
  switch (normalized) {
    case 'springwebmvc':
      return 'spring_mvc';
    case 'springwebflux':
      return 'spring_webflux';
    case 'springcloudgateway':
    case 'spring_cloud_gateway':
    case 'scg':
      return 'spring_cloud_gateway';
    case 'xxljob':
      return 'xxljob';
    case 'apachedubbo':
    case 'apache_dubbo':
    case 'dubbo':
      return 'dubbo';
    case 'grpc':
    case 'grpc_java':
      return 'grpc';
    case 'quartz':
      return 'quartz';
    default:
      return normalized as JavaContainer;
  }
}

function componentIdForShellType(container: JavaContainer, shellType: string): JavaComponent {
  const normalized = shellType.trim();
  const generic: Record<string, JavaComponent> = {
    Filter: 'filter',
    JakartaFilter: 'jakarta_filter',
    Valve: 'valve',
    JakartaValve: 'jakarta_valve',
    ProxyValve: 'proxy_valve',
    JakartaProxyValve: 'jakarta_proxy_valve',
    Listener: 'listener',
    JakartaListener: 'jakarta_listener',
    Servlet: 'servlet',
    JakartaServlet: 'jakarta_servlet',
    Upgrade: 'upgrade',
    AgentFilterChain: 'agent_filter_chain',
    AgentContextValve: 'catalina_agent_context_valve',
    AgentServletContext: 'weblogic_agent_servlet_context',
    WebLogicAgentServletContext: 'weblogic_agent_servlet_context',
    AgentFilterManager: 'was_agent_filter_manager',
    WasAgentFilterManager: 'was_agent_filter_manager',
    WebSocket: 'websocket',
    JakartaWebSocket: 'jakarta_websocket',
    RawWebSocket: 'raw_websocket',
    JakartaRawWebSocket: 'jakarta_raw_websocket',
    Customizer: 'customizer',
    Handler: 'handler',
    JakartaHandler: 'jakarta_handler',
    AgentHandler: 'jetty_agent_handler',
    AgentServletHandler: 'undertow_agent_servlet_handler',
    Interceptor: 'spring_interceptor',
    JakartaInterceptor: 'spring_jakarta_interceptor',
    ControllerHandler: 'spring_controller',
    JakartaControllerHandler: 'spring_jakarta_controller',
    AgentFrameworkServlet: 'spring_agent_framework_servlet',
    WebFilter: 'spring_webflux_filter',
    HandlerMethod: 'spring_webflux_handler_method',
    HandlerFunction: 'spring_webflux_handler_function',
    ScgGlobalFilter: 'scg_global_filter',
    GlobalFilter: 'scg_global_filter',
    DubboFilter: 'dubbo_filter',
    DubboExporter: 'dubbo_exporter',
    DubboService: 'dubbo_service',
    TripleService: 'triple_service',
    GrpcInterceptor: 'grpc_interceptor',
    GrpcService: 'grpc_service',
    JobHandler: 'xxljob_job_handler',
    IJobHandler: 'xxljob_job_handler',
    XxlJobHandler: 'xxljob_job_handler',
    XxlJobJobHandler: 'xxljob_job_handler',
    QuartzJob: 'quartz_job',
  };
  if (normalized === 'NettyHandler') {
    return container === 'xxljob' ? 'xxljob_netty_handler' : 'spring_webflux_netty_handler';
  }
  return generic[normalized] || normalized.toLowerCase().replace(/[^a-z0-9]+/g, '_');
}

function labelKeyForComponent(component: JavaComponent): string {
  const keys: Record<string, string> = {
    filter: 'modal.javagen_component_filter',
    jakarta_filter: 'modal.javagen_component_jakarta_filter',
    valve: 'modal.javagen_component_valve',
    jakarta_valve: 'modal.javagen_component_jakarta_valve',
    proxy_valve: 'modal.javagen_component_proxy_valve',
    jakarta_proxy_valve: 'modal.javagen_component_jakarta_proxy_valve',
    listener: 'modal.javagen_component_listener',
    jakarta_listener: 'modal.javagen_component_jakarta_listener',
    servlet: 'modal.javagen_component_servlet',
    jakarta_servlet: 'modal.javagen_component_jakarta_servlet',
    upgrade: 'modal.javagen_component_upgrade',
    handler: 'modal.javagen_component_handler',
    jakarta_handler: 'modal.javagen_component_jakarta_handler',
    agent_filter_chain: 'modal.javagen_component_agent_filter_chain',
    catalina_agent_context_valve: 'modal.javagen_component_agent_context_valve',
    weblogic_agent_servlet_context: 'modal.javagen_component_weblogic_agent_servlet_context',
    was_agent_filter_manager: 'modal.javagen_component_was_agent_filter_manager',
    websocket: 'modal.javagen_component_websocket',
    jakarta_websocket: 'modal.javagen_component_jakarta_websocket',
    raw_websocket: 'modal.javagen_component_raw_websocket',
    jakarta_raw_websocket: 'modal.javagen_component_jakarta_raw_websocket',
    customizer: 'modal.javagen_component_customizer',
    jetty_agent_handler: 'modal.javagen_component_agent_handler',
    undertow_agent_servlet_handler: 'modal.javagen_component_agent_servlet_handler',
    spring_interceptor: 'modal.javagen_component_interceptor',
    spring_jakarta_interceptor: 'modal.javagen_component_jakarta_interceptor',
    spring_controller: 'modal.javagen_component_controller',
    spring_jakarta_controller: 'modal.javagen_component_jakarta_controller',
    spring_agent_framework_servlet: 'modal.javagen_component_agent_framework_servlet',
    spring_webflux_filter: 'modal.javagen_component_web_filter',
    spring_webflux_netty_handler: 'modal.javagen_component_netty_handler',
    spring_webflux_handler_method: 'modal.javagen_component_handler_method',
    spring_webflux_handler_function: 'modal.javagen_component_handler_function',
    scg_global_filter: 'modal.javagen_component_scg_global_filter',
    xxljob_netty_handler: 'modal.javagen_component_netty_handler',
    xxljob_job_handler: 'modal.javagen_component_xxljob_job_handler',
    dubbo_filter: 'modal.javagen_component_dubbo_filter',
    dubbo_exporter: 'modal.javagen_component_dubbo_exporter',
    dubbo_service: 'modal.javagen_component_dubbo_service',
    triple_service: 'modal.javagen_component_triple_service',
    grpc_interceptor: 'modal.javagen_component_grpc_interceptor',
    grpc_service: 'modal.javagen_component_grpc_service',
    quartz_job: 'modal.javagen_component_quartz_job',
  };
  return keys[component] || component;
}

function componentsForServer(
  server: JavaGenServer,
  shellTool: 'noone' | 'suo5' = 'noone'
): { id: JavaComponent; labelKey: string }[] {
  const container = serverContainerId(server.name);
  const shellTypes =
    shellTool === 'suo5' ? server.suo5_shell_types || [] : server.shell_types || [];
  return shellTypes.map((shellType) => {
    const id = componentIdForShellType(container, shellType);
    return { id, labelKey: labelKeyForComponent(id) };
  });
}

function componentUrlPattern(component: JavaComponent): string | undefined {
  if (
    component === 'raw_websocket' ||
    component === 'jakarta_raw_websocket' ||
    component === 'websocket' ||
    component === 'jakarta_websocket'
  ) {
    return '/ws';
  }
  if (component === 'upgrade') return '/upgrade';
  if (
    component === 'servlet' ||
    component === 'jakarta_servlet' ||
    component === 'spring_controller' ||
    component === 'spring_jakarta_controller' ||
    component === 'spring_webflux_handler_method' ||
    component === 'spring_webflux_handler_function'
  ) {
    return '/noone';
  }
  if (
    component === 'filter' ||
    component === 'jakarta_filter' ||
    component === 'spring_webflux_filter'
  ) {
    return '/*';
  }
  if (component === 'triple_service') {
    return '/noone.TripleService';
  }
  return undefined;
}

function isStandaloneComponent(component: JavaComponent): boolean {
  return (
    component === 'servlet' ||
    component === 'jakarta_servlet' ||
    component === 'spring_controller' ||
    component === 'spring_jakarta_controller'
  );
}

function isJakartaComponent(component: JavaComponent): boolean {
  return component.includes('jakarta');
}

function supportsUrlPattern(component: JavaComponent): boolean {
  return componentUrlPattern(component) !== undefined;
}

function isAgentComponent(component: JavaComponent): boolean {
  return component.includes('agent');
}

function isAgentPacker(name: string): boolean {
  return name.startsWith('Agent') || name === 'FilelessAgent';
}

export function requiresJava8Runtime(container: JavaContainer, component: JavaComponent): boolean {
  return (
    container === 'dubbo' ||
    container === 'grpc' ||
    container === 'spring_cloud_gateway' ||
    container === 'xxljob' ||
    container === 'quartz' ||
    component === 'scg_global_filter'
  );
}

const DEFAULT_HEADER_GATE_NAME = 'User-Agent';
const GATE_TOKEN_ALPHABET = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz';

function resetTrafficForComponent(
  previous: JavaGenOptions,
  component: JavaComponent
): JavaGenOptions['traffic_match'] {
  if (isStandaloneComponent(component)) {
    return { mode: 'none' };
  }
  const mode =
    isNativeDubboComponent(component) || previous.traffic_match?.mode !== 'req_param'
      ? 'header'
      : 'req_param';
  const prevName = previous.traffic_match?.name;
  const name =
    mode === 'header' && previous.traffic_match?.mode === 'req_param' && prevName === 'nn_gate'
      ? DEFAULT_HEADER_GATE_NAME
      : prevName || DEFAULT_HEADER_GATE_NAME;
  return {
    mode,
    name,
    value: previous.traffic_match?.value || randomGateToken(6),
  };
}

export function applyJavaComponentSelection(
  previous: JavaGenOptions,
  component: JavaComponent
): JavaGenOptions {
  const jakartaChanged = isJakartaComponent(component) !== isJakartaComponent(previous.component);
  const targetJdk =
    requiresJava8Runtime(previous.container, component) && previous.target_jdk < 8
      ? 8
      : previous.target_jdk;
  return {
    ...previous,
    component,
    target_jdk: jakartaChanged ? (isJakartaComponent(component) ? 17 : 8) : targetJdk,
    url_pattern: componentUrlPattern(component),
    traffic_match: resetTrafficForComponent(previous, component),
  };
}

export function selectJavaContainerComponent(
  previous: JavaGenOptions,
  container: JavaContainer,
  component: JavaComponent
): JavaGenOptions {
  return applyJavaComponentSelection({ ...previous, container }, component);
}

function randomGateToken(length = 6): string {
  const limit = Math.floor(256 / GATE_TOKEN_ALPHABET.length) * GATE_TOKEN_ALPHABET.length;
  const buf = new Uint8Array(Math.max(length * 2, 16));
  let out = '';
  while (out.length < length) {
    crypto.getRandomValues(buf);
    for (let i = 0; i < buf.length && out.length < length; i++) {
      if (buf[i] < limit) {
        out += GATE_TOKEN_ALPHABET[buf[i] % GATE_TOKEN_ALPHABET.length];
      }
    }
  }
  return out;
}

export function defaultJavaOptions(): JavaGenOptions {
  return {
    container: 'tomcat',
    component: 'filter',
    server_version: '',
    target_jdk: 8,
    shrink: true,
    static_initialize: true,
    debug: false,
    by_pass_java_module: false,
    lambda_suffix: false,
    obfuscation: { enabled: false },
    obfuscation_scope: 'ALL',
    packer: 'DefaultBase64',
    shell_tool: 'noone',
    probe: defaultJavaProbe(),
    url_pattern: '/*',
    traffic_match: {
      mode: 'header',
      name: DEFAULT_HEADER_GATE_NAME,
      value: randomGateToken(6),
    },
  };
}

interface Props {
  javaGenAvailable: boolean;
  javaGenStatusLoading?: boolean;
  javaGenPackers: JavaPackerCategory[];
  javaGenServers: JavaGenServer[];
  javaGenMode: 'builtin' | 'advanced';
  javaOpts: JavaGenOptions;
  isDirty: boolean;
  hasGenerated: boolean;
  scriptLoading: boolean;
  generateDisabled?: boolean;
  hideModeHeader?: boolean;
  hideGenerateAction?: boolean;
  allowSuo5?: boolean;
  activeProfileMatchCount?: number;
  activeProfileMatchRules?: TrafficMatchRule[];
  afterTrafficGate?: React.ReactNode;
  onChangeMode: (mode: 'builtin' | 'advanced') => void;
  onChangeOpts: React.Dispatch<React.SetStateAction<JavaGenOptions>>;
  onGenerate: () => void;
}

const InfoTooltip: React.FC<{ label: string; text: string }> = ({ label, text }) => {
  const { t } = useI18n();
  return (
    <TooltipLabel content={text} side="top" touchBehavior="tap">
      <button
        type="button"
        aria-label={t('common.info_aria', { label })}
        className="inline-flex size-4 shrink-0 cursor-help items-center justify-center rounded-full text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
      >
        <HugeiconsIcon icon={InformationCircleIcon} strokeWidth={2} className="size-4" />
      </button>
    </TooltipLabel>
  );
};

const CheckboxRow: React.FC<{
  id: string;
  testId?: string;
  sectionTestId?: string;
  icon: IconSvgElement;
  label: string;
  checked: boolean;
  disabled?: boolean;
  tooltip?: string;
  expanded?: boolean;
  onCheckedChange: (checked: boolean) => void;
  children?: React.ReactNode;
}> = ({
  id,
  testId,
  sectionTestId,
  icon,
  label,
  checked,
  disabled = false,
  tooltip,
  expanded = false,
  onCheckedChange,
  children,
}) => (
  <div className="flex flex-col gap-3" data-testid={sectionTestId}>
    <div className="flex items-center gap-2">
      <Checkbox
        id={id}
        data-testid={testId}
        checked={checked}
        disabled={disabled}
        onCheckedChange={(value) => onCheckedChange(value)}
      />
      <label
        htmlFor={id}
        className={
          disabled
            ? 'flex cursor-not-allowed items-center gap-2 text-xs font-medium text-foreground opacity-50 select-none'
            : 'flex cursor-pointer items-center gap-2 text-xs font-medium text-foreground select-none'
        }
      >
        <HugeiconsIcon
          icon={icon}
          strokeWidth={2}
          className="size-4 shrink-0 text-muted-foreground"
        />
        <span>{label}</span>
      </label>
      {tooltip && <InfoTooltip label={label} text={tooltip} />}
    </div>
    {expanded && children}
  </div>
);

const CheckboxOption: React.FC<{
  id: string;
  checked: boolean;
  label: string;
  tooltip: string;
  onCheckedChange: (checked: boolean) => void;
}> = ({ id, checked, label, tooltip, onCheckedChange }) => (
  <div className="flex items-center gap-2">
    <Checkbox id={id} checked={checked} onCheckedChange={(value) => onCheckedChange(value)} />
    <label htmlFor={id} className="cursor-pointer text-xs font-medium text-foreground select-none">
      {label}
    </label>
    <InfoTooltip label={label} text={tooltip} />
  </div>
);

const RequiredMark: React.FC = () => (
  <span aria-hidden="true" className="ml-1 text-destructive">
    *
  </span>
);

function countCustomizedBuildOptions(javaOpts: JavaGenOptions, autoClassName: boolean): number {
  const checks = [
    !autoClassName || Boolean(javaOpts.class_name || javaOpts.injector_helper_class_name),
    Boolean(javaOpts.probe?.enabled),
    Boolean(javaOpts.obfuscation?.enabled),
    Boolean(javaOpts.debug),
    Boolean(javaOpts.by_pass_java_module),
    Boolean(javaOpts.lambda_suffix),
    javaOpts.shrink === false,
    javaOpts.static_initialize === false,
  ];
  return checks.filter(Boolean).length;
}

function formatTrafficGateSummary(
  trafficMatch: JavaGenOptions['traffic_match'],
  labels: { header: string; query: string; none: string }
): string {
  const mode = trafficMatch?.mode || 'header';
  if (mode === 'none') return labels.none;
  const modeLabel = mode === 'req_param' ? labels.query : labels.header;
  const name = trafficMatch?.name?.trim();
  return name ? `${modeLabel} · ${name}` : modeLabel;
}

const JavaGenTrafficGateSection: React.FC<{
  javaOpts: JavaGenOptions;
  isStandalone: boolean;
  activeProfileMatchCount: number;
  activeProfileMatchRules?: TrafficMatchRule[];
  onChangeOpts: React.Dispatch<React.SetStateAction<JavaGenOptions>>;
}> = ({
  javaOpts,
  isStandalone,
  activeProfileMatchCount,
  activeProfileMatchRules,
  onChangeOpts,
}) => {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const isNativeDubbo = isNativeDubboComponent(javaOpts.component);
  const effectiveMatchCount = activeProfileMatchRules?.length ?? activeProfileMatchCount;
  const hasProfileMatchOverride = effectiveMatchCount > 0;
  const matchRuleSummary = useMemo(() => {
    if (!activeProfileMatchRules || activeProfileMatchRules.length === 0) return '';
    const labels = Array.from(
      new Set(
        activeProfileMatchRules
          .map((rule) => rule.name.trim() || rule.value?.trim() || rule.location)
          .filter(Boolean)
      )
    );
    return labels.slice(0, 2).join(', ');
  }, [activeProfileMatchRules]);
  const gateMode = javaOpts.traffic_match?.mode || 'header';
  const gateSummary = hasProfileMatchOverride
    ? matchRuleSummary
      ? t('modal.javagen_gate_profile_override_summary', { summary: matchRuleSummary })
      : t('modal.javagen_gate_profile_override_badge', { count: effectiveMatchCount })
    : formatTrafficGateSummary(javaOpts.traffic_match, {
        header: t('modal.javagen_gate_header'),
        query: t('modal.javagen_gate_query'),
        none: t('modal.javagen_gate_none'),
      });

  useEffect(() => {
    if (!isNativeDubbo || javaOpts.traffic_match?.mode !== 'req_param') return;
    onChangeOpts((prev) => applyJavaComponentSelection(prev, prev.component));
  }, [isNativeDubbo, javaOpts.traffic_match?.mode, onChangeOpts]);

  function updateTrafficField(field: 'name' | 'value', nextValue: string) {
    onChangeOpts((prev) => ({
      ...prev,
      traffic_match: {
        mode: prev.traffic_match?.mode || 'header',
        name: field === 'name' ? nextValue : prev.traffic_match?.name || DEFAULT_HEADER_GATE_NAME,
        value: field === 'value' ? nextValue : prev.traffic_match?.value || '',
      },
    }));
  }

  return (
    <div
      className="overflow-hidden rounded-xl border border-border/80 bg-muted/15"
      data-testid="javagen-traffic-gate-section"
    >
      <button
        type="button"
        data-testid="javagen-traffic-gate-toggle"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
        className="flex w-full cursor-pointer items-center justify-between gap-2 px-3 py-2 text-left text-xs font-medium text-foreground transition-colors hover:bg-muted/40"
      >
        <span className="flex min-w-0 items-center gap-2">
          <HugeiconsIcon
            icon={open ? ArrowDown01Icon : ArrowRight01Icon}
            strokeWidth={2}
            className="size-4 shrink-0 text-muted-foreground"
          />
          <span>{t('modal.javagen_traffic_gate')}</span>
        </span>
        <span
          className="max-w-56 shrink-0 truncate font-mono text-3xs font-normal text-muted-foreground"
          data-testid="javagen-traffic-gate-badge"
        >
          {gateSummary}
        </span>
      </button>

      {open && (
        <div
          className="flex flex-col gap-3 border-t border-border/70 p-4"
          data-testid="javagen-traffic-gate-content"
        >
          {hasProfileMatchOverride && (
            <div
              className="rounded-md border border-primary/25 bg-primary/5 px-3 py-2 text-2xs leading-relaxed text-foreground"
              data-testid="javagen-traffic-gate-profile-override-note"
            >
              {t('modal.javagen_gate_profile_override_note', { count: effectiveMatchCount })}
            </div>
          )}
          <FieldDescription id="javagen-traffic-gate-desc">
            {t('modal.javagen_traffic_gate_desc')} {t('modal.gate_precedence_note')}
          </FieldDescription>

          <Field>
            <FieldLabel id="javagen-traffic-mode-label">{t('modal.javagen_gate_mode')}</FieldLabel>
            <SegmentedControl
              size="sm"
              aria-labelledby="javagen-traffic-mode-label"
              aria-describedby="javagen-traffic-gate-desc"
              data-testid="javagen-traffic-mode"
              disabled={hasProfileMatchOverride}
              value={gateMode}
              onValueChange={(next) => {
                if (hasProfileMatchOverride) return;
                const mode = next;
                if (isNativeDubbo && mode === 'req_param') return;
                if (mode === 'none' && !isStandalone) return;
                onChangeOpts((prev) => ({
                  ...prev,
                  traffic_match:
                    mode === 'none'
                      ? { mode: 'none' }
                      : {
                          mode,
                          name: mode === 'req_param' ? 'nn_gate' : DEFAULT_HEADER_GATE_NAME,
                          value: prev.traffic_match?.value || randomGateToken(6),
                        },
                }));
              }}
            >
              <SegmentedControlItem
                value="header"
                data-testid="javagen-traffic-mode-header"
                disabled={hasProfileMatchOverride}
              >
                {t('modal.javagen_gate_header')}
              </SegmentedControlItem>
              <DisabledTooltipWrapper
                reason={isNativeDubbo ? t('modal.javagen_gate_query_disabled') : undefined}
              >
                <SegmentedControlItem
                  value="req_param"
                  data-testid="javagen-traffic-mode-req_param"
                  disabled={hasProfileMatchOverride || isNativeDubbo}
                >
                  {t('modal.javagen_gate_query')}
                </SegmentedControlItem>
              </DisabledTooltipWrapper>
              <DisabledTooltipWrapper
                reason={!isStandalone ? t('modal.javagen_gate_none_disabled') : undefined}
              >
                <SegmentedControlItem
                  value="none"
                  data-testid="javagen-traffic-mode-none"
                  disabled={hasProfileMatchOverride || !isStandalone}
                >
                  {t('modal.javagen_gate_none')}
                </SegmentedControlItem>
              </DisabledTooltipWrapper>
            </SegmentedControl>
          </Field>

          {gateMode !== 'none' && (
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Field>
                <FieldLabel htmlFor="javagen-traffic-name-input">
                  {t('modal.javagen_gate_name')}
                </FieldLabel>
                <Input
                  id="javagen-traffic-name-input"
                  size="sm"
                  data-testid="javagen-traffic-name"
                  className="font-mono text-xs"
                  disabled={hasProfileMatchOverride}
                  readOnly={hasProfileMatchOverride}
                  value={javaOpts.traffic_match?.name || ''}
                  onChange={(e) => updateTrafficField('name', e.target.value)}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="javagen-traffic-value-input">
                  {t('modal.javagen_gate_value')}
                </FieldLabel>
                <div className="flex items-center gap-1">
                  <Input
                    id="javagen-traffic-value-input"
                    size="sm"
                    data-testid="javagen-traffic-value"
                    className="min-w-0 flex-1 font-mono text-xs"
                    disabled={hasProfileMatchOverride}
                    readOnly={hasProfileMatchOverride}
                    value={javaOpts.traffic_match?.value || ''}
                    onChange={(e) => updateTrafficField('value', e.target.value)}
                  />
                  <TooltipLabel content={t('modal.javagen_regen_gate_value')} side="top">
                    <Button
                      type="button"
                      size="icon-sm"
                      variant="outline"
                      className="shrink-0"
                      data-testid="javagen-regen-gate-value-btn"
                      aria-label={t('modal.javagen_regen_gate_value')}
                      disabled={hasProfileMatchOverride}
                      onClick={() => updateTrafficField('value', randomGateToken(6))}
                    >
                      <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} className="size-4" />
                    </Button>
                  </TooltipLabel>
                </div>
              </Field>
            </div>
          )}
        </div>
      )}
    </div>
  );
};

const JavaGenProbeSection: React.FC<{
  javaOpts: JavaGenOptions;
  onChangeOpts: React.Dispatch<React.SetStateAction<JavaGenOptions>>;
}> = ({ javaOpts, onChangeOpts }) => {
  const { t } = useI18n();
  const probe = normalizeJavaProbeState(javaOpts.probe);
  const probeEnabled = probe.enabled;
  const probeMethod = probe.method || 'ResponseBody';
  const probeUnsupported = isJavaProbeUnsupported(javaOpts.container, javaOpts.component);
  const probeDisabled = probeUnsupported && !probeEnabled;
  const unsupportedActive = probeEnabled && probeUnsupported;
  const headerInvalid =
    probeEnabled &&
    probeMethod === 'ResponseHeader' &&
    !isJavaProbeHeaderNameValid(probe.resp_header_name);

  return (
    <CheckboxRow
      id="javagen-probe"
      testId="javagen-probe-switch"
      sectionTestId="javagen-probe-section"
      icon={MessageSquareReplyIcon}
      label={t('modal.javagen_probe')}
      checked={probeEnabled}
      disabled={probeDisabled}
      tooltip={probeDisabled ? t('modal.javagen_probe_unsupported') : undefined}
      expanded={probeEnabled}
      onCheckedChange={(checked) => {
        onChangeOpts((prev) => ({
          ...prev,
          probe: checked
            ? { enabled: true, method: 'ResponseBody', resp_header_name: '' }
            : defaultJavaProbe(),
        }));
      }}
    >
      <div
        className="grid grid-cols-1 gap-3 pl-6 sm:grid-cols-2"
        data-testid="javagen-probe-fields"
      >
        <Field>
          <FieldLabel htmlFor="javagen-probe-method-select">
            {t('modal.javagen_probe_method')}
          </FieldLabel>
          <NativeSelect
            id="javagen-probe-method-select"
            size="sm"
            data-testid="javagen-probe-method"
            className="w-full"
            value={probeMethod}
            onChange={(e) => {
              const nextMethod =
                e.target.value === 'ResponseHeader' ? 'ResponseHeader' : 'ResponseBody';
              onChangeOpts((prev) => {
                const prevProbe = normalizeJavaProbeState(prev.probe);
                return {
                  ...prev,
                  probe: {
                    enabled: true,
                    method: nextMethod,
                    resp_header_name:
                      nextMethod === 'ResponseHeader' ? prevProbe.resp_header_name : '',
                  },
                };
              });
            }}
          >
            <NativeSelectOption value="ResponseBody">
              {t('modal.javagen_probe_method_response_body')}
            </NativeSelectOption>
            <NativeSelectOption value="ResponseHeader">
              {t('modal.javagen_probe_method_response_header')}
            </NativeSelectOption>
          </NativeSelect>
        </Field>

        {probeMethod === 'ResponseHeader' && (
          <Field>
            <FieldLabel htmlFor="javagen-probe-resp-header-name-input">
              {t('modal.javagen_probe_resp_header_name')}
            </FieldLabel>
            <Input
              id="javagen-probe-resp-header-name-input"
              size="sm"
              data-testid="javagen-probe-resp-header-name"
              className="font-mono text-xs"
              value={probe.resp_header_name || ''}
              aria-invalid={headerInvalid || undefined}
              onChange={(e) =>
                onChangeOpts((prev) => ({
                  ...prev,
                  probe: {
                    enabled: true,
                    method: 'ResponseHeader',
                    resp_header_name: e.target.value,
                  },
                }))
              }
              placeholder={t('modal.javagen_probe_resp_header_name_placeholder')}
            />
            {headerInvalid && (
              <FieldError
                data-testid="javagen-probe-resp-header-name-error"
                errors={[{ message: t('modal.javagen_probe_resp_header_name_invalid') }]}
              />
            )}
          </Field>
        )}

        {unsupportedActive && (
          <div className="sm:col-span-2">
            <FieldError
              data-testid="javagen-probe-unsupported-error"
              errors={[{ message: t('modal.javagen_probe_unsupported') }]}
            />
          </div>
        )}
      </div>
    </CheckboxRow>
  );
};

const JavaGenBuildOptionsSection: React.FC<{
  javaOpts: JavaGenOptions;
  onChangeOpts: React.Dispatch<React.SetStateAction<JavaGenOptions>>;
}> = ({ javaOpts, onChangeOpts }) => {
  const { t } = useI18n();
  const hasCustomClassNames = Boolean(javaOpts.class_name || javaOpts.injector_helper_class_name);
  const [autoClassName, setAutoClassName] = useState(() => !hasCustomClassNames);
  const [draftClassNames, setDraftClassNames] = useState<{
    class_name?: string;
    injector_helper_class_name?: string;
  }>({});
  const customizedCount = countCustomizedBuildOptions(javaOpts, autoClassName);
  const [open, setOpen] = useState(() => customizedCount > 0);

  useEffect(() => {
    if (hasCustomClassNames) {
      setAutoClassName(false);
    }
  }, [hasCustomClassNames]);

  useEffect(() => {
    if (customizedCount > 0) {
      setOpen(true);
    }
  }, [customizedCount]);

  return (
    <div className="overflow-hidden rounded-xl border border-border/80 bg-muted/15">
      <button
        type="button"
        data-testid="javagen-build-options-toggle"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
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
          data-testid="javagen-build-options-badge"
        >
          {customizedCount > 0
            ? t('modal.javagen_build_options_custom', { count: customizedCount })
            : t('modal.javagen_build_options_default')}
        </span>
      </button>

      {open && (
        <div
          className="flex flex-col gap-3 border-t border-border/70 px-4 py-3"
          data-testid="javagen-build-options-content"
        >
          <CheckboxRow
            id="javagen-auto-class-name"
            testId="javagen-auto-class-name-switch"
            icon={ShuffleIcon}
            label={t('modal.javagen_auto_class_name')}
            checked={autoClassName}
            expanded={!autoClassName}
            onCheckedChange={(checked) => {
              setAutoClassName(checked);
              if (checked) {
                setDraftClassNames({
                  class_name: javaOpts.class_name,
                  injector_helper_class_name: javaOpts.injector_helper_class_name,
                });
                onChangeOpts((prev) => ({
                  ...prev,
                  class_name: undefined,
                  injector_helper_class_name: undefined,
                }));
              } else if (draftClassNames.class_name || draftClassNames.injector_helper_class_name) {
                onChangeOpts((prev) => ({
                  ...prev,
                  class_name: draftClassNames.class_name || prev.class_name,
                  injector_helper_class_name:
                    draftClassNames.injector_helper_class_name || prev.injector_helper_class_name,
                }));
              }
            }}
          >
            <div className="grid grid-cols-1 gap-3 pl-6 sm:grid-cols-2">
              <Field>
                <FieldLabel htmlFor="javagen-class-name-input">
                  {t('modal.javagen_class_name')}
                </FieldLabel>
                <Input
                  id="javagen-class-name-input"
                  size="sm"
                  data-testid="javagen-class-name"
                  className="font-mono text-xs"
                  value={javaOpts.class_name || ''}
                  onChange={(e) =>
                    onChangeOpts((prev) => ({
                      ...prev,
                      class_name: e.target.value || undefined,
                    }))
                  }
                  placeholder="com.example.NoOneAdapter"
                />
              </Field>

              <Field>
                <FieldLabel htmlFor="javagen-injector-helper-input">
                  {t('modal.javagen_injector_helper_class')}
                </FieldLabel>
                <Input
                  id="javagen-injector-helper-input"
                  size="sm"
                  data-testid="javagen-injector-helper-class"
                  className="font-mono text-xs"
                  value={javaOpts.injector_helper_class_name || ''}
                  onChange={(e) =>
                    onChangeOpts((prev) => ({
                      ...prev,
                      injector_helper_class_name: e.target.value || undefined,
                    }))
                  }
                  placeholder="com.example.NoOneHelper"
                />
              </Field>
            </div>
          </CheckboxRow>

          <JavaGenProbeSection javaOpts={javaOpts} onChangeOpts={onChangeOpts} />

          <CheckboxRow
            id="javagen-obfuscation"
            testId="javagen-obfuscation-switch"
            icon={GhostIcon}
            label={t('modal.javagen_obfuscation')}
            checked={Boolean(javaOpts.obfuscation?.enabled)}
            expanded={Boolean(javaOpts.obfuscation?.enabled)}
            onCheckedChange={(checked) =>
              onChangeOpts((prev) => ({ ...prev, obfuscation: { enabled: checked } }))
            }
          >
            <div className="pl-6">
              <Field>
                <FieldLabel id="javagen-obfuscation-scope-label">
                  {t('modal.javagen_obfuscation_scope')}
                </FieldLabel>
                <RadioGroup
                  aria-labelledby="javagen-obfuscation-scope-label"
                  data-testid="javagen-obfuscation-scope"
                  value={javaOpts.obfuscation_scope || 'ALL'}
                  onValueChange={(next) =>
                    onChangeOpts((prev) => ({
                      ...prev,
                      obfuscation_scope: next,
                    }))
                  }
                >
                  <RadioOption
                    value="ALL"
                    testId="javagen-obf-scope-ALL"
                    label={t('modal.obf_scope_all')}
                    description={t('modal.obf_scope_all_desc')}
                  />
                  <RadioOption
                    value="MEMSHELL_INJECTOR"
                    testId="javagen-obf-scope-MEMSHELL_INJECTOR"
                    label={t('modal.obf_scope_memshell_injector')}
                    description={t('modal.obf_scope_memshell_injector_desc')}
                  />
                  <RadioOption
                    value="INJECTOR"
                    testId="javagen-obf-scope-INJECTOR"
                    label={t('modal.obf_scope_injector')}
                    description={t('modal.obf_scope_injector_desc')}
                  />
                  <RadioOption
                    value="MEMSHELL"
                    testId="javagen-obf-scope-MEMSHELL"
                    label={t('modal.obf_scope_memshell')}
                    description={t('modal.obf_scope_memshell_desc')}
                  />
                </RadioGroup>
              </Field>
            </div>
          </CheckboxRow>

          <Separator />

          <TooltipGroup side="top" sideOffset={4} className="flex flex-col gap-3">
            <CheckboxOption
              id="javagen-debug"
              checked={Boolean(javaOpts.debug)}
              label={t('modal.javagen_debug')}
              tooltip={t('modal.javagen_debug_tip')}
              onCheckedChange={(checked) => onChangeOpts((prev) => ({ ...prev, debug: checked }))}
            />
            <CheckboxOption
              id="javagen-bypass-module"
              checked={Boolean(javaOpts.by_pass_java_module)}
              label={t('modal.javagen_bypass_module')}
              tooltip={t('modal.javagen_bypass_module_tip')}
              onCheckedChange={(checked) =>
                onChangeOpts((prev) => ({ ...prev, by_pass_java_module: checked }))
              }
            />
            <CheckboxOption
              id="javagen-lambda-suffix"
              checked={Boolean(javaOpts.lambda_suffix)}
              label={t('modal.javagen_lambda_suffix')}
              tooltip={t('modal.javagen_lambda_suffix_tip')}
              onCheckedChange={(checked) =>
                onChangeOpts((prev) => ({ ...prev, lambda_suffix: checked }))
              }
            />
            <CheckboxOption
              id="javagen-shrink"
              checked={javaOpts.shrink !== false}
              label={t('modal.javagen_shrink')}
              tooltip={t('modal.javagen_shrink_tip')}
              onCheckedChange={(checked) => onChangeOpts((prev) => ({ ...prev, shrink: checked }))}
            />
            <CheckboxOption
              id="javagen-static-initialize"
              checked={javaOpts.static_initialize !== false}
              label={t('modal.javagen_static_initialize')}
              tooltip={t('modal.javagen_static_initialize_tip')}
              onCheckedChange={(checked) =>
                onChangeOpts((prev) => ({ ...prev, static_initialize: checked }))
              }
            />
          </TooltipGroup>
        </div>
      )}
    </div>
  );
};

const JavaGenSuo5GateSection: React.FC<{
  javaOpts: JavaGenOptions;
  onChangeOpts: React.Dispatch<React.SetStateAction<JavaGenOptions>>;
}> = ({ javaOpts, onChangeOpts }) => {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const headerName = javaOpts.suo5_header_name?.trim() || 'User-Agent';
  const headerValue = javaOpts.suo5_header_value?.trim();
  const gateSummary = `${headerName} · ${headerValue || t('modal.javagen_suo5_gate_random')}`;

  return (
    <div
      className="overflow-hidden rounded-xl border border-border/80 bg-muted/15"
      data-testid="javagen-suo5-gate-section"
    >
      <button
        type="button"
        data-testid="javagen-suo5-gate-toggle"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
        className="flex w-full cursor-pointer items-center justify-between gap-2 px-3 py-2 text-left text-xs font-medium text-foreground transition-colors hover:bg-muted/40"
      >
        <span className="flex min-w-0 items-center gap-2">
          <HugeiconsIcon
            icon={open ? ArrowDown01Icon : ArrowRight01Icon}
            strokeWidth={2}
            className="size-4 shrink-0 text-muted-foreground"
          />
          <span>{t('modal.javagen_suo5_gate_title')}</span>
        </span>
        <span
          className="max-w-56 shrink-0 truncate font-mono text-3xs font-normal text-muted-foreground"
          data-testid="javagen-suo5-gate-badge"
        >
          {gateSummary}
        </span>
      </button>

      {open && (
        <div
          className="flex flex-col gap-3 border-t border-border/70 p-4"
          data-testid="javagen-suo5-gate-fields"
        >
          <FieldDescription id="javagen-suo5-gate-desc">
            {t('modal.javagen_suo5_gate_desc')}
          </FieldDescription>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Field>
              <FieldLabel htmlFor="javagen-suo5-header-name-input">
                {t('modal.javagen_suo5_header_name')}
              </FieldLabel>
              <Input
                id="javagen-suo5-header-name-input"
                size="sm"
                data-testid="javagen-suo5-header-name"
                className="font-mono text-xs"
                value={javaOpts.suo5_header_name || ''}
                onChange={(e) =>
                  onChangeOpts((prev) => ({
                    ...prev,
                    suo5_header_name: e.target.value || undefined,
                  }))
                }
                placeholder="User-Agent"
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="javagen-suo5-header-value-input">
                {t('modal.javagen_suo5_header_value')}
              </FieldLabel>
              <div className="flex items-center gap-1">
                <Input
                  id="javagen-suo5-header-value-input"
                  size="sm"
                  data-testid="javagen-suo5-header-value"
                  className="min-w-0 flex-1 font-mono text-xs"
                  value={javaOpts.suo5_header_value || ''}
                  onChange={(e) =>
                    onChangeOpts((prev) => ({
                      ...prev,
                      suo5_header_value: e.target.value || undefined,
                    }))
                  }
                  placeholder={t('modal.javagen_suo5_header_value_placeholder')}
                />
                <TooltipLabel content={t('modal.javagen_regen_suo5_value')} side="top">
                  <Button
                    type="button"
                    size="icon-sm"
                    variant="outline"
                    className="shrink-0"
                    data-testid="javagen-regen-suo5-value-btn"
                    aria-label={t('modal.javagen_regen_suo5_value')}
                    onClick={() =>
                      onChangeOpts((prev) => ({
                        ...prev,
                        suo5_header_value: randomGateToken(8),
                      }))
                    }
                  >
                    <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} className="size-4" />
                  </Button>
                </TooltipLabel>
              </div>
            </Field>
          </div>
        </div>
      )}
    </div>
  );
};

export const JavaGenAdvancedForm: React.FC<Props> = ({
  javaGenAvailable,
  javaGenStatusLoading = false,
  javaGenPackers,
  javaGenServers,
  javaGenMode,
  javaOpts,
  isDirty,
  hasGenerated,
  scriptLoading,
  generateDisabled = false,
  hideModeHeader = false,
  hideGenerateAction = false,
  allowSuo5 = false,
  activeProfileMatchCount = 0,
  activeProfileMatchRules,
  afterTrafficGate,
  onChangeMode,
  onChangeOpts,
  onGenerate,
}) => {
  const { t } = useI18n();
  const shellTool: 'noone' | 'suo5' =
    allowSuo5 && javaOpts.shell_tool === 'suo5' ? 'suo5' : 'noone';
  const isSuo5 = shellTool === 'suo5';

  const hasUrlPattern = supportsUrlPattern(javaOpts.component);
  const isStandalone = isStandaloneComponent(javaOpts.component);
  const isNativeDubbo = isNativeDubboComponent(javaOpts.component);
  const needsJava8 = requiresJava8Runtime(javaOpts.container, javaOpts.component);
  const isWebFlux =
    javaOpts.container === 'spring_webflux' || javaOpts.component === 'xxljob_netty_handler';
  const probeInvalid =
    javaProbeValidationErrorKey({
      probe: normalizeJavaProbeState(javaOpts.probe),
      container: javaOpts.container,
      component: javaOpts.component,
    }) !== null;

  const packerCategories = useMemo<JavaPackerCategory[]>(() => {
    const agentComponent = isAgentComponent(javaOpts.component);
    const filtered = javaGenPackers.filter(({ name }) =>
      agentComponent
        ? isAgentPacker(name)
        : !isAgentPacker(name) && !name.toLowerCase().startsWith('xxl')
    );
    if (agentComponent || javaGenPackers.length === 0) return filtered;
    if (filtered.some(({ name }) => name === 'class')) return filtered;
    return [...filtered, { name: 'class', children: [] }];
  }, [javaGenPackers, javaOpts.component]);

  const componentsByContainer = useMemo(() => {
    if (javaGenServers.length === 0) return JAVA_COMPONENTS_BY_CONTAINER;
    return Object.fromEntries(
      javaGenServers.map((server) => [
        serverContainerId(server.name),
        componentsForServer(server, shellTool),
      ])
    ) as Record<string, { id: JavaComponent; labelKey: string }[]>;
  }, [javaGenServers, shellTool]);

  const serverOptions = useMemo(() => {
    if (javaGenServers.length === 0) return JAVA_CONTAINER_OPTIONS;
    return javaGenServers
      .filter((server) => componentsForServer(server, shellTool).length > 0)
      .map((server) => {
        const value = serverContainerId(server.name);
        return { value, label: JAVA_CONTAINER_LABELS[value] || server.name };
      });
  }, [javaGenServers, shellTool]);

  const availableComponents = useMemo(
    () => componentsByContainer[javaOpts.container] || [],
    [componentsByContainer, javaOpts.container]
  );

  useEffect(() => {
    if (!javaGenAvailable || javaGenMode !== 'advanced') return;
    const availableEntries = Object.entries(componentsByContainer).filter(
      ([, comps]) => comps.length > 0
    );
    if (availableEntries.length === 0) return;
    if (availableComponents.length === 0) {
      const [nextContainer, nextComps] = availableEntries[0];
      onChangeOpts((prev) =>
        selectJavaContainerComponent(prev, nextContainer as JavaContainer, nextComps[0].id)
      );
      return;
    }
    if (!availableComponents.some((c) => c.id === javaOpts.component)) {
      onChangeOpts((prev) => applyJavaComponentSelection(prev, availableComponents[0].id));
    }
  }, [
    availableComponents,
    componentsByContainer,
    javaGenAvailable,
    javaGenMode,
    javaOpts.component,
    onChangeOpts,
  ]);

  useEffect(() => {
    if (!needsJava8 || javaOpts.target_jdk >= 8) return;
    onChangeOpts((prev) =>
      requiresJava8Runtime(prev.container, prev.component) && prev.target_jdk < 8
        ? { ...prev, target_jdk: 8 }
        : prev
    );
  }, [needsJava8, javaOpts.target_jdk, onChangeOpts]);

  const urlPatternHint = isWebFlux
    ? t('modal.javagen_url_pattern_webflux')
    : t('modal.javagen_url_pattern_global');

  const formBody = javaGenAvailable && javaGenMode === 'advanced' && (
    <div className="flex flex-col gap-3" data-testid="javagen-advanced-form">
      {allowSuo5 && (
        <Field>
          <FieldLabel id="javagen-shell-tool-label">{t('modal.javagen_shell_tool')}</FieldLabel>
          <RadioGroup
            aria-labelledby="javagen-shell-tool-label"
            data-testid="javagen-shell-tool"
            value={shellTool}
            onValueChange={(val) =>
              onChangeOpts((prev) => ({
                ...prev,
                shell_tool: val === 'suo5' ? 'suo5' : 'noone',
              }))
            }
            className="grid grid-cols-1 gap-2 sm:grid-cols-2"
          >
            <RadioOption
              value="noone"
              variant="compact-card"
              testId="javagen-shell-tool-noone"
              className={
                !isSuo5
                  ? 'transition-none border-primary bg-primary/10 ring-1 ring-primary/30'
                  : 'transition-none border-border bg-card ring-0'
              }
              label={t('modal.javagen_shell_tool_noone')}
              badge={
                <span
                  className={
                    !isSuo5
                      ? 'shrink-0 rounded-sm bg-primary/10 px-1 py-0 font-mono text-3xs font-medium text-primary'
                      : 'shrink-0 rounded-sm bg-muted px-1 py-0 font-mono text-3xs font-medium text-muted-foreground'
                  }
                >
                  NNEP/5.0
                </span>
              }
              description={t('modal.javagen_shell_tool_noone_desc')}
            />
            <RadioOption
              value="suo5"
              variant="compact-card"
              testId="javagen-shell-tool-suo5"
              className={
                isSuo5
                  ? 'transition-none border-primary bg-primary/10 ring-1 ring-primary/30'
                  : 'transition-none border-border bg-card ring-0'
              }
              label={t('modal.javagen_shell_tool_suo5')}
              badge={
                <span
                  className={
                    isSuo5
                      ? 'shrink-0 rounded-sm bg-primary/10 px-1 py-0 font-mono text-3xs font-medium text-primary'
                      : 'shrink-0 rounded-sm bg-muted px-1 py-0 font-mono text-3xs font-medium text-muted-foreground'
                  }
                >
                  {t('modal.javagen_shell_tool_suo5_badge')}
                </span>
              }
              description={t('modal.javagen_shell_tool_suo5_desc')}
            />
          </RadioGroup>
        </Field>
      )}
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <Field>
          <FieldLabel htmlFor="javagen-container-select">
            <span>
              {t('modal.javagen_container')}
              <RequiredMark />
            </span>
          </FieldLabel>
          <NativeSelect
            id="javagen-container-select"
            size="sm"
            data-testid="javagen-container"
            className="w-full"
            value={javaOpts.container}
            aria-required="true"
            onChange={(e) => {
              const nextContainer = e.target.value as JavaContainer;
              const comps = componentsByContainer[nextContainer] || [];
              const nextComp = comps[0].id;
              onChangeOpts((prev) => selectJavaContainerComponent(prev, nextContainer, nextComp));
            }}
          >
            {serverOptions.map(({ value, label }) => (
              <NativeSelectOption key={value} value={value}>
                {value === 'spring_webflux' ? t('modal.javagen_container_webflux') : label}
              </NativeSelectOption>
            ))}
          </NativeSelect>
        </Field>

        <Field>
          <FieldLabel htmlFor="javagen-server-version-input">
            {t('modal.javagen_server_version')}
          </FieldLabel>
          <Input
            id="javagen-server-version-input"
            size="sm"
            data-testid="javagen-server-version"
            className="font-mono text-xs"
            value={javaOpts.server_version || ''}
            onChange={(e) =>
              onChangeOpts((prev) => ({
                ...prev,
                server_version: e.target.value || undefined,
              }))
            }
            placeholder={t('modal.javagen_server_version_placeholder')}
          />
        </Field>

        <Field>
          <FieldLabel htmlFor="javagen-component-select">
            <span>
              {t('modal.javagen_component')}
              <RequiredMark />
            </span>
          </FieldLabel>
          <NativeSelect
            id="javagen-component-select"
            size="sm"
            data-testid="javagen-component"
            className="w-full"
            value={javaOpts.component}
            aria-required="true"
            onChange={(e) => {
              const nextComp = e.target.value as JavaComponent;
              onChangeOpts((prev) => applyJavaComponentSelection(prev, nextComp));
            }}
          >
            {availableComponents.map((c) => (
              <NativeSelectOption key={c.id} value={c.id}>
                {t(c.labelKey as Parameters<typeof t>[0])}
              </NativeSelectOption>
            ))}
          </NativeSelect>
        </Field>

        <Field>
          <FieldLabel htmlFor="javagen-target-jdk-select">
            {t('modal.javagen_target_jdk')}
          </FieldLabel>
          <NativeSelect
            id="javagen-target-jdk-select"
            size="sm"
            data-testid="javagen-target-jdk"
            className="w-full"
            value={String(javaOpts.target_jdk)}
            onChange={(e) =>
              onChangeOpts((prev) => ({ ...prev, target_jdk: Number(e.target.value) }))
            }
          >
            <NativeSelectOption value="6" disabled={needsJava8}>
              {t('modal.javagen_jdk_6')}
            </NativeSelectOption>
            <NativeSelectOption value="8">{t('modal.javagen_jdk_8')}</NativeSelectOption>
            <NativeSelectOption value="11">{t('modal.javagen_jdk_11')}</NativeSelectOption>
            <NativeSelectOption value="17">{t('modal.javagen_jdk_17')}</NativeSelectOption>
            <NativeSelectOption value="21">{t('modal.javagen_jdk_21')}</NativeSelectOption>
            <NativeSelectOption value="25">{t('modal.javagen_jdk_25')}</NativeSelectOption>
          </NativeSelect>
        </Field>

        {hasUrlPattern ? (
          <Field className="sm:col-span-2">
            <FieldLabel htmlFor="javagen-url-pattern-input">
              {t('modal.javagen_url_pattern')}
            </FieldLabel>
            <Input
              id="javagen-url-pattern-input"
              size="sm"
              data-testid="javagen-url-pattern"
              className="font-mono text-xs"
              value={javaOpts.url_pattern || ''}
              onChange={(e) => onChangeOpts((prev) => ({ ...prev, url_pattern: e.target.value }))}
              placeholder={
                componentUrlPattern(javaOpts.component) || (isStandalone ? '/noone' : '/*')
              }
            />
          </Field>
        ) : (
          <Field className="sm:col-span-2">
            <FieldTitle className="text-muted-foreground">
              {t('modal.javagen_url_pattern')}
            </FieldTitle>
            <div className="flex h-7 items-center rounded-md border border-dashed border-border/70 bg-muted/20 px-3 text-2xs text-muted-foreground">
              <TruncatedTooltip content={urlPatternHint} className="min-w-0 flex-1">
                {urlPatternHint}
              </TruncatedTooltip>
            </div>
          </Field>
        )}
      </div>

      {isNativeDubbo && (
        <FieldDescription data-testid="javagen-dubbo-protocol-hint">
          {t('modal.javagen_protocol_dubbo_native')}
        </FieldDescription>
      )}
      {javaOpts.component === 'triple_service' && (
        <FieldDescription data-testid="javagen-triple-protocol-hint">
          {t('modal.javagen_protocol_dubbo_triple')}
        </FieldDescription>
      )}

      <Separator />

      <div className="flex flex-col gap-2">
        {isSuo5 ? (
          <JavaGenSuo5GateSection javaOpts={javaOpts} onChangeOpts={onChangeOpts} />
        ) : (
          <JavaGenTrafficGateSection
            javaOpts={javaOpts}
            isStandalone={isStandalone}
            activeProfileMatchCount={activeProfileMatchCount}
            activeProfileMatchRules={activeProfileMatchRules}
            onChangeOpts={onChangeOpts}
          />
        )}

        {afterTrafficGate}

        <JavaGenBuildOptionsSection javaOpts={javaOpts} onChangeOpts={onChangeOpts} />
      </div>

      <Separator />

      <div className="flex flex-col gap-3" data-testid="javagen-packaging-section">
        <div className="flex items-center gap-2 text-xs font-semibold text-foreground">
          <HugeiconsIcon
            icon={PackageIcon}
            strokeWidth={2}
            className="size-4 shrink-0 text-muted-foreground"
          />
          <span>{t('modal.javagen_section_packaging')}</span>
        </div>
        <PackerSelector
          categories={packerCategories}
          value={javaOpts.packer}
          onChange={(packer) => onChangeOpts((prev) => ({ ...prev, packer }))}
        />
      </div>

      {!hideGenerateAction && (
        <div className="flex flex-col gap-2">
          {isDirty && hasGenerated && (
            <span className="text-2xs text-status-warn" data-testid="javagen-dirty-hint">
              {t('modal.javagen_dirty_hint')}
            </span>
          )}
          <div className="flex flex-wrap items-center justify-end gap-2">
            <Button
              type="button"
              size="sm"
              variant={isDirty ? 'default' : 'outline'}
              data-testid="javagen-generate-btn"
              data-dirty={isDirty ? 'true' : 'false'}
              disabled={scriptLoading || generateDisabled || probeInvalid}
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
                <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
              ) : (
                <HugeiconsIcon icon={TestTube01Icon} strokeWidth={2} data-icon="inline-start" />
              )}
              {!hasGenerated
                ? t('modal.javagen_generate')
                : isDirty
                  ? t('modal.javagen_regenerate')
                  : t('modal.javagen_generated')}
            </Button>
          </div>
        </div>
      )}
    </div>
  );

  const showJavaGenUnavailable = !javaGenStatusLoading && !javaGenAvailable;

  if (hideModeHeader) {
    return (
      <>
        {showJavaGenUnavailable && (
          <p className="text-xs text-muted-foreground" data-testid="javagen-unavailable-hint">
            {t('modal.javagen_unavailable')}
          </p>
        )}
        {formBody}
      </>
    );
  }

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span id="javagen-mode-label" className="text-xs font-semibold text-foreground">
          {t('modal.javagen_mode')}
        </span>
        <SegmentedControl
          size="sm"
          aria-labelledby="javagen-mode-label"
          value={javaGenMode}
          onValueChange={(next) => onChangeMode(next === 'advanced' ? 'advanced' : 'builtin')}
        >
          <SegmentedControlItem value="builtin" data-testid="javagen-mode-builtin">
            {t('modal.javagen_builtin')}
          </SegmentedControlItem>
          <DisabledTooltipWrapper
            reason={showJavaGenUnavailable ? t('modal.javagen_unavailable') : undefined}
          >
            <SegmentedControlItem
              value="advanced"
              data-testid="javagen-mode-advanced"
              disabled={javaGenStatusLoading || !javaGenAvailable}
            >
              {t('modal.javagen_advanced')}
            </SegmentedControlItem>
          </DisabledTooltipWrapper>
        </SegmentedControl>
      </div>

      {showJavaGenUnavailable && (
        <span className="text-2xs text-muted-foreground" data-testid="javagen-unavailable-hint">
          {t('modal.javagen_unavailable')}
        </span>
      )}

      {formBody}
    </div>
  );
};
