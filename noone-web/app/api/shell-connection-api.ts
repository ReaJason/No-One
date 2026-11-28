import type { AuthFetch } from "@/api/api";
import type { PaginatedResponse, ServerPaginatedResponse } from "@/types/api";
import type {
  ShellConnection,
  ShellClientConfig,
  ShellConnectionSearchParams,
  ShellLanguage,
} from "@/types/shell-connection";
import type { FetchOptions } from "ofetch";

const baseUrl = "/shells";

export interface CreateShellConnectionRequest {
  name: string;
  url: string;
  staging?: boolean;
  shellType?: string;
  interfaceName?: string;
  language: ShellLanguage;
  group?: string;
  projectId?: number;
  profileId: number;
  loaderProfileId?: number;
  clientConfig?: ShellClientConfig;
}

export interface UpdateShellConnectionRequest {
  name?: string;
  url?: string;
  staging?: boolean;
  shellType?: string | null;
  interfaceName?: string | null;
  language: ShellLanguage;
  group?: string;
  projectId?: number | null;
  profileId: number;
  loaderProfileId?: number | null;
  clientConfig?: ShellClientConfig;
}

interface ShellConnectionRequestOptions {
  signal?: AbortSignal;
  options?: FetchOptions<"json", any>;
}

export async function getShellConnections(
  filters: ShellConnectionSearchParams = {},
  authFetch: AuthFetch,
): Promise<PaginatedResponse<ShellConnection>> {
  const {
    url,
    language,
    status,
    projectId,
    page = 1,
    perPage = 10,
    sortBy = "createdAt",
    sortOrder = "desc",
  } = filters;

  const params: Record<string, any> = {
    page,
    perPage,
    sortBy,
    sortOrder,
  };

  if (url) params.url = url;
  if (language) params.language = String(language).toLowerCase();
  if (status) params.status = String(status).toUpperCase();
  if (typeof projectId === "number" && Number.isFinite(projectId)) {
    params.projectId = projectId;
  }

  const response = await authFetch<ServerPaginatedResponse<ShellConnection>>(baseUrl, {
    query: { ...params, page: (params.page ?? 1) - 1, pageSize: params.perPage },
  });

  return mapPaginatedResponse(response);
}

export async function getShellConnectionById(
  id: number | string,
  authFetch: AuthFetch,
  requestOptions: ShellConnectionRequestOptions = {},
): Promise<ShellConnection> {
  const { signal, options } = requestOptions;
  return await authFetch<ShellConnection>(`${baseUrl}/${id}`, {
    ...options,
    signal,
  });
}

export async function createShellConnection(
  payload: CreateShellConnectionRequest,
  authFetch: AuthFetch,
): Promise<ShellConnection> {
  return await authFetch<ShellConnection>(baseUrl, {
    method: "POST",
    body: payload,
  });
}

export async function updateShellConnection(
  id: number | string,
  payload: UpdateShellConnectionRequest,
  authFetch: AuthFetch,
): Promise<ShellConnection> {
  return await authFetch<ShellConnection>(`${baseUrl}/${id}`, {
    method: "PUT",
    body: payload,
  });
}

export async function deleteShellConnection(
  id: number | string,
  authFetch: AuthFetch,
): Promise<void> {
  await authFetch(`${baseUrl}/${id}`, {
    method: "DELETE",
  });
}

export interface ShellTransferProfile {
  sourceId?: number;
  name: string;
  protocolType: string;
  identifier?: unknown;
  protocolConfig: unknown;
  requestTransformations?: string[] | null;
  responseTransformations?: string[] | null;
  passwordHash?: string;
}

export interface ShellTransferShell {
  sourceId?: number;
  name: string;
  url: string;
  staging: boolean;
  shellType?: string;
  interfaceName?: string;
  language: ShellLanguage;
  tags?: string;
  projectCode?: string;
  projectName?: string;
  profileName: string;
  loaderProfileName?: string;
  clientConfig?: ShellClientConfig;
  remark?: string;
}

export interface ShellTransferBundle {
  schemaVersion: number;
  exportedAt: string;
  containsSecrets: boolean;
  profiles: ShellTransferProfile[];
  shells: ShellTransferShell[];
}

export type ShellImportConflictStrategy = "SKIP" | "UPDATE" | "RENAME";

export interface ShellImportOptions {
  createMissingProfiles: boolean;
  conflictStrategy: ShellImportConflictStrategy;
}

export interface ShellImportRequest {
  schemaVersion: number;
  profiles: ShellTransferProfile[];
  shells: ShellTransferShell[];
  options: ShellImportOptions;
}

export interface ShellImportIssue {
  code: string;
  message: string;
  shellName?: string;
  profileName?: string;
}

export interface ShellImportPlan {
  name: string;
  url: string;
  action: string;
  projectCode?: string;
  profileName: string;
  loaderProfileName?: string;
}

export interface ShellImportPreview {
  valid: boolean;
  shellCount: number;
  profileCount: number;
  containsSecrets: boolean;
  issues: ShellImportIssue[];
  shells: ShellImportPlan[];
}

export interface ShellImportResult {
  name: string;
  action: string;
  id?: number;
  message?: string;
}

export interface ShellImportResponse {
  success: boolean;
  createdShells: number;
  updatedShells: number;
  skippedShells: number;
  createdProfiles: number;
  updatedProfiles: number;
  skippedProfiles: number;
  results: ShellImportResult[];
}

export async function exportShellConnections(
  ids: number[] | undefined,
  includeSecrets: boolean,
  authFetch: AuthFetch,
): Promise<ShellTransferBundle> {
  return await authFetch<ShellTransferBundle>(`${baseUrl}/export`, {
    method: "POST",
    body: { ids, includeSecrets },
  });
}

export async function previewShellImport(
  payload: ShellImportRequest,
  authFetch: AuthFetch,
): Promise<ShellImportPreview> {
  return await authFetch<ShellImportPreview>(`${baseUrl}/import/preview`, {
    method: "POST",
    body: payload,
  });
}

export async function importShellConnections(
  payload: ShellImportRequest,
  authFetch: AuthFetch,
): Promise<ShellImportResponse> {
  return await authFetch<ShellImportResponse>(`${baseUrl}/import`, {
    method: "POST",
    body: payload,
  });
}

export interface TestShellConfigRequest {
  url: string;
  staging?: boolean;
  shellType?: string;
  interfaceName?: string;
  language: ShellLanguage;
  profileId: number;
  loaderProfileId?: number;
  clientConfig?: ShellClientConfig;
}

export interface TestShellConfigResponse {
  connected: boolean;
  status: "CONNECTED" | "ERROR";
  error?: string;
  errorMessage?: string;
}

export interface TestShellConnectionResponse {
  connected: boolean;
  status: "CONNECTED" | "ERROR";
  error?: string;
  errorMessage?: string;
}

export interface InitCoreResponse {
  success: boolean;
  staging: boolean;
  skipped: boolean;
  durationMs: number;
  error?: string;
}

export interface PingShellResponse {
  connected: boolean;
  status: "CONNECTED" | "ERROR";
  latencyMs: number;
  recoveryAttempted: boolean;
  recovered: boolean;
  error?: string;
}

export async function testShellConfig(
  payload: TestShellConfigRequest,
  authFetch: AuthFetch,
): Promise<TestShellConfigResponse> {
  const response = await authFetch<unknown>(`${baseUrl}/test-config`, {
    method: "POST",
    body: payload,
  });

  if (!isTestShellConfigResponse(response)) {
    throw new Error(resolveErrorMessage(response, "Connection test failed"));
  }
  return response;
}

export async function testShellConnection(
  id: number | string,
  authFetch: AuthFetch,
  requestOptions: ShellConnectionRequestOptions = {},
): Promise<TestShellConnectionResponse> {
  const { signal, options } = requestOptions;
  const response = await authFetch<unknown>(`${baseUrl}/${id}/test`, {
    ...options,
    method: "POST",
    signal,
  });

  if (!isTestShellConnectionResponse(response)) {
    throw new Error(resolveErrorMessage(response, "Connection test failed"));
  }
  return response;
}

export async function initShellCore(
  id: number | string,
  authFetch: AuthFetch,
): Promise<InitCoreResponse> {
  return await authFetch<InitCoreResponse>(`${baseUrl}/${id}/init-core`, {
    method: "POST",
  });
}

export async function pingShell(
  id: number | string,
  authFetch: AuthFetch,
): Promise<PingShellResponse> {
  return await authFetch<PingShellResponse>(`${baseUrl}/${id}/ping`, {
    method: "POST",
  });
}

function mapPaginatedResponse<T>(response: ServerPaginatedResponse<T>): PaginatedResponse<T> {
  return {
    content: response.content,
    total: response.page.totalElements,
    page: response.page.number + 1,
    pageSize: response.page.size,
    totalPages: response.page.totalPages,
  };
}

function isTestShellConfigResponse(data: unknown): data is TestShellConfigResponse {
  if (!data || typeof data !== "object") {
    return false;
  }

  const candidate = data as Partial<TestShellConfigResponse>;
  return typeof candidate.connected === "boolean";
}

function isTestShellConnectionResponse(data: unknown): data is TestShellConnectionResponse {
  if (!data || typeof data !== "object") {
    return false;
  }

  const candidate = data as Partial<TestShellConnectionResponse>;
  return typeof candidate.connected === "boolean" && typeof candidate.status === "string";
}

function resolveErrorMessage(data: any, fallback: string): string {
  if (data && typeof data.error === "string" && data.error.trim()) {
    return data.error.trim();
  }
  if (data && typeof data.errorMessage === "string" && data.errorMessage.trim()) {
    return data.errorMessage.trim();
  }

  return fallback;
}
