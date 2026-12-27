import React, { useRef } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowDown01Icon,
  ArrowRight01Icon,
  Copy01Icon,
  Download01Icon,
  Layers01Icon,
  PlayIcon,
  PuzzleIcon,
  RefreshIcon,
  Settings01Icon,
  Tick02Icon,
  Upload01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { formatBytes } from '@/components/diagnostics/formatters';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible';
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Kbd } from '@/components/ui/kbd';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { useI18n } from '@/lib/i18n';
import {
  canSendSnippetToBytecode,
  formatJavaMajorVersion,
  type ClassHeaderInfo,
  type SnippetHandoffArtifact,
} from '@/lib/java/javaExecHelpers';
import { JAVA_EXEC_RECIPES } from '@/lib/java/javaRecipes';
import type { JavaJARHandle, JavaSnippetCompileData } from '@/types';

import type { JavaExecWorkbenchParentMode } from './useJavaExecRunner';

export interface ActiveRunOutputView {
  className?: string;
  method?: string;
  parentKind?: string;
  result?: string;
  stdout: string;
  stderr: string;
  stdoutTruncated: boolean;
  stderrTruncated: boolean;
  exceptionClass?: string;
  exceptionMessage?: string;
  stackTrace?: string;
  timedOut?: boolean;
  truncated?: boolean;
  chunkedUpload?: boolean;
}

interface JavaExecCodePanelProps {
  controlsDisabled: boolean;
  offlineCachedMode: boolean;
  codeMode: 'source' | 'bytecode';
  onCodeModeChange: (mode: 'source' | 'bytecode') => void;
  codeDragActive: boolean;
  onCodeDragActiveChange: (active: boolean) => void;
  codeSource: string;
  onCodeSourceChange: (value: string) => void;
  codeSourceFileName: string;
  hasLiveObjectHandle: boolean;
  objectHandle: string;
  onClearObjectHandle: () => void;
  selectedRecipeId: string;
  onApplyRecipe: (recipeId: string) => void;
  onOpenSaveScriptDialog: () => void;
  estimatedBytecodeLen: number;
  bcPrefill: { artifactId: string; className: string } | null;
  onClearBcPrefill: () => void;
  bcEncoding: 'b64' | 'hex';
  onBcEncodingChange: (enc: 'b64' | 'hex') => void;
  bcPayload: string;
  onBcPayloadChange: (val: string) => void;
  bcFileLabel: string;
  derivedHeader: ClassHeaderInfo | null;
  bcClassName: string;
  onBcClassNameChange: (val: string) => void;
  envOpen: boolean;
  onEnvOpenChange: (open: boolean) => void;
  parentSummaryLabel: string;
  targetRelease: string;
  onTargetReleaseChange: (val: string) => void;
  recommendedRel: number;
  timeoutMS: string;
  onTimeoutMSChange: (val: string) => void;
  methodName: string;
  onMethodNameChange: (val: string) => void;
  parentMode: JavaExecWorkbenchParentMode;
  effectiveParentMode: JavaExecWorkbenchParentMode;
  onParentModeChange: (mode: JavaExecWorkbenchParentMode) => void;
  jarHandles: JavaJARHandle[];
  selectedJarIds: string[];
  onToggleJarSelection: (jarId: string) => void;
  manualJarIds: string;
  onManualJarIdsChange: (val: string) => void;
  parentLoaderId: string;
  onParentLoaderIdChange: (val: string) => void;
  onRefreshJarHandles: () => Promise<void>;
  autoStub: boolean;
  onAutoStubChange: (val: boolean) => void;
  argsText: string;
  onArgsTextChange: (val: string) => void;
  paramsText: string;
  onParamsTextChange: (val: string) => void;
  paramsError?: string;
  resolvedParentError?: string;
  mountingJar: boolean;
  runningPluginId: string | null;
  canRunCurrent: boolean;
  runShortcutLabel: string;
  activeRunOutput: ActiveRunOutputView | null;
  activeCompile: JavaSnippetCompileData | null;
  snippetArtifact: SnippetHandoffArtifact | null;
  copiedKey: string | null;
  onEditorKeyDown: (e: React.KeyboardEvent) => void;
  onCodeFileLoaded: (file: File) => Promise<void>;
  onCompileSource: () => Promise<unknown>;
  onMountMemoryJar: () => Promise<void>;
  onPrimaryExecute: () => void;
  onCopyText: (key: string, value: string) => Promise<void>;
  onDownloadArtifact: (artifact: SnippetHandoffArtifact, className?: string) => Promise<void>;
  onInspectInBytecode: () => void;
}

export const JavaExecCodePanel: React.FC<JavaExecCodePanelProps> = ({
  controlsDisabled,
  offlineCachedMode,
  codeMode,
  onCodeModeChange,
  codeDragActive,
  onCodeDragActiveChange,
  codeSource,
  onCodeSourceChange,
  codeSourceFileName,
  hasLiveObjectHandle,
  objectHandle,
  onClearObjectHandle,
  selectedRecipeId,
  onApplyRecipe,
  onOpenSaveScriptDialog,
  estimatedBytecodeLen,
  bcPrefill,
  onClearBcPrefill,
  bcEncoding,
  onBcEncodingChange,
  bcPayload,
  onBcPayloadChange,
  bcFileLabel,
  derivedHeader,
  bcClassName,
  onBcClassNameChange,
  envOpen,
  onEnvOpenChange,
  parentSummaryLabel,
  targetRelease,
  onTargetReleaseChange,
  recommendedRel,
  timeoutMS,
  onTimeoutMSChange,
  methodName,
  onMethodNameChange,
  parentMode,
  effectiveParentMode,
  onParentModeChange,
  jarHandles,
  selectedJarIds,
  onToggleJarSelection,
  manualJarIds,
  onManualJarIdsChange,
  parentLoaderId,
  onParentLoaderIdChange,
  onRefreshJarHandles,
  autoStub,
  onAutoStubChange,
  argsText,
  onArgsTextChange,
  paramsText,
  onParamsTextChange,
  paramsError,
  resolvedParentError,
  mountingJar,
  runningPluginId,
  canRunCurrent,
  runShortcutLabel,
  activeRunOutput,
  activeCompile,
  snippetArtifact,
  copiedKey,
  onEditorKeyDown,
  onCodeFileLoaded,
  onCompileSource,
  onMountMemoryJar,
  onPrimaryExecute,
  onCopyText,
  onDownloadArtifact,
  onInspectInBytecode,
}) => {
  const { t } = useI18n();
  const codeFileInputRef = useRef<HTMLInputElement | null>(null);

  const handleCodeFileInputChange = (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = '';
    if (file) void onCodeFileLoaded(file);
  };

  return (
    <section
      className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4"
      data-testid="java-exec-code-panel"
      onKeyDown={onEditorKeyDown}
      onDragOver={(e) => {
        e.preventDefault();
        if (!controlsDisabled) onCodeDragActiveChange(true);
      }}
      onDragLeave={() => onCodeDragActiveChange(false)}
      onDrop={(e) => {
        e.preventDefault();
        onCodeDragActiveChange(false);
        if (controlsDisabled) return;
        const file = e.dataTransfer.files?.[0];
        if (file) void onCodeFileLoaded(file);
      }}
    >
      {/* Editor Header: Inline Source/Bytecode Switch + File Import */}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <SegmentedControl
            size="sm"
            value={codeMode}
            disabled={controlsDisabled}
            onValueChange={(v) => onCodeModeChange(v === 'bytecode' ? 'bytecode' : 'source')}
          >
            <SegmentedControlItem value="source" data-testid="java-exec-code-mode-source">
              {t('je.code_mode_source')}
            </SegmentedControlItem>
            <SegmentedControlItem value="bytecode" data-testid="java-exec-code-mode-bytecode">
              {t('je.code_mode_bytecode')}
            </SegmentedControlItem>
          </SegmentedControl>

          <input
            ref={codeFileInputRef}
            type="file"
            accept=".java,.class"
            className="hidden"
            disabled={controlsDisabled}
            onChange={handleCodeFileInputChange}
            data-testid="java-exec-code-file-input"
          />
          <Button
            type="button"
            size="sm"
            variant="outline"
            disabled={controlsDisabled}
            onClick={() => codeFileInputRef.current?.click()}
          >
            <HugeiconsIcon icon={Upload01Icon} strokeWidth={2} data-icon="inline-start" />
            {t('je.code_import_file')}
          </Button>

          {hasLiveObjectHandle && (
            <div
              className="flex items-center gap-2 rounded-md border border-border bg-muted px-2 py-1 text-xs"
              data-testid="java-exec-object-handle-badge"
            >
              <span className="font-mono text-foreground">
                {t('je.object_handle_bound', { handle: objectHandle.trim() })}
              </span>
              <Button
                type="button"
                size="xs"
                variant="ghost"
                disabled={controlsDisabled}
                data-testid="java-exec-object-handle-clear"
                onClick={onClearObjectHandle}
              >
                {t('je.object_handle_clear')}
              </Button>
            </div>
          )}

          {codeMode === 'source' && (
            <>
              <NativeSelect
                size="sm"
                className="w-56"
                aria-label={t('je.recipes_select_aria')}
                data-testid="java-exec-recipe-select"
                disabled={controlsDisabled}
                value={selectedRecipeId}
                onChange={(e) => onApplyRecipe(e.target.value)}
              >
                <NativeSelectOption value="">
                  {t('je.recipes_select_placeholder')}
                </NativeSelectOption>
                {JAVA_EXEC_RECIPES.map((recipe) => (
                  <NativeSelectOption key={recipe.id} value={recipe.id}>
                    {t(recipe.nameKey)}
                  </NativeSelectOption>
                ))}
              </NativeSelect>

              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={!codeSource.trim()}
                data-testid="java-exec-save-script-plugin-btn"
                onClick={onOpenSaveScriptDialog}
              >
                <HugeiconsIcon icon={PuzzleIcon} strokeWidth={2} data-icon="inline-start" />
                <span>{t('je.save_script_plugin_btn')}</span>
              </Button>
            </>
          )}

          {codeMode === 'source' && codeSourceFileName && (
            <Badge variant="outline" className="font-mono text-2xs">
              <span className="truncate">{codeSourceFileName}</span>
            </Badge>
          )}
          {codeMode === 'bytecode' && estimatedBytecodeLen > 512 * 1024 && (
            <Badge variant="secondary" className="font-mono text-2xs">
              <span className="truncate">
                {t('je.chunked_badge', { size: formatBytes(estimatedBytecodeLen) })}
              </span>
            </Badge>
          )}
        </div>

        <span className="text-2xs text-muted-foreground">{t('je.code_drop_hint')}</span>
      </div>

      {/* Editor Surface */}
      <div
        className={cn(
          'flex flex-col gap-3 rounded-lg border p-3 transition-colors',
          codeDragActive ? 'border-primary bg-primary/5' : 'border-border/70 bg-background/60'
        )}
      >
        {codeMode === 'source' ? (
          <Field>
            <FieldLabel htmlFor="je-code-editor">{t('je.code_editor_label')}</FieldLabel>
            <Textarea
              id="je-code-editor"
              rows={12}
              className="font-mono text-xs"
              disabled={controlsDisabled}
              value={codeSource}
              onChange={(e) => onCodeSourceChange(e.target.value)}
              placeholder={t('je.code_editor_ph')}
              data-testid="java-exec-code-editor"
            />
          </Field>
        ) : (
          <FieldGroup>
            {bcPrefill && (
              <div className="flex items-center justify-between gap-2 rounded-lg border border-primary/30 bg-primary/5 px-3 py-2 text-xs">
                <span className="truncate font-mono">
                  {t('je.prefilled_from_snippet', {
                    artifactId: bcPrefill.artifactId,
                    className: bcPrefill.className,
                  })}
                </span>
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  disabled={controlsDisabled}
                  onClick={onClearBcPrefill}
                >
                  {t('je.clear_prefill')}
                </Button>
              </div>
            )}

            <Field>
              <div className="flex items-center justify-between gap-2">
                <FieldLabel htmlFor="je-bc-payload">{t('je.class_bytes')}</FieldLabel>
                <SegmentedControl
                  size="sm"
                  disabled={controlsDisabled}
                  value={bcEncoding}
                  onValueChange={(v) => onBcEncodingChange(v === 'hex' ? 'hex' : 'b64')}
                >
                  <SegmentedControlItem value="b64">{t('je.encoding_b64')}</SegmentedControlItem>
                  <SegmentedControlItem value="hex">{t('je.encoding_hex')}</SegmentedControlItem>
                </SegmentedControl>
              </div>
              <Textarea
                id="je-bc-payload"
                rows={6}
                className="font-mono text-xs"
                disabled={controlsDisabled}
                value={bcPayload}
                onChange={(e) => onBcPayloadChange(e.target.value)}
                placeholder={bcEncoding === 'hex' ? 'cafebabe00000034...' : 'yv66vgAAADQ...'}
                data-testid="java-exec-bytecode-payload"
              />
              {(bcFileLabel || derivedHeader) && (
                <FieldDescription className="font-mono text-2xs">
                  {bcFileLabel ? `${bcFileLabel} · ` : ''}
                  {derivedHeader
                    ? derivedHeader.valid
                      ? t('je.class_header_valid', {
                          release: derivedHeader.javaRelease,
                          major: String(derivedHeader.majorVersion),
                        })
                      : t('je.class_header_invalid_magic', {
                          magic: derivedHeader.magic || '?',
                        })
                    : ''}
                </FieldDescription>
              )}
            </Field>

            <Field>
              <FieldLabel htmlFor="je-bc-class">{t('je.class_name')}</FieldLabel>
              <Input
                id="je-bc-class"
                size="sm"
                className="font-mono"
                disabled={controlsDisabled}
                value={bcClassName}
                onChange={(e) => onBcClassNameChange(e.target.value)}
                placeholder={t('je.class_name_ph')}
              />
            </Field>
          </FieldGroup>
        )}
      </div>

      {/* Collapsible Execution Environment & Parameters Bar */}
      <Collapsible open={envOpen} onOpenChange={onEnvOpenChange}>
        <div className="flex flex-col gap-2 rounded-lg border border-border bg-muted/20 p-3">
          <CollapsibleTrigger
            className="flex w-full flex-wrap items-center justify-between gap-2 text-left text-xs"
            data-testid="java-exec-env-toggle"
          >
            <div className="flex items-center gap-2 font-medium text-foreground">
              <HugeiconsIcon
                icon={envOpen ? ArrowDown01Icon : ArrowRight01Icon}
                strokeWidth={2}
                className="size-4 shrink-0 text-muted-foreground"
              />
              <HugeiconsIcon
                icon={Settings01Icon}
                strokeWidth={2}
                className="size-4 shrink-0 text-muted-foreground"
              />
              <span>{t('je.code_env_toggle')}</span>
            </div>
            <div className="flex flex-wrap items-center gap-1">
              <Badge variant="outline" className="font-mono text-3xs">
                <span className="truncate">{parentSummaryLabel}</span>
              </Badge>
              {codeMode === 'source' && (
                <Badge variant="outline" className="font-mono text-3xs">
                  <span className="truncate">
                    {targetRelease === 'auto'
                      ? t('je.target_auto', { release: String(recommendedRel) })
                      : t('je.java_release_option', { release: targetRelease })}
                  </span>
                </Badge>
              )}
              <Badge variant="outline" className="font-mono text-3xs">
                <span className="truncate">{timeoutMS}ms</span>
              </Badge>
              {methodName.trim() && (
                <Badge variant="secondary" className="font-mono text-3xs">
                  <span className="truncate">#{methodName.trim()}</span>
                </Badge>
              )}
            </div>
          </CollapsibleTrigger>

          <CollapsibleContent>
            <div className="flex flex-col gap-3 border-t border-border/60 pt-3">
              {/* Parent ClassLoader */}
              <Field>
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <FieldLabel>{t('je.parent_loader')}</FieldLabel>
                  {parentMode === 'jars' && (
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      disabled={controlsDisabled}
                      onClick={() => void onRefreshJarHandles()}
                    >
                      <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                      {t('je.jar_refresh_handles')}
                    </Button>
                  )}
                </div>
                <SegmentedControl
                  size="sm"
                  disabled={controlsDisabled}
                  value={effectiveParentMode}
                  onValueChange={(next) => {
                    onParentModeChange(next);
                    if (next === 'jars' && jarHandles.length === 0 && !offlineCachedMode) {
                      void onRefreshJarHandles();
                    }
                  }}
                >
                  <SegmentedControlItem value="tccl" data-testid="java-exec-parent-tccl">
                    {t('je.parent_tccl_short')}
                  </SegmentedControlItem>
                  <SegmentedControlItem value="system" data-testid="java-exec-parent-system">
                    {t('je.parent_system_short')}
                  </SegmentedControlItem>
                  <SegmentedControlItem value="jdk_only" data-testid="java-exec-parent-jdk-only">
                    {t('je.parent_jdk_only_short')}
                  </SegmentedControlItem>
                  <SegmentedControlItem value="jars" data-testid="java-exec-parent-jars">
                    {t('je.parent_jars_label')}
                  </SegmentedControlItem>
                  <SegmentedControlItem value="loader" data-testid="java-exec-parent-loader">
                    {t('je.parent_loader_id_tab')}
                  </SegmentedControlItem>
                  {hasLiveObjectHandle && (
                    <SegmentedControlItem value="object" data-testid="java-exec-parent-object">
                      {t('je.parent_object_short')}
                    </SegmentedControlItem>
                  )}
                </SegmentedControl>
              </Field>

              {effectiveParentMode === 'jars' && (
                <div className="flex flex-col gap-2">
                  {jarHandles.length > 0 ? (
                    <div
                      className="flex flex-wrap items-center gap-2"
                      data-testid="java-exec-parent-jar-chips"
                    >
                      {jarHandles.map((h) => {
                        const selected = selectedJarIds.includes(h.jar_id);
                        return (
                          <button
                            key={h.jar_id}
                            type="button"
                            disabled={controlsDisabled}
                            aria-pressed={selected}
                            data-testid={`java-exec-parent-jar-chip-${h.jar_id}`}
                            onClick={() => onToggleJarSelection(h.jar_id)}
                            className={cn(
                              'inline-flex items-center gap-1 rounded-md border px-2 py-1 font-mono text-2xs transition-colors',
                              selected
                                ? 'border-primary bg-primary/10 text-foreground'
                                : 'border-border bg-background text-muted-foreground hover:bg-muted'
                            )}
                          >
                            {selected && (
                              <HugeiconsIcon
                                icon={Tick02Icon}
                                strokeWidth={2}
                                className="size-3 shrink-0 text-primary"
                              />
                            )}
                            <span>{h.label || h.jar_id}</span>
                            <span className="text-3xs text-muted-foreground">({h.jar_id})</span>
                          </button>
                        );
                      })}
                    </div>
                  ) : (
                    <p className="text-2xs text-muted-foreground">{t('je.parent_jars_empty')}</p>
                  )}
                  <Input
                    size="sm"
                    className="font-mono"
                    disabled={controlsDisabled}
                    value={manualJarIds}
                    onChange={(e) => onManualJarIdsChange(e.target.value)}
                    placeholder={t('je.parent_jars_manual_ph')}
                    aria-label={t('je.parent_jar_id_label')}
                    data-testid="java-exec-parent-jar-manual"
                  />
                </div>
              )}

              {effectiveParentMode === 'loader' && (
                <Field>
                  <FieldLabel htmlFor="je-parent-loader-id">
                    {t('je.parent_loader_id_label')}
                  </FieldLabel>
                  <Input
                    id="je-parent-loader-id"
                    size="sm"
                    className="font-mono"
                    disabled={controlsDisabled}
                    value={parentLoaderId}
                    onChange={(e) => {
                      if (parentMode === 'object') {
                        onParentModeChange('loader');
                      }
                      onParentLoaderIdChange(e.target.value);
                    }}
                    placeholder={t('je.parent_loader_id_ph')}
                    data-testid="java-exec-parent-loader-id"
                  />
                </Field>
              )}

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                {codeMode === 'source' && (
                  <Field>
                    <FieldLabel htmlFor="je-target-release">{t('je.target_release')}</FieldLabel>
                    <NativeSelect
                      id="je-target-release"
                      size="sm"
                      className="w-full font-mono"
                      data-testid="java-exec-target-release"
                      disabled={controlsDisabled}
                      value={targetRelease}
                      onChange={(e) => onTargetReleaseChange(e.target.value)}
                    >
                      <NativeSelectOption value="auto">
                        {t('je.target_auto', { release: String(recommendedRel) })}
                      </NativeSelectOption>
                      {[5, 6, 7, 8, 11, 17, 21, 25].map((rel) => (
                        <NativeSelectOption key={rel} value={String(rel)}>
                          {t('je.java_release_option', { release: String(rel) })}
                        </NativeSelectOption>
                      ))}
                    </NativeSelect>
                  </Field>
                )}

                <Field>
                  <FieldLabel htmlFor="je-timeout">{t('je.timeout_ms')}</FieldLabel>
                  <Input
                    id="je-timeout"
                    size="sm"
                    className="font-mono"
                    disabled={controlsDisabled}
                    value={timeoutMS}
                    onChange={(e) => onTimeoutMSChange(e.target.value)}
                  />
                </Field>

                <Field className={codeMode === 'bytecode' ? 'sm:col-span-2' : undefined}>
                  <FieldLabel htmlFor="je-method">{t('je.method_name')}</FieldLabel>
                  <Input
                    id="je-method"
                    size="sm"
                    className="font-mono"
                    disabled={controlsDisabled}
                    value={methodName}
                    onChange={(e) => onMethodNameChange(e.target.value)}
                    placeholder={t('je.method_auto_ph')}
                    data-testid="java-exec-method-input"
                  />
                </Field>
              </div>

              {codeMode === 'source' && (
                <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border/60 bg-background px-3 py-2">
                  <div className="flex flex-col gap-1">
                    <span className="text-xs font-medium text-foreground">
                      {t('je.auto_stub_label')}
                    </span>
                    <span className="text-2xs text-muted-foreground">{t('je.auto_stub_hint')}</span>
                  </div>
                  <Switch
                    aria-label={t('je.auto_stub_label')}
                    checked={autoStub}
                    onCheckedChange={onAutoStubChange}
                    disabled={controlsDisabled}
                    data-testid="java-exec-auto-stub-switch"
                  />
                </div>
              )}

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field>
                  <FieldLabel htmlFor="je-args">{t('je.snippet_args')}</FieldLabel>
                  <Textarea
                    id="je-args"
                    rows={2}
                    className="font-mono text-xs"
                    disabled={controlsDisabled}
                    value={argsText}
                    onChange={(e) => onArgsTextChange(e.target.value)}
                  />
                </Field>

                {codeMode === 'source' && (
                  <Field>
                    <FieldLabel htmlFor="je-params">{t('je.params_json_or_kv')}</FieldLabel>
                    <Textarea
                      id="je-params"
                      rows={2}
                      className="font-mono text-xs"
                      disabled={controlsDisabled}
                      value={paramsText}
                      onChange={(e) => onParamsTextChange(e.target.value)}
                      placeholder={t('je.params_json_or_kv_ph')}
                      data-testid="java-exec-params-input"
                    />
                    {paramsError && (
                      <FieldDescription className="text-destructive">
                        {t('je.params_invalid_json')}
                      </FieldDescription>
                    )}
                  </Field>
                )}
              </div>
            </div>
          </CollapsibleContent>
        </div>
      </Collapsible>

      {/* Primary & Secondary Action Buttons */}
      <div className="flex flex-wrap items-center justify-end gap-2">
        {codeMode === 'source' && (
          <>
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={controlsDisabled || !codeSource.trim() || Boolean(resolvedParentError)}
              onClick={() => void onCompileSource()}
              data-testid="java-exec-code-compile-btn"
            >
              {t('je.compile_only')}
            </Button>
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={controlsDisabled || !codeSource.trim() || Boolean(resolvedParentError)}
              onClick={() => void onMountMemoryJar()}
              data-testid="java-exec-mount-jar-btn"
            >
              <HugeiconsIcon icon={Layers01Icon} strokeWidth={2} data-icon="inline-start" />
              {mountingJar ? t('je.mounting_jar') : t('je.mount_memory_jar')}
            </Button>
          </>
        )}
        <Button
          type="button"
          size="sm"
          disabled={!canRunCurrent}
          onClick={onPrimaryExecute}
          data-testid="java-exec-code-run-btn"
        >
          <HugeiconsIcon icon={PlayIcon} strokeWidth={2} data-icon="inline-start" />
          <span>
            {runningPluginId === 'java.snippet' || runningPluginId === 'java.bytecode'
              ? t('je.running')
              : codeMode === 'source'
                ? t('je.compile_and_run')
                : t('je.run_bytecode')}
          </span>
          <Kbd className="ms-1 border-primary-foreground/30 bg-primary-foreground/15 text-primary-foreground">
            {runShortcutLabel}
          </Kbd>
        </Button>
      </div>

      {/* Result Panel */}
      {activeRunOutput && (
        <div
          className="flex flex-col gap-2 rounded-lg border border-border bg-muted/30 p-3 text-xs"
          data-testid="java-exec-code-result"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-semibold text-foreground">{t('je.result_title')}</span>
              {activeRunOutput.className && (
                <code className="font-mono text-2xs text-muted-foreground">
                  {activeRunOutput.className}
                  {activeRunOutput.method ? `#${activeRunOutput.method}` : ''}
                </code>
              )}
              {activeRunOutput.parentKind && (
                <Badge variant="outline" className="font-mono text-3xs">
                  <span className="truncate">{activeRunOutput.parentKind}</span>
                </Badge>
              )}
              {activeRunOutput.chunkedUpload && (
                <Badge variant="secondary" className="text-3xs">
                  <span className="truncate">{t('je.chunked_label')}</span>
                </Badge>
              )}
              {activeRunOutput.timedOut && (
                <Badge variant="destructive" className="text-3xs">
                  <span className="truncate">{t('je.timed_out_badge')}</span>
                </Badge>
              )}
              {activeRunOutput.truncated && (
                <Badge variant="destructive" className="text-3xs">
                  <span className="truncate">{t('je.truncated_badge')}</span>
                </Badge>
              )}
            </div>
            {activeRunOutput.result !== undefined && activeRunOutput.result !== '' && (
              <Button
                type="button"
                size="xs"
                variant="ghost"
                onClick={() => void onCopyText('result', activeRunOutput.result ?? '')}
              >
                <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                {copiedKey === 'result' ? t('je.copied_output') : t('je.copy_output')}
              </Button>
            )}
          </div>

          {activeRunOutput.result !== undefined && activeRunOutput.result !== '' && (
            <div className="flex flex-col gap-1">
              <span className="text-2xs font-medium text-muted-foreground">
                {t('je.result_return_value')}
              </span>
              <pre className="whitespace-pre-wrap break-all rounded-md bg-background p-2 font-mono text-xs text-foreground">
                {activeRunOutput.result}
              </pre>
            </div>
          )}

          <div className="grid grid-cols-1 gap-2 md:grid-cols-2">
            <div
              className="flex flex-col gap-1 rounded-md border border-border/60 bg-background/70 p-2"
              data-testid="java-exec-result-stdout"
            >
              <div className="flex items-center justify-between gap-2">
                <div className="flex items-center gap-2">
                  <span className="font-mono text-3xs font-medium text-muted-foreground">
                    {t('je.result_stdout')}
                  </span>
                  {activeRunOutput.stdoutTruncated && (
                    <Badge variant="destructive" className="text-3xs">
                      <span className="truncate">{t('je.truncated_badge')}</span>
                    </Badge>
                  )}
                </div>
                {activeRunOutput.stdout && (
                  <Button
                    type="button"
                    size="xs"
                    variant="ghost"
                    onClick={() => void onCopyText('stdout', activeRunOutput.stdout)}
                  >
                    <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                    {copiedKey === 'stdout' ? t('je.copied_output') : t('je.copy_output')}
                  </Button>
                )}
              </div>
              {activeRunOutput.stdout ? (
                <ScrollArea variant="compact" className="max-h-56" viewportClassName="p-1">
                  <pre className="whitespace-pre-wrap break-all font-mono text-2xs text-foreground">
                    {activeRunOutput.stdout}
                  </pre>
                </ScrollArea>
              ) : (
                <span className="font-mono text-3xs text-muted-foreground">
                  {t('je.result_stream_empty')}
                </span>
              )}
            </div>
            <div
              className="flex flex-col gap-1 rounded-md border border-border/60 bg-background/70 p-2"
              data-testid="java-exec-result-stderr"
            >
              <div className="flex items-center justify-between gap-2">
                <div className="flex items-center gap-2">
                  <span className="font-mono text-3xs font-medium text-muted-foreground">
                    {t('je.result_stderr')}
                  </span>
                  {activeRunOutput.stderrTruncated && (
                    <Badge variant="destructive" className="text-3xs">
                      <span className="truncate">{t('je.truncated_badge')}</span>
                    </Badge>
                  )}
                </div>
                {activeRunOutput.stderr && (
                  <Button
                    type="button"
                    size="xs"
                    variant="ghost"
                    onClick={() => void onCopyText('stderr', activeRunOutput.stderr)}
                  >
                    <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                    {copiedKey === 'stderr' ? t('je.copied_output') : t('je.copy_output')}
                  </Button>
                )}
              </div>
              {activeRunOutput.stderr ? (
                <ScrollArea variant="compact" className="max-h-56" viewportClassName="p-1">
                  <pre className="whitespace-pre-wrap break-all font-mono text-2xs text-destructive">
                    {activeRunOutput.stderr}
                  </pre>
                </ScrollArea>
              ) : (
                <span className="font-mono text-3xs text-muted-foreground">
                  {t('je.result_stream_empty')}
                </span>
              )}
            </div>
          </div>

          {(activeRunOutput.exceptionClass || activeRunOutput.stackTrace) && (
            <div className="flex flex-col gap-1">
              <span className="font-semibold text-destructive">
                {t('je.exception_title')}: {activeRunOutput.exceptionClass}{' '}
                {activeRunOutput.exceptionMessage}
              </span>
              {activeRunOutput.stackTrace && (
                <ScrollArea
                  variant="compact"
                  className="max-h-64 rounded-md bg-status-danger-subtle"
                  viewportClassName="p-2"
                >
                  <pre className="whitespace-pre-wrap break-all font-mono text-2xs text-status-danger-fg">
                    {activeRunOutput.stackTrace}
                  </pre>
                </ScrollArea>
              )}
            </div>
          )}
        </div>
      )}

      {/* Compiled Classes & Diagnostics */}
      {codeMode === 'source' && activeCompile && (
        <div
          className="flex flex-col gap-2 rounded-lg border border-border bg-muted/30 p-3 text-xs"
          data-testid="java-exec-compile-info"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2">
              <Badge variant="outline" className="font-mono text-3xs">
                <span className="truncate">
                  {t('je.ecj_target_badge', {
                    release: String(activeCompile.target_release),
                  })}
                </span>
              </Badge>
              <span className="font-mono text-2xs text-muted-foreground">
                {t('je.compile_summary', {
                  count: String(activeCompile.class_count),
                  size: formatBytes(activeCompile.total_bytes),
                  ms: String(activeCompile.compile_ms),
                })}
              </span>
            </div>
            {snippetArtifact && (
              <div className="flex flex-wrap items-center gap-2">
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  onClick={() => void onDownloadArtifact(snippetArtifact)}
                  data-testid="java-exec-download-artifact-btn"
                >
                  <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
                  {t('je.download_artifact')}
                </Button>
                {canSendSnippetToBytecode(snippetArtifact) && (
                  <Button
                    type="button"
                    size="xs"
                    variant="secondary"
                    disabled={controlsDisabled}
                    onClick={onInspectInBytecode}
                    data-testid="java-exec-inspect-bytecode-btn"
                  >
                    {t('je.switch_to_bytecode')}
                  </Button>
                )}
              </div>
            )}
          </div>

          {activeCompile.classes.length > 0 && snippetArtifact && (
            <div className="flex flex-col gap-1" data-testid="java-exec-compiled-classes">
              <span className="text-2xs font-semibold text-foreground">
                {t('je.compiled_classes_title', {
                  count: String(activeCompile.classes.length),
                })}
              </span>
              <div className="flex flex-col gap-1">
                {activeCompile.classes.map((cls) => (
                  <div
                    key={cls.class_name}
                    className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border/60 bg-background px-2 py-1 font-mono text-2xs"
                  >
                    <div className="flex min-w-0 flex-wrap items-center gap-2">
                      <span className="truncate text-foreground">{cls.class_name}</span>
                      <Badge variant="outline" className="text-3xs">
                        <span className="truncate">
                          {formatJavaMajorVersion(cls.major_version)}
                        </span>
                      </Badge>
                      <span className="text-3xs text-muted-foreground">
                        {formatBytes(cls.size_bytes)}
                      </span>
                    </div>
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      onClick={() => void onDownloadArtifact(snippetArtifact, cls.class_name)}
                      data-testid={`java-exec-download-class-${cls.simple_name}`}
                    >
                      <HugeiconsIcon
                        icon={Download01Icon}
                        strokeWidth={2}
                        data-icon="inline-start"
                      />
                      {t('je.download_class_btn')}
                    </Button>
                  </div>
                ))}
              </div>
            </div>
          )}

          {(activeCompile.generated_stub_classes?.length ?? 0) > 0 && (
            <div
              className="flex flex-col gap-1 rounded-md border border-status-info-border bg-status-info-subtle p-2 text-2xs text-status-info-fg"
              data-testid="java-exec-generated-stubs"
            >
              <div className="flex flex-wrap items-center gap-2 font-semibold">
                <span>
                  {t('je.stub_classes_badge', {
                    count: activeCompile.generated_stub_classes!.length,
                    ms: activeCompile.stub_fetch_ms ?? 0,
                  })}
                </span>
              </div>
              <div className="flex flex-wrap gap-1 font-mono text-3xs">
                <span className="text-muted-foreground">{t('je.stub_classes_list')}:</span>
                {activeCompile.generated_stub_classes!.map((stubName) => (
                  <Badge key={stubName} variant="outline" className="font-mono text-3xs">
                    <span>{stubName}</span>
                  </Badge>
                ))}
              </div>
            </div>
          )}

          {activeCompile.diagnostics.length > 0 && (
            <div className="flex flex-col gap-1">
              <span className="font-semibold text-foreground">{t('je.diagnostics_title')}</span>
              <ul className="flex flex-col gap-1 font-mono text-2xs">
                {activeCompile.diagnostics.map((d, idx) => (
                  <li
                    key={`${d.line}-${d.column}-${idx}`}
                    className={cn(
                      'rounded-sm px-2 py-1',
                      d.kind === 'ERROR'
                        ? 'bg-status-danger-subtle text-status-danger-fg'
                        : 'bg-muted text-muted-foreground'
                    )}
                  >
                    [{d.kind}] L{d.user_line || d.line}:{d.column} {d.message}
                  </li>
                ))}
              </ul>
            </div>
          )}

          {activeCompile.generated_source && activeCompile.template === 'body' && (
            <details className="text-2xs text-muted-foreground">
              <summary className="cursor-pointer select-none">{t('je.generated_source')}</summary>
              <ScrollArea
                variant="compact"
                className="mt-1 max-h-56 rounded-md bg-background"
                viewportClassName="p-2"
              >
                <pre className="font-mono text-2xs text-foreground">
                  {activeCompile.generated_source}
                </pre>
              </ScrollArea>
            </details>
          )}
        </div>
      )}
    </section>
  );
};
