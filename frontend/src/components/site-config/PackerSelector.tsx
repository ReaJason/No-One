import React, { useEffect, useMemo } from 'react';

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
import { Field, FieldLabel } from '@/components/ui/field';
import { TruncatedTooltip } from '@/components/ui/tooltip';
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
      categories.find(
        (category) => category.name === value || category.children.includes(value)
      ) ?? categories[0],
    [categories, value]
  );

  const categoryItems = useMemo(
    () => categories.map((category) => category.name),
    [categories]
  );

  const variantItems = useMemo(() => {
    if (!activeCategory) return [];
    return activeCategory.children.length > 0
      ? activeCategory.children
      : [activeCategory.name];
  }, [activeCategory]);

  const label = (name: string) =>
    name === 'class' ? t('modal.javagen_packer_class') : name;

  const selectCategory = (name: string | null) => {
    const category = name ? categoryByName.get(name) : undefined;
    if (category) onChange(category.children[0] ?? category.name);
  };

  return (
    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
      <Field className="gap-1.5">
        <FieldLabel htmlFor="javagen-packer-category">
          {t('modal.javagen_packer_category')}
        </FieldLabel>
        <Combobox
          autoHighlight
          items={categoryItems}
          value={activeCategory?.name ?? null}
          onValueChange={selectCategory}
        >
          <ComboboxInput
            anchorRef={categoryAnchor}
            id="javagen-packer-category"
            data-testid="javagen-packer-category"
            className="w-full"
            placeholder={t('modal.javagen_packer_search')}
          />
          <ComboboxContent anchor={categoryAnchor}>
            <ComboboxEmpty>{t('modal.javagen_packer_empty')}</ComboboxEmpty>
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
                    <TruncatedTooltip focusable={false} className="min-w-0 flex-1" content={display}>
                      {display}
                    </TruncatedTooltip>
                    {childCount > 0 && (
                      <Badge
                        variant={activeCategory?.name === name ? 'secondary' : 'outline'}
                        className="h-4 shrink-0 px-1.5 text-[10px] font-normal tabular-nums"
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

      <Field className="gap-1.5">
        <FieldLabel htmlFor="javagen-packer-variant">
          {t('modal.javagen_packer_variant')}
        </FieldLabel>
        <Combobox
          autoHighlight
          items={variantItems}
          value={value || null}
          onValueChange={(next) => {
            if (next) onChange(next);
          }}
        >
          <ComboboxInput
            anchorRef={variantAnchor}
            id="javagen-packer-variant"
            data-testid="javagen-packer-variant"
            className="w-full"
            placeholder={t('modal.javagen_packer_search')}
          />
          <ComboboxContent anchor={variantAnchor}>
            <ComboboxEmpty>{t('modal.javagen_packer_empty')}</ComboboxEmpty>
            <ComboboxList>
              {(name: string) => {
                const display = label(name);
                return (
                  <ComboboxItem
                    key={name}
                    value={name}
                    data-testid={`javagen-packer-variant-option-${name}`}
                  >
                    <TruncatedTooltip focusable={false} className="min-w-0 flex-1" content={display}>
                      {display}
                    </TruncatedTooltip>
                  </ComboboxItem>
                );
              }}
            </ComboboxList>
          </ComboboxContent>
        </Combobox>
      </Field>
    </div>
  );
};
