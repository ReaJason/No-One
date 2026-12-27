import React, { useEffect, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  AlertCircleIcon,
  Copy01Icon,
  Key01Icon,
  McpServerIcon,
  PencilEdit01Icon,
  Plug01Icon,
  PlusSignIcon,
  RefreshIcon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, classifyError, formatErrorHint, type AppError } from '@/api';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import { EmptyState } from '@/components/empty/EmptyState';
import { FailedState } from '@/components/empty/FailedState';
import type { SysInfoSnapshotData } from '@/components/diagnostics/formatters';
import { useDelayedAction } from '@/hooks/useDelayedLoading';
import { copyText } from '@/lib/clipboard';
import { type I18nKey, type TranslateFn, useI18n } from '@/lib/i18n';
import { formatLocalDateTime, formatRelativeTime, utcIsoToLocalDatetimeInput } from '@/lib/time';
import { Alert, AlertDescription } from '@/components/ui/alert';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog';
import { pushToast } from '@/components/ui/toast';
import { TooltipGroup, TooltipLabel } from '@/components/ui/tooltip';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import {
  Field,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { TruncatedTooltip } from '@/components/ui/tooltip';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import type {
  IssuedMCPKey,
  MCPKeyConfig,
  MCPSitePermission,
  MCPStatus,
  MCPToolInfo,
  Site,
} from '@/types';

interface Props {
  sites: Site[];
  initialStatus?: MCPStatus;
  onRefreshSites?: () => Promise<void>;
  onCreateSite?: () => void;
}

type MCPBusyAction =
  | 'none'
  | 'toggle-server'
  | 'rotate-key'
  | 'toggle-key'
  | 'save-perm'
  | 'revoke-perm';

function resolveListenAddr(st?: MCPStatus): string {
  if (st?.running && st.address) return st.address;
  if (st?.configured_addr) return st.configured_addr;
  if (st?.address) return st.address;
  return '127.0.0.1:18765';
}

const HIGH_RISK_SCOPES = new Set([
  'file:write',
  'cmd:exec',
  'http:send',
  'container:manage',
  'codeexec:manage',
  'native:execute',
  'inspector:manage',
  'plugin:manage',
  'priv:manage',
  'db:write',
]);

const PLUGIN_SCOPES: Array<{
  id: string;
  label: string;
  descKey: I18nKey;
  highRisk: boolean;
}> = [
  {
    id: 'diag:read',
    label: 'diag:read',
    descKey: 'mcp.scope_diag_read_desc',
    highRisk: false,
  },
  {
    id: 'port:scan',
    label: 'port:scan',
    descKey: 'mcp.scope_port_scan_desc',
    highRisk: false,
  },
  {
    id: 'proc:read',
    label: 'proc:read',
    descKey: 'mcp.scope_proc_read_desc',
    highRisk: false,
  },
  {
    id: 'http:send',
    label: 'http:send',
    descKey: 'mcp.scope_http_send_desc',
    highRisk: true,
  },
  {
    id: 'container:read',
    label: 'container:read',
    descKey: 'mcp.scope_container_read_desc',
    highRisk: false,
  },
  {
    id: 'container:manage',
    label: 'container:manage',
    descKey: 'mcp.scope_container_manage_desc',
    highRisk: true,
  },
  {
    id: 'codeexec:read',
    label: 'codeexec:read',
    descKey: 'mcp.scope_codeexec_read_desc',
    highRisk: false,
  },
  {
    id: 'codeexec:manage',
    label: 'codeexec:manage',
    descKey: 'mcp.scope_codeexec_manage_desc',
    highRisk: true,
  },
  {
    id: 'native:execute',
    label: 'native:execute',
    descKey: 'mcp.scope_native_execute_desc',
    highRisk: true,
  },
  {
    id: 'inspector:read',
    label: 'inspector:read',
    descKey: 'mcp.scope_inspector_read_desc',
    highRisk: false,
  },
  {
    id: 'inspector:manage',
    label: 'inspector:manage',
    descKey: 'mcp.scope_inspector_manage_desc',
    highRisk: true,
  },
  {
    id: 'file:read',
    label: 'file:read',
    descKey: 'mcp.scope_file_read_desc',
    highRisk: false,
  },
  {
    id: 'file:write',
    label: 'file:write',
    descKey: 'mcp.scope_file_write_desc',
    highRisk: true,
  },
  {
    id: 'cmd:exec',
    label: 'cmd:exec',
    descKey: 'mcp.scope_cmd_exec_desc',
    highRisk: true,
  },
  {
    id: 'plugin:manage',
    label: 'plugin:manage',
    descKey: 'mcp.scope_plugin_manage_desc',
    highRisk: true,
  },
  {
    id: 'priv:read',
    label: 'priv:read',
    descKey: 'mcp.scope_priv_read_desc',
    highRisk: false,
  },
  {
    id: 'priv:manage',
    label: 'priv:manage',
    descKey: 'mcp.scope_priv_manage_desc',
    highRisk: true,
  },
  {
    id: 'db:read',
    label: 'db:read',
    descKey: 'mcp.scope_db_read_desc',
    highRisk: false,
  },
  {
    id: 'db:write',
    label: 'db:write',
    descKey: 'mcp.scope_db_write_desc',
    highRisk: true,
  },
];

type ClientTemplateFormat = 'claude-code' | 'cursor' | 'codex' | 'json';

function buildClientConfig(format: ClientTemplateFormat, url: string, token: string): string {
  switch (format) {
    case 'claude-code':
      return `claude mcp add --transport http noone ${url} \\\n  --header "Authorization: Bearer ${token}"`;
    case 'codex':
      return `[mcp_servers.noone]\nurl = "${url}"\nhttp_headers = { Authorization = "Bearer ${token}" }`;
    case 'cursor':
      return JSON.stringify(
        {
          mcpServers: {
            noone: {
              url,
              headers: {
                Authorization: `Bearer ${token}`,
              },
            },
          },
        },
        null,
        2
      );
    case 'json':
    default:
      return JSON.stringify(
        {
          mcpServers: {
            noone: {
              type: 'streamable-http',
              url,
              headers: {
                Authorization: `Bearer ${token}`,
              },
            },
          },
        },
        null,
        2
      );
  }
}

const FALLBACK_MCP_TOOLS: MCPToolInfo[] = [
  {
    name: 'list_sites',
    description: 'List active sites and plugin scopes',
    category: 'site_onboarding',
  },
  {
    name: 'get_site',
    description: 'Inspect single site metadata & permissions',
    category: 'site_onboarding',
  },
  {
    name: 'create_site',
    description: 'Create a site with a workspace-managed PSK',
    category: 'site_onboarding',
  },
  {
    name: 'update_site',
    description: 'Update endpoint URL, proxy, or TLS settings',
    category: 'site_onboarding',
  },
  {
    name: 'download_script',
    description: 'Save inline-PSK connector script locally',
    category: 'site_onboarding',
  },
  {
    name: 'confirm_deployment',
    description: 'Confirm deployed traffic profile contract hash for a site',
    category: 'site_onboarding',
  },
  {
    name: 'export_site_share_links',
    description: 'Export one or more active sites as noone://site/v1/... share links',
    category: 'site_onboarding',
  },
  {
    name: 'import_site_share_links',
    description: 'Parse and import noone://site/v1/... share links into the workspace',
    category: 'site_onboarding',
  },
  {
    name: 'list_traffic_profiles',
    description: 'List built-in and custom HTTP traffic profiles',
    category: 'traffic_profile',
  },
  {
    name: 'preview_traffic_profile',
    description: 'Preview encoded HTTP wire exchange and contract hash',
    category: 'traffic_profile',
  },
  {
    name: 'connect_site',
    description: 'Ping and auto-collect initial diagnostics',
    category: 'diagnostics',
  },
  {
    name: 'check_connection',
    description: 'Lightweight authenticated NNEP health ping',
    category: 'diagnostics',
  },
  {
    name: 'upgrade_site_transport',
    description: 'Stage and upgrade site to persistent stream',
    category: 'diagnostics',
  },
  {
    name: 'downgrade_site_transport',
    description: 'Downgrade site back to Unary HTTP',
    category: 'diagnostics',
  },
  {
    name: 'list_snapshots',
    description: 'List stored diagnostic snapshot history',
    category: 'diagnostics',
  },
  {
    name: 'get_snapshot',
    description: 'Fetch compact AI summary or full snapshot JSON',
    category: 'diagnostics',
  },
  {
    name: 'collect_snapshot',
    description: 'Run live diag.sys_info probe on target',
    category: 'diag_sys_info',
    required_scope: 'diag:read',
  },
  {
    name: 'scan_risk_ports',
    description:
      'Scan target TCP ports or CIDR ranges with optional banner capture, fingerprinting, UDP probes, and exportable history',
    category: 'port_scan',
    required_scope: 'port:scan',
  },
  {
    name: 'dns_bulk',
    description: 'Resolve multiple DNS names from the managed site',
    category: 'recon',
    required_scope: 'port:scan',
  },
  {
    name: 'dns_query',
    description: 'Query a specific DNS record type from the managed site',
    category: 'recon',
    required_scope: 'port:scan',
  },
  {
    name: 'tcp_probe',
    description:
      'Connect to a TCP endpoint and optionally exchange a payload from the managed site',
    category: 'recon',
    required_scope: 'port:scan',
  },
  {
    name: 'icmp_probe',
    description: 'Send an ICMP echo request from the managed site',
    category: 'recon',
    required_scope: 'port:scan',
  },
  {
    name: 'udp_probe',
    description: 'Send a UDP datagram probe from the managed site',
    category: 'recon',
    required_scope: 'port:scan',
  },
  {
    name: 'smb_probe',
    description: 'Perform an SMB dialect negotiation probe from the managed site',
    category: 'recon',
    required_scope: 'port:scan',
  },
  {
    name: 'netbios_probe',
    description: 'Send a NetBIOS node status probe from the managed site',
    category: 'recon',
    required_scope: 'port:scan',
  },
  {
    name: 'oxid_probe',
    description: 'Request a DCOM OXID resolver response from the managed site',
    category: 'recon',
    required_scope: 'port:scan',
  },
  {
    name: 'ms17_probe',
    description: 'Inspect SMB named pipe state for MS17-010 exposure from the managed site',
    category: 'recon',
    required_scope: 'port:scan',
  },
  {
    name: 'inspect_process_ports',
    description: 'Collect processes and active ports by PID',
    category: 'proc_net',
    required_scope: 'proc:read',
  },
  {
    name: 'send_http_request',
    description: 'Send and replay HTTP/HTTPS requests from the site',
    category: 'http_repeater',
    required_scope: 'http:send',
  },
  {
    name: 'start_http_download',
    description:
      'Start an asynchronous HTTP/HTTPS download on the target with allowed_roots enforcement',
    category: 'http_download',
    required_scope: 'file:write',
  },
  {
    name: 'probe_http_download',
    description: 'Probe an HTTP/HTTPS URL from the target with HEAD and GET Range fallback',
    category: 'http_download',
    required_scope: 'plugin:manage',
  },
  {
    name: 'manage_http_download',
    description: 'List, inspect, cancel, or retry target-side HTTP download tasks',
    category: 'http_download',
    required_scope: 'file:read',
  },
  {
    name: 'list_java_components',
    description: 'List Servlets, Filters, Listeners, and Valves in a Java web container',
    category: 'java_container',
    required_scope: 'container:read',
  },
  {
    name: 'remove_java_component',
    description:
      'Remove a live Servlet, Filter, Listener, or non-basic Valve from a Java web container',
    category: 'java_container',
    required_scope: 'container:manage',
  },
  {
    name: 'list_dotnet_components',
    description:
      'List live IIS ASP.NET Framework and ASP.NET Core pipeline, routing, filter, and endpoint components',
    category: 'dotnet_container',
    required_scope: 'container:read',
  },
  {
    name: 'remove_dotnet_component',
    description:
      'Remove or logically disable a mutable .NET container component in the current host process',
    category: 'dotnet_container',
    required_scope: 'container:manage',
  },
  {
    name: 'audit_dotnet_config',
    description:
      'Run pure-managed .NET configuration, ProtectedConfigurationSection, machineKey, IDataProtection KeyRing, IIS APP_POOL_CONFIG, and cloud IMDS/Kubernetes posture audit on a .NET target site',
    category: 'dotnet_config_audit',
    required_scope: 'plugin:manage',
  },
  {
    name: 'inspect_dotnet_native',
    description:
      'Probe a .NET target host for native helper OS/architecture, staging directory writability, Linux noexec mount status, and optional helper binary verification',
    category: 'dotnet_native',
    required_scope: 'codeexec:read',
  },
  {
    name: 'execute_dotnet_native_shellcode',
    description:
      'Execute platform-matched shellcode via the isolated 6-platform native helper process on a .NET target site',
    category: 'dotnet_native',
    required_scope: 'native:execute',
  },
  {
    name: 'execute_dotnet_native_pe',
    description:
      'Execute a Windows x86/x64 PE image inside the isolated Windows native helper process on a .NET target site',
    category: 'dotnet_native',
    required_scope: 'native:execute',
  },
  {
    name: 'inspect_java_code_exec',
    description:
      'Probe Java target JVM metadata, classfile major, staging writability, noexec status, and local ECJ status',
    category: 'java_code_exec',
    required_scope: 'codeexec:read',
  },
  {
    name: 'run_java_bytecode',
    description:
      'Load JVM .class bytecode purely in memory (up to 2 MiB, auto-chunked above 512 KiB) and invoke a method',
    category: 'java_code_exec',
    required_scope: 'codeexec:manage',
  },
  {
    name: 'run_java_snippet',
    description:
      'Compile Java source locally via ECJ and run toString() in memory on a target JVM daemon worker thread',
    category: 'java_code_exec',
    required_scope: 'codeexec:manage',
  },
  {
    name: 'list_java_script_plugins',
    description:
      'List saved SQLite Java scripted plugins with argument schemas, parent ClassLoader specs, and target release',
    category: 'java_code_exec',
    required_scope: 'codeexec:read',
  },
  {
    name: 'run_java_script_plugin',
    description:
      'Execute a saved SQLite Java scripted plugin on a Java target site with schema-validated parameters',
    category: 'java_code_exec',
    required_scope: 'codeexec:manage',
  },
  {
    name: 'manage_java_jna_tool',
    description:
      'Install, inspect, or uninstall the slimmed JNA runtime provider and manage cross-plugin tools bridge leases',
    category: 'java_code_exec',
    required_scope: 'codeexec:manage',
  },
  {
    name: 'invoke_java_native',
    description:
      'Load native libraries, resolve symbols, invoke typed C-ABI functions, and manage native memory via JNA',
    category: 'java_code_exec',
    required_scope: 'native:execute',
  },
  {
    name: 'load_java_jar',
    description:
      'Load a disk or in-memory JAR handle into the Java code execution host with Multi-Release support',
    category: 'java_code_exec',
    required_scope: 'codeexec:manage',
  },
  {
    name: 'invoke_java_jar',
    description:
      'Invoke a method or run_main() inside a loaded JAR handle on a target JVM daemon worker thread',
    category: 'java_code_exec',
    required_scope: 'codeexec:manage',
  },
  {
    name: 'unload_java_jar',
    description: 'Unload a mounted JAR handle and close its ClassLoader resources on the host',
    category: 'java_code_exec',
    required_scope: 'codeexec:manage',
  },
  {
    name: 'execute_native_shellcode',
    description:
      'Execute platform-matched shellcode via isolated helper process or confirmed in-process JNA mode',
    category: 'java_code_exec',
    required_scope: 'native:execute',
  },
  {
    name: 'execute_native_pe',
    description: 'Execute a Windows x86/x64 PE image inside the isolated Windows native helper',
    category: 'java_code_exec',
    required_scope: 'native:execute',
  },
  {
    name: 'java_exec_native_bof',
    description:
      'Execute a Windows x86/x64 COFF Beacon Object File (BOF) inside the isolated Windows native helper',
    category: 'java_code_exec',
    required_scope: 'native:execute',
  },
  {
    name: 'inspect_java_instrumentation',
    description:
      'Inspect target JVM runtime instrumentation state (Instrumentation/JVMTI availability, channel, capabilities, and active ClassFileTransformers) without triggering disk bootstrap. Requires codeexec:read authorization.',
    category: 'java_code_exec',
    required_scope: 'codeexec:read',
  },
  {
    name: 'manage_java_instrumentation',
    description:
      'Bootstrap dual-channel JVM Instrumentation/JVMTI (attach or jvmti_jna), open JPMS modules, list/remove ClassFileTransformers, or HotSwap live classes via redefineClasses. Requires codeexec:manage authorization.',
    category: 'java_code_exec',
    required_scope: 'codeexec:manage',
  },
  {
    name: 'harvest_java_secrets',
    description:
      'Harvest plaintext secrets from target JVM memory across Spring Environment, Nacos/Apollo/ConfigServer/Consul, JWT/Sa-Token, active Sessions, cloud AK/SK/STS, and Redis handles (full plaintext visibility; requires codeexec:read authorization).',
    category: 'java_code_exec',
    required_scope: 'codeexec:read',
  },
  {
    name: 'inspect_java_redis',
    description:
      'Execute read-only Redis inspection commands via live in-memory Redis handle reuse (RedisConnectionFactory/JedisPool/RedissonClient) or direct RESP2 socket. Rejects write/admin commands with read_only_violation. Requires codeexec:read authorization.',
    category: 'java_code_exec',
    required_scope: 'codeexec:read',
  },
  {
    name: 'exec_java_redis',
    description:
      'Execute any Redis command (including mutating and administrative commands) via live in-memory Redis handle reuse or direct RESP2 socket. Requires codeexec:manage authorization.',
    category: 'java_code_exec',
    required_scope: 'codeexec:manage',
  },
  {
    name: 'inspect_java_runtime',
    description:
      'Probe a Java target JVM for Java Inspector capabilities (inline, does not consume LRU cache slots)',
    category: 'java_inspector',
    required_scope: 'inspector:read',
  },
  {
    name: 'inspect_java_threads',
    description:
      'Inspect Java threads (list, stack trace, or deadlock detection) via java.inspector.threads',
    category: 'java_inspector',
    required_scope: 'inspector:read',
  },
  {
    name: 'interrupt_java_thread',
    description:
      'Send Thread.interrupt() to a non-protected target JVM thread (current/container/system threads blocked)',
    category: 'java_inspector',
    required_scope: 'inspector:manage',
  },
  {
    name: 'search_java_objects',
    description:
      'Discover object roots, search object graphs safely, or inspect an object by structured path',
    category: 'java_inspector',
    required_scope: 'inspector:read',
  },
  {
    name: 'search_java_classes',
    description:
      'Search loaded/classpath classes, inspect class metadata, or fetch raw class bytecode (base64)',
    category: 'java_inspector',
    required_scope: 'inspector:read',
  },
  {
    name: 'inspect_java_classloaders',
    description:
      'Inspect the target JVM ClassLoader hierarchy tree, URLs, thread TCCL refs, and container context refs',
    category: 'java_inspector',
    required_scope: 'inspector:read',
  },
  {
    name: 'inspect_java_heap',
    description:
      'Inspect target JVM heap/memory pool/GC summary via java.memory_dump v1.1.0 info action',
    category: 'java_inspector',
    required_scope: 'inspector:read',
  },
  {
    name: 'histogram_java_heap',
    description: 'Run HotSpot DiagnosticCommand.gcClassHistogram via java.memory_dump v1.1.0',
    category: 'java_inspector',
    required_scope: 'inspector:manage',
  },
  {
    name: 'dump_java_heap',
    description:
      'Dump target JVM heap to an .hprof file via java.memory_dump v1.1.0 (enforces allowed_roots)',
    category: 'java_inspector',
    required_scope: 'inspector:manage',
  },
  {
    name: 'run_target_toolkit',
    description:
      'Run archive.pack, java.memory_dump, java.bytecode, or java.shiro_key on a Java target',
    category: 'target_toolkit',
    required_scope: 'plugin:manage',
  },
  {
    name: 'capture_desktop',
    description: 'Probe or capture desktop PNG screenshots on Java and Windows .NET targets',
    category: 'plugin_manage',
    required_scope: 'plugin:manage',
  },
  {
    name: 'file_list',
    description: 'Paginated remote directory listing within allowed roots',
    category: 'file_read',
    required_scope: 'file:read',
  },
  {
    name: 'file_read',
    description: 'Read text or binary file chunks (bytes/lines)',
    category: 'file_read',
    required_scope: 'file:read',
  },
  {
    name: 'file_download',
    description: 'Chunked SHA-256 verified download to workspace',
    category: 'file_read',
    required_scope: 'file:read',
  },
  {
    name: 'file_archive_list',
    description:
      'Inspect remote ZIP archive entries with pre-extraction security checks within allowed roots',
    category: 'file_read',
    required_scope: 'file:read',
  },
  {
    name: 'file_write',
    description: 'Write UTF-8 text files within allowed roots',
    category: 'file_write',
    required_scope: 'file:write',
  },
  {
    name: 'file_upload',
    description: 'Chunked SHA-256 verified file upload',
    category: 'file_write',
    required_scope: 'file:write',
  },
  {
    name: 'file_delete',
    description: 'Delete files or directories within allowed roots',
    category: 'file_write',
    required_scope: 'file:write',
  },
  {
    name: 'file_archive',
    description: 'Compress remote files or directories into a ZIP archive within allowed roots',
    category: 'file_write',
    required_scope: 'file:write',
  },
  {
    name: 'file_copy',
    description: 'Copy a remote file or directory to another path within allowed roots',
    category: 'file_write',
    required_scope: 'file:write',
  },
  {
    name: 'file_archive_extract',
    description:
      'Safely extract a remote ZIP archive after security preflight checks within allowed roots',
    category: 'file_write',
    required_scope: 'file:write',
  },
  {
    name: 'exec_command',
    description: 'Execute a shell command on the remote host',
    category: 'cmd_exec',
    required_scope: 'cmd:exec',
  },
  {
    name: 'get_site_privilege_status',
    description:
      'Query site privilege status, current identity, candidate chains, and elevated capability metadata',
    category: 'privilege',
    required_scope: 'priv:read',
  },
  {
    name: 'elevate_site',
    description: 'Attempt privilege elevation on a .NET site using eligible chains',
    category: 'privilege',
    required_scope: 'priv:manage',
  },
  {
    name: 'unelevate_site',
    description: 'Release the active elevated capability on a .NET site',
    category: 'privilege',
    required_scope: 'priv:manage',
  },
  {
    name: 'list_plugins',
    description: 'List cached remote plugins and built-in compatibility',
    category: 'plugin_manage',
    required_scope: 'plugin:manage',
  },
  {
    name: 'load_plugin',
    description: 'Stage a built-in or custom plugin into remote memory',
    category: 'plugin_manage',
    required_scope: 'plugin:manage',
  },
  {
    name: 'exec_plugin',
    description: 'Invoke a cached or inline custom plugin on the site',
    category: 'plugin_manage',
    required_scope: 'plugin:manage',
  },
  {
    name: 'unload_plugin',
    description: 'Evict a cached plugin or all plugins from remote memory',
    category: 'plugin_manage',
    required_scope: 'plugin:manage',
  },
  {
    name: 'db_list_connections',
    description: 'List saved database connection profiles for a site',
    category: 'database',
    required_scope: 'db:read',
  },
  {
    name: 'db_inspect',
    description: 'Inspect database catalogs, tables, columns, DDL, capabilities, or drivers',
    category: 'database',
    required_scope: 'db:read',
  },
  {
    name: 'db_query',
    description: 'Execute a read-only SQL query or fetch cursor rows on a saved connection',
    category: 'database',
    required_scope: 'db:read',
  },
  {
    name: 'db_execute',
    description: 'Execute write SQL, DDL, or atomic statement batches on a saved connection',
    category: 'database',
    required_scope: 'db:write',
  },
  {
    name: 'linux_priv_audit',
    description: 'Run pure-Java Linux privilege escalation posture audit on a Linux Java site',
    category: 'diagnostics',
    required_scope: 'priv:read',
  },
  {
    name: 'reverse_tunnel_manage',
    description: 'List, create, start, stop, or delete reverse port-forwarding rules',
    category: 'tunnel',
  },
];

const FALLBACK_SCOPE_BY_TOOL = new Map<string, string>(
  FALLBACK_MCP_TOOLS.filter((item) => item.required_scope).map((item) => [
    item.name,
    item.required_scope as string,
  ])
);

const TOOL_GROUP_ORDER: Array<{
  scope: string;
  labelKey: I18nKey;
  badge: string;
  tone: 'base' | 'ok' | 'danger';
}> = [
  { scope: '', labelKey: 'mcp.group_base', badge: 'Base', tone: 'base' },
  { scope: 'diag:read', labelKey: 'mcp.group_diag_read', badge: 'diag:read', tone: 'ok' },
  { scope: 'port:scan', labelKey: 'mcp.group_port_scan', badge: 'port:scan', tone: 'ok' },
  { scope: 'proc:read', labelKey: 'mcp.group_proc_read', badge: 'proc:read', tone: 'ok' },
  { scope: 'http:send', labelKey: 'mcp.group_http_send', badge: 'http:send', tone: 'danger' },
  {
    scope: 'container:read',
    labelKey: 'mcp.group_container_read',
    badge: 'container:read',
    tone: 'ok',
  },
  {
    scope: 'container:manage',
    labelKey: 'mcp.group_container_manage',
    badge: 'container:manage',
    tone: 'danger',
  },
  {
    scope: 'codeexec:read',
    labelKey: 'mcp.group_codeexec_read',
    badge: 'codeexec:read',
    tone: 'ok',
  },
  {
    scope: 'codeexec:manage',
    labelKey: 'mcp.group_codeexec_manage',
    badge: 'codeexec:manage',
    tone: 'danger',
  },
  {
    scope: 'native:execute',
    labelKey: 'mcp.group_native_execute',
    badge: 'native:execute',
    tone: 'danger',
  },
  {
    scope: 'inspector:read',
    labelKey: 'mcp.group_inspector_read',
    badge: 'inspector:read',
    tone: 'ok',
  },
  {
    scope: 'inspector:manage',
    labelKey: 'mcp.group_inspector_manage',
    badge: 'inspector:manage',
    tone: 'danger',
  },
  { scope: 'file:read', labelKey: 'mcp.group_file_read', badge: 'file:read', tone: 'ok' },
  { scope: 'file:write', labelKey: 'mcp.group_file_write', badge: 'file:write', tone: 'danger' },
  { scope: 'cmd:exec', labelKey: 'mcp.group_cmd_exec', badge: 'cmd:exec', tone: 'danger' },
  { scope: 'priv:read', labelKey: 'mcp.group_priv_read', badge: 'priv:read', tone: 'ok' },
  {
    scope: 'priv:manage',
    labelKey: 'mcp.group_priv_manage',
    badge: 'priv:manage',
    tone: 'danger',
  },
  {
    scope: 'plugin:manage',
    labelKey: 'mcp.group_plugin_manage',
    badge: 'plugin:manage',
    tone: 'danger',
  },
  {
    scope: 'db:read',
    labelKey: 'mcp.group_db_read',
    badge: 'db:read',
    tone: 'ok',
  },
  {
    scope: 'db:write',
    labelKey: 'mcp.group_db_write',
    badge: 'db:write',
    tone: 'danger',
  },
];

function groupMcpTools(
  tools: MCPToolInfo[],
  t: TranslateFn
): Array<{ group: string; badge: string; tone: 'base' | 'ok' | 'danger'; tools: MCPToolInfo[] }> {
  const buckets = new Map<string, MCPToolInfo[]>();
  for (const tool of tools) {
    const scope = tool.required_scope ?? FALLBACK_SCOPE_BY_TOOL.get(tool.name) ?? '';
    const list = buckets.get(scope);
    if (list) list.push(tool);
    else buckets.set(scope, [tool]);
  }
  const groups: Array<{
    group: string;
    badge: string;
    tone: 'base' | 'ok' | 'danger';
    tools: MCPToolInfo[];
  }> = [];
  for (const def of TOOL_GROUP_ORDER) {
    const list = buckets.get(def.scope);
    if (list && list.length > 0) {
      groups.push({ group: t(def.labelKey), badge: def.badge, tone: def.tone, tools: list });
      buckets.delete(def.scope);
    }
  }
  for (const [scope, list] of buckets.entries()) {
    if (list.length > 0) {
      groups.push({
        group: scope || t('mcp.group_base'),
        badge: scope || 'Base',
        tone: HIGH_RISK_SCOPES.has(scope) ? 'danger' : scope ? 'ok' : 'base',
        tools: list,
      });
    }
  }
  return groups;
}

function isExpired(expiresAt?: string | null): boolean {
  if (!expiresAt) return false;
  const t = Date.parse(expiresAt);
  return Number.isNaN(t) || Date.now() > t;
}

export const MCPView: React.FC<Props> = ({
  sites,
  initialStatus,
  onRefreshSites,
  onCreateSite,
}) => {
  const { t, locale } = useI18n();
  const [status, setStatus] = useState<MCPStatus>(
    () =>
      initialStatus ?? {
        running: false,
        address: '127.0.0.1:18765',
        url: '',
      }
  );
  const [listenAddr, setListenAddr] = useState(() => resolveListenAddr(initialStatus));
  const [keyConfig, setKeyConfig] = useState<MCPKeyConfig>({
    configured: false,
    status: 'disabled',
  });
  const [initialLoading, setInitialLoading] = useState(true);
  const [retrying, setRetrying] = useState(false);
  const [loadedOnce, setLoadedOnce] = useState(false);
  const [initialError, setInitialError] = useState<AppError | null>(null);
  const [issuedKey, setIssuedKey] = useState<IssuedMCPKey | null>(null);
  const [hasCopiedIssuedKey, setHasCopiedIssuedKey] = useState(false);
  const [dismissKeyConfirmOpen, setDismissKeyConfirmOpen] = useState(false);
  const [keyActionConfirm, setKeyActionConfirm] = useState<'rotate' | 'disable' | null>(null);
  const [revokePermTarget, setRevokePermTarget] = useState<Site | null>(null);
  const [permissions, setPermissions] = useState<Record<string, MCPSitePermission>>({});

  const [editingSite, setEditingSite] = useState<Site | null>(null);
  const [selectedScopes, setSelectedScopes] = useState<string[]>([]);
  const [allowedRootsInput, setAllowedRootsInput] = useState('');
  const [allowUnrestrictedRoots, setAllowUnrestrictedRoots] = useState(false);
  const [suggestedRoots, setSuggestedRoots] = useState<string[]>([]);
  const [expiresAt, setExpiresAt] = useState('');
  const [permSaveError, setPermSaveError] = useState('');
  const [permSubmitted, setPermSubmitted] = useState(false);
  const [showConfigTemplate, setShowConfigTemplate] = useState(false);

  const [busyAction, setBusyAction] = useState<MCPBusyAction>('none');
  const spinnerAction = useDelayedAction<MCPBusyAction>(busyAction, 'none');
  const permModalSeqRef = useRef(0);

  async function loadAll(refreshSites = false) {
    if (!loadedOnce && !initialError) {
      setInitialLoading(true);
    } else {
      setRetrying(true);
    }
    try {
      const tasks: Promise<unknown>[] = [
        api.mcpStatus(),
        api.getMCPKey(),
        api.listMCPPermissions(),
      ];
      if (refreshSites && onRefreshSites) {
        tasks.push(onRefreshSites());
      }
      const [st, keyRes, permRes] = (await Promise.all(tasks)) as [
        MCPStatus,
        { key: MCPKeyConfig },
        { permissions: MCPSitePermission[] },
      ];
      setStatus(st);
      setListenAddr(resolveListenAddr(st));
      setKeyConfig(keyRes.key);
      const map: Record<string, MCPSitePermission> = {};
      for (const p of permRes.permissions || []) {
        map[p.site_id] = p;
      }
      setPermissions(map);
      setInitialError(null);
      setLoadedOnce(true);
    } catch (err) {
      setInitialError(classifyError(err, locale));
    } finally {
      setInitialLoading(false);
      setRetrying(false);
    }
  }

  const loadAllRef = useRef(loadAll);
  loadAllRef.current = loadAll;

  useEffect(() => {
    void loadAllRef.current(true);
  }, []);

  useEffect(() => {
    if (!issuedKey || hasCopiedIssuedKey) return;
    const handleBeforeUnload = (e: BeforeUnloadEvent) => {
      e.preventDefault();
      e.returnValue = '';
    };
    window.addEventListener('beforeunload', handleBeforeUnload);
    return () => window.removeEventListener('beforeunload', handleBeforeUnload);
  }, [issuedKey, hasCopiedIssuedKey]);

  async function handleToggleServer() {
    setBusyAction('toggle-server');
    try {
      if (status.running) {
        const st = await api.mcpStop();
        setStatus(st);
        pushToast(t('mcp.toast_stopped'), 'info');
      } else {
        const st = await api.mcpStart(listenAddr);
        setStatus(st);
        pushToast(t('mcp.toast_started', { url: st.url }), 'success');
      }
      if (onRefreshSites) {
        await onRefreshSites();
      }
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setBusyAction('none');
    }
  }

  async function handleRotateKey() {
    setBusyAction('rotate-key');
    try {
      const hadKey = keyConfig.configured;
      const res = await api.rotateMCPKey();
      setIssuedKey(res);
      setHasCopiedIssuedKey(false);
      setDismissKeyConfirmOpen(false);
      setKeyConfig(res.key);
      pushToast(
        hadKey ? t('mcp.toast_key_rotated') : t('mcp.toast_key_generated'),
        'success',
        4500
      );
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setBusyAction('none');
    }
  }

  async function handleToggleKeyStatus() {
    setBusyAction('toggle-key');
    try {
      const next = keyConfig.status === 'active' ? 'disabled' : 'active';
      const res = await api.setMCPKeyStatus(next);
      setKeyConfig(res.key);
      pushToast(
        next === 'active' ? t('mcp.toast_key_enabled') : t('mcp.toast_key_disabled'),
        next === 'active' ? 'success' : 'info'
      );
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setBusyAction('none');
    }
  }

  function openSitePermModal(site: Site) {
    const seq = ++permModalSeqRef.current;
    const existing = permissions[site.id];
    setEditingSite(site);
    setSelectedScopes([...(existing?.scopes || [])]);
    setAllowedRootsInput((existing?.allowed_roots || []).join(', '));
    setAllowUnrestrictedRoots(false);
    setExpiresAt(utcIsoToLocalDatetimeInput(existing?.expires_at));
    setSuggestedRoots([]);
    setPermSaveError('');
    setPermSubmitted(false);
    if (site.snapshot_count > 0) {
      api
        .listSnapshots(site.id)
        .then((res) => {
          if (seq !== permModalSeqRef.current) return;
          const latest = res.snapshots?.[0];
          if (!latest) return;
          return api.getSnapshot(site.id, latest.run_id);
        })
        .then((snapRes) => {
          if (seq !== permModalSeqRef.current) return;
          if (!snapRes?.snapshot?.body_json) return;
          const parsed = JSON.parse(snapRes.snapshot.body_json) as SysInfoSnapshotData;
          const candidates = [
            parsed.filesystem?.app_root,
            parsed.filesystem?.working_dir,
            parsed.filesystem?.temp_dir,
            ...(parsed.filesystem?.known_log_dirs || []),
          ]
            .map((p) => p?.trim())
            .filter((p): p is string => Boolean(p));
          setSuggestedRoots(Array.from(new Set(candidates)));
        })
        .catch(() => {});
    }
  }

  function appendSuggestedRoot(rootPath: string) {
    const existing = allowedRootsInput
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean);
    if (!existing.includes(rootPath)) {
      setAllowedRootsInput([...existing, rootPath].join(', '));
    }
  }

  function closeSitePermModal() {
    permModalSeqRef.current++;
    setEditingSite(null);
    setSelectedScopes([]);
    setAllowedRootsInput('');
    setAllowUnrestrictedRoots(false);
    setSuggestedRoots([]);
    setExpiresAt('');
    setPermSaveError('');
    setPermSubmitted(false);
  }

  function setScopeChecked(sc: string, checked: boolean) {
    setSelectedScopes((prev) =>
      checked ? (prev.includes(sc) ? prev : [...prev, sc]) : prev.filter((x) => x !== sc)
    );
  }

  const parsedAllowedRoots = allowedRootsInput
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean);
  const needsFileRoots =
    selectedScopes.includes('file:read') || selectedScopes.includes('file:write');
  const isUnrestrictedRootsBlocked =
    needsFileRoots && parsedAllowedRoots.length === 0 && !allowUnrestrictedRoots;
  const expiresAtInPast = Boolean(expiresAt && Date.parse(expiresAt) <= Date.now());

  async function handleSaveSitePerm(e: React.FormEvent) {
    e.preventDefault();
    if (!editingSite) return;
    setPermSubmitted(true);
    setPermSaveError('');
    if (isUnrestrictedRootsBlocked || expiresAtInPast) {
      return;
    }
    setBusyAction('save-perm');
    try {
      const roots = parsedAllowedRoots;
      await api.setMCPSitePermission(editingSite.id, {
        scopes: selectedScopes,
        allowed_roots: roots,
        expires_at: expiresAt ? new Date(expiresAt).toISOString() : undefined,
        clear_expires_at: !expiresAt,
      });
      const siteName = editingSite.name;
      closeSitePermModal();
      pushToast(
        selectedScopes.length > 0
          ? t('mcp.toast_perm_updated', { name: siteName })
          : t('mcp.toast_perm_cleared', { name: siteName }),
        'success'
      );
      await loadAll();
    } catch (err) {
      setPermSaveError(formatErrorHint(err));
    } finally {
      setBusyAction('none');
    }
  }

  async function handleRevokeSitePerm(site: Site) {
    setBusyAction('revoke-perm');
    try {
      await api.revokeMCPSitePermission(site.id);
      pushToast(t('mcp.toast_perm_revoked', { name: site.name }), 'info');
      await loadAll();
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setBusyAction('none');
    }
  }

  const [templateFormat, setTemplateFormat] = useState<ClientTemplateFormat>('claude-code');
  const [showToolsCatalog, setShowToolsCatalog] = useState(false);

  const mcpURL = status.url || `http://${listenAddr}/mcp`;
  const templateSnippet = buildClientConfig(
    templateFormat,
    mcpURL,
    keyConfig.token || '<YOUR_PLATFORM_MCP_KEY>'
  );
  const mcpSnippet = issuedKey ? buildClientConfig(templateFormat, mcpURL, issuedKey.token) : '';
  const activeTools = status.tools && status.tools.length > 0 ? status.tools : FALLBACK_MCP_TOOLS;
  const toolGroups = groupMcpTools(activeTools, t);

  async function copyIssuedSecret(
    text: string,
    successKey: 'mcp.toast_copied_token' | 'mcp.toast_copied_setup'
  ) {
    const ok = await copyText(text);
    if (!ok) {
      pushToast(t('common.copy_failed'), 'error');
      return;
    }
    setHasCopiedIssuedKey(true);
    pushToast(t(successKey), 'success');
  }

  async function handleCopyIssuedToken() {
    if (!issuedKey) return;
    await copyIssuedSecret(issuedKey.token, 'mcp.toast_copied_token');
  }

  async function handleCopyIssuedConfig() {
    if (!issuedKey) return;
    await copyIssuedSecret(mcpSnippet, 'mcp.toast_copied_setup');
  }

  function handleDismissIssuedKey() {
    if (hasCopiedIssuedKey) {
      setIssuedKey(null);
      setHasCopiedIssuedKey(false);
      return;
    }
    setDismissKeyConfirmOpen(true);
  }

  function setExpiryPresetHours(hours: number | null) {
    if (hours === null) {
      setExpiresAt('');
      return;
    }
    const target = new Date(Date.now() + hours * 3600 * 1000).toISOString();
    setExpiresAt(utcIsoToLocalDatetimeInput(target));
  }

  if (initialLoading) {
    return (
      <div className="flex flex-col gap-6" data-testid="mcp-loading">
        <div className="grid grid-cols-1 gap-8 lg:grid-cols-2">
          <Skeleton className="h-28 w-full rounded-md" />
          <Skeleton className="h-28 w-full rounded-md" />
        </div>
        <Skeleton className="h-56 w-full rounded-md" />
      </div>
    );
  }

  if (initialError && !loadedOnce) {
    return (
      <FailedState
        size="page"
        data-testid="mcp-error"
        error={initialError}
        title={t('empty.mcp_failed')}
        onRetry={() => void loadAll(true)}
        retrying={initialLoading || retrying}
      />
    );
  }

  return (
    <div className="flex flex-col gap-8" data-testid="mcp-view">
      {initialError && loadedOnce && (
        <div className="flex flex-col gap-2" data-testid="mcp-refresh-error">
          <ErrorFeedbackPanel error={initialError} compact />
          <div className="flex justify-end">
            <Button type="button" size="xs" variant="outline" onClick={() => void loadAll(false)}>
              <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
              {t('common.retry')}
            </Button>
          </div>
        </div>
      )}
      {/* Server & Platform Key aligned two-column top band */}
      <div className="grid grid-cols-1 gap-8 lg:grid-cols-2">
        <section className="flex flex-col gap-3">
          <div className="flex items-center justify-between gap-3">
            <h2 className="flex items-center gap-2 font-heading text-sm font-semibold text-foreground">
              <HugeiconsIcon
                icon={McpServerIcon}
                strokeWidth={2}
                className="size-4 shrink-0 text-muted-foreground"
              />
              <ZhHeadingText>{t('mcp.server')}</ZhHeadingText>
            </h2>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <Input
              size="sm"
              className="w-60 font-mono"
              data-testid="mcp-listen-addr"
              value={listenAddr}
              onChange={(e) => setListenAddr(e.target.value)}
              disabled={status.running}
            />
            <Button
              size="sm"
              variant={status.running ? 'destructive' : 'default'}
              data-testid="mcp-toggle-btn"
              onClick={handleToggleServer}
              disabled={busyAction === 'toggle-server'}
            >
              {spinnerAction === 'toggle-server' ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <HugeiconsIcon icon={Plug01Icon} strokeWidth={2} data-icon="inline-start" />
              )}
              {status.running ? t('mcp.stop') : t('mcp.start')}
            </Button>
          </div>
        </section>

        <section className="flex flex-col gap-3" data-testid="mcp-platform-key-card">
          <div className="flex items-center justify-between gap-3">
            <h2 className="flex items-center gap-2 font-heading text-sm font-semibold text-foreground">
              <HugeiconsIcon
                icon={Key01Icon}
                strokeWidth={2}
                className="size-4 shrink-0 text-muted-foreground"
              />
              <ZhHeadingText>{t('mcp.platform_key')}</ZhHeadingText>
            </h2>
            <span
              className={cn(
                'inline-flex items-center gap-2 text-xs font-medium',
                !keyConfig.configured
                  ? 'text-muted-foreground'
                  : keyConfig.status === 'active'
                    ? 'text-status-ok'
                    : 'text-destructive'
              )}
              data-testid="mcp-key-status"
            >
              {!keyConfig.configured
                ? t('mcp.key_not_generated')
                : keyConfig.status === 'active'
                  ? t('mcp.key_active')
                  : t('mcp.key_disabled')}
            </span>
          </div>

          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex flex-wrap items-center gap-2">
              <Button
                size="sm"
                data-testid="mcp-rotate-key-btn"
                onClick={() => {
                  if (keyConfig.configured) {
                    setKeyActionConfirm('rotate');
                  } else {
                    void handleRotateKey();
                  }
                }}
                disabled={busyAction === 'rotate-key' || busyAction === 'toggle-key'}
              >
                {spinnerAction === 'rotate-key' ? (
                  <Spinner data-icon="inline-start" />
                ) : (
                  <HugeiconsIcon icon={Key01Icon} strokeWidth={2} data-icon="inline-start" />
                )}
                {keyConfig.configured ? t('mcp.rotate_key') : t('mcp.generate_key')}
              </Button>
              {keyConfig.configured && (
                <Button
                  size="sm"
                  variant="outline"
                  data-testid="mcp-key-toggle-btn"
                  onClick={() => {
                    if (keyConfig.status === 'active') {
                      setKeyActionConfirm('disable');
                    } else {
                      void handleToggleKeyStatus();
                    }
                  }}
                  disabled={busyAction === 'rotate-key' || busyAction === 'toggle-key'}
                >
                  {keyConfig.status === 'active' ? t('mcp.disable_key') : t('mcp.enable_key')}
                </Button>
              )}
              {!issuedKey && (
                <Button
                  size="sm"
                  variant="ghost"
                  aria-expanded={showConfigTemplate}
                  aria-controls="mcp-client-template-panel"
                  data-testid="mcp-template-toggle-btn"
                  onClick={() => setShowConfigTemplate((v) => !v)}
                >
                  {showConfigTemplate ? t('mcp.hide_template') : t('mcp.client_template')}
                </Button>
              )}
            </div>
          </div>

          {keyConfig.configured && (
            <TooltipGroup
              side="top"
              sideOffset={4}
              className="flex flex-wrap items-center gap-x-3 gap-y-1 text-2xs tabular-nums text-muted-foreground"
            >
              <TooltipLabel content={formatLocalDateTime(keyConfig.created_at)} touchBehavior="tap">
                <span
                  tabIndex={0}
                  className="rounded-sm outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                >
                  {t('mcp.created_at')} {formatRelativeTime(keyConfig.created_at, locale)}
                </span>
              </TooltipLabel>
              {keyConfig.rotated_at && (
                <TooltipLabel
                  content={formatLocalDateTime(keyConfig.rotated_at)}
                  touchBehavior="tap"
                >
                  <span
                    tabIndex={0}
                    className="rounded-sm outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                  >
                    · {t('mcp.rotated_at')} {formatRelativeTime(keyConfig.rotated_at, locale)}
                  </span>
                </TooltipLabel>
              )}
              {keyConfig.last_used_at && (
                <TooltipLabel
                  content={formatLocalDateTime(keyConfig.last_used_at)}
                  touchBehavior="tap"
                >
                  <span
                    tabIndex={0}
                    className="rounded-sm outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                  >
                    · {t('mcp.last_used_at')} {formatRelativeTime(keyConfig.last_used_at, locale)}
                  </span>
                </TooltipLabel>
              )}
            </TooltipGroup>
          )}

          {!issuedKey && showConfigTemplate && (
            <div
              id="mcp-client-template-panel"
              className="flex flex-col gap-2 pt-1"
              data-testid="mcp-client-template-panel"
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <SegmentedControl
                  size="sm"
                  aria-label={t('mcp.template_format_aria')}
                  value={templateFormat}
                  onValueChange={(v) => setTemplateFormat(v)}
                >
                  <SegmentedControlItem value="claude-code">Claude Code</SegmentedControlItem>
                  <SegmentedControlItem value="cursor">Cursor</SegmentedControlItem>
                  <SegmentedControlItem value="codex">Codex</SegmentedControlItem>
                  <SegmentedControlItem value="json">JSON</SegmentedControlItem>
                </SegmentedControl>
                <Button
                  size="xs"
                  variant="ghost"
                  onClick={async () => {
                    if (await copyText(templateSnippet)) {
                      pushToast(t('mcp.toast_copied_template'), 'success');
                    }
                  }}
                >
                  <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                  {t('common.copy')}
                </Button>
              </div>
              <ScrollArea
                as="pre"
                orientation="both"
                className="max-h-56 rounded-md bg-muted/40"
                viewportClassName="p-3 pr-4 pb-4 font-mono text-xs leading-relaxed text-foreground"
                padContent={false}
              >
                {templateSnippet}
              </ScrollArea>
            </div>
          )}
        </section>
      </div>

      {/* Newly generated/rotated token panel */}
      {issuedKey && (
        <section
          className="flex flex-col gap-3 rounded-3xl bg-muted/30 p-4"
          data-testid="mcp-token-card"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h2 className="flex items-center gap-2 font-heading text-sm font-semibold text-foreground">
              <HugeiconsIcon icon={Key01Icon} strokeWidth={2} className="size-4 text-status-ok" />
              {t('mcp.new_key_title')}
            </h2>
            <div className="flex flex-wrap items-center gap-2">
              <Button
                size="xs"
                data-testid="copy-mcp-token-btn"
                onClick={() => void handleCopyIssuedToken()}
              >
                <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                {t('mcp.copy_token')}
              </Button>
              <Button
                size="xs"
                variant="outline"
                data-testid="copy-mcp-config-btn"
                onClick={() => void handleCopyIssuedConfig()}
              >
                {t('mcp.copy_setup')}
              </Button>
              <Button
                size="xs"
                variant="ghost"
                data-testid="dismiss-mcp-key-btn"
                onClick={handleDismissIssuedKey}
              >
                {t('common.dismiss')}
              </Button>
            </div>
          </div>

          <div
            className="flex flex-col gap-1 rounded-md border border-border/70 bg-background p-3 select-text"
            data-testid="mcp-token-value"
          >
            <span className="font-mono text-xs break-all text-foreground">{issuedKey.token}</span>
          </div>
          <div className="flex flex-col gap-2">
            <SegmentedControl
              size="sm"
              aria-label={t('mcp.template_format_aria')}
              value={templateFormat}
              onValueChange={(v) => setTemplateFormat(v)}
            >
              <SegmentedControlItem value="claude-code">Claude Code</SegmentedControlItem>
              <SegmentedControlItem value="cursor">Cursor</SegmentedControlItem>
              <SegmentedControlItem value="codex">Codex</SegmentedControlItem>
              <SegmentedControlItem value="json">JSON</SegmentedControlItem>
            </SegmentedControl>
            <ScrollArea
              as="pre"
              orientation="both"
              className="max-h-64 rounded-md bg-background"
              viewportClassName="p-3 pr-4 pb-4 font-mono text-xs leading-relaxed text-foreground"
              viewportProps={{ 'data-testid': 'mcp-setup-preview' }}
              padContent={false}
            >
              {mcpSnippet}
            </ScrollArea>
          </div>
        </section>
      )}

      {/* Per-Site Plugin Authorizations */}
      <section className="flex flex-col gap-3">
        <div className="flex items-center justify-between gap-3">
          <div className="flex flex-col gap-1">
            <h2 className="font-heading text-sm font-semibold text-foreground">
              <ZhHeadingText>{t('mcp.site_auths')}</ZhHeadingText>
            </h2>
            <p className="text-2xs text-muted-foreground">{t('mcp.auth_tier_note')}</p>
          </div>
          <Button
            size="sm"
            variant="ghost"
            data-testid="mcp-refresh-perms-btn"
            onClick={() => loadAll(true)}
            disabled={busyAction !== 'none'}
          >
            <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
            {t('common.refresh')}
          </Button>
        </div>

        {sites.length === 0 ? (
          <EmptyState
            size="card"
            data-testid="mcp-empty-sites"
            icon={{ name: 'globe', tone: 'accent' }}
            title={t('empty.mcp_no_sites')}
            actions={
              onCreateSite
                ? [
                    {
                      label: t('sites.new_site'),
                      onClick: onCreateSite,
                      variant: 'ghost',
                      icon: PlusSignIcon,
                      testId: 'mcp-empty-create-site-btn',
                    },
                  ]
                : undefined
            }
          />
        ) : (
          <Table data-testid="mcp-site-perms-table">
            <TableHeader>
              <TableRow className="hover:bg-transparent">
                <TableHead className="ps-2">{t('mcp.col_site')}</TableHead>
                <TableHead>{t('mcp.col_scopes')}</TableHead>
                <TableHead>{t('mcp.col_roots')}</TableHead>
                <TableHead align="end" className="pe-2">
                  {t('mcp.col_actions')}
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {sites.map((st) => {
                const perm = permissions[st.id];
                const scopes = perm?.scopes || [];
                const roots = perm?.allowed_roots || [];
                const expired = isExpired(perm?.expires_at);
                const hasAuth = scopes.length > 0;
                const hasFileScope = scopes.includes('file:read') || scopes.includes('file:write');
                const archived = Boolean(st.archived_at);

                return (
                  <TableRow key={st.id} data-testid={`mcp-site-row-${st.id}`}>
                    <TableCell className="ps-2">
                      <div className="flex min-w-0 flex-col gap-1">
                        <div className="flex min-w-0 items-center gap-2">
                          <TruncatedTooltip
                            className="max-w-56 font-medium text-foreground"
                            content={st.name}
                          >
                            {st.name}
                          </TruncatedTooltip>
                          <span className="font-mono text-2xs text-muted-foreground">
                            {st.runtime}
                          </span>
                          {archived && (
                            <span className="text-2xs text-muted-foreground">
                              {t('sites.status_archived')}
                            </span>
                          )}
                        </div>
                        {st.endpoint && (
                          <TruncatedTooltip
                            className="max-w-sm font-mono text-2xs text-muted-foreground"
                            content={st.endpoint}
                            data-testid={`mcp-site-endpoint-${st.id}`}
                          >
                            {st.endpoint}
                          </TruncatedTooltip>
                        )}
                      </div>
                    </TableCell>
                    <TableCell>
                      <div
                        className="flex max-w-md flex-wrap items-center gap-x-3 gap-y-1 font-mono text-xs"
                        data-testid={`mcp-site-scopes-${st.id}`}
                      >
                        {!hasAuth ? (
                          <span className="font-sans text-muted-foreground">{t('mcp.denied')}</span>
                        ) : (
                          <>
                            {scopes.map((sc) => (
                              <span
                                key={sc}
                                className={cn(
                                  HIGH_RISK_SCOPES.has(sc)
                                    ? 'font-medium text-destructive'
                                    : 'text-status-ok'
                                )}
                              >
                                {sc}
                              </span>
                            ))}
                            {expired && (
                              <span className="font-sans text-destructive">{t('mcp.expired')}</span>
                            )}
                          </>
                        )}
                      </div>
                    </TableCell>
                    <TableCell className="font-mono text-xs">
                      {hasAuth ? (
                        <div className="flex flex-col gap-1">
                          <div>
                            {hasFileScope ? (roots.length > 0 ? roots.join(', ') : '*') : '-'}
                          </div>
                          {perm?.expires_at && (
                            <div
                              className={cn(
                                'text-2xs',
                                expired ? 'text-destructive' : 'text-muted-foreground'
                              )}
                            >
                              {t('mcp.expires_prefix')} {formatLocalDateTime(perm.expires_at)}
                            </div>
                          )}
                        </div>
                      ) : (
                        <span className="text-muted-foreground">-</span>
                      )}
                    </TableCell>
                    <TableCell align="end" className="pe-2">
                      <div className="flex items-center justify-end gap-1 whitespace-nowrap">
                        <Button
                          size="xs"
                          variant="ghost"
                          data-testid={`edit-mcp-site-perm-${st.id}`}
                          onClick={() => openSitePermModal(st)}
                          disabled={
                            busyAction === 'save-perm' || busyAction === 'revoke-perm' || archived
                          }
                        >
                          <HugeiconsIcon
                            icon={PencilEdit01Icon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                          {t('mcp.authorize')}
                        </Button>
                        {hasAuth && (
                          <Button
                            size="xs"
                            variant="destructive-ghost"
                            data-testid={`revoke-mcp-site-perm-${st.id}`}
                            onClick={() => setRevokePermTarget(st)}
                            disabled={busyAction === 'save-perm' || busyAction === 'revoke-perm'}
                          >
                            {t('mcp.revoke')}
                          </Button>
                        )}
                      </div>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}
      </section>

      {/* Available MCP Tools Reference */}
      <section className="flex flex-col gap-3 border-t border-border/60 pt-4">
        <div className="flex items-center justify-between gap-3">
          <div className="flex items-baseline gap-3">
            <h2 className="font-heading text-sm font-semibold text-foreground">
              <ZhHeadingText>{t('mcp.available_tools')}</ZhHeadingText>
            </h2>
            <span
              className="font-mono text-2xs tabular-nums text-muted-foreground"
              data-testid="mcp-tools-count"
            >
              {t('mcp.tools_count', { count: activeTools.length })}
            </span>
          </div>
          <Button
            size="xs"
            variant="ghost"
            aria-expanded={showToolsCatalog}
            aria-controls="mcp-tools-catalog"
            data-testid="mcp-tools-catalog-toggle"
            onClick={() => setShowToolsCatalog((v) => !v)}
          >
            {showToolsCatalog ? t('mcp.hide_tools') : t('mcp.show_tools')}
          </Button>
        </div>

        {showToolsCatalog && (
          <div
            id="mcp-tools-catalog"
            className="grid grid-cols-1 gap-4 md:grid-cols-2 lg:grid-cols-3"
            data-testid="mcp-tools-catalog"
          >
            {toolGroups.map((cat) => (
              <div
                key={cat.badge}
                data-testid={`mcp-tools-group-${cat.badge}`}
                className="flex flex-col gap-2 rounded-xl border border-border/60 bg-muted/20 p-3"
              >
                <div className="flex items-center justify-between gap-2">
                  <span className="text-xs font-semibold text-foreground">{cat.group}</span>
                  <span
                    className={cn(
                      'shrink-0 rounded-sm px-2 py-1 font-mono text-3xs',
                      cat.tone === 'danger'
                        ? 'bg-status-danger-subtle text-status-danger-fg'
                        : cat.tone === 'ok'
                          ? 'bg-status-ok-subtle text-status-ok-fg'
                          : 'bg-status-info-subtle text-status-info-fg'
                    )}
                  >
                    {cat.badge}
                  </span>
                </div>
                <div className="flex flex-col gap-2">
                  {cat.tools.map((tool) => (
                    <div key={tool.name} className="flex flex-col gap-1 text-2xs">
                      <code className="font-mono font-medium text-foreground">{tool.name}</code>
                      <span className="text-muted-foreground">{tool.description}</span>
                    </div>
                  ))}
                </div>
              </div>
            ))}
          </div>
        )}
      </section>

      {/* Per-Site Plugin Authorization Dialog */}
      <Dialog
        open={Boolean(editingSite)}
        onOpenChange={(open) => {
          if (!open) closeSitePermModal();
        }}
      >
        <DialogContent className="max-h-[90vh] sm:max-w-lg" data-testid="mcp-site-perm-modal">
          <DialogHeader>
            <DialogTitle>
              {t('mcp.perm_modal_title', { name: editingSite?.name || '' })}
            </DialogTitle>
            {editingSite?.endpoint && (
              <DialogDescription
                className="font-mono text-2xs break-all"
                data-testid="mcp-site-perm-modal-endpoint"
              >
                {editingSite.endpoint}
              </DialogDescription>
            )}
          </DialogHeader>

          <form onSubmit={handleSaveSitePerm} className="flex flex-col gap-4">
            {permSaveError && (
              <Alert variant="destructive" data-testid="mcp-site-perm-error">
                <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                <AlertDescription>{permSaveError}</AlertDescription>
              </Alert>
            )}
            <FieldGroup>
              <FieldSet>
                <div className="flex items-center justify-between gap-2">
                  <FieldLegend variant="label" className="mb-0">
                    {t('mcp.col_scopes')}
                  </FieldLegend>
                  <div className="flex items-center gap-1">
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      data-testid="mcp-scopes-select-all"
                      onClick={() => setSelectedScopes(PLUGIN_SCOPES.map((sc) => sc.id))}
                    >
                      {t('mcp.select_all_scopes')}
                    </Button>
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      data-testid="mcp-scopes-clear"
                      onClick={() => setSelectedScopes([])}
                    >
                      {t('mcp.clear_scopes')}
                    </Button>
                  </div>
                </div>
                <FieldGroup className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  {PLUGIN_SCOPES.map((sc) => {
                    const scopeDescId = `mcp-scope-desc-${sc.id}`;
                    return (
                      <div key={sc.id} className="flex items-start gap-2">
                        <Checkbox
                          id={`mcp-scope-check-${sc.id}`}
                          data-testid={`mcp-scope-${sc.id}`}
                          aria-describedby={scopeDescId}
                          checked={selectedScopes.includes(sc.id)}
                          onCheckedChange={(checked) => setScopeChecked(sc.id, checked)}
                        />
                        <div className="flex min-w-0 flex-1 flex-col gap-1">
                          <FieldLabel
                            htmlFor={`mcp-scope-check-${sc.id}`}
                            className={cn(
                              'font-mono font-normal',
                              sc.highRisk && 'font-medium text-destructive'
                            )}
                          >
                            {sc.label}
                          </FieldLabel>
                          <span
                            id={scopeDescId}
                            className="text-2xs leading-relaxed text-muted-foreground"
                          >
                            {t(sc.descKey)}
                          </span>
                        </div>
                      </div>
                    );
                  })}
                </FieldGroup>
                {(() => {
                  const riskWarnings = [
                    selectedScopes.includes('file:write') && {
                      testId: 'file-write-risk-warning',
                      text: t('mcp.file_write_warning'),
                    },
                    selectedScopes.includes('cmd:exec') && {
                      testId: 'cmd-exec-risk-warning',
                      text: t('mcp.cmd_exec_warning'),
                    },
                    selectedScopes.includes('plugin:manage') && {
                      testId: 'plugin-manage-risk-warning',
                      text: t('mcp.plugin_manage_warning'),
                    },
                    selectedScopes.includes('priv:manage') && {
                      testId: 'priv-manage-risk-warning',
                      text: t('mcp.priv_manage_warning'),
                    },
                  ].filter((item): item is { testId: string; text: string } => Boolean(item));
                  if (riskWarnings.length === 0) return null;
                  return (
                    <Alert variant="warning" className="p-3" data-testid="mcp-high-risk-warnings">
                      <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                      <AlertDescription className="flex flex-col gap-1">
                        {riskWarnings.map((item) => (
                          <div key={item.testId} data-testid={item.testId}>
                            {item.text}
                          </div>
                        ))}
                      </AlertDescription>
                    </Alert>
                  );
                })()}
              </FieldSet>

              <Field>
                <FieldLabel htmlFor="mcp-site-allowed-roots-input">
                  {t('mcp.allowed_roots')}
                </FieldLabel>
                <Input
                  id="mcp-site-allowed-roots-input"
                  size="sm"
                  className="font-mono"
                  data-testid="mcp-site-allowed-roots"
                  aria-invalid={permSubmitted && isUnrestrictedRootsBlocked ? true : undefined}
                  value={allowedRootsInput}
                  onChange={(e) => {
                    setAllowedRootsInput(e.target.value);
                    if (e.target.value.trim()) setAllowUnrestrictedRoots(false);
                  }}
                  placeholder={suggestedRoots[0] || '/var/www/html, /tmp'}
                />
                {needsFileRoots && (
                  <FieldDescription>{t('mcp.allowed_roots_guide')}</FieldDescription>
                )}
                {needsFileRoots && parsedAllowedRoots.length === 0 && (
                  <div className="mt-2 flex flex-col gap-2">
                    <Alert
                      id="mcp-unrestricted-roots-warning"
                      variant="destructive"
                      data-testid="mcp-unrestricted-roots-warning"
                    >
                      <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                      <AlertDescription>{t('mcp.unrestricted_roots_warning')}</AlertDescription>
                    </Alert>
                    <Field orientation="horizontal">
                      <Checkbox
                        id="mcp-allow-all-roots-check"
                        data-testid="mcp-allow-all-roots"
                        aria-describedby="mcp-unrestricted-roots-warning"
                        checked={allowUnrestrictedRoots}
                        onCheckedChange={(checked) => setAllowUnrestrictedRoots(checked)}
                      />
                      <FieldLabel
                        htmlFor="mcp-allow-all-roots-check"
                        className="font-normal text-destructive"
                      >
                        {t('mcp.allow_unrestricted_roots_confirm')}
                      </FieldLabel>
                    </Field>
                    {permSubmitted && isUnrestrictedRootsBlocked && (
                      <FieldError data-testid="mcp-roots-field-error">
                        {t('mcp.roots_required_toast')}
                      </FieldError>
                    )}
                  </div>
                )}
                {suggestedRoots.length > 0 && (
                  <div className="flex flex-wrap items-center gap-1 pt-1">
                    {suggestedRoots.map((r) => (
                      <Button
                        key={r}
                        type="button"
                        size="xs"
                        variant="ghost"
                        className="h-5 font-mono text-3xs text-muted-foreground hover:text-foreground"
                        onClick={() => appendSuggestedRoot(r)}
                      >
                        + {r}
                      </Button>
                    ))}
                  </div>
                )}
              </Field>

              <Field>
                <FieldLabel htmlFor="mcp-site-expires-input">{t('mcp.expires_at')}</FieldLabel>
                <Input
                  id="mcp-site-expires-input"
                  size="sm"
                  type="datetime-local"
                  aria-invalid={expiresAtInPast}
                  data-testid="mcp-site-expires-at"
                  value={expiresAt}
                  onChange={(e) => setExpiresAt(e.target.value)}
                />
                {expiresAtInPast && (
                  <FieldError data-testid="mcp-expires-field-error">{t('mcp.expired')}</FieldError>
                )}
                <div className="flex flex-wrap items-center gap-1 pt-1">
                  {[
                    { label: '+1h', hours: 1 },
                    { label: '+24h', hours: 24 },
                    { label: '+7d', hours: 24 * 7 },
                    { label: t('mcp.no_expiry'), hours: null },
                  ].map((preset) => (
                    <Button
                      key={preset.label}
                      type="button"
                      size="xs"
                      variant="ghost"
                      className="h-5 font-mono text-3xs text-muted-foreground hover:text-foreground"
                      onClick={() => setExpiryPresetHours(preset.hours)}
                    >
                      {preset.label}
                    </Button>
                  ))}
                </div>
              </Field>
            </FieldGroup>

            <DialogFooter>
              <Button type="button" variant="outline" size="sm" onClick={closeSitePermModal}>
                {t('common.cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                data-testid="mcp-site-perm-submit"
                disabled={busyAction === 'save-perm'}
              >
                {spinnerAction === 'save-perm' && <Spinner data-icon="inline-start" />}
                {t('mcp.save_auth')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <AlertDialog
        open={keyActionConfirm !== null}
        onOpenChange={(open) => {
          if (!open) setKeyActionConfirm(null);
        }}
      >
        <AlertDialogContent data-testid="mcp-key-action-confirm-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>
              {keyActionConfirm === 'rotate'
                ? t('mcp.rotate_key_confirm_title')
                : t('mcp.disable_key_confirm_title')}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {keyActionConfirm === 'rotate'
                ? t('mcp.rotate_key_confirm_desc')
                : t('mcp.disable_key_confirm_desc')}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel onClick={() => setKeyActionConfirm(null)}>
              {t('common.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              data-testid="mcp-key-action-confirm-btn"
              onClick={() => {
                const action = keyActionConfirm;
                setKeyActionConfirm(null);
                if (action === 'rotate') {
                  void handleRotateKey();
                } else if (action === 'disable') {
                  void handleToggleKeyStatus();
                }
              }}
            >
              {keyActionConfirm === 'rotate' ? t('mcp.rotate_key') : t('mcp.disable_key')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog
        open={Boolean(revokePermTarget)}
        onOpenChange={(open) => {
          if (!open && busyAction !== 'revoke-perm') setRevokePermTarget(null);
        }}
      >
        <AlertDialogContent data-testid="mcp-revoke-site-perm-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('mcp.revoke_perm_title', { name: revokePermTarget?.name || '' })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t('mcp.revoke_perm_desc', { name: revokePermTarget?.name || '' })}
            </AlertDialogDescription>
            {revokePermTarget?.endpoint && (
              <div
                className="font-mono text-2xs break-all text-muted-foreground"
                data-testid="mcp-revoke-site-perm-endpoint"
              >
                {revokePermTarget.endpoint}
              </div>
            )}
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel
              disabled={busyAction === 'revoke-perm'}
              onClick={() => setRevokePermTarget(null)}
            >
              {t('common.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={busyAction === 'revoke-perm'}
              data-testid="mcp-confirm-revoke-site-perm-btn"
              onClick={async () => {
                if (!revokePermTarget) return;
                const target = revokePermTarget;
                await handleRevokeSitePerm(target);
                setRevokePermTarget(null);
              }}
            >
              {busyAction === 'revoke-perm' && <Spinner data-icon="inline-start" />}
              {t('mcp.revoke')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog open={dismissKeyConfirmOpen} onOpenChange={setDismissKeyConfirmOpen}>
        <AlertDialogContent data-testid="mcp-dismiss-key-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('mcp.dismiss_uncopied_title')}</AlertDialogTitle>
            <AlertDialogDescription>{t('mcp.dismiss_uncopied_desc')}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel onClick={() => setDismissKeyConfirmOpen(false)}>
              {t('common.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              data-testid="confirm-dismiss-mcp-key-btn"
              onClick={() => {
                setDismissKeyConfirmOpen(false);
                setIssuedKey(null);
                setHasCopiedIssuedKey(false);
              }}
            >
              {t('mcp.dismiss_uncopied_confirm')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
};
