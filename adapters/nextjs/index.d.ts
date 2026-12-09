export interface LoupeRoute {
  name: string;
  path: string;
  kind?: string;
  hash?: string;
}

export interface NextManifestOptions {
  rootDir?: string;
  enabled?: boolean;
  extraRoutes?: LoupeRoute[];
  personas?: Array<{ name: string; headers?: Record<string, string> }>;
}

export function buildNextManifest(options?: NextManifestOptions): {
  version: string;
  framework: string;
  prefix: string;
  assets_hash: string;
  routes: LoupeRoute[];
};

export function createLoupeManifestHandler(options?: NextManifestOptions): () => Promise<Response>;
