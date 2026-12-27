import React, { useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  Cancel01Icon,
  CheckmarkCircle02Icon,
  Delete02Icon,
  PencilEdit01Icon,
  PlusSignIcon,
  RefreshIcon,
  Search01Icon,
  Tag01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { EmptyState } from '@/components/empty/EmptyState';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { HairlineList, HairlineListItem } from '@/components/ui/hairline-list';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { Switch } from '@/components/ui/switch';
import { pushToast, pushUndoToast } from '@/components/ui/toast';
import { TooltipLabel } from '@/components/ui/tooltip';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { useI18n, type I18nKey } from '@/lib/i18n';
import {
  PROCESS_SIGNATURES,
  formatProcessHeuristic,
  formatSignatureMatchType,
  identifyProcess,
  localizedCategoryLabel,
  localizedCmdKeywordDesc,
  localizedCmdKeywordName,
  localizedSignatureDesc,
  localizedSignatureName,
  localizedSignatureVendor,
  signatureCategoryTone,
} from '@/lib/process/processSignatures';
import {
  PROCESS_TAG_CATEGORIES,
  PROCESS_TAG_TONES,
  compileProcessTagRules,
  createProcessTagRuleId,
  formatProcessTagRuleLabel,
  isDefaultProcessTagRules,
  matchProcessTags,
  processTagBadgeClass,
  processTagDotClass,
  validateProcessTagPattern,
  type ProcessTagCategory,
  type ProcessTagRule,
  type ProcessTagTone,
} from '@/lib/process/processTagRules';
import { useSyncedProcessTagRules } from '@/lib/windowSync';

const CATEGORY_LABEL_KEYS: Record<ProcessTagCategory, I18nKey> = {
  hids: 'settings.proc_tags_cat_hids',
  tool: 'settings.proc_tags_cat_tool',
  suspicious: 'settings.proc_tags_cat_suspicious',
  remote: 'settings.proc_tags_cat_remote',
  service: 'settings.proc_tags_cat_service',
  ops: 'settings.proc_tags_cat_ops',
  runtime: 'settings.proc_tags_cat_runtime',
  custom: 'settings.proc_tags_cat_custom',
};

const TONE_LABEL_KEYS: Record<ProcessTagTone, I18nKey> = {
  danger: 'settings.proc_tags_tone_danger',
  warn: 'settings.proc_tags_tone_warn',
  info: 'settings.proc_tags_tone_info',
  success: 'settings.proc_tags_tone_success',
  purple: 'settings.proc_tags_tone_purple',
  neutral: 'settings.proc_tags_tone_neutral',
};

type CategoryFilter = 'all' | ProcessTagCategory;

interface RuleDraft {
  id: string | null;
  label: string;
  pattern: string;
  category: ProcessTagCategory;
  tone: ProcessTagTone;
  caseSensitive: boolean;
  enabled: boolean;
  builtin?: boolean;
}

function emptyDraft(): RuleDraft {
  return {
    id: null,
    label: '',
    pattern: '',
    category: 'custom',
    tone: 'danger',
    caseSensitive: false,
    enabled: true,
  };
}

export const ProcessTagRulesPane: React.FC = () => {
  const { t, locale } = useI18n();
  const { rules, setRules, resetRules } = useSyncedProcessTagRules();
  const [draft, setDraft] = useState<RuleDraft | null>(null);
  const [scrollEditFormNonce, setScrollEditFormNonce] = useState(0);
  const editorFormRef = useRef<HTMLFormElement | null>(null);
  const [testInput, setTestInput] = useState('');
  const [categoryFilter, setCategoryFilter] = useState<CategoryFilter>('all');
  const [searchQuery, setSearchQuery] = useState('');

  useEffect(() => {
    if (scrollEditFormNonce > 0) {
      editorFormRef.current?.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
    }
  }, [scrollEditFormNonce]);

  const isDefault = useMemo(() => isDefaultProcessTagRules(rules), [rules]);
  const compiledEnabled = useMemo(() => compileProcessTagRules(rules), [rules]);
  const enabledCount = useMemo(() => rules.filter((r) => r.enabled).length, [rules]);

  const categoryCounts = useMemo(() => {
    const counts = new Map<ProcessTagCategory, number>();
    for (const rule of rules) {
      counts.set(rule.category, (counts.get(rule.category) ?? 0) + 1);
    }
    return counts;
  }, [rules]);

  const filteredRules = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    return rules.filter((rule) => {
      if (categoryFilter !== 'all' && rule.category !== categoryFilter) {
        return false;
      }
      if (!q) return true;
      const displayLabel = formatProcessTagRuleLabel(rule, t).toLowerCase();
      return (
        displayLabel.includes(q) ||
        rule.label.toLowerCase().includes(q) ||
        rule.pattern.toLowerCase().includes(q)
      );
    });
  }, [categoryFilter, rules, searchQuery, t]);

  const draftValidation = useMemo(() => {
    if (!draft) return null;
    if (!draft.pattern.trim()) return null;
    return validateProcessTagPattern(draft.pattern, draft.caseSensitive);
  }, [draft]);

  const testMatches = useMemo(() => {
    const line = testInput.trim();
    if (!line) return [];
    return matchProcessTags({ command: line }, compiledEnabled);
  }, [compiledEnabled, testInput]);

  const testIdentification = useMemo(() => {
    const line = testInput.trim();
    if (!line) return null;
    return identifyProcess({ command: line });
  }, [testInput]);

  const draftTestHit = useMemo(() => {
    if (!draft || !testInput.trim() || !draftValidation || !draftValidation.valid) return null;
    return draftValidation.regex.test(testInput.trim());
  }, [draft, draftValidation, testInput]);

  function openNewDraft() {
    setDraft(emptyDraft());
  }

  function openEditDraft(rule: ProcessTagRule) {
    setDraft({
      id: rule.id,
      label: rule.label,
      pattern: rule.pattern,
      category: rule.category,
      tone: rule.tone,
      caseSensitive: rule.caseSensitive,
      enabled: rule.enabled,
      builtin: rule.builtin,
    });
    setScrollEditFormNonce((n) => n + 1);
  }

  function handleSaveDraft(e: React.FormEvent) {
    e.preventDefault();
    if (!draft) return;
    const label = draft.label.trim();
    const pattern = draft.pattern.trim();
    if (!label) {
      pushToast(t('settings.proc_tags_need_label'), 'error');
      return;
    }
    const validation = validateProcessTagPattern(pattern, draft.caseSensitive);
    if (!validation.valid) {
      pushToast(
        validation.error === 'empty_pattern'
          ? t('settings.proc_tags_need_pattern')
          : t('settings.proc_tags_invalid_regex', { error: validation.error }),
        'error'
      );
      return;
    }

    const nextRule: ProcessTagRule = {
      id: draft.id ?? createProcessTagRuleId(),
      label: label.slice(0, 40),
      pattern,
      category: draft.category,
      tone: draft.tone,
      caseSensitive: draft.caseSensitive,
      enabled: draft.enabled,
      builtin: draft.builtin,
    };

    const displayLabel = formatProcessTagRuleLabel(nextRule, t);
    if (draft.id) {
      if (!rules.some((r) => r.id === draft.id)) {
        setDraft({ ...draft, id: null, builtin: false });
        pushToast(t('settings.proc_tags_conflict_deleted'), 'info');
        return;
      }
      setRules((prev) => prev.map((r) => (r.id === draft.id ? nextRule : r)));
      pushToast(t('settings.proc_tags_updated', { label: displayLabel }), 'success');
    } else {
      setRules((prev) => [nextRule, ...prev]);
      pushToast(t('settings.proc_tags_added', { label: displayLabel }), 'success');
    }
    setDraft(null);
  }

  function handleToggleRule(id: string, enabled: boolean) {
    setRules((prev) => prev.map((r) => (r.id === id ? { ...r, enabled } : r)));
  }

  function handleDeleteRule(rule: ProcessTagRule) {
    const deletedIndex = rules.findIndex((r) => r.id === rule.id);
    const deletedRule: ProcessTagRule = { ...rule };
    setRules((prev) => prev.filter((r) => r.id !== rule.id));
    if (draft?.id === rule.id) {
      setDraft(null);
    }
    pushUndoToast({
      message: t('settings.rule_deleted_undo'),
      undoLabel: t('common.undo'),
      restoredMessage: t('common.restored'),
      onUndo: () => {
        setRules((prev) => {
          if (prev.some((r) => r.id === deletedRule.id)) return prev;
          const next = [...prev];
          const insertAt =
            deletedIndex >= 0 && deletedIndex <= next.length ? deletedIndex : next.length;
          next.splice(insertAt, 0, deletedRule);
          return next;
        });
      },
    });
  }

  function handleResetDefaults() {
    resetRules();
    setDraft(null);
    setCategoryFilter('all');
    setSearchQuery('');
    pushToast(t('settings.proc_tags_reset_toast'), 'info');
  }

  const hasTestSignature = Boolean(testIdentification?.signature);
  const hasTestCmdTools = Boolean(testIdentification && testIdentification.cmdKeywords.length > 0);
  const hasTestHeuristics = Boolean(testIdentification && testIdentification.heuristics.length > 0);

  return (
    <section data-testid="settings-pane-process_tags" className="flex max-w-[760px] flex-col gap-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex min-w-0 max-w-prose flex-1 flex-col gap-1">
          <h2 className="flex min-h-7 items-center font-heading text-base font-semibold tracking-tight text-foreground">
            <ZhHeadingText>{t('settings.tab_process_tags')}</ZhHeadingText>
          </h2>
          <p className="text-xs leading-relaxed font-prose text-muted-foreground">
            {t('settings.proc_tags_desc')}
          </p>
          <p className="font-mono text-2xs tabular-nums text-muted-foreground/90">
            {t('settings.proc_tags_summary', {
              enabled: enabledCount,
              total: rules.length,
              sigs: PROCESS_SIGNATURES.length,
            })}
          </p>
        </div>

        <div className="flex shrink-0 items-center gap-2">
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={isDefault}
            onClick={handleResetDefaults}
            data-testid="proc-tags-reset-btn"
          >
            <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
            {t('settings.proc_tags_reset')}
          </Button>
          <Button type="button" size="sm" onClick={openNewDraft} data-testid="proc-tags-add-btn">
            <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2} data-icon="inline-start" />
            {t('settings.proc_tags_add')}
          </Button>
        </div>
      </div>

      {/* 实时指纹与正则测试栏 */}
      <div className="flex flex-col gap-3 rounded-xl border border-border/80 bg-muted/25 p-4">
        <div className="flex items-center justify-between gap-2">
          <span className="text-xs font-semibold text-foreground">
            {t('settings.proc_tags_tester_title')}
          </span>
          {testInput.trim() && (
            <span className="font-mono text-2xs tabular-nums text-muted-foreground">
              {testMatches.length > 0
                ? t('settings.proc_tags_tester_hits', { count: testMatches.length })
                : t('settings.proc_tags_tester_no_hit')}
            </span>
          )}
        </div>
        <Input
          size="sm"
          value={testInput}
          onChange={(e) => setTestInput(e.target.value)}
          aria-label={t('settings.proc_tags_tester_placeholder')}
          placeholder={t('settings.proc_tags_tester_placeholder')}
          className="bg-background font-mono text-xs"
          data-testid="proc-tags-tester-input"
        />
        {testInput.trim() && testMatches.length > 0 && (
          <div className="flex flex-wrap items-center gap-2" data-testid="proc-tags-tester-result">
            {testMatches.map((rule) => (
              <Badge
                key={rule.id}
                variant="outline"
                className={cn('text-2xs font-medium', processTagBadgeClass(rule.tone))}
              >
                <span className={cn('size-2 rounded-full', processTagDotClass(rule.tone))} />
                <span>{formatProcessTagRuleLabel(rule, t)}</span>
              </Badge>
            ))}
          </div>
        )}
        {testIdentification && (hasTestSignature || hasTestCmdTools || hasTestHeuristics) && (
          <div
            className="flex flex-col gap-2 rounded-lg border border-border/70 bg-background/80 p-3 text-xs"
            data-testid="proc-tags-tester-fingerprint"
          >
            {testIdentification.signature && (
              <div className="flex flex-col gap-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-2xs font-medium text-muted-foreground">
                    {t('settings.proc_tags_tester_signature')}
                  </span>
                  <Badge
                    variant="outline"
                    className={cn(
                      'text-2xs font-medium',
                      processTagBadgeClass(signatureCategoryTone(testIdentification.signature.cat))
                    )}
                  >
                    {localizedSignatureName(testIdentification.signature, locale)}
                  </Badge>
                  <Badge variant="secondary" className="text-3xs">
                    {localizedCategoryLabel(testIdentification.signature.cat, locale)}
                  </Badge>
                  <span className="font-mono text-2xs text-muted-foreground">
                    {localizedSignatureVendor(testIdentification.signature, locale)}
                  </span>
                  {testIdentification.matchType && (
                    <span className="font-mono text-3xs text-muted-foreground/80">
                      {formatSignatureMatchType(testIdentification.matchType, t)}
                    </span>
                  )}
                </div>
                <p className="text-2xs leading-relaxed text-muted-foreground">
                  {localizedSignatureDesc(testIdentification.signature, locale)}
                </p>
              </div>
            )}

            {hasTestCmdTools && (
              <div className="flex flex-col gap-1">
                <span className="text-2xs font-medium text-muted-foreground">
                  {t('settings.proc_tags_tester_cmd_tool')}
                </span>
                <div className="flex flex-wrap items-center gap-2">
                  {testIdentification.cmdKeywords.map((kw) => (
                    <Badge
                      key={kw.name}
                      variant="outline"
                      className={cn('text-2xs font-medium', processTagBadgeClass('warn'))}
                      title={localizedCmdKeywordDesc(kw, locale)}
                    >
                      <span>{localizedCmdKeywordName(kw, locale)}</span>
                    </Badge>
                  ))}
                </div>
              </div>
            )}

            {hasTestHeuristics && (
              <div className="flex flex-col gap-1">
                <span className="text-2xs font-medium text-destructive">
                  {t('settings.proc_tags_tester_heuristics')}
                </span>
                <div className="flex flex-col gap-1">
                  {testIdentification.heuristics.map((flag, idx) => (
                    <div
                      key={`${flag.code}-${idx}`}
                      className={cn(
                        'flex items-center gap-2 text-2xs',
                        flag.severity === 'high' ? 'text-destructive' : 'text-status-warn'
                      )}
                    >
                      <HugeiconsIcon
                        icon={Alert02Icon}
                        strokeWidth={2}
                        className="size-4 shrink-0"
                      />
                      <span>{formatProcessHeuristic(flag, t)}</span>
                    </div>
                  ))}
                </div>
              </div>
            )}
          </div>
        )}
      </div>

      {/* 新建 / 编辑表单 */}
      {draft && (
        <form
          ref={editorFormRef}
          onSubmit={handleSaveDraft}
          data-testid="proc-tags-editor-form"
          className="flex flex-col gap-3 rounded-xl border border-primary/35 bg-card p-4 shadow-xs"
        >
          <div className="flex items-center justify-between gap-2">
            <div className="flex items-center gap-2 text-xs font-semibold text-foreground">
              <HugeiconsIcon icon={Tag01Icon} strokeWidth={2} className="size-4 text-primary" />
              <span>
                {draft.id ? t('settings.proc_tags_edit_title') : t('settings.proc_tags_new_title')}
              </span>
              {draft.label.trim() && (
                <Badge
                  variant="outline"
                  className={cn('ml-1 text-2xs font-medium', processTagBadgeClass(draft.tone))}
                >
                  <span className={cn('size-2 rounded-full', processTagDotClass(draft.tone))} />
                  <span>{draft.label.trim()}</span>
                </Badge>
              )}
            </div>
            <Button
              type="button"
              size="icon-xs"
              variant="ghost"
              aria-label={t('common.cancel')}
              onClick={() => setDraft(null)}
            >
              <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} className="size-4" />
            </Button>
          </div>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label className="flex flex-col gap-1">
              <span className="text-2xs font-medium text-muted-foreground">
                {t('settings.proc_tags_field_label')}
              </span>
              <Input
                size="sm"
                value={draft.label}
                maxLength={40}
                onChange={(e) => setDraft({ ...draft, label: e.target.value })}
                placeholder={t('settings.proc_tags_field_label_ph')}
                className="text-xs"
                data-testid="proc-tags-input-label"
              />
            </label>

            <label className="flex flex-col gap-1">
              <span className="text-2xs font-medium text-muted-foreground">
                {t('settings.proc_tags_field_category')}
              </span>
              <NativeSelect
                size="sm"
                value={draft.category}
                onChange={(e) =>
                  setDraft({ ...draft, category: e.target.value as ProcessTagCategory })
                }
                aria-label={t('settings.proc_tags_field_category')}
                data-testid="proc-tags-input-category"
                className="w-full"
              >
                {PROCESS_TAG_CATEGORIES.map((cat) => (
                  <NativeSelectOption key={cat} value={cat}>
                    {t(CATEGORY_LABEL_KEYS[cat])}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
            </label>
          </div>

          <label className="flex flex-col gap-1">
            <div className="flex items-center justify-between gap-2">
              <span className="text-2xs font-medium text-muted-foreground">
                {t('settings.proc_tags_field_pattern')}
              </span>
              {draftTestHit !== null && (
                <span
                  className={cn(
                    'text-2xs font-medium',
                    draftTestHit ? 'text-status-ok' : 'text-muted-foreground'
                  )}
                >
                  {draftTestHit
                    ? t('settings.proc_tags_draft_hit')
                    : t('settings.proc_tags_draft_miss')}
                </span>
              )}
            </div>
            <Input
              size="sm"
              value={draft.pattern}
              onChange={(e) => setDraft({ ...draft, pattern: e.target.value })}
              placeholder={t('settings.proc_tags_field_pattern_ph')}
              aria-invalid={Boolean(draftValidation && !draftValidation.valid)}
              className="font-mono text-xs"
              data-testid="proc-tags-input-pattern"
            />
            {draftValidation && !draftValidation.valid && (
              <span className="text-2xs text-destructive" data-testid="proc-tags-pattern-error">
                {t('settings.proc_tags_invalid_regex', { error: draftValidation.error })}
              </span>
            )}
          </label>

          <div className="flex flex-wrap items-center justify-between gap-3 pt-1">
            <div className="flex flex-wrap items-center gap-3">
              <div className="flex items-center gap-2" role="radiogroup">
                <span className="mr-1 text-2xs text-muted-foreground">
                  {t('settings.proc_tags_field_tone')}
                </span>
                {PROCESS_TAG_TONES.map((tone) => {
                  const selected = draft.tone === tone;
                  return (
                    <TooltipLabel key={tone} content={t(TONE_LABEL_KEYS[tone])}>
                      <button
                        type="button"
                        role="radio"
                        aria-checked={selected}
                        aria-label={t(TONE_LABEL_KEYS[tone])}
                        data-testid={`proc-tags-tone-${tone}`}
                        onClick={() => setDraft({ ...draft, tone })}
                        className={cn(
                          'inline-flex size-5 cursor-pointer items-center justify-center rounded-full border transition-transform hover:scale-110',
                          processTagDotClass(tone),
                          selected
                            ? 'border-transparent shadow-[0_0_0_2px_var(--background),0_0_0_3.5px_var(--foreground)]'
                            : 'border-transparent opacity-80 hover:opacity-100'
                        )}
                      />
                    </TooltipLabel>
                  );
                })}
              </div>

              <label className="flex cursor-pointer items-center gap-2 text-xs text-muted-foreground">
                <Switch
                  checked={draft.caseSensitive}
                  onCheckedChange={(checked) => setDraft({ ...draft, caseSensitive: checked })}
                  data-testid="proc-tags-input-case"
                />
                <span>{t('settings.proc_tags_case_sensitive')}</span>
              </label>
            </div>

            <div className="flex items-center gap-2">
              <Button type="button" variant="outline" size="sm" onClick={() => setDraft(null)}>
                {t('common.cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                disabled={
                  !draft.label.trim() ||
                  !draft.pattern.trim() ||
                  Boolean(draftValidation && !draftValidation.valid)
                }
                data-testid="proc-tags-save-btn"
              >
                <HugeiconsIcon
                  icon={CheckmarkCircle02Icon}
                  strokeWidth={2}
                  data-icon="inline-start"
                />
                {t('common.save')}
              </Button>
            </div>
          </div>
        </form>
      )}

      {/* 分类筛选与搜索栏 */}
      {rules.length > 0 && (
        <div className="flex flex-col gap-3">
          <div className="relative">
            <HugeiconsIcon
              icon={Search01Icon}
              strokeWidth={2}
              className="size-4 pointer-events-none absolute top-1/2 left-2 -translate-y-1/2 text-muted-foreground"
            />
            <Input
              size="sm"
              value={searchQuery}
              onChange={(e) => setSearchQuery(e.target.value)}
              aria-label={t('settings.proc_tags_search_placeholder')}
              placeholder={t('settings.proc_tags_search_placeholder')}
              className="pl-8 text-xs"
              data-testid="proc-tags-search-input"
            />
          </div>

          <div
            className="flex flex-wrap items-center gap-2"
            data-testid="proc-tags-category-filter"
          >
            <Button
              type="button"
              size="xs"
              variant={categoryFilter === 'all' ? 'secondary' : 'ghost'}
              onClick={() => setCategoryFilter('all')}
              data-testid="proc-tags-cat-filter-all"
            >
              <span>{t('settings.proc_tags_cat_all')}</span>
              <span className="font-mono text-3xs opacity-75">{rules.length}</span>
            </Button>
            {PROCESS_TAG_CATEGORIES.map((cat) => {
              const count = categoryCounts.get(cat) ?? 0;
              if (count === 0) return null;
              return (
                <Button
                  key={cat}
                  type="button"
                  size="xs"
                  variant={categoryFilter === cat ? 'secondary' : 'ghost'}
                  onClick={() => setCategoryFilter(cat)}
                  data-testid={`proc-tags-cat-filter-${cat}`}
                >
                  <span>{t(CATEGORY_LABEL_KEYS[cat])}</span>
                  <span className="font-mono text-3xs opacity-75">{count}</span>
                </Button>
              );
            })}
          </div>
        </div>
      )}

      <HairlineList>
        {rules.length === 0 ? (
          <EmptyState
            size="row"
            title={t('settings.proc_tags_empty')}
            actions={[
              {
                label: t('settings.proc_tags_reset'),
                onClick: handleResetDefaults,
                variant: 'secondary',
              },
            ]}
          />
        ) : filteredRules.length === 0 ? (
          <EmptyState
            size="row"
            title={t('settings.proc_tags_filter_empty')}
            actions={[
              {
                label: t('settings.proc_tags_clear_filter'),
                onClick: () => {
                  setCategoryFilter('all');
                  setSearchQuery('');
                },
                variant: 'ghost',
              },
            ]}
          />
        ) : (
          filteredRules.map((rule) => {
            const displayLabel = formatProcessTagRuleLabel(rule, t);
            return (
              <HairlineListItem
                key={rule.id}
                selected={draft?.id === rule.id}
                data-testid={`proc-tag-rule-${rule.id}`}
                className={cn(
                  'flex flex-col gap-2 px-4 py-3 transition-opacity sm:flex-row sm:items-center sm:justify-between',
                  !rule.enabled && 'opacity-55'
                )}
              >
                <div className="flex min-w-0 flex-1 flex-col gap-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge
                      variant="outline"
                      className={cn('text-2xs font-medium', processTagBadgeClass(rule.tone))}
                    >
                      <span className={cn('size-2 rounded-full', processTagDotClass(rule.tone))} />
                      <span>{displayLabel}</span>
                    </Badge>
                    <Badge variant="secondary" className="text-3xs">
                      {t(CATEGORY_LABEL_KEYS[rule.category])}
                    </Badge>
                    {rule.caseSensitive && (
                      <Badge variant="outline" className="font-mono text-3xs">
                        Aa
                      </Badge>
                    )}
                  </div>
                  <div
                    className="truncate font-mono text-2xs text-muted-foreground"
                    title={rule.pattern}
                  >
                    /{rule.pattern}/{rule.caseSensitive ? '' : 'i'}
                  </div>
                </div>

                <div className="flex shrink-0 items-center gap-2">
                  <Switch
                    checked={rule.enabled}
                    aria-label={`${displayLabel} ${t('settings.proc_tags_toggle_aria')}`}
                    data-testid={`proc-tag-toggle-${rule.id}`}
                    onCheckedChange={(checked) => handleToggleRule(rule.id, checked)}
                  />
                  <TooltipLabel content={t('common.edit')}>
                    <Button
                      type="button"
                      size="icon-xs"
                      variant="ghost"
                      aria-label={`${t('common.edit')} ${displayLabel}`}
                      data-testid={`proc-tag-edit-${rule.id}`}
                      onClick={() => openEditDraft(rule)}
                    >
                      <HugeiconsIcon icon={PencilEdit01Icon} strokeWidth={2} className="size-4" />
                    </Button>
                  </TooltipLabel>
                  <TooltipLabel content={t('common.delete')}>
                    <Button
                      type="button"
                      size="icon-xs"
                      variant="ghost"
                      aria-label={`${t('common.delete')} ${displayLabel}`}
                      data-testid={`proc-tag-delete-${rule.id}`}
                      onClick={() => handleDeleteRule(rule)}
                      className="text-muted-foreground hover:text-destructive"
                    >
                      <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} className="size-4" />
                    </Button>
                  </TooltipLabel>
                </div>
              </HairlineListItem>
            );
          })
        )}
      </HairlineList>
    </section>
  );
};
