export interface LoupeRoute {
  name: string;
  path: string;
  kind?: string;
  hash?: string;
}

export interface NuxtManifestOptions {
  rootDir?: string;
  enabled?: boolean;
  extraRoutes?: LoupeRoute[];
  personas?: Array<{ name: string; headers?: Record<string, string> }>;
}

export function buildNuxtManifest(options?: NuxtManifestOptions): {
  version: string;
  framework: string;
  prefix: string;
  routes: LoupeRoute[];
};

export function createLoupeNuxtHandler(options?: NuxtManifestOptions): (event?: any) => any;
