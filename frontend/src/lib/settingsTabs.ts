export type SettingsTab =
  | 'appearance'
  | 'opsec'
  | 'transfers'
  | 'proxy_presets'
  | 'process_tags'
  | 'portscan'
  | 'workspace'
  | 'about';

export function isSettingsTab(value: string | null | undefined): value is SettingsTab {
  return (
    value === 'appearance' ||
    value === 'opsec' ||
    value === 'transfers' ||
    value === 'proxy_presets' ||
    value === 'process_tags' ||
    value === 'portscan' ||
    value === 'workspace' ||
    value === 'about'
  );
}
