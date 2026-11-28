"use client";

import type { AuthFetch } from "@/api/api";

import { AlertTriangle, Download, FileJson, Upload } from "lucide-react";
import { useCallback, useState } from "react";
import { toast } from "sonner";

import {
  exportShellConnections,
  importShellConnections,
  previewShellImport,
  type ShellImportConflictStrategy,
  type ShellImportPreview,
  type ShellImportRequest,
  type ShellTransferBundle,
} from "@/api/shell-connection-api";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";

interface ShellTransferButtonsProps {
  authFetch: AuthFetch;
  selectedIds?: number[];
  exportLabel?: string;
  showImport?: boolean;
  onImported?: () => void;
}

function isTransferBundle(value: unknown): value is ShellTransferBundle {
  if (!value || typeof value !== "object") return false;
  const candidate = value as Partial<ShellTransferBundle>;
  return (
    typeof candidate.schemaVersion === "number" &&
    Array.isArray(candidate.profiles) &&
    Array.isArray(candidate.shells)
  );
}

function errorMessage(error: unknown, fallback: string) {
  return error instanceof Error ? error.message : fallback;
}

export function ShellTransferButtons({
  authFetch,
  selectedIds = [],
  exportLabel = "Export All",
  showImport = true,
  onImported,
}: ShellTransferButtonsProps) {
  const [exportOpen, setExportOpen] = useState(false);
  const [includeSecrets, setIncludeSecrets] = useState(false);
  const [exporting, setExporting] = useState(false);
  const [exportError, setExportError] = useState<string | null>(null);

  const [importOpen, setImportOpen] = useState(false);
  const [bundle, setBundle] = useState<ShellTransferBundle | null>(null);
  const [fileName, setFileName] = useState("");
  const [createMissingProfiles, setCreateMissingProfiles] = useState(true);
  const [conflictStrategy, setConflictStrategy] = useState<ShellImportConflictStrategy>("SKIP");
  const [preview, setPreview] = useState<ShellImportPreview | null>(null);
  const [importing, setImporting] = useState(false);
  const [importError, setImportError] = useState<string | null>(null);

  const resetExport = useCallback(() => {
    setIncludeSecrets(false);
    setExportError(null);
  }, []);

  const resetImport = useCallback(() => {
    setBundle(null);
    setFileName("");
    setCreateMissingProfiles(true);
    setConflictStrategy("SKIP");
    setPreview(null);
    setImportError(null);
  }, []);

  const handleExport = useCallback(async () => {
    setExporting(true);
    setExportError(null);
    try {
      const result = await exportShellConnections(
        selectedIds.length > 0 ? selectedIds : undefined,
        includeSecrets,
        authFetch,
      );
      const blob = new Blob([JSON.stringify(result, null, 2)], {
        type: "application/json",
      });
      const url = URL.createObjectURL(blob);
      const anchor = document.createElement("a");
      anchor.href = url;
      anchor.download = `noone-shells-${new Date().toISOString().slice(0, 10)}.json`;
      anchor.click();
      URL.revokeObjectURL(url);
      toast.success(`Exported ${result.shells.length} shell connections`);
      setExportOpen(false);
      resetExport();
    } catch (error) {
      setExportError(errorMessage(error, "Failed to export shell connections"));
    } finally {
      setExporting(false);
    }
  }, [authFetch, includeSecrets, resetExport, selectedIds]);

  const handleFile = useCallback(async (file: File | undefined) => {
    if (!file) return;
    setImportError(null);
    setPreview(null);
    try {
      const parsed: unknown = JSON.parse(await file.text());
      if (!isTransferBundle(parsed)) {
        throw new Error("Invalid No-One shell transfer file");
      }
      setBundle(parsed);
      setFileName(file.name);
    } catch (error) {
      setBundle(null);
      setFileName("");
      setImportError(errorMessage(error, "Failed to read import file"));
    }
  }, []);

  const importRequest = useCallback((): ShellImportRequest | null => {
    if (!bundle) return null;
    return {
      schemaVersion: bundle.schemaVersion,
      profiles: bundle.profiles,
      shells: bundle.shells,
      options: { createMissingProfiles, conflictStrategy },
    };
  }, [bundle, conflictStrategy, createMissingProfiles]);

  const handlePreview = useCallback(async () => {
    const request = importRequest();
    if (!request) return;
    setImporting(true);
    setImportError(null);
    try {
      setPreview(await previewShellImport(request, authFetch));
    } catch (error) {
      setPreview(null);
      setImportError(errorMessage(error, "Failed to preview import"));
    } finally {
      setImporting(false);
    }
  }, [authFetch, importRequest]);

  const handleImport = useCallback(async () => {
    const request = importRequest();
    if (!request || !preview?.valid) return;
    setImporting(true);
    setImportError(null);
    try {
      const result = await importShellConnections(request, authFetch);
      toast.success(
        `Imported ${result.createdShells} shells, updated ${result.updatedShells}, skipped ${result.skippedShells}`,
      );
      setImportOpen(false);
      resetImport();
      onImported?.();
    } catch (error) {
      setImportError(errorMessage(error, "Failed to import shell connections"));
    } finally {
      setImporting(false);
    }
  }, [authFetch, importRequest, onImported, preview, resetImport]);

  return (
    <div className="flex items-center gap-2">
      <Dialog
        open={exportOpen}
        onOpenChange={(open) => {
          setExportOpen(open);
          if (!open) resetExport();
        }}
      >
        <DialogTrigger
          render={
            <Button variant="outline" size="sm">
              <Download className="mr-2 h-4 w-4" />
              {exportLabel}
            </Button>
          }
        />
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>Export Shell Connections</DialogTitle>
            <DialogDescription>
              Download a versioned JSON file containing Shell and Profile configuration.
            </DialogDescription>
          </DialogHeader>

          <div className="rounded-md border p-3 text-sm">
            {selectedIds.length > 0
              ? `${selectedIds.length} selected shell connections`
              : "All shell connections"}
          </div>

          <label className="flex items-start gap-3 rounded-md border p-3">
            <Checkbox
              checked={includeSecrets}
              onCheckedChange={(checked) => setIncludeSecrets(checked === true)}
            />
            <span className="space-y-1">
              <span className="block font-medium">Include sensitive configuration</span>
              <span className="block text-xs text-muted-foreground">
                Includes Profile password hashes, identifier values, client certificates and
                authentication headers. Keep the exported file secure.
              </span>
            </span>
          </label>

          {exportError ? <p className="text-sm text-destructive">{exportError}</p> : null}

          <DialogFooter>
            <DialogClose render={<Button variant="outline">Cancel</Button>} />
            <Button onClick={handleExport} disabled={exporting}>
              <Download className="mr-2 h-4 w-4" />
              {exporting ? "Exporting..." : "Export JSON"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {showImport ? (
        <Dialog
          open={importOpen}
          onOpenChange={(open) => {
            setImportOpen(open);
            if (!open) resetImport();
          }}
        >
          <DialogTrigger
            render={
              <Button variant="outline" size="sm">
                <Upload className="mr-2 h-4 w-4" />
                Import
              </Button>
            }
          />
          <DialogContent className="sm:max-w-2xl">
            <DialogHeader>
              <DialogTitle>Import Shell Connections</DialogTitle>
              <DialogDescription>
                Select a No-One JSON export, preview project and Profile mappings, then confirm.
              </DialogDescription>
            </DialogHeader>

            <Field>
              <FieldLabel htmlFor="shell-transfer-file">Transfer file</FieldLabel>
              <input
                id="shell-transfer-file"
                type="file"
                accept=".json,application/json"
                className="block w-full rounded-md border border-input px-3 py-2 text-sm"
                onChange={(event) => {
                  const file = event.target.files?.[0];
                  event.currentTarget.value = "";
                  void handleFile(file);
                }}
              />
              {fileName ? (
                <FieldDescription className="flex items-center gap-2">
                  <FileJson className="h-4 w-4" />
                  {fileName}
                </FieldDescription>
              ) : null}
            </Field>

            {bundle ? (
              <>
                <div className="flex flex-wrap items-center gap-2 text-sm">
                  <Badge variant="secondary">{bundle.shells.length} shells</Badge>
                  <Badge variant="secondary">{bundle.profiles.length} profiles</Badge>
                  {bundle.containsSecrets || preview?.containsSecrets ? (
                    <Badge variant="destructive" className="gap-1">
                      <AlertTriangle className="h-3 w-3" />
                      Contains secrets
                    </Badge>
                  ) : null}
                </div>

                <div className="grid gap-4 sm:grid-cols-2">
                  <label className="flex items-start gap-3 rounded-md border p-3">
                    <Checkbox
                      checked={createMissingProfiles}
                      onCheckedChange={(checked) => {
                        setCreateMissingProfiles(checked === true);
                        setPreview(null);
                      }}
                    />
                    <span className="space-y-1">
                      <span className="block font-medium">Create missing Profiles</span>
                      <span className="block text-xs text-muted-foreground">
                        Requires password hashes in the transfer file.
                      </span>
                    </span>
                  </label>

                  <Field>
                    <FieldLabel>Conflict strategy</FieldLabel>
                    <Select
                      value={conflictStrategy}
                      onValueChange={(value) => {
                        setConflictStrategy(value as ShellImportConflictStrategy);
                        setPreview(null);
                      }}
                    >
                      <SelectTrigger>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="SKIP">Skip existing</SelectItem>
                        <SelectItem value="UPDATE">Update existing</SelectItem>
                        <SelectItem value="RENAME">Import as renamed copies</SelectItem>
                      </SelectContent>
                    </Select>
                  </Field>
                </div>

                <Button
                  variant="outline"
                  onClick={handlePreview}
                  disabled={importing || bundle.shells.length === 0}
                >
                  {preview ? "Refresh Preview" : "Preview Import"}
                </Button>

                {preview ? (
                  <div className="max-h-72 space-y-3 overflow-auto rounded-md border p-3">
                    <div className="flex items-center gap-2">
                      <Badge variant={preview.valid ? "secondary" : "destructive"}>
                        {preview.valid ? "Ready to import" : "Import blocked"}
                      </Badge>
                      <span className="text-xs text-muted-foreground">
                        {preview.issues.length} issue(s)
                      </span>
                    </div>
                    {preview.issues.map((issue, index) => (
                      <p key={`${issue.code}-${index}`} className="text-sm text-destructive">
                        {issue.shellName ? `${issue.shellName}: ` : ""}
                        {issue.message}
                      </p>
                    ))}
                    {preview.shells.map((shell, index) => (
                      <div
                        key={`${shell.name}-${index}`}
                        className="flex items-center justify-between gap-3 border-t pt-2 text-sm first:border-t-0 first:pt-0"
                      >
                        <span className="min-w-0 truncate">{shell.name}</span>
                        <Badge variant="outline">{shell.action}</Badge>
                      </div>
                    ))}
                  </div>
                ) : null}
              </>
            ) : null}

            {importError ? <p className="text-sm text-destructive">{importError}</p> : null}

            <DialogFooter>
              <DialogClose render={<Button variant="outline">Cancel</Button>} />
              <Button onClick={handleImport} disabled={!preview?.valid || importing}>
                <Upload className="mr-2 h-4 w-4" />
                {importing ? "Importing..." : "Confirm Import"}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      ) : null}
    </div>
  );
}
