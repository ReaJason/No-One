import React, { useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Alert02Icon, Upload01Icon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Field, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { Textarea } from '@/components/ui/textarea';
import { useI18n } from '@/lib/i18n';
import type { NativePayloadState } from './useNativePayloadState';

export interface NativePEFormProps {
  payload: NativePayloadState;
  asSection?: boolean;
  testIdPrefix: string;
  payloadInputTestId: string;
  controlsDisabled: boolean;
  showNonWindowsNote?: boolean;
  enableDragDrop?: boolean;
  showHeaderBadges?: boolean;
  memoryLoadModeSlot?: React.ReactNode;
  showTimeout?: boolean;
  onRun: () => void;
}

export const NativePEForm: React.FC<NativePEFormProps> = ({
  payload,
  asSection = false,
  testIdPrefix,
  payloadInputTestId,
  controlsDisabled,
  showNonWindowsNote = false,
  enableDragDrop = false,
  showHeaderBadges = false,
  memoryLoadModeSlot,
  showTimeout = false,
  onRun,
}) => {
  const { t } = useI18n();
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const [dragActive, setDragActive] = useState(false);

  const { peInfo, peMismatch } = payload;
  const hasExports = Boolean(peInfo && peInfo.exports.length > 0);
  const splitRows = Boolean(memoryLoadModeSlot || showTimeout);
  const Container = asSection ? 'section' : 'div';

  const exportSelectField = peInfo && peInfo.exports.length > 0 && (
    <Field>
      <FieldLabel htmlFor={`${testIdPrefix}-pe-export-select`}>
        {t('je.native_pe_exports_select', { count: String(peInfo.exports.length) })}
      </FieldLabel>
      <NativeSelect
        id={`${testIdPrefix}-pe-export-select`}
        size="sm"
        className="w-full font-mono"
        data-testid={`${testIdPrefix}-pe-export-select`}
        disabled={controlsDisabled}
        value={peInfo.exports.includes(payload.exportName) ? payload.exportName : ''}
        onChange={(e) => payload.setExportName(e.target.value)}
      >
        <NativeSelectOption value="">{t('je.native_pe_export_default')}</NativeSelectOption>
        {peInfo.exports.map((exp) => (
          <NativeSelectOption key={exp} value={exp}>
            {exp}
          </NativeSelectOption>
        ))}
      </NativeSelect>
    </Field>
  );

  const exportNameField = (
    <Field>
      <FieldLabel htmlFor={`${testIdPrefix}-pe-export-name`}>
        {t('je.native_export_name')}
      </FieldLabel>
      <Input
        id={`${testIdPrefix}-pe-export-name`}
        data-testid={`${testIdPrefix}-pe-export-name`}
        value={payload.exportName}
        onChange={(e) => payload.setExportName(e.target.value)}
        disabled={controlsDisabled}
      />
    </Field>
  );

  const argTextField = (
    <Field className={splitRows && hasExports ? 'md:col-span-2' : undefined}>
      <FieldLabel htmlFor={`${testIdPrefix}-pe-arg-text`}>
        {t('je.native_arg_text_label')}
      </FieldLabel>
      <Input
        id={`${testIdPrefix}-pe-arg-text`}
        data-testid={`${testIdPrefix}-pe-arg-text`}
        value={payload.peArgText}
        onChange={(e) => payload.setPeArgText(e.target.value)}
        placeholder={t('je.native_arg_text_ph')}
        disabled={controlsDisabled}
      />
    </Field>
  );

  return (
    <Container
      className={
        asSection
          ? 'flex flex-col gap-3 rounded-xl border border-border bg-card p-4'
          : 'flex flex-col gap-3'
      }
    >
      {showNonWindowsNote && (
        <p className="text-xs text-muted-foreground">{t('je.native_non_win_note')}</p>
      )}

      <div
        onDragOver={
          enableDragDrop
            ? (e) => {
                e.preventDefault();
                if (!controlsDisabled) setDragActive(true);
              }
            : undefined
        }
        onDragLeave={enableDragDrop ? () => setDragActive(false) : undefined}
        onDrop={
          enableDragDrop
            ? (e) => {
                e.preventDefault();
                setDragActive(false);
                if (controlsDisabled) return;
                const file = e.dataTransfer.files?.[0];
                if (file) void payload.handleLoadPEFile(file);
              }
            : undefined
        }
        data-testid={enableDragDrop ? `${testIdPrefix}-pe-dropzone` : undefined}
        className={cn(
          'flex flex-wrap items-center justify-between rounded-lg border border-dashed p-3 text-xs',
          enableDragDrop
            ? cn(
                'gap-3 transition-colors',
                dragActive ? 'border-primary bg-primary/5' : 'border-border bg-muted/20'
              )
            : 'gap-2 border-border bg-muted/20'
        )}
      >
        <div className="flex min-w-0 items-center gap-2">
          <HugeiconsIcon
            icon={Upload01Icon}
            strokeWidth={2}
            className="size-4 shrink-0 text-muted-foreground"
          />
          {enableDragDrop ? (
            <div className="flex min-w-0 flex-col gap-1">
              <span className="font-medium text-foreground">{t('je.native_pe_drop_title')}</span>
              {payload.peFileLabel && (
                <span className="truncate font-mono text-2xs text-muted-foreground">
                  {payload.peFileLabel}
                </span>
              )}
            </div>
          ) : (
            <span
              className={cn(
                'truncate',
                payload.peFileLabel ? 'font-mono' : 'text-muted-foreground'
              )}
            >
              {payload.peFileLabel || t('je.native_pe_drop_title')}
            </span>
          )}
        </div>
        <input
          ref={fileInputRef}
          type="file"
          accept=".exe,.dll,.bin"
          className="hidden"
          disabled={controlsDisabled}
          onChange={(e) => {
            const file = e.target.files?.[0];
            e.target.value = '';
            if (file) void payload.handleLoadPEFile(file);
          }}
          data-testid={enableDragDrop ? `${testIdPrefix}-pe-file-input` : undefined}
        />
        <Button
          type="button"
          size="sm"
          variant="outline"
          disabled={controlsDisabled}
          onClick={() => fileInputRef.current?.click()}
        >
          {t('je.native_pe_file_btn')}
        </Button>
      </div>

      {payload.peParseFailed && (
        <Alert variant="destructive" data-testid={`${testIdPrefix}-pe-parse-error`}>
          <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
          <AlertDescription>{t('je.native_pe_parsed_invalid')}</AlertDescription>
        </Alert>
      )}

      {showHeaderBadges && peInfo && (
        <div
          className="flex flex-wrap items-center gap-2"
          data-testid={`${testIdPrefix}-pe-header-badges`}
        >
          <Badge variant="secondary" className="font-mono text-2xs">
            <span className="truncate">{peInfo.format}</span>
          </Badge>
          <Badge variant="default" className="font-mono text-2xs">
            <span className="truncate">
              {peInfo.arch}
              {peInfo.bits ? ` (${t('je.arch_bits', { bits: String(peInfo.bits) })})` : ''}
            </span>
          </Badge>
          <Badge variant="outline" className="font-mono text-2xs">
            <span className="truncate">{peInfo.imageType}</span>
          </Badge>
          {peInfo.dllName && (
            <Badge variant="outline" className="font-mono text-2xs">
              <span className="truncate">{peInfo.dllName}</span>
            </Badge>
          )}
          {peInfo.exports.length > 0 && (
            <Badge variant="secondary" className="font-mono text-2xs">
              <span className="truncate">
                {t('je.native_pe_exports_count', { count: String(peInfo.exports.length) })}
              </span>
            </Badge>
          )}
        </div>
      )}

      {peInfo && peMismatch.mismatch && (
        <Alert variant="warning" data-testid={`${testIdPrefix}-pe-arch-warning`}>
          <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
          <AlertDescription>
            {peMismatch.reason === 'bits'
              ? t('je.native_pe_mismatch_bits', {
                  peBits: String(peInfo.bits),
                  peArch: peInfo.arch,
                  jvmBits: peMismatch.targetBits || payload.targetBits,
                })
              : t('je.native_pe_mismatch_arch', {
                  peArch: peInfo.arch,
                  jvmArch: payload.targetArch,
                })}
          </AlertDescription>
        </Alert>
      )}

      {splitRows ? (
        <>
          <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
            <Field>
              <FieldLabel>{t('je.native_payload_path')}</FieldLabel>
              <Input
                value={payload.pePayloadPath}
                onChange={(e) => payload.setPePayloadPath(e.target.value)}
                disabled={controlsDisabled}
              />
            </Field>
            {memoryLoadModeSlot}
            {showTimeout && (
              <Field>
                <FieldLabel>{t('je.native_timeout_ms')}</FieldLabel>
                <Input
                  value={payload.timeoutMs}
                  onChange={(e) => payload.setTimeoutMs(e.target.value)}
                  disabled={controlsDisabled}
                />
              </Field>
            )}
          </div>

          <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
            {exportSelectField}
            {exportNameField}
            {argTextField}
          </div>
        </>
      ) : (
        <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
          <Field>
            <FieldLabel>{t('je.native_payload_path')}</FieldLabel>
            <Input
              value={payload.pePayloadPath}
              onChange={(e) => payload.setPePayloadPath(e.target.value)}
              disabled={controlsDisabled}
            />
          </Field>
          {hasExports ? exportSelectField : exportNameField}
          {argTextField}
        </div>
      )}

      <Field>
        <FieldLabel>{t('je.native_payload_hex')}</FieldLabel>
        <Textarea
          data-testid={payloadInputTestId}
          rows={3}
          className="font-mono text-xs"
          value={payload.pePayloadRaw}
          onChange={(e) => payload.handlePePayloadRawChange(e.target.value)}
          disabled={controlsDisabled}
        />
      </Field>

      <div>
        <Button
          type="button"
          data-testid={`${testIdPrefix}-run-pe-btn`}
          disabled={controlsDisabled}
          onClick={onRun}
        >
          {t('je.native_run_pe_btn')}
        </Button>
      </div>
    </Container>
  );
};
