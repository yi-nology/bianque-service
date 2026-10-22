// 凭证平面端点：类型名册 / 实例 CRUD / 启停 / 连通性测试 / 系统级审计。
// 语义：凭证永不回传明文（masked 掩码视图）；修改在 MCP server 重启后生效（staging-at-boot）。
import type {
  AuditListView,
  CreateCredentialReq,
  CredOAuthAuthorizeReq,
  CredentialDeleteView,
  CredentialNlDraftReq,
  CredentialNlDraftView,
  CredentialResyncListView,
  CredentialTestView,
  CredentialView,
  DeleteCredentialReq,
  ListCredentialTypesView,
  ListCredentialsView,
  SetCredentialEnabledReq,
  TestCredentialReq,
  UpdateCredentialReq,
} from '../types/api';
import { BASE, get, post } from './client';

export function listCredentialTypes(): Promise<ListCredentialTypesView> {
  return get(`${BASE}/credential-types`);
}

export function listCredentials(): Promise<ListCredentialsView> {
  return get(`${BASE}/credentials`);
}

export function createCredential(body: {
  name: string;
  type: string;
  fields: Record<string, string>;
  labels?: string[];
  scope?: string;   // 作用域三档（批次九十四）：global|team|user；缺省 global
  team_id?: string; // scope=team 必填
}): Promise<CredentialView> {
  return post(`${BASE}/credentials/create`, body satisfies Partial<CreateCredentialReq>);
}

// 更新：fields 中 secret 类字段传空串=保持不变（前端编辑态留空语义）。
export function updateCredential(
  name: string,
  fields: Record<string, string>,
  labels?: string[],
  scope?: string,   // 带值才迁移（空=保持不变）
  teamId?: string,
): Promise<CredentialView> {
  return post(`${BASE}/credentials/update`, { name, fields, labels, scope, team_id: teamId } satisfies Partial<UpdateCredentialReq>);
}

export function deleteCredential(name: string): Promise<CredentialDeleteView> {
  return post(`${BASE}/credentials/delete`, { name } satisfies Partial<DeleteCredentialReq>);
}

export function setCredentialEnabled(name: string, enabled: boolean): Promise<CredentialView> {
  return post(`${BASE}/credentials/enabled`, { name, enabled } satisfies Partial<SetCredentialEnabledReq>);
}

// 连通性测试：supported=false 表示类型未声明测试；设施不可用 ≠ 凭证坏。
export function testCredential(name: string): Promise<CredentialTestView> {
  return post(`${BASE}/credentials/test`, { name } satisfies Partial<TestCredentialReq>);
}

// 自然语言配置草稿（批次一百八十三）：LLM 产「类型+实例名+非敏感字段」草稿→服务端
// 注册表校验，不落库——ok 回填新建表单人工确认，secret 类永远在表单里粘贴（服务端
// 强制剥离，不进对话/草稿）。真 LLM 实测 10~30s+（自修轮更久），10s 全站缺省必断
//（批次一百八十二实弹形态）——宽限 120s，同 chains/automations nl-draft。
export function nlDraftCredential(text: string): Promise<CredentialNlDraftView> {
  return post(`${BASE}/credentials/nl-draft`, { text } satisfies Partial<CredentialNlDraftReq>, 120_000);
}

export function listAudit(typePrefix: string, limit = 50, offset = 0): Promise<AuditListView> {
  return get(`${BASE}/audit?type_prefix=${encodeURIComponent(typePrefix)}&limit=${limit}&offset=${offset}`);
}

// OAuth2 动态授权（批次一百九十七 R8）：发起授权换 IdP 跳转 URL（新窗完成授权码流，
// 回调自动关闭页）。类型=oauth2 的实例才可授权。
export function oauthAuthorize(name: string): Promise<{ name: string; auth_url: string }> {
  return post(`${BASE}/credentials/oauth/authorize`, { name } satisfies Partial<CredOAuthAuthorizeReq>);
}

// resyncCredentials 凭证重物化（staging 重物化，admin-only）：把已落库的凭证改动重新
// 物化到各 server 的 staging 面。**ssh 类**消费端每次建连重读 → 免进程重启即生效；
// env 绑定具体实例路径型（kubeconfig 等）新增实例仍需进程重启。
// 响应逐 server 如实返回 staged/skipped——**判据在生产者**（后端 restageAll），
// 界面不自行推断哪个生效了。IDL 方法不带 req 参数（无请求体）。
export function resyncCredentials(): Promise<CredentialResyncListView> {
  return post(`${BASE}/credentials/resync`, {});
}
