import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type React from 'react';

import { formatBytes } from '@/components/diagnostics/formatters';
import { pushToast } from '@/components/ui/toast';
import { bytesToBase64 } from '@/lib/execHelpers';
import { useI18n } from '@/lib/i18n';
import { checkPEArchMismatch, parsePEHeader, type PEHeaderInfo } from '@/lib/peParser';

export interface NativeTargetEnv {
  osFamily: string;
  normalizedArch: string;
  bits: string;
  osArch?: string;
}

export interface NativePayloadPrefill {
  nonce: number;
  mode: string;
  declaredOs?: string;
  declaredArch?: string;
  declaredBits?: string;
  executionMode?: 'helper' | 'in_process';
  payloadPath?: string;
  exportName?: string;
  argText?: string;
}

export interface UseNativePayloadStateOptions {
  siteId: string;
  targetEnv: NativeTargetEnv;
  controlsDisabled: boolean;
  mountedRef: React.RefObject<boolean>;
  prefill?: NativePayloadPrefill | null;
  maxInlineBytes?: number;
  resetOnSiteChange?: boolean;
  clearMismatchedExportOnLoad?: boolean;
}

export function useNativePayloadState({
  siteId,
  targetEnv,
  controlsDisabled,
  mountedRef,
  prefill,
  maxInlineBytes,
  resetOnSiteChange = false,
  clearMismatchedExportOnLoad = false,
}: UseNativePayloadStateOptions) {
  const { t } = useI18n();

  // Shellcode state (auto-populated from targetEnv)
  const [execMode, setExecMode] = useState<'helper' | 'in_process'>('helper');
  const [declOS, setDeclOS] = useState<string>(targetEnv.osFamily || 'linux');
  const [declArch, setDeclArch] = useState<string>(targetEnv.normalizedArch || 'x86_64');
  const [declBits, setDeclBits] = useState<string>(targetEnv.bits || '64');
  const osEditedRef = useRef(false);
  const archEditedRef = useRef(false);
  const bitsEditedRef = useRef(false);
  const [entryOffset, setEntryOffset] = useState('0');
  const [scPayloadPath, setScPayloadPath] = useState('');
  const [scPayloadRaw, setScPayloadRaw] = useState('');
  const [scArgText, setScArgText] = useState('');

  // Windows PE state
  const [pePayloadPath, setPePayloadPath] = useState('');
  const [pePayloadRaw, setPePayloadRaw] = useState('');
  const [peFileLabel, setPeFileLabel] = useState('');
  const [peInfo, setPeInfo] = useState<PEHeaderInfo | null>(null);
  const [peParseFailed, setPeParseFailed] = useState(false);
  const [exportName, setExportName] = useState('');
  const [peArgText, setPeArgText] = useState('');

  const [timeoutMs, setTimeoutMs] = useState('10000');

  useEffect(() => {
    if (!resetOnSiteChange) return;
    setScPayloadPath('');
    setScPayloadRaw('');
    setPePayloadPath('');
    setPePayloadRaw('');
    setPeFileLabel('');
    setPeInfo(null);
    setPeParseFailed(false);
    osEditedRef.current = false;
    archEditedRef.current = false;
    bitsEditedRef.current = false;
  }, [resetOnSiteChange, siteId]);

  useEffect(() => {
    if (!prefill) return;
    if (prefill.mode === 'shellcode') {
      if (prefill.declaredOs) {
        setDeclOS(prefill.declaredOs);
        osEditedRef.current = true;
      }
      if (prefill.declaredArch) {
        setDeclArch(prefill.declaredArch);
        archEditedRef.current = true;
      }
      if (prefill.declaredBits) {
        setDeclBits(prefill.declaredBits);
        bitsEditedRef.current = true;
      }
      if (prefill.executionMode) setExecMode(prefill.executionMode);
      if (prefill.payloadPath !== undefined) setScPayloadPath(prefill.payloadPath);
      if (prefill.argText !== undefined) setScArgText(prefill.argText);
    } else if (prefill.mode === 'pe') {
      if (prefill.payloadPath !== undefined) setPePayloadPath(prefill.payloadPath);
      if (prefill.exportName !== undefined) setExportName(prefill.exportName);
      if (prefill.argText !== undefined) setPeArgText(prefill.argText);
    }
  }, [prefill]);

  useEffect(() => {
    if (targetEnv.osFamily && !osEditedRef.current) setDeclOS(targetEnv.osFamily);
    if (targetEnv.normalizedArch && !archEditedRef.current) setDeclArch(targetEnv.normalizedArch);
    if (targetEnv.bits && !bitsEditedRef.current) setDeclBits(targetEnv.bits);
  }, [targetEnv.bits, targetEnv.normalizedArch, targetEnv.osFamily]);

  const targetBits = targetEnv.bits || '';
  const targetArch = targetEnv.osArch || targetEnv.normalizedArch || '';
  const peMismatch = useMemo(
    () => checkPEArchMismatch(peInfo, targetBits, targetArch),
    [peInfo, targetArch, targetBits]
  );

  const handleDeclOSChange = useCallback((value: string) => {
    osEditedRef.current = true;
    setDeclOS(value);
  }, []);

  const handleDeclArchChange = useCallback((value: string) => {
    archEditedRef.current = true;
    setDeclArch(value);
  }, []);

  const handleDeclBitsChange = useCallback((value: string) => {
    bitsEditedRef.current = true;
    setDeclBits(value);
  }, []);

  const handlePePayloadRawChange = useCallback((value: string) => {
    setPePayloadRaw(value);
    setPeInfo(null);
    setPeParseFailed(false);
  }, []);

  const readInlineFile = useCallback(
    async (file: File): Promise<Uint8Array | null> => {
      if (controlsDisabled) return null;
      if (maxInlineBytes !== undefined && file.size > maxInlineBytes) {
        pushToast(
          t('je.inline_file_too_large', {
            max: formatBytes(maxInlineBytes),
            size: formatBytes(file.size),
          }),
          'error',
          4500
        );
        return null;
      }
      const buf = new Uint8Array(await file.arrayBuffer());
      return mountedRef.current ? buf : null;
    },
    [controlsDisabled, maxInlineBytes, mountedRef, t]
  );

  const handleLoadShellcodeFile = useCallback(
    async (file: File) => {
      const buf = await readInlineFile(file);
      if (!buf) return;
      setScPayloadRaw(bytesToBase64(buf));
      setScPayloadPath('');
    },
    [readInlineFile]
  );

  const handleLoadPEFile = useCallback(
    async (file: File) => {
      const buf = await readInlineFile(file);
      if (!buf) return;
      setPePayloadRaw(bytesToBase64(buf));
      setPePayloadPath('');
      setPeFileLabel(`${file.name} (${formatBytes(buf.byteLength)})`);
      const parsed = parsePEHeader(buf);
      setPeInfo(parsed);
      setPeParseFailed(parsed === null);
      if (clearMismatchedExportOnLoad && parsed && parsed.exports.length > 0) {
        setExportName((prev) => (parsed.exports.includes(prev) ? prev : ''));
      }
    },
    [clearMismatchedExportOnLoad, readInlineFile]
  );

  return {
    execMode,
    setExecMode,
    declOS,
    handleDeclOSChange,
    declArch,
    handleDeclArchChange,
    declBits,
    handleDeclBitsChange,
    entryOffset,
    setEntryOffset,
    scPayloadPath,
    setScPayloadPath,
    scPayloadRaw,
    setScPayloadRaw,
    scArgText,
    setScArgText,
    pePayloadPath,
    setPePayloadPath,
    pePayloadRaw,
    handlePePayloadRawChange,
    peFileLabel,
    peInfo,
    peParseFailed,
    peMismatch,
    targetBits,
    targetArch,
    exportName,
    setExportName,
    peArgText,
    setPeArgText,
    timeoutMs,
    setTimeoutMs,
    handleLoadShellcodeFile,
    handleLoadPEFile,
  };
}

export type NativePayloadState = ReturnType<typeof useNativePayloadState>;
