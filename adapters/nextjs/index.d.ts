export interface LoupeRoute {
  name: string;
  path: string;
  kind?: string;
  hash?: string;
  discover_form?: boolean;
  form_schema?: Record<string, unknown>;
  form_rules?: Record<string, string[]>;
}

export interface NextManifestOptions {
  rootDir?: string;
  enabled?: boolean;
  formSchemas?: Record<string, Record<string, unknown>>;
  formRules?: Record<string, Record<string, string[]>>;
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
