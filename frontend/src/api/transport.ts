import type { saveBlobWithPicker } from '../lib/saveFile.ts';

export type JavaRecipesModule = typeof import('../lib/java/javaRecipes.ts');

export interface ApiTransport {
  req<T>(path: string, init?: RequestInit): Promise<T>;
  reqBlobResponse(path: string): Promise<{ blob: Blob; headers: Headers }>;
  uploadFormData<T>(
    path: string,
    formData: FormData,
    onProgress?: (loaded: number, total: number) => void,
    signal?: AbortSignal
  ): Promise<T>;
  sitePath(id: string, suffix?: string): string;
  apiURL(path: string): string;
  getSessionToken(): string;
  isDesktopRuntime(): boolean;
  loadJavaRecipesModule(): Promise<JavaRecipesModule>;
  saveBlobWithPicker: typeof saveBlobWithPicker;
}
