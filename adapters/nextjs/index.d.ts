export interface LoupeCondition {
  field: string;
  op: '==' | '!=' | 'in' | 'not_in' | '>' | '<' | '>=' | '<=' | 'truthy' | 'falsy';
  value?: string;
  values?: string[];
}

export interface LoupeFieldValidation {
  field: string;
  selector: string;
  control: string;
  editable?: boolean;
  visible?: boolean;
  read_only?: boolean;
  always_required?: boolean;
  options?: string[];
  visible_when?: LoupeCondition | LoupeCondition[];
  required_when?: LoupeCondition | LoupeCondition[];
  disabled_when?: LoupeCondition | LoupeCondition[];
  browser_attributes?: Record<string, string>;
}

export interface LoupeActionOutcome {
  closes_dialog?: boolean;
  sends_request?: boolean;
  request?: { method?: string; path?: string };
  keeps_form_values?: boolean;
  reloads?: boolean;
  flash?: boolean;
  flash_selector?: string;
  side_effects?: boolean;
}

export interface LoupeRecordChecks {
  row_edits?: LoupeRowEdit[];
  drag_cancels?: LoupeDragCancel[];
  equivalent_actions?: LoupeEquivalentAction[];
  validation_recoveries?: LoupeValidationRecovery[];
  autosave_switches?: LoupeAutosaveSwitch[];
  upload_races?: LoupeUploadRace[];
}

export interface LoupeRecordOperation {
  action: string;
  selector?: string;
  value?: string;
}

export interface LoupeRowEdit {
  viewport?: string;
  rows: string;
  key: string;
  target: string;
  neighbor: string;
  field: string;
  value: string;
  before_edit: LoupeRecordOperation[];
  save: string;
  saved: string;
  reopen: string;
}

export interface LoupeDragCancel {
  active?: string;
  rows: string;
  key: string;
  from: string;
  to: string;
  outside?: string;
  scroll_container?: string;
  probe: string;
  probe_result: string;
}

export interface LoupeActionVariant {
  name: string;
  start: string;
  steps: LoupeRecordOperation[];
}

export interface LoupeObservable {
  selector: string;
  before: string;
  after: string;
}

export interface LoupeEquivalentAction {
  variants: LoupeActionVariant[];
  outputs: LoupeObservable[];
}

export interface LoupeRecordField {
  selector: string;
  value: string;
}

export interface LoupeValidationRecovery {
  error_text?: string;
  field: string;
  invalid: string;
  valid: string;
  keep: LoupeRecordField[];
  save: string;
  error: string;
  saved: string;
  request: {method: string; path: string};
  error_status: number;
  reopen: string;
  count: string;
  before: number;
  record: string;
}

export interface LoupeAutosaveSwitch {
  field: string;
  value: string;
  other_value: string;
  switch: string;
  other_marker: string;
  first: string;
  second: string;
  request: {method: string; path: string};
}

export interface LoupeUploadRace {
  settled?: string;
  input: string;
  request: {method: string; path: string};
  replacement_request?: string;
  cancel?: string;
  save: string;
  saved: string;
  reopen: string;
  attachments: string;
  name_attribute?: string;
}

export interface LoupeFormContract {
  record_checks?: LoupeRecordChecks;
  retry_saves?: Array<{ edits: Array<{field: string; value: string}>; save: string; request: {method: string; path: string}; error: string; retry: string; saved: string; reopen: string; count: string; before: string }>;
  concurrent_edits?: Array<{first: {field: string; value: string}; second: {field: string; value: string}; save: string; saved: string; peer?: string; conflict?: string}>;
  history_checks?: Array<{edits?: Array<{field: string; value: string}>; link: string; detail?: string; scroll?: boolean; scroll_selector?: string; reload?: boolean}>;
  outputs?: string[];
  order_checks?: Array<{ fields: string[]; output: string; values?: Record<string, string>; expected?: string }>;
  search_races?: Array<{ field: string; first: string; latest: string; hold_path: string; latest_path: string; settled?: string; observe_ms?: number; output: string; expected: string }>;
  persistence?: { preflight?: string; absent?: string; fields: string[]; save: string; saved: string; reopen: string; cleanup?: string; cleaned?: string; order_scope?: string; order?: string[] };
  tab_order?: string[];
  paths?: Record<string, Array<{
    action: 'click' | 'wait_visible' | 'wait_hidden' | 'select' | 'fill' | 'check' | 'uncheck';
    selector: string;
    value?: string;
  }>>;
  unsupported?: Array<{ field?: string; reason: string }>;
  actions?: Array<{
    name: string;
    label?: string;
    selector: string;
    modal?: boolean;
    dialog?: string;
    close_button?: boolean;
    close?: string;
    restore_focus?: boolean;
    single_request?: { method: string; path: string };
    confirm_selector?: string;
    form_selector?: string;
    cancel?: LoupeActionOutcome;
    success?: LoupeActionOutcome;
  }>;
  wizards?: Array<{ id?: string; start: number; next?: string; previous?: string; steps: Array<{ id?: string; selector?: string; label?: string; fields: string[] }> }>;
}

export interface LoupeRoute {
  name: string;
  path: string;
  kind?: string;
  hash?: string;
  discover_form?: boolean;
  field_validation?: LoupeFieldValidation[];
  form?: LoupeFormContract;
  expect_status?: number;
  form_schema?: Record<string, unknown>;
  form_rules?: Record<string, string[]>;
}

export interface NextManifestOptions {
  rootDir?: string;
  enabled?: boolean;
  formContracts?: Record<string, Pick<LoupeRoute, 'field_validation' | 'form' | 'expect_status'>>;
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
