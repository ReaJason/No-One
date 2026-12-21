import type { DatabaseColumnMeta } from '@/types';

export type TableSubView = 'data' | 'structure' | 'ddl';
export type TableCatalogAction = 'columns' | 'indexes' | 'constraints' | 'triggers' | 'ddl';

export interface TableCatalogLoadedState {
  columns: boolean;
  indexes: boolean;
  constraints: boolean;
  triggers: boolean;
  ddl: boolean;
}

export function createEmptyCatalogLoadedState(): TableCatalogLoadedState {
  return {
    columns: false,
    indexes: false,
    constraints: false,
    triggers: false,
    ddl: false,
  };
}

export function planTableCatalogActions(params: {
  subView: TableSubView;
  loaded: TableCatalogLoadedState;
  refresh?: boolean;
  canExtractDdl: boolean;
  needIndexFallback?: boolean;
}): TableCatalogAction[] {
  const { subView, loaded, refresh = false, canExtractDdl, needIndexFallback = false } = params;

  if (subView === 'data') {
    const actions: TableCatalogAction[] = [];
    if (refresh || !loaded.columns) {
      actions.push('columns');
    } else if (needIndexFallback && !loaded.indexes) {
      actions.push('indexes');
    }
    return actions;
  }

  if (subView === 'structure') {
    const needed: TableCatalogAction[] = ['columns', 'indexes', 'constraints', 'triggers'];
    return refresh ? needed : needed.filter((act) => !loaded[act]);
  }

  if (!canExtractDdl) {
    return [];
  }
  return refresh || !loaded.ddl ? ['ddl'] : [];
}

export function shouldFetchIndexesFallbackForDataView(params: {
  columns: readonly DatabaseColumnMeta[];
  objectType: string;
  readOnly: boolean;
  structuredMutateSupported: boolean;
  indexesAlreadyLoaded: boolean;
  refresh?: boolean;
}): boolean {
  const {
    columns,
    objectType,
    readOnly,
    structuredMutateSupported,
    indexesAlreadyLoaded,
    refresh = false,
  } = params;
  if (objectType !== 'table' || readOnly || !structuredMutateSupported) {
    return false;
  }
  if (!refresh && indexesAlreadyLoaded) {
    return false;
  }
  return !columns.some((col) => Boolean(col.primary_key));
}

export function nextLoadedStateOnRefresh(
  prev: TableCatalogLoadedState,
  subView: TableSubView
): TableCatalogLoadedState {
  if (subView === 'data') {
    return {
      columns: false,
      indexes: false,
      constraints: false,
      triggers: false,
      ddl: false,
    };
  }
  if (subView === 'structure') {
    return {
      ...prev,
      columns: false,
      indexes: false,
      constraints: false,
      triggers: false,
      ddl: false,
    };
  }
  return {
    ...prev,
    ddl: false,
  };
}
