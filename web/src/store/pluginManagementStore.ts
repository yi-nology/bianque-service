// 插件管理 store（批597 前端第一步，对标 ZCode pluginManagementStore）：把
// PluginsView 单文件的 useState+直调 api 拆成 store 分层——清单/组成双视图拉取、
// 操作队列（running→success/error + 成功后重拉真值）、披露分类（变更面（破坏性）
// 工具授权 / 环境前提未满足两类「知情同意」词面的判定单源）、诊断摘要（warning
// 聚合）。交互词面串逐字沿用旧组件（后续组件任务按这些词面接披露 Modal）。
import { errMsg } from '../api/client';
import { create } from 'zustand';
import * as pluginsApi from '../api/plugins';
import type { MarketEntryView, PluginAdminView, PluginView } from '../types/api';

// 操作种类词表：rollback=回滚到上一历史版本（批次四百三十八）；toggle=包级启停；
// reload=全量重载；config=包用户配置保存（批598E）。错误兜底文案映射见 OP_FALLBACK
//（逐字沿用旧组件）。
export type PluginOpKind = 'install' | 'upgrade' | 'uninstall' | 'rollback' | 'toggle' | 'reload' | 'config';
export type PluginOpStatus = 'running' | 'success' | 'error';

// 需要管理员「知情同意」的两类拒绝面（服务端词面判定）：
// destructive_tools=包带入变更面（破坏性）工具授权；missing_deps=环境前提未满足。
export type PluginConsentKind = 'destructive_tools' | 'missing_deps';

export interface PluginOperation {
  id: number;
  kind: PluginOpKind;
  label: string;
  status: PluginOpStatus;
  startedAt: number;
  error?: string;
}

// runOperation 的结构化回执：ok=成败；error=errMsg 提取的原始文案；
// consent=命中披露面时告知组件弹「知情同意」确认（generic 拒绝时缺省）。
export interface OperationResult {
  ok: boolean;
  error?: string;
  consent?: PluginConsentKind;
}

export interface ClassifiedError {
  kind: PluginConsentKind | 'generic';
  rawMsg: string;
}

export type PluginHubTab = 'plugins' | 'skills' | 'mcp';

// 插件 Tab 双视图分段（批598 A）：installed=已安装清单（批597 产物）；market=市场目录。
export type PluginMarketView = 'installed' | 'market';

// 诊断摘要行（selectDiagnosticsSummary）：只聚合 severity==='warning'
// （informational=观测+已自愈，不进需人工摘要）。
export interface DiagnosticsSummaryRow {
  code: string;
  severity: string;
  count: number;
}

export interface PluginManagementState {
  // admin 登记视图（含 diagnostics / tool_surface）
  plugins: PluginAdminView[];
  // 装配/组成视图（experts/skills/chains/mcp_manifests 聚合，搜索词面与详情抽屉共用）
  components: PluginView[];
  loading: boolean;
  // fetchAll 失败信息（store 不弹 UI，由组件层显形）
  fetchError: string | null;
  operations: PluginOperation[];
  // 启停中（in-flight）的包名：组件据此禁用对应 Switch 防双击
  togglingPluginName: string | null;
  searchQuery: string;
  activeTab: PluginHubTab;
  // 详情抽屉当前包名（组件从 components 按名解析 PluginView）
  detailName: string | null;

  // ── 市场切片（批598 A）──
  // 市场目录行（hub 索引 × 本机登记态合并视图）；Loading/Error 分离——失败落
  // marketFetchError 由组件层显形（不弹 toast、不伪装空目录），同 fetchError 纪律。
  marketEntries: MarketEntryView[];
  marketLoading: boolean;
  marketFetchError: string | null;
  // 本次目录实际来源（hub_url 展示面）
  marketHubUrl: string;
  // 插件 Tab 分段控制态（默认已安装）
  marketView: PluginMarketView;
  // 市场搜索词（独立于已安装搜索 searchQuery）
  marketQuery: string;

  fetchAll: () => Promise<void>;
  fetchMarket: () => Promise<void>;
  installFromMarket: (name: string, allowDestructiveTools?: boolean) => Promise<OperationResult>;
  upgradeFromMarket: (name: string, allowDestructiveTools?: boolean) => Promise<OperationResult>;
  saveUserConfig: (name: string, values: Record<string, string>) => Promise<OperationResult>;
  runOperation: (kind: PluginOpKind, label: string, fn: () => Promise<unknown>) => Promise<OperationResult>;
  classifyError: (rawMsg: string) => ClassifiedError;
  setToggling: (name: string | null) => void;
  setSearchQuery: (q: string) => void;
  setActiveTab: (tab: PluginHubTab) => void;
  setDetailName: (name: string | null) => void;
  setMarketView: (v: PluginMarketView) => void;
  setMarketQuery: (q: string) => void;
  dismissOperation: (id: number) => void;
  clearFinishedOperations: () => void;
}

// 操作失败兜底文案（errMsg 仅在 throw 非 Error 时使用；逐字沿用旧组件的按动词兜底）。
const OP_FALLBACK: Record<PluginOpKind, string> = {
  install: '安装失败',
  upgrade: '升级失败',
  uninstall: '卸载失败',
  rollback: '回滚失败',
  toggle: '启停失败',
  reload: '重载失败',
  config: '配置保存失败',
};

let operationSeq = 0;

export const usePluginManagementStore = create<PluginManagementState>((set, get) => ({
  plugins: [],
  components: [],
  loading: false,
  fetchError: null,
  operations: [],
  togglingPluginName: null,
  searchQuery: '',
  activeTab: 'plugins',
  detailName: null,

  marketEntries: [],
  marketLoading: false,
  marketFetchError: null,
  marketHubUrl: '',
  marketView: 'installed',
  marketQuery: '',

  // 登记视图与组成视图并行拉取；失败态如实显形（专家名册同款纪律：静默吞会把
  // 故障伪装成「清单为空」误导空态）。
  fetchAll: async () => {
    set({ loading: true });
    try {
      const [admin, list] = await Promise.all([pluginsApi.listPluginAdmin(), pluginsApi.listPlugins()]);
      set({ plugins: admin.plugins, components: list.plugins, loading: false, fetchError: null });
    } catch (e) {
      set({ loading: false, fetchError: errMsg(e, '插件清单加载失败') });
    }
  },

  // 操作队列：入队 running → await fn()（api 闭包由组件侧组装，store 不感知参数
  // 形态）→ success 后重拉真值；error 走 classifyError 判披露面并返回结构化回执，
  // 不在此弹任何 UI（弹 Modal/消息是组件层的职责）。
  runOperation: async (kind, label, fn) => {
    const id = ++operationSeq;
    set({ operations: [...get().operations, { id, kind, label, status: 'running', startedAt: Date.now() }] });
    try {
      await fn();
      set({ operations: get().operations.map((op) => (op.id === id ? { ...op, status: 'success' as const } : op)) });
      void get().fetchAll();
      return { ok: true };
    } catch (e) {
      const rawMsg = errMsg(e, OP_FALLBACK[kind]);
      const cls = get().classifyError(rawMsg);
      set({
        operations: get().operations.map((op) => (op.id === id ? { ...op, status: 'error' as const, error: rawMsg } : op)),
      });
      const result: OperationResult = { ok: false, error: rawMsg };
      if (cls.kind !== 'generic') result.consent = cls.kind;
      return result;
    }
  },

  // 披露分类判定单源（词面沿用旧组件 PluginsView 的 doInstall catch 分支，逐字保留；
  // 服务端同款词面：plugin_svc.go「环境前提未满足」/「变更面（破坏性）工具授权」）。
  classifyError: (rawMsg) => {
    if (rawMsg.includes('变更面（破坏性）工具授权')) return { kind: 'destructive_tools', rawMsg };
    if (rawMsg.includes('环境前提未满足')) return { kind: 'missing_deps', rawMsg };
    return { kind: 'generic', rawMsg };
  },

  setToggling: (name) => set({ togglingPluginName: name }),
  setSearchQuery: (q) => set({ searchQuery: q }),
  setActiveTab: (tab) => set({ activeTab: tab }),
  setDetailName: (name) => set({ detailName: name }),
  setMarketView: (v) => set({ marketView: v }),
  setMarketQuery: (q) => set({ marketQuery: q }),

  // 市场目录拉取（单请求，无并行）；失败落 marketFetchError 不弹 UI（组件层显形）。
  fetchMarket: async () => {
    set({ marketLoading: true });
    try {
      const v = await pluginsApi.listMarket();
      set({ marketEntries: v.entries ?? [], marketHubUrl: v.hub_url, marketLoading: false, marketFetchError: null });
    } catch (e) {
      set({ marketLoading: false, marketFetchError: errMsg(e, '市场目录加载失败') });
    }
  },

  // 市场按名安装：走同一操作队列与披露分类（runOperation 内部成功即 fetchAll 刷新
  // 已安装视图）；再拉市场目录刷新 installed/可升级徽标。
  installFromMarket: async (name, allowDestructiveTools = false) => {
    const r = await get().runOperation('install', `安装（市场） ${name}`, () =>
      pluginsApi.installMarketPlugin(name, allowDestructiveTools),
    );
    if (r.ok) void get().fetchMarket();
    return r;
  },

  // 市场在线升级（批599 C）：与 installFromMarket 同款双刷——runOperation 内部成功即
  // fetchAll（已安装徽标/版本），此处再 fetchMarket（可升级橙徽标消失）。kind=upgrade
  // 复用既有「升级失败」兜底词面（OP_FALLBACK，不新增词条）；披露分类走同一 classifyError
  //（破坏性词面与手工 bundle 升级同款）。市场通道无 allow_missing_deps：缺前提/闭包
  // 缺失直接落 generic 拒绝（message.error 如实显形，不弹同意框）。
  upgradeFromMarket: async (name, allowDestructiveTools = false) => {
    const r = await get().runOperation('upgrade', `升级（市场） ${name}`, () =>
      pluginsApi.upgradeMarketPlugin(name, allowDestructiveTools),
    );
    if (r.ok) void get().fetchMarket();
    return r;
  },

  // 包用户配置保存（批598E）：走同一操作队列（kind=config，成功后 runOperation 内部
  // 已重拉 fetchAll——打码回显与 config_incomplete 徽标随之刷新）；values 全字符串化
  // （组装与占位往返在组件层，store 不感知 schema 形态）。
  saveUserConfig: async (name, values) =>
    get().runOperation('config', `配置 ${name}`, () => pluginsApi.setPluginUserConfig(name, values)),

  dismissOperation: (id) => set({ operations: get().operations.filter((op) => op.id !== id) }),
  // 清理已完成/已失败项；in-flight 的 running 项保留（清掉会丢「操作进行中」的可见性）。
  clearFinishedOperations: () => set({ operations: get().operations.filter((op) => op.status === 'running') }),
}));

// 搜索过滤（形态照抄旧组件 visible 过滤）：词面 = 登记面 name/description/version
// 拼组成面 experts/skills/chains，空查询全量返回。
export function selectVisiblePlugins(s: PluginManagementState): PluginAdminView[] {
  const q = s.searchQuery.trim().toLowerCase();
  if (!q) return s.plugins;
  const composeByName = new Map<string, PluginView>();
  for (const c of s.components) composeByName.set(c.name, c);
  return s.plugins.filter((p) => {
    const comp = composeByName.get(p.name);
    const hay = [p.name, p.description ?? '', p.version ?? '', ...(comp?.experts ?? []), ...(comp?.skills ?? []), ...(comp?.chains ?? [])]
      .join(' ')
      .toLowerCase();
    return hay.includes(q);
  });
}

// 诊断摘要：只聚合 severity==='warning'（informational=观测+已自愈，不进需人工
// 摘要）；同 code 计数，按首次出现顺序排列（前端拿不到 Go 侧 DiagCodes 词表）。
export function selectDiagnosticsSummary(s: PluginManagementState): DiagnosticsSummaryRow[] {
  const order: string[] = [];
  const counts = new Map<string, number>();
  for (const p of s.plugins) {
    // ?? []：后端历史/旧镜像可能回 null（批613 实弹 null 崩整页），消费侧兜底
    for (const d of p.diagnostics ?? []) {
      if (d.severity !== 'warning') continue;
      if (!counts.has(d.code)) {
        counts.set(d.code, 0);
        order.push(d.code);
      }
      counts.set(d.code, (counts.get(d.code) ?? 0) + 1);
    }
  }
  return order.map((code) => ({ code, severity: 'warning', count: counts.get(code) ?? 0 }));
}

// 市场搜索过滤（批598 A）：词面 = name/description/experts，空查询全量返回；
// 大小写不敏感 + 前后空白裁剪（selectVisiblePlugins 同款纪律）。
export function selectMarketVisible(s: PluginManagementState): MarketEntryView[] {
  const q = s.marketQuery.trim().toLowerCase();
  if (!q) return s.marketEntries;
  return s.marketEntries.filter((e) =>
    [e.name, e.description ?? '', ...e.experts].join(' ').toLowerCase().includes(q),
  );
}
