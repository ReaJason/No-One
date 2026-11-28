import type { PaginatedResponse, ServerPaginatedResponse } from "@/types/api";
import type { Project } from "@/types/project";
import type { ShellConnection } from "@/types/shell-connection";
import type { ActionFunctionArgs, LoaderFunctionArgs } from "react-router";

import { Plus } from "lucide-react";
import React, { use, useMemo } from "react";
import { Link, useLoaderData, useRevalidator } from "react-router";

import { createAuthFetch } from "@/api/api";
import { deleteShellConnection, getShellConnections, pingShell } from "@/api/shell-connection-api";
import { AuthRedirectErrorBoundary } from "@/components/auth-redirect-error-boundary";
import { DataTable } from "@/components/data-table/data-table";
import { DataTableSkeleton } from "@/components/data-table/data-table-skeleton";
import { DataTableToolbar } from "@/components/data-table/data-table-toolbar";
import { getShellColumns } from "@/components/shell/shell-columns";
import { ShellTransferButtons } from "@/components/shell/shell-transfer-buttons";
import { Button } from "@/components/ui/button";
import { useDataTable } from "@/hooks/use-data-table";
import { createBreadcrumb } from "@/lib/breadcrumb-utils";
import { loadShellConnectionSearchParams } from "@/lib/shell-connection-search-param";

async function getAllProject(authFetch: ReturnType<typeof createAuthFetch>) {
  const params: Record<string, any> = {
    page: 1,
    perPage: 1000,
    sortBy: "createdAt",
    sortOrder: "desc",
  };
  const response = await authFetch<ServerPaginatedResponse<Project>>("/projects", {
    query: { ...params, page: (params?.page ?? 1) - 1, pageSize: params?.perPage },
  });
  return {
    content: response.content,
    total: response.page.totalElements,
    page: response.page.number + 1,
    pageSize: response.page.size,
    totalPages: response.page.totalPages,
  }.content;
}

export async function clientLoader({ request, context }: LoaderFunctionArgs) {
  const params = await loadShellConnectionSearchParams(request);
  const authFetch = createAuthFetch(request, context);

  return {
    shellConnectionResponse: getShellConnections(params, authFetch),
    projectsResponse: getAllProject(authFetch),
  };
}

export async function clientAction({ request, context }: ActionFunctionArgs) {
  const formData = await request.formData();
  const intent = String(formData.get("intent") ?? "");
  if (intent !== "delete" && intent !== "ping") {
    return { errors: { general: "Unsupported action" } };
  }

  const shellIdRaw = formData.get("shellId");
  const shellId = Number(shellIdRaw);
  if (!Number.isInteger(shellId) || shellId <= 0) {
    return { errors: { general: "Invalid shell ID" } };
  }

  try {
    const authFetch = createAuthFetch(request, context);
    if (intent === "ping") {
      const ping = await pingShell(shellId, authFetch);
      return { success: true, ping };
    }

    await deleteShellConnection(shellId, authFetch);
    return { success: true };
  } catch (error: any) {
    return {
      errors: {
        general:
          error?.message ||
          (intent === "ping" ? "Ping failed" : "Failed to delete shell connection"),
      },
    };
  }
}

export const handle = createBreadcrumb(() => ({
  id: "shells",
  label: "All Shell Connections",
  to: "/shells",
}));

export default function ShellList() {
  const { shellConnectionResponse, projectsResponse } = useLoaderData() as {
    shellConnectionResponse: Promise<PaginatedResponse<ShellConnection>>;
    projectsResponse: Promise<Project[]>;
  };
  const revalidator = useRevalidator();
  const authFetch = useMemo(() => createAuthFetch(new Request(window.location.href)), []);

  return (
    <div className="container mx-auto max-w-7xl p-6">
      <div className="mb-8 flex items-center justify-between">
        <div>
          <h1 className="text-3xl font-bold text-foreground">Shell Connections</h1>
          <p className="mt-1 text-muted-foreground">Manage shell connections and remote access</p>
        </div>
        <div className="flex items-center gap-2">
          <ShellTransferButtons authFetch={authFetch} onImported={() => revalidator.revalidate()} />
          <Link to="/shells/create">
            <Button>
              <Plus className="mr-2 h-4 w-4" />
              Add Shell
            </Button>
          </Link>
        </div>
      </div>

      <AuthRedirectErrorBoundary>
        <React.Suspense
          fallback={
            <DataTableSkeleton
              columnCount={8}
              filterCount={2}
              cellWidths={["3rem", "20rem", "8rem", "10rem", "12rem", "10rem", "10rem", "3rem"]}
              shrinkZero
            />
          }
        >
          <ShellConnectionTable
            shellConnectionResponse={shellConnectionResponse}
            projectsResponse={projectsResponse}
            authFetch={authFetch}
          />
        </React.Suspense>
      </AuthRedirectErrorBoundary>
    </div>
  );
}

export function ShellConnectionTable({
  shellConnectionResponse,
  projectsResponse,
  authFetch,
}: {
  shellConnectionResponse: Promise<PaginatedResponse<ShellConnection>>;
  projectsResponse: Promise<Project[]>;
  authFetch: ReturnType<typeof createAuthFetch>;
}) {
  const shellConnectionResponseData = use(shellConnectionResponse);
  const projects = use(projectsResponse);

  const { projectMap, projectOptions } = useMemo(() => {
    const map = new Map<number, string>();
    const options: Array<{ label: string; value: string }> = [];
    for (const project of projects) {
      map.set(Number(project.id), project.name);
      options.push({ label: project.name, value: project.id });
    }
    return { projectMap: map, projectOptions: options };
  }, [projects]);

  const columns = useMemo(
    () => getShellColumns({ projectMap, projectOptions }),
    [projectMap, projectOptions],
  );

  const { table } = useDataTable({
    columns,
    data: shellConnectionResponseData.content,
    pageCount: shellConnectionResponseData.totalPages,
    initialState: {
      pagination: {
        pageIndex: shellConnectionResponseData.page - 1,
        pageSize: shellConnectionResponseData.pageSize,
      },
      columnPinning: { start: [], end: ["actions"] },
    },
    shallow: false,
    clearOnDefault: true,
  });
  return (
    <DataTable table={table}>
      <DataTableToolbar table={table}>
        {table.getSelectedRowModel().rows.length > 0 ? (
          <ShellTransferButtons
            authFetch={authFetch}
            selectedIds={table.getSelectedRowModel().rows.map((row) => Number(row.original.id))}
            exportLabel={`Export Selected (${table.getSelectedRowModel().rows.length})`}
            showImport={false}
          />
        ) : null}
      </DataTableToolbar>
    </DataTable>
  );
}
