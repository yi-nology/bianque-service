// ── 凭证管理（spec 2026-09-11-credential-plane-design §10；与 idl/bianque.thrift 一一对应）──
export interface FieldDefView {
  name: string;
  title: string;
  kind: 'string' | 'int' | 'bool' | 'enum' | 'secret' | 'secret_multiline' | 'credential_ref' | string;
  required: boolean;
  default?: string;
  options?: string[];
  placeholder?: string;
  help?: string;
  ref_type?: string; // kind=credential_ref 的目标类型
  mask?: 'hidden' | 'fingerprint' | string;
}

export interface CredentialTypeView {
  name: string;
  title: string;
  maturity?: string;
  category?: 'hosts' | 'kubernetes' | 'observability' | 'knowledge' | 'collab' | 'itsm' | 'storage' | string; // 领域分组，空=未分组（归「其他」）
  fields: FieldDefView[];
  testable: boolean;
}

export interface ListCredentialTypesResult {
  types: CredentialTypeView[];
}

export interface CredentialView {
  name: string;
  type: string;
  enabled: boolean;
  masked: Record<string, string>; // 掩码视图，永不回明文
  labels?: string[];
  last_test_at?: string;
  last_test_ok?: boolean;
  has_last_test?: boolean;
  last_test_reason?: string;
  created_at?: string;
  updated_at?: string;
  staged_servers?: string[];
  used_by_packs?: string[]; // requires_credentials 引用该类型的领域包（血缘）
  scope?: string;  // 作用域三档（批次九十四）：global|team|user；空=global
  team_id?: string;
  creator?: string;
}

export interface ListCredentialsResult {
  credentials: CredentialView[];
}

export interface CredentialTestResult {
  supported: boolean; // 类型未声明测试=false
  skipped?: boolean; // 前置守卫不满足（如 mode=local）
  ok: boolean;
  reason?: string;
  latency_ms?: number;
}

export interface CredentialDeleteResult {
  name: string;
  staged_servers?: string[];
}

export interface CredentialRequirementView {
  type: string;
  satisfied: boolean;
}
