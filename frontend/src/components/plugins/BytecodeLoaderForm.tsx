import React, { useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { PlayIcon } from '@hugeicons/core-free-icons';

import { formatBytes } from '@/components/diagnostics/formatters';
import type { PluginFormSubmitPayload } from '@/components/plugins/pluginForm';
import { Button } from '@/components/ui/button';
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Spinner } from '@/components/ui/spinner';
import { Textarea } from '@/components/ui/textarea';
import { useI18n } from '@/lib/i18n';

interface Props {
  disabled: boolean;
  executing: boolean;
  onExecute: (payload: PluginFormSubmitPayload) => void;
}

function bytesToBase64(buf: ArrayBuffer): string {
  const bytes = new Uint8Array(buf);
  let bin = '';
  const chunk = 8192;
  for (let i = 0; i < bytes.length; i += chunk) {
    bin += String.fromCharCode(...bytes.subarray(i, i + chunk));
  }
  return btoa(bin);
}

export const BytecodeLoaderForm: React.FC<Props> = ({ disabled, executing, onExecute }) => {
  const { t } = useI18n();
  const [encoding, setEncoding] = useState<'b64' | 'hex'>('b64');
  const [classPayload, setClassPayload] = useState('');
  const [fileInfo, setFileInfo] = useState('');
  const [className, setClassName] = useState('');
  const [methodName, setMethodName] = useState('run');
  const [parentKind, setParentKind] = useState<'tccl' | 'jdk_only' | 'jar'>('tccl');
  const [parentJarId, setParentJarId] = useState('');
  const [methodArgs, setMethodArgs] = useState('');

  async function handleClassFileChange(e: React.ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0];
    e.target.value = '';
    if (!file) return;
    const buf = await file.arrayBuffer();
    setEncoding('b64');
    setClassPayload(bytesToBase64(buf));
    setFileInfo(`${file.name} (${formatBytes(buf.byteLength)})`);
  }

  function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    const args: Record<string, string> = {};
    if (encoding === 'hex') {
      args.class_bytes_hex = classPayload.trim();
    } else {
      args.class_bytes_b64 = classPayload.trim();
    }
    if (className.trim()) {
      args.class_name = className.trim();
    }
    if (methodName.trim()) {
      args.method = methodName.trim();
    }
    if (parentKind === 'jar') {
      args.parent_kind = 'jar';
      args.parent_jar_id = parentJarId.trim();
    } else if (parentKind !== 'tccl') {
      args.parent_kind = parentKind;
    }
    if (methodArgs.length > 0) {
      args.args = methodArgs;
    }
    onExecute({ args, timeoutMS: 30000 });
  }

  const canSubmit =
    !disabled &&
    !executing &&
    classPayload.trim().length > 0 &&
    !(parentKind === 'jar' && !parentJarId.trim());

  return (
    <form
      onSubmit={handleSubmit}
      className="flex flex-col gap-4"
      data-testid="plugin-form-java.bytecode"
    >
      <FieldGroup>
        <Field>
          <FieldLabel htmlFor="bytecode-file">{t('plugins.ext_bytecode_file')}</FieldLabel>
          <Input
            id="bytecode-file"
            size="sm"
            type="file"
            accept=".class"
            data-testid="plugin-bytecode-file"
            onChange={handleClassFileChange}
          />
          {fileInfo && (
            <FieldDescription className="font-mono text-2xs">{fileInfo}</FieldDescription>
          )}
        </Field>

        <Field>
          <div className="flex items-center justify-between gap-2">
            <FieldLabel htmlFor="bytecode-payload">{t('plugins.ext_bytecode_bytes')}</FieldLabel>
            <SegmentedControl size="sm" value={encoding} onValueChange={(v) => setEncoding(v)}>
              <SegmentedControlItem value="b64">Base64</SegmentedControlItem>
              <SegmentedControlItem value="hex">
                {t('plugins.ext_encoding_hex')}
              </SegmentedControlItem>
            </SegmentedControl>
          </div>
          <Textarea
            id="bytecode-payload"
            rows={4}
            className="font-mono text-xs"
            data-testid="plugin-bytecode-payload"
            value={classPayload}
            onChange={(e) => setClassPayload(e.target.value)}
            placeholder={encoding === 'hex' ? 'cafebabe00000034...' : 'yv66vgAAADQ...'}
            required
          />
        </Field>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <Field>
            <FieldLabel htmlFor="bytecode-classname">{t('plugins.ext_bytecode_class')}</FieldLabel>
            <Input
              id="bytecode-classname"
              size="sm"
              className="font-mono"
              data-testid="plugin-bytecode-class"
              value={className}
              onChange={(e) => setClassName(e.target.value)}
              placeholder={t('plugins.ext_bytecode_class_placeholder')}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="bytecode-method">{t('plugins.ext_bytecode_method')}</FieldLabel>
            <Input
              id="bytecode-method"
              size="sm"
              className="font-mono"
              data-testid="plugin-bytecode-method"
              value={methodName}
              onChange={(e) => setMethodName(e.target.value)}
              placeholder={t('plugins.ext_bytecode_method_placeholder')}
            />
          </Field>
        </div>

        <Field>
          <div className="flex items-center justify-between gap-2">
            <FieldLabel>{t('je.parent_loader')}</FieldLabel>
            <SegmentedControl
              size="xs"
              value={parentKind}
              onValueChange={(v) =>
                setParentKind(v === 'jdk_only' ? 'jdk_only' : v === 'jar' ? 'jar' : 'tccl')
              }
            >
              <SegmentedControlItem value="tccl">{t('je.parent_tccl_short')}</SegmentedControlItem>
              <SegmentedControlItem value="jdk_only">
                {t('je.parent_jdk_only_short')}
              </SegmentedControlItem>
              <SegmentedControlItem value="jar">{t('je.parent_jar_short')}</SegmentedControlItem>
            </SegmentedControl>
          </div>
        </Field>

        {parentKind === 'jar' && (
          <Field>
            <FieldLabel htmlFor="bytecode-parent-jar">{t('je.parent_jar_id_label')}</FieldLabel>
            <Input
              id="bytecode-parent-jar"
              size="sm"
              className="font-mono"
              data-testid="plugin-bytecode-parent-jar"
              value={parentJarId}
              onChange={(e) => setParentJarId(e.target.value)}
              placeholder={t('je.jar_parent_id_ph')}
              aria-label={t('je.parent_jar_id_label')}
            />
          </Field>
        )}

        <Field>
          <FieldLabel htmlFor="bytecode-args">{t('plugins.ext_bytecode_args')}</FieldLabel>
          <Textarea
            id="bytecode-args"
            rows={3}
            className="font-mono text-xs"
            data-testid="plugin-bytecode-args"
            value={methodArgs}
            onChange={(e) => setMethodArgs(e.target.value)}
            placeholder={t('plugins.ext_bytecode_args_placeholder')}
          />
        </Field>
      </FieldGroup>

      <div className="flex justify-end">
        <Button type="submit" size="sm" disabled={!canSubmit} data-testid="plugin-execute-btn">
          {executing ? (
            <Spinner data-icon="inline-start" />
          ) : (
            <HugeiconsIcon icon={PlayIcon} strokeWidth={2} data-icon="inline-start" />
          )}
          {t('plugins.execute')}
        </Button>
      </div>
    </form>
  );
};
