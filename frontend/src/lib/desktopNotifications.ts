import { ApiError } from './errors.ts';

export type DesktopNotificationPermissionState = 'granted' | 'denied' | 'unsupported';

export interface DesktopNotificationBridge {
  isDesktopRuntime: () => boolean;
  sendDesktopNotification: (body: {
    id?: string;
    title: string;
    body: string;
    site_id?: string;
  }) => Promise<{ delivered: boolean; status: 'delivered' | 'denied' | 'unsupported' }>;
}

let desktopNotificationBridge: DesktopNotificationBridge | null = null;
let desktopPermissionState: DesktopNotificationPermissionState = 'granted';
const listeners = new Set<() => void>();

function notifyListeners(): void {
  for (const listener of listeners) {
    listener();
  }
}

export function registerDesktopNotifications(bridge: DesktopNotificationBridge | null): void {
  desktopNotificationBridge = bridge;
}

export function setDesktopNotificationsSupported(supported: boolean): void {
  const next: DesktopNotificationPermissionState = supported
    ? desktopPermissionState === 'denied'
      ? 'denied'
      : 'granted'
    : 'unsupported';
  if (next === desktopPermissionState) return;
  desktopPermissionState = next;
  notifyListeners();
}

export function resetDesktopNotificationStateForTest(): void {
  desktopPermissionState = 'granted';
  notifyListeners();
}

export function getDesktopNotificationPermissionState(): DesktopNotificationPermissionState | null {
  if (!desktopNotificationBridge?.isDesktopRuntime()) {
    return null;
  }
  return desktopPermissionState;
}

export function subscribeDesktopNotificationState(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

export async function sendDesktopSystemNotification(input: {
  id?: string;
  title: string;
  body: string;
  siteId?: string;
}): Promise<'handled' | 'fallback'> {
  if (!desktopNotificationBridge?.isDesktopRuntime()) {
    return 'fallback';
  }
  if (desktopPermissionState === 'unsupported') {
    return 'handled';
  }
  try {
    const res = await desktopNotificationBridge.sendDesktopNotification({
      ...(input.id ? { id: input.id } : {}),
      title: input.title,
      body: input.body,
      ...(input.siteId ? { site_id: input.siteId } : {}),
    });
    const nextState: DesktopNotificationPermissionState =
      res.status === 'denied' ? 'denied' : res.status === 'unsupported' ? 'unsupported' : 'granted';
    if (nextState !== desktopPermissionState) {
      desktopPermissionState = nextState;
      notifyListeners();
    }
    return 'handled';
  } catch (err) {
    if (err instanceof ApiError && err.code === 'desktop_unavailable') {
      return 'fallback';
    }
    return 'handled';
  }
}
