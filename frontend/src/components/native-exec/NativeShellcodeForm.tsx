import React, { useRef } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Upload01Icon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { Button } from '@/components/ui/button';
import { Field, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Textarea } from '@/components/ui/textarea';
import { useI18n } from '@/lib/i18n';
import type { NativePayloadState } from './useNativePayloadState';

export interface NativeShellcodeFormProps {
  payload: NativePayloadState;
  asSection?: boolean;
  testIdPrefix: string;
  controlsDisabled: boolean;
  modeHelperLabel: string;
  modeInProcLabel: string;
  headerActions?: React.ReactNode;
  memoryLoadModeSlot?: React.ReactNode;
  argTextId?: string;
  argTextTestId?: string;
  onRun: () => void;
}

export const NativeShellcodeForm: React.FC<NativeShellcodeFormProps> = ({
  payload,
  asSection = false,
  testIdPrefix,
  controlsDisabled,
  modeHelperLabel,
  modeInProcLabel,
  headerActions,
  memoryLoadModeSlot,
  argTextId,
  argTextTestId,
  onRun,
}) => {
  const { t } = useI18n();
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const Container = asSection ? 'section' : 'div';

  return (
    <Container
      className={
        asSection
          ? 'flex flex-col gap-3 rounded-xl border border-border bg-card p-4'
          : 'flex flex-col gap-3'
      }
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <SegmentedControl
            size="sm"
            value={payload.execMode}
            disabled={controlsDisabled}
            onValueChange={(v) => payload.setExecMode(v === 'in_process' ? 'in_process' : 'helper')}
          >
            <SegmentedControlItem value="helper" data-testid={`${testIdPrefix}-mode-helper`}>
              {modeHelperLabel}
            </SegmentedControlItem>
            <SegmentedControlItem value="in_process" data-testid={`${testIdPrefix}-mode-inproc`}>
              {modeInProcLabel}
            </SegmentedControlItem>
          </SegmentedControl>
          {headerActions}
        </div>
        <div className="flex items-center gap-2">
          <input
            ref={fileInputRef}
            type="file"
            className="hidden"
            disabled={controlsDisabled}
            onChange={(e) => {
              const file = e.target.files?.[0];
              e.target.value = '';
              if (file) void payload.handleLoadShellcodeFile(file);
            }}
          />
          <Button
            type="button"
            size="sm"
            variant="outline"
            disabled={controlsDisabled}
            onClick={() => fileInputRef.current?.click()}
          >
            <HugeiconsIcon icon={Upload01Icon} strokeWidth={2} data-icon="inline-start" />
            {t('je.native_shellcode_file_btn')}
          </Button>
        </div>
      </div>

      <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
        <Field>
          <FieldLabel>{t('je.native_decl_os')}</FieldLabel>
          <Input
            disabled={controlsDisabled}
            value={payload.declOS}
            onChange={(e) => payload.handleDeclOSChange(e.target.value)}
          />
        </Field>
        <Field>
          <FieldLabel>{t('je.native_decl_arch')}</FieldLabel>
          <Input
            disabled={controlsDisabled}
            value={payload.declArch}
            onChange={(e) => payload.handleDeclArchChange(e.target.value)}
          />
        </Field>
        <Field>
          <FieldLabel>{t('je.native_decl_bits')}</FieldLabel>
          <Input
            disabled={controlsDisabled}
            value={payload.declBits}
            onChange={(e) => payload.handleDeclBitsChange(e.target.value)}
          />
        </Field>
        <Field>
          <FieldLabel>{t('je.native_entry_offset')}</FieldLabel>
          <Input
            disabled={controlsDisabled}
            value={payload.entryOffset}
            onChange={(e) => payload.setEntryOffset(e.target.value)}
          />
        </Field>
      </div>

      <div
        className={cn(
          'grid grid-cols-1 gap-3',
          memoryLoadModeSlot ? 'md:grid-cols-4' : 'md:grid-cols-3'
        )}
      >
        <Field>
          <FieldLabel>{t('je.native_payload_path')}</FieldLabel>
          <Input
            value={payload.scPayloadPath}
            onChange={(e) => payload.setScPayloadPath(e.target.value)}
            disabled={controlsDisabled}
          />
        </Field>
        <Field>
          <FieldLabel htmlFor={argTextId}>{t('je.native_arg_text_label')}</FieldLabel>
          <Input
            id={argTextId}
            data-testid={argTextTestId}
            value={payload.scArgText}
            onChange={(e) => payload.setScArgText(e.target.value)}
            placeholder={t('je.native_arg_text_ph')}
            disabled={controlsDisabled}
          />
        </Field>
        {memoryLoadModeSlot}
        <Field>
          <FieldLabel>{t('je.native_timeout_ms')}</FieldLabel>
          <Input
            value={payload.timeoutMs}
            onChange={(e) => payload.setTimeoutMs(e.target.value)}
            disabled={controlsDisabled}
          />
        </Field>
      </div>

      <Field>
        <FieldLabel>{t('je.native_payload_hex')}</FieldLabel>
        <Textarea
          data-testid={`${testIdPrefix}-payload-input`}
          rows={3}
          className="font-mono text-xs"
          value={payload.scPayloadRaw}
          onChange={(e) => payload.setScPayloadRaw(e.target.value)}
          placeholder={payload.declArch === 'aarch64' ? '40058052c0035fd6' : 'b82a000000c3'}
          disabled={controlsDisabled}
        />
      </Field>

      <div>
        <Button
          type="button"
          data-testid={`${testIdPrefix}-run-shellcode-btn`}
          disabled={controlsDisabled}
          onClick={onRun}
        >
          {t('je.native_run_shellcode_btn')}
        </Button>
      </div>
    </Container>
  );
};
