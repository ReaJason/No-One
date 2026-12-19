import { ensureDesktopBinary } from './server';

export default async function ensureDesktopBinSetup(): Promise<void> {
  ensureDesktopBinary();
}
