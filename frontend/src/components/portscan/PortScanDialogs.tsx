import React, { useEffect, useMemo, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { ArrowDown01Icon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Field, FieldDescription, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import type { TranslateFn } from '@/lib/i18n';
import {
  DEFAULT_PORT_SCAN_ENHANCE_INPUT,
  MAX_BANNER_MAX_BYTES,
  MAX_BANNER_TIMEOUT_MS,
  MAX_ENHANCED_BUDGET_MS,
  MAX_UDP_MAX_BYTES,
  MAX_UDP_PAYLOAD_BYTES,
  MAX_UDP_PROBE_PORTS,
  MAX_UDP_TIMEOUT_MS,
  MIN_BANNER_MAX_BYTES,
  MIN_BANNER_TIMEOUT_MS,
  MIN_ENHANCED_BUDGET_MS,
  MIN_UDP_MAX_BYTES,
  MIN_UDP_TIMEOUT_MS,
  buildPortScanEnhanceFields,
  type PortScanEnhanceInput,
  type UDPPayloadMode,
} from '@/lib/portscan/portScanEnhanced';
import type { RiskPortSpec } from '@/types';
import {
  CATEGORY_LABEL_KEY,
  RISK_SORT_WEIGHT,
  RiskLevelBadge,
  formatPortScanEnhanceError,
} from './portScanUi';

interface OptionsDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  timeoutMs: string;
  concurrency: string;
  defaultConcurrency: string;
  enhanceInput: PortScanEnhanceInput;
  disabled: boolean;
  onSave: (next: {
    timeoutMs: string;
    concurrency: string;
    enhanceInput: PortScanEnhanceInput;
  }) => void;
  t: TranslateFn;
}

function hasActiveEnhanceOptions(input: PortScanEnhanceInput): boolean {
  return (
    input.grabBanners ||
    input.fingerprint ||
    input.udpPortsExpr.trim().length > 0 ||
    input.udpPayloadMode !== 'none'
  );
}

export const PortScanOptionsDialog: React.FC<OptionsDialogProps> = ({
  open,
  onOpenChange,
  timeoutMs,
  concurrency,
  defaultConcurrency,
  enhanceInput,
  disabled,
  onSave,
  t,
}) => {
  const [draftTimeoutMs, setDraftTimeoutMs] = useState(timeoutMs);
  const [draftConcurrency, setDraftConcurrency] = useState(concurrency);
  const [draftEnhanceInput, setDraftEnhanceInput] = useState<PortScanEnhanceInput>(enhanceInput);
  const [enhancedOpen, setEnhancedOpen] = useState(() => hasActiveEnhanceOptions(enhanceInput));

  useEffect(() => {
    if (!open) return;
    setDraftTimeoutMs(timeoutMs);
    setDraftConcurrency(concurrency);
    setDraftEnhanceInput(enhanceInput);
    setEnhancedOpen(hasActiveEnhanceOptions(enhanceInput));
  }, [concurrency, enhanceInput, open, timeoutMs]);

  const enhanceResult = useMemo(
    () => buildPortScanEnhanceFields(draftEnhanceInput),
    [draftEnhanceInput]
  );
  const enhanceError = useMemo(
    () => formatPortScanEnhanceError(enhanceResult, t),
    [enhanceResult, t]
  );
  const updateEnhance = (patch: Partial<PortScanEnhanceInput>) => {
    setDraftEnhanceInput((prev) => ({ ...prev, ...patch }));
  };

  const handleSave = () => {
    if (disabled || enhanceError) return;
    onSave({
      timeoutMs: draftTimeoutMs,
      concurrency: draftConcurrency,
      enhanceInput: draftEnhanceInput,
    });
    onOpenChange(false);
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        className="flex max-h-[85vh] flex-col gap-3 overflow-hidden sm:max-w-lg"
        data-testid="portscan-options-dialog"
      >
        <DialogHeader className="shrink-0 pe-8">
          <DialogTitle>{t('portscan.advanced_title')}</DialogTitle>
          <DialogDescription>{t('portscan.advanced_desc')}</DialogDescription>
        </DialogHeader>
        <ScrollArea
          className="min-h-0 flex-1"
          viewportClassName="flex flex-col gap-3 pe-4 pb-2"
          viewportProps={{ 'data-testid': 'portscan-options-scroll' }}
        >
          <div className="flex flex-col gap-4 py-1">
            <Field>
              <FieldLabel htmlFor="portscan-timeout">{t('portscan.timeout_ms')}</FieldLabel>
              <Input
                id="portscan-timeout"
                size="sm"
                type="number"
                min={100}
                max={5000}
                value={draftTimeoutMs}
                onChange={(e) => setDraftTimeoutMs(e.target.value)}
                disabled={disabled}
                className="text-end font-mono text-xs tabular-nums"
              />
              <FieldDescription>{t('portscan.timeout_hint')}</FieldDescription>
            </Field>

            <Field>
              <FieldLabel htmlFor="portscan-conc">{t('portscan.concurrency')}</FieldLabel>
              <Input
                id="portscan-conc"
                size="sm"
                type="number"
                min={1}
                max={128}
                value={draftConcurrency}
                onChange={(e) => setDraftConcurrency(e.target.value)}
                disabled={disabled}
                className="text-end font-mono text-xs tabular-nums"
              />
              <FieldDescription>{t('portscan.concurrency_hint')}</FieldDescription>
            </Field>
          </div>

          <Collapsible
            open={enhancedOpen}
            onOpenChange={setEnhancedOpen}
            className="flex flex-col gap-3 border-t border-border/50 pt-3"
          >
            <CollapsibleTrigger
              data-testid="portscan-options-enhance-trigger"
              className="flex w-full items-center justify-between gap-2 rounded-md px-1 py-1 text-start transition-colors hover:bg-muted/40"
            >
              <div className="flex min-w-0 flex-col gap-1">
                <div className="flex items-center gap-2">
                  <span className="text-xs font-semibold text-foreground">
                    {t('portscan.enh_options_title')}
                  </span>
                  {hasActiveEnhanceOptions(draftEnhanceInput) && (
                    <Badge variant="secondary" className="text-2xs">
                      {t('portscan.history_enhanced_badge')}
                    </Badge>
                  )}
                </div>
                <span className="text-2xs text-muted-foreground">
                  {t('portscan.enh_options_desc')}
                </span>
              </div>
              <HugeiconsIcon
                icon={ArrowDown01Icon}
                strokeWidth={2}
                className={cn(
                  'size-4',
                  'shrink-0 text-muted-foreground transition-transform duration-150',
                  enhancedOpen && 'rotate-180'
                )}
              />
            </CollapsibleTrigger>

            <CollapsibleContent className="flex flex-col gap-3">
              <label className="flex cursor-pointer items-center gap-2 text-xs text-foreground">
                <Checkbox
                  checked={draftEnhanceInput.grabBanners}
                  onCheckedChange={(checked) => updateEnhance({ grabBanners: checked })}
                  disabled={disabled}
                  data-testid="portscan-opt-grab-banners"
                />
                <span>{t('portscan.enh_grab_banners')}</span>
              </label>

              <label className="flex cursor-pointer items-center gap-2 text-xs text-foreground">
                <Checkbox
                  checked={draftEnhanceInput.fingerprint}
                  onCheckedChange={(checked) => updateEnhance({ fingerprint: checked })}
                  disabled={disabled}
                  data-testid="portscan-opt-fingerprint"
                />
                <span>{t('portscan.enh_fingerprint')}</span>
              </label>

              <Field>
                <FieldLabel htmlFor="portscan-banner-timeout">
                  {t('portscan.enh_banner_timeout')}
                </FieldLabel>
                <Input
                  id="portscan-banner-timeout"
                  size="sm"
                  type="number"
                  min={MIN_BANNER_TIMEOUT_MS}
                  max={MAX_BANNER_TIMEOUT_MS}
                  value={draftEnhanceInput.bannerTimeoutMs}
                  onChange={(e) => updateEnhance({ bannerTimeoutMs: e.target.value })}
                  disabled={disabled}
                  className="text-end font-mono text-xs tabular-nums"
                  data-testid="portscan-opt-banner-timeout"
                />
                <FieldDescription>
                  {t('portscan.enh_banner_timeout_hint', {
                    min: MIN_BANNER_TIMEOUT_MS,
                    max: MAX_BANNER_TIMEOUT_MS,
                  })}
                </FieldDescription>
              </Field>

              <Field>
                <FieldLabel htmlFor="portscan-banner-max-bytes">
                  {t('portscan.enh_banner_max_bytes')}
                </FieldLabel>
                <Input
                  id="portscan-banner-max-bytes"
                  size="sm"
                  type="number"
                  min={MIN_BANNER_MAX_BYTES}
                  max={MAX_BANNER_MAX_BYTES}
                  value={draftEnhanceInput.bannerMaxBytes}
                  onChange={(e) => updateEnhance({ bannerMaxBytes: e.target.value })}
                  disabled={disabled}
                  className="text-end font-mono text-xs tabular-nums"
                  data-testid="portscan-opt-banner-max-bytes"
                />
                <FieldDescription>
                  {t('portscan.enh_banner_max_bytes_hint', {
                    min: MIN_BANNER_MAX_BYTES,
                    max: MAX_BANNER_MAX_BYTES,
                  })}
                </FieldDescription>
              </Field>

              <Field>
                <FieldLabel htmlFor="portscan-udp-ports">{t('portscan.enh_udp_ports')}</FieldLabel>
                <Input
                  id="portscan-udp-ports"
                  size="sm"
                  value={draftEnhanceInput.udpPortsExpr}
                  onChange={(e) => updateEnhance({ udpPortsExpr: e.target.value })}
                  placeholder={t('portscan.enh_udp_ports_placeholder')}
                  disabled={disabled}
                  aria-invalid={Boolean(enhanceError) || undefined}
                  className="font-mono text-xs"
                  data-testid="portscan-opt-udp-ports"
                />
                <FieldDescription>
                  {t('portscan.enh_udp_ports_hint', { max: MAX_UDP_PROBE_PORTS })}
                </FieldDescription>
              </Field>

              <Field>
                <FieldLabel htmlFor="portscan-udp-payload-mode">
                  {t('portscan.enh_udp_payload_mode')}
                </FieldLabel>
                <NativeSelect
                  id="portscan-udp-payload-mode"
                  size="sm"
                  className="w-full"
                  value={draftEnhanceInput.udpPayloadMode}
                  onChange={(e) =>
                    updateEnhance({ udpPayloadMode: e.target.value as UDPPayloadMode })
                  }
                  disabled={disabled}
                  data-testid="portscan-opt-udp-payload-mode"
                >
                  <NativeSelectOption value="none">
                    {t('portscan.enh_payload_none')}
                  </NativeSelectOption>
                  <NativeSelectOption value="hex">
                    {t('portscan.enh_payload_hex')}
                  </NativeSelectOption>
                  <NativeSelectOption value="text">
                    {t('portscan.enh_payload_text')}
                  </NativeSelectOption>
                </NativeSelect>
                <FieldDescription>{t('portscan.enh_udp_payload_mode_hint')}</FieldDescription>
              </Field>

              {draftEnhanceInput.udpPayloadMode === 'hex' && (
                <Field>
                  <FieldLabel htmlFor="portscan-udp-payload-hex">
                    {t('portscan.enh_udp_payload_hex')}
                  </FieldLabel>
                  <Textarea
                    id="portscan-udp-payload-hex"
                    rows={3}
                    value={draftEnhanceInput.udpPayloadHex}
                    onChange={(e) => updateEnhance({ udpPayloadHex: e.target.value })}
                    disabled={disabled}
                    aria-invalid={Boolean(enhanceError) || undefined}
                    className="font-mono text-xs"
                    data-testid="portscan-opt-udp-payload-hex"
                  />
                  <FieldDescription>
                    {t('portscan.enh_udp_payload_hex_hint', { max: MAX_UDP_PAYLOAD_BYTES })}
                  </FieldDescription>
                </Field>
              )}

              {draftEnhanceInput.udpPayloadMode === 'text' && (
                <Field>
                  <FieldLabel htmlFor="portscan-udp-payload-text">
                    {t('portscan.enh_udp_payload_text')}
                  </FieldLabel>
                  <Textarea
                    id="portscan-udp-payload-text"
                    rows={3}
                    value={draftEnhanceInput.udpPayloadText}
                    onChange={(e) => updateEnhance({ udpPayloadText: e.target.value })}
                    disabled={disabled}
                    aria-invalid={Boolean(enhanceError) || undefined}
                    className="font-mono text-xs"
                    data-testid="portscan-opt-udp-payload-text"
                  />
                  <FieldDescription>
                    {t('portscan.enh_udp_payload_text_hint', { max: MAX_UDP_PAYLOAD_BYTES })}
                  </FieldDescription>
                </Field>
              )}

              <Field>
                <FieldLabel htmlFor="portscan-udp-timeout">
                  {t('portscan.enh_udp_timeout')}
                </FieldLabel>
                <Input
                  id="portscan-udp-timeout"
                  size="sm"
                  type="number"
                  min={MIN_UDP_TIMEOUT_MS}
                  max={MAX_UDP_TIMEOUT_MS}
                  value={draftEnhanceInput.udpTimeoutMs}
                  onChange={(e) => updateEnhance({ udpTimeoutMs: e.target.value })}
                  disabled={disabled}
                  className="text-end font-mono text-xs tabular-nums"
                  data-testid="portscan-opt-udp-timeout"
                />
                <FieldDescription>
                  {t('portscan.enh_udp_timeout_hint', {
                    min: MIN_UDP_TIMEOUT_MS,
                    max: MAX_UDP_TIMEOUT_MS,
                  })}
                </FieldDescription>
              </Field>

              <Field>
                <FieldLabel htmlFor="portscan-udp-max-bytes">
                  {t('portscan.enh_udp_max_bytes')}
                </FieldLabel>
                <Input
                  id="portscan-udp-max-bytes"
                  size="sm"
                  type="number"
                  min={MIN_UDP_MAX_BYTES}
                  max={MAX_UDP_MAX_BYTES}
                  value={draftEnhanceInput.udpMaxBytes}
                  onChange={(e) => updateEnhance({ udpMaxBytes: e.target.value })}
                  disabled={disabled}
                  className="text-end font-mono text-xs tabular-nums"
                  data-testid="portscan-opt-udp-max-bytes"
                />
                <FieldDescription>
                  {t('portscan.enh_udp_max_bytes_hint', {
                    min: MIN_UDP_MAX_BYTES,
                    max: MAX_UDP_MAX_BYTES,
                  })}
                </FieldDescription>
              </Field>

              <Field>
                <FieldLabel htmlFor="portscan-enhanced-budget">
                  {t('portscan.enh_budget')}
                </FieldLabel>
                <Input
                  id="portscan-enhanced-budget"
                  size="sm"
                  type="number"
                  min={MIN_ENHANCED_BUDGET_MS}
                  max={MAX_ENHANCED_BUDGET_MS}
                  value={draftEnhanceInput.enhancedBudgetMs}
                  onChange={(e) => updateEnhance({ enhancedBudgetMs: e.target.value })}
                  disabled={disabled}
                  className="text-end font-mono text-xs tabular-nums"
                  data-testid="portscan-opt-enhanced-budget"
                />
                <FieldDescription>
                  {t('portscan.enh_budget_hint', {
                    min: MIN_ENHANCED_BUDGET_MS,
                    max: MAX_ENHANCED_BUDGET_MS,
                  })}
                </FieldDescription>
              </Field>
            </CollapsibleContent>

            {enhanceError && (
              <Alert
                variant="destructive"
                className="rounded-md py-2"
                data-testid="portscan-enhance-validation"
              >
                <AlertDescription className="text-xs">{enhanceError}</AlertDescription>
              </Alert>
            )}
          </Collapsible>
        </ScrollArea>
        <DialogFooter className="flex shrink-0 items-center justify-between sm:justify-between">
          <Button
            type="button"
            variant="ghost"
            size="sm"
            disabled={disabled}
            onClick={() => {
              setDraftTimeoutMs('800');
              setDraftConcurrency(defaultConcurrency);
              setDraftEnhanceInput({ ...DEFAULT_PORT_SCAN_ENHANCE_INPUT });
            }}
            data-testid="portscan-options-reset-btn"
          >
            {t('portscan.advanced_reset')}
          </Button>
          <div className="flex items-center gap-2">
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() => onOpenChange(false)}
              data-testid="portscan-options-cancel-btn"
            >
              {t('common.cancel')}
            </Button>
            <Button
              type="button"
              size="sm"
              disabled={disabled || Boolean(enhanceError)}
              onClick={handleSave}
              data-testid="portscan-options-done-btn"
            >
              {t('common.save')}
            </Button>
          </div>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
};

interface CatalogDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  catalog: readonly RiskPortSpec[];
  t: TranslateFn;
}

export const PortScanCatalogDialog: React.FC<CatalogDialogProps> = ({
  open,
  onOpenChange,
  catalog,
  t,
}) => {
  const sortedCatalog = useMemo(() => {
    return [...catalog].sort((a, b) => {
      const weightDiff = RISK_SORT_WEIGHT[a.risk_level] - RISK_SORT_WEIGHT[b.risk_level];
      return weightDiff !== 0 ? weightDiff : a.port - b.port;
    });
  }, [catalog]);

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        className="flex max-h-[80vh] flex-col overflow-hidden sm:max-w-xl"
        data-testid="portscan-catalog-dialog"
      >
        <DialogHeader>
          <DialogTitle>{t('portscan.catalog_dialog_title', { count: catalog.length })}</DialogTitle>
          <DialogDescription>{t('portscan.catalog_dialog_desc')}</DialogDescription>
        </DialogHeader>
        <div className="min-h-0 flex-1 overflow-hidden rounded-lg border border-border">
          <ScrollArea className="h-[52vh]">
            <Table containerClassName="overflow-visible">
              <TableHeader className="sticky top-0 z-10 bg-popover">
                <TableRow>
                  <TableHead align="end" className="w-20">
                    {t('portscan.col_port')}
                  </TableHead>
                  <TableHead>{t('portscan.col_service')}</TableHead>
                  <TableHead>{t('portscan.col_category')}</TableHead>
                  <TableHead className="w-28">{t('portscan.col_risk')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {sortedCatalog.map((item) => (
                  <TableRow key={item.port}>
                    <TableCell
                      align="end"
                      className="font-mono font-semibold tabular-nums text-foreground"
                    >
                      {item.port}
                    </TableCell>
                    <TableCell className="font-medium text-foreground">{item.service}</TableCell>
                    <TableCell className="text-xs text-muted-foreground">
                      {CATEGORY_LABEL_KEY[item.category]
                        ? t(CATEGORY_LABEL_KEY[item.category])
                        : item.category}
                    </TableCell>
                    <TableCell>
                      <RiskLevelBadge level={item.risk_level} t={t} />
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </ScrollArea>
        </div>
      </DialogContent>
    </Dialog>
  );
};
