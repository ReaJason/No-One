import React, { useEffect, useMemo, useState } from 'react';

import { EmptyState } from '@/components/empty/EmptyState';
import { Badge } from '@/components/ui/badge';
import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
  useComboboxAnchor,
} from '@/components/ui/combobox';
import { Field, FieldDescription, FieldLabel } from '@/components/ui/field';
import { DisabledTooltipWrapper, TruncatedTooltip } from '@/components/ui/tooltip';
import { useI18n } from '@/lib/i18n';
import type { JavaPackerCategory } from '@/types';

interface Props {
  categories: JavaPackerCategory[];
  value: string;
  onChange: (value: string) => void;
}

export const PackerSelector: React.FC<Props> = ({ categories, value, onChange }) => {
  const { t } = useI18n();
  const categoryAnchor = useComboboxAnchor();
  const variantAnchor = useComboboxAnchor();
  const [categoryQuery, setCategoryQuery] = useState('');
  const [variantQuery, setVariantQuery] = useState('');

  const values = useMemo(
    () =>
      categories.flatMap((category) =>
        category.children.length > 0 ? category.children : [category.name]
      ),
    [categories]
  );

  useEffect(() => {
    if (values.length === 0 || values.includes(value)) return;
    onChange(values.includes('DefaultBase64') ? 'DefaultBase64' : values[0]);
  }, [values, value, onChange]);

  const categoryByName = useMemo(
    () => new Map(categories.map((category) => [category.name, category])),
    [categories]
  );

  const activeCategory = useMemo(
    () =>
      categories.find((category) => category.name === value || category.children.includes(value)) ??
      categories[0],
    [categories, value]
  );

  const categoryItems = useMemo(() => categories.map((category) => category.name), [categories]);

  const variantItems = useMemo(() => {
    if (!activeCategory) return [];
    return activeCategory.children.length > 0 ? activeCategory.children : [activeCategory.name];
  }, [activeCategory]);

  const label = (name: string) => (name === 'class' ? t('modal.javagen_packer_class') : name);

  const selectCategory = (name: string | null) => {
    const category = name ? categoryByName.get(name) : undefined;
    if (category) onChange(category.children[0] ?? category.name);
  };

  return (
    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
      <Field>
        <FieldLabel htmlFor="javagen-packer-category">
          {t('modal.javagen_packer_category')}
        </FieldLabel>
        <Combobox
          autoHighlight
          items={categoryItems}
          value={activeCategory?.name ?? null}
          itemToStringLabel={(val) => (val ? label(val) : '')}
          onInputValueChange={(val) => setCategoryQuery(val)}
          onValueChange={selectCategory}
        >
          <ComboboxInput
            anchorRef={categoryAnchor}
            id="javagen-packer-category"
            size="sm"
            data-testid="javagen-packer-category"
            className="w-full"
            placeholder={t('modal.javagen_packer_search')}
          />
          <ComboboxContent anchor={categoryAnchor}>
            <ComboboxEmpty>
              <EmptyState
                size="menu"
                announce
                className="px-0 py-0 text-center"
                title={
                  categoryQuery.trim()
                    ? t('modal.javagen_packer_empty', { query: categoryQuery.trim() })
                    : t('common.no_matches')
                }
              />
            </ComboboxEmpty>
            <ComboboxList>
              {(name: string) => {
                const category = categoryByName.get(name);
                const childCount = category?.children.length ?? 0;
                const display = label(name);
                return (
                  <ComboboxItem
                    key={name}
                    value={name}
                    data-testid={`javagen-packer-category-option-${name}`}
                  >
                    <TruncatedTooltip
                      focusable={false}
                      className="min-w-0 flex-1"
                      content={display}
                    >
                      {display}
                    </TruncatedTooltip>
                    {childCount > 0 && (
                      <Badge
                        variant={activeCategory?.name === name ? 'secondary' : 'outline'}
                        className="h-4 shrink-0 px-2 text-[10px] font-normal tabular-nums"
                      >
                        {childCount}
                      </Badge>
                    )}
                  </ComboboxItem>
                );
              }}
            </ComboboxList>
          </ComboboxContent>
        </Combobox>
      </Field>

      <Field>
        <FieldLabel htmlFor="javagen-packer-variant">
          {t('modal.javagen_packer_variant')}
        </FieldLabel>
        <DisabledTooltipWrapper
          reason={variantItems.length <= 1 ? t('modal.javagen_packer_single_variant') : undefined}
        >
          <Combobox
            autoHighlight
            disabled={variantItems.length <= 1}
            items={variantItems}
            value={value || null}
            itemToStringLabel={(val) => (val ? label(val) : '')}
            onInputValueChange={(val) => setVariantQuery(val)}
            onValueChange={(next) => {
              if (next) onChange(next);
            }}
          >
            <ComboboxInput
              anchorRef={variantAnchor}
              id="javagen-packer-variant"
              size="sm"
              data-testid="javagen-packer-variant"
              disabled={variantItems.length <= 1}
              className="w-full"
              placeholder={t('modal.javagen_packer_search')}
            />
            <ComboboxContent anchor={variantAnchor}>
              <ComboboxEmpty>
                <EmptyState
                  size="menu"
                  announce
                  className="px-0 py-0 text-center"
                  title={
                    variantQuery.trim()
                      ? t('modal.javagen_packer_empty', { query: variantQuery.trim() })
                      : t('common.no_matches')
                  }
                />
              </ComboboxEmpty>
              <ComboboxList>
                {(name: string) => {
                  const display = label(name);
                  return (
                    <ComboboxItem
                      key={name}
                      value={name}
                      data-testid={`javagen-packer-variant-option-${name}`}
                    >
                      <TruncatedTooltip
                        focusable={false}
                        className="min-w-0 flex-1"
                        content={display}
                      >
                        {display}
                      </TruncatedTooltip>
                    </ComboboxItem>
                  );
                }}
              </ComboboxList>
            </ComboboxContent>
          </Combobox>
        </DisabledTooltipWrapper>
        {variantItems.length <= 1 && (
          <FieldDescription>{t('modal.javagen_packer_single_variant')}</FieldDescription>
        )}
      </Field>
    </div>
  );
};
