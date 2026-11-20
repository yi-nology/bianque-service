// 工作流画布编辑器（spec 2026-09-18-chain-v2-workflow §9 画布补课）：DAG 拓扑 +
// 节点属性面板 + 结构编辑（增删/移位/分支管理）+ YAML 直编双 Tab 双向同步。
// 自然语言一句话生成草稿内嵌新建态（批次一百八十由独立入口收敛进来，对齐定时任务
// 「用一句话创建」形态）：LLM 产 YAML→服务端 ValidateSpec→画布预填，人工审阅才保存。
// 序列化口径 spec_yaml 直取直存不变（后端保存期全量校验是唯一法律，画布校验只是预检）。
// 语义提醒：链可派发不可路由——分支/并行只改变执行形状，治理闸门全程串行。
//
// 批611 拆分：纯算子与无 JSX 的 hooks 收进 editor/ 分件——
//   validate.ts   = 校验派生（problems/nodeCount/nodeBudget）+ 问题定位 + 选中态自愈
//   scheduleConn.ts = 连线端口候选/重连目标（纯）+ 连线三态 hook
//   nlDraft.ts    = NL 草稿 touched 判据（纯）+ 生成/预填 hook
//   graphEdit.ts  = v3 图结构编辑 handler 簇
//   treeEdit.ts   = v2 树结构编辑 handler 簇
// 本文件 = Drawer 容器：装载 effect / 撤销栈 / 快捷键 / YAML 双向 / 保存编排 / JSX 渲染。
import { App as AntApp, Alert, Badge, Button, Drawer, Dropdown, Input, Popconfirm, Segmented, Select, Space, Tag, Tooltip, Typography } from 'antd';
import {
  ApartmentOutlined,
  ArrowDownOutlined,
  ArrowUpOutlined,
  CodeOutlined,
  DeleteOutlined,
  DeploymentUnitOutlined,
  PlusOutlined,
  RedoOutlined,
  ReloadOutlined,
  SafetyOutlined,
  StopOutlined,
  UndoOutlined,
} from '@ant-design/icons';
import { useEffect, useMemo, useRef, useState } from 'react';
import * as chainsApi from '../../api/chains';
import { listMcp } from '../../api/inventory';
import { errMsg } from '../../api/client';
import type { ChainTemplateView, ChainValidateView, McpServerView } from '../../types/api';
import {
  GRAPH_PORT_FAIL,
  GRAPH_PORT_OUT,
  chainTypeMeta,
  createHistory,
  dumpChainSpec,
  getStep,
  graphNodeType,
  historyCanRedo,
  historyCanUndo,
  isGraphSpec,
  parseChainSpec,
  pushHistory,
  redoHistory,
  templateGraphSpec,
  undoHistory,
} from '../../utils/chainGraph';
import type {
  ChainNodeType,
  ChainSpecVM,
  ChainStepVM,
  GraphEdgeVM,
  GraphNodeVM,
  HistoryState,
} from '../../utils/chainGraph';
import { upgradeSpecToGraph } from './upgrade';
import { ChainCanvas } from './ChainCanvas';
import type { ChainCanvasHandle } from './ChainCanvas';
import { useExpertOptions } from '../../hooks/useExpertNames';
import { useHotkeys } from '../../hooks/useHotkeys';
import { useAuthStore } from '../../store/authStore';
import { toTeamOptions, useTeamInfos } from '../../hooks/useTeamInfos';
import { CUSTOM_SLUG_RE, TYPE_OPTIONS, GRAPH_TYPE_OPTIONS } from './editor/constants';
import { GraphNodePropPanel, StepPropPanel, TYPE_ICONS } from './editor/PropPanels';
import { deriveSpecValidation, issueLocate, parseEdgeSelection, useSelectionHeal } from './editor/validate';
import { connectPortOptionsOf, reconnectTargetOptionsOf, useGraphConnect } from './editor/scheduleConn';
import { useNlDraft } from './editor/nlDraft';
import { slugHintOf } from './editor/helpers';
import { fmtDateTime } from '../../utils/datetime';
import { chainDraftKey, clearChainDraft, loadChainDraft, saveChainDraft } from './editor/chainDraft';
import { useDirtyBeforeUnload } from '../../hooks/useDirtyBeforeUnload';
import { useGraphEditing } from './editor/graphEdit';
import { useTreeEditing } from './editor/treeEdit';
import { VarKeysProvider } from '../../utils/chainGraph/varKeysContext';

// ── 主编辑器 ──

export interface ChainDagEditorProps {
  open: boolean;
  creating: boolean;
  chain: ChainTemplateView | null; // editing 时非空
  initialSpec?: ChainSpecVM | null; // creating 时的预填草稿（专家页「生成操作流程链」P3；null=出厂模板）
  onClose: () => void;
  onSaved: () => void;
}

export function ChainDagEditor({ open, creating, chain, initialSpec, onClose, onSaved }: ChainDagEditorProps) {
  const { message, modal } = AntApp.useApp();
  const [mode, setMode] = useState<'canvas' | 'yaml'>('canvas');
  const [slug, setSlug] = useState('');
  // slug 是否被用户/NL 显式定过（批617：新建态名称→slug 自动派生只覆盖未定过的 slug）。
  const slugTouchedRef = useRef(false);
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  // 团队作用域（批次一百一十六，链=资产）：creating 时可选挂本队（空=全局仅 admin）。
  // 团队候选按角色分源走 useTeamInfos 单源 hook（新建态才拉）。
  const isAdmin = useAuthStore((s) => s.role) === 'admin';
  const [teamId, setTeamId] = useState<string | undefined>(undefined);
  const teamOptions = toTeamOptions(useTeamInfos(open && creating));
  // 文档状态 = 撤销栈的 current（快照式历史：past/future 存「编辑前」的整份 spec）。
  // 编辑一律经 applySpec 提交（自动入栈 ⇒ 可撤销）；保存/运行不改 spec ⇒ 不入栈。
  // ⭐ 初始历史用 **v3 图模板**（批次四百二十一，与新建路径一致 ⇒ 打开编辑器就是
  // 可保存的 v3 图，而不是「v2 骨架 + 保存必 400」的死路）。
  const [history, setHistory] = useState<HistoryState>(() => createHistory(templateGraphSpec('', '', '')));
  const spec = history.current;
  const [yamlText, setYamlText] = useState('');
  const [selected, setSelected] = useState<string | null>(null);
  // 图模型编辑态（v3）：选中边 / 框选多选（Shift+拖拽命中的节点 id 集合，批量删除用）。
  const [selectedEdge, setSelectedEdge] = useState<string | null>(null);
  const [multiSelected, setMultiSelected] = useState<string[]>([]);
  const { experts, bySlug: expertNames } = useExpertOptions();
  const [mcps, setMcps] = useState<McpServerView[]>([]);
  const [saving, setSaving] = useState(false);
  const [validating, setValidating] = useState(false);
  const [serverCheck, setServerCheck] = useState<ChainValidateView | null>(null);
  const canvasRef = useRef<ChainCanvasHandle | null>(null);

  // ── 结构编辑提交面（clone → mutate → set）──
  //
  // applySpec 把新状态压进历史栈（⇒ 可撤销）。coalesceKey 相同且在时间窗内的连续编辑
  // 合成一次撤销（属性面板逐字输入不会把撤销栈打成逐字符）；结构性编辑不带 key ⇒
  // 永远独立成步。v2 树/v3 图两套 handler 簇分别收在 editor/treeEdit.ts / graphEdit.ts。
  const applySpec = (next: ChainSpecVM | ((prev: ChainSpecVM) => ChainSpecVM), opts?: { coalesceKey?: string }): void => {
    setHistory((h) => {
      const nxt = typeof next === 'function' ? next(h.current) : next;
      return pushHistory(h, nxt, opts);
    });
  };

  const graphMode = isGraphSpec(spec);
  const selectedEdgeIdx = parseEdgeSelection(selectedEdge);
  const treeEdit = useTreeEditing({ spec, applySpec, selected, setSelected });
  const graphEdit = useGraphEditing({
    spec,
    applySpec,
    selected,
    selectedEdgeIdx,
    multiSelected,
    setSelected,
    setSelectedEdge,
    setMultiSelected,
  });
  const conn = useGraphConnect({ nodes: spec.nodes ?? [], mutateGraph: graphEdit.mutateGraph });
  // 连线态 ref 镜像（Esc 快捷键只注册一次，回调读现状——批617：Esc 先取消连线再清选中）。
  const connectRef = useRef<{ active: boolean; end: () => void }>({ active: false, end: () => {} });
  connectRef.current = { active: conn.connectMode, end: conn.endConnect };

  // 自然语言生成草稿（仅新建态显形）：一句话→LLM 产 YAML→服务端 ValidateSpec→
  // 画布预填人工审阅。issues 内联回显（改话术原地重试），生成覆盖前有确认防手搭内容被冲。
  const nl = useNlDraft({
    spec,
    name,
    slug,
    applySpec,
    onFill: (parsed) => {
      // NL 给出的 slug 视为「已定」：后续改名称不再自动派生覆盖它（批617）。
      slugTouchedRef.current = true;
      setSlug(parsed.slug || 'workflow/custom/');
      setName(parsed.name ?? '');
      setDescription(parsed.description ?? '');
      setYamlText('');
      setSelected(null);
      setSelectedEdge(null);
      setMultiSelected([]);
      setMode('canvas');
    },
  });

  // 草稿键与状态（批620）：编辑按链 id、新建固定 new。声明必须早于装载/自动保存/恢复
  // 三个 effect（load effect 会重置恢复检查标记）。
  const draftKey = chainDraftKey(chain?.id ?? null);
  const draftReadyRef = useRef(false);
  const draftRestoreCheckedRef = useRef<string | null>(null);

  // 打开时装载初始内容；YAML 脏数据兜底：解析失败留在 YAML 面修复。
  // creating 时优先消费 initialSpec 草稿（专家页生成链 P3——slug/名称/步骤全预填，
  // 技能钉扎节点直接可校验保存）；无草稿回出厂模板。
  useEffect(() => {
    if (!open) return;
    setSelected(null);
    setSelectedEdge(null);
    setMultiSelected([]);
    setMode('canvas');
    slugTouchedRef.current = false;
    nl.resetNl();
    if (creating) {
      if (initialSpec) {
        setSlug(initialSpec.slug || 'workflow/custom/');
        setName(initialSpec.name ?? '');
        setDescription(initialSpec.description ?? '');
        setHistory(createHistory(initialSpec));
        setYamlText('');
        // 脏守卫基线（批616）：统一 dump 归一化口径，避免格式差异假报脏
        closeGuardRef.current = {
          slug: initialSpec.slug || 'workflow/custom/',
          name: initialSpec.name ?? '',
          description: initialSpec.description ?? '',
          yaml: dumpChainSpec(initialSpec),
        };
      } else {
        setSlug('workflow/custom/');
        setName('');
        setDescription('');
        // ⭐ 新建链出厂模板给 **v3 图模型**（批次四百二十一）：此前给 v2 树模型，
        // 而 v2 执行面已在批次四百一十八退役 ⇒ 服务端 ValidateSpec 对 v2 **阻断**
        // （文案无 ⚠ 前缀 ⇒ blockingProbs 判为阻断）⇒ 前端清单却显示「✓ 无问题」
        // （前端校验无退役闸门）、保存按钮可点 ⇒ **点保存必 400**：新建工作流的
        // 主路径是个死路。
        // templateGraphSpec 早已实现（4 节点 4 边、单入口、每个 case 有出边 ⇒ 满足
        // 批次四百二十新增的死边规则）却全仓无调用点 —— 现在接上。
        const s = templateGraphSpec('', '我的工作流', '示例：内存分析 → 低置信转人工闸门');
        setHistory(createHistory(s));
        setYamlText('');
        closeGuardRef.current = {
          slug: 'workflow/custom/',
          name: '我的工作流',
          description: '示例：内存分析 → 低置信转人工闸门',
          yaml: dumpChainSpec(s),
        };
      }
    } else if (chain) {
      setSlug(chain.slug);
      setName(chain.name);
      setDescription(chain.description);
      setYamlText(chain.spec_yaml);
      try {
        const parsed = parseChainSpec(chain.spec_yaml);
        setHistory(createHistory(parsed));
        // 脏守卫基线（批616）：initial yaml 取 parse→dump 归一化后的形态——存量链
        // spec_yaml 若与 dump 格式不一致，打开即关不应假报脏。
        closeGuardRef.current = {
          slug: chain.slug,
          name: chain.name,
          description: chain.description,
          yaml: dumpChainSpec(parsed),
        };
      } catch {
        setHistory(createHistory(templateGraphSpec(chain.slug, chain.name, chain.description)));
        setMode('yaml');
        message.warning('存量 spec_yaml 解析失败，请在 YAML 面修复后保存');
        closeGuardRef.current = { slug: chain.slug, name: chain.name, description: chain.description, yaml: chain.spec_yaml };
      }
    }
    // 画布视图由 ChainCanvas 的 fitKey 机制复位（打开/切换链自动适应）
    // MCP 工具面（tool 节点选择器）；专家名册经 useExpertOptions 单源懒拉
    void listMcp()
      .then((r) => setMcps(r.servers ?? []))
      .catch(() => {});
    // 重新打开时允许恢复检查重跑（批620）
    draftRestoreCheckedRef.current = null;
  }, [open, creating, chain, initialSpec, message]);

  // ── 草稿自动保存与恢复（批620）──
  // 自动保存：仅在偏离装载基线时写（回基线即清）；恢复检查完成前不写，防覆盖待恢复草稿。
  useEffect(() => {
    if (!open || !draftReadyRef.current) return;
    const t = setTimeout(() => {
      if (!editorDirty()) {
        clearChainDraft(draftKey);
        return;
      }
      const yamlNow = mode === 'yaml' ? yamlText : dumpChainSpec(spec);
      saveChainDraft(draftKey, { v: 1, savedAt: Date.now(), slug, name, description, teamId, yaml: yamlNow });
    }, 400);
    return () => clearTimeout(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, draftKey, slug, name, description, teamId, mode, spec, yamlText]);

  // 恢复：打开编辑器时发现与该链基线不同的草稿 → 提示一键恢复（丢弃则清）。
  useEffect(() => {
    if (!open) return;
    if (draftRestoreCheckedRef.current === draftKey) return;
    draftRestoreCheckedRef.current = draftKey;
    draftReadyRef.current = true;
    const d = loadChainDraft(draftKey);
    const base = closeGuardRef.current;
    if (!d || !base) return;
    const same = d.yaml === base.yaml && d.slug === base.slug && d.name === base.name && d.description === base.description;
    if (same) {
      clearChainDraft(draftKey);
      return;
    }
    modal.confirm({
      title: '恢复上次未保存的画布草稿？',
      content: `离开时自动保存于 ${fmtDateTime(new Date(d.savedAt).toISOString())}。点「丢弃草稿」从已保存版本开始。`,
      okText: '恢复草稿',
      cancelText: '丢弃草稿',
      onOk: () => {
        setSlug(d.slug);
        setName(d.name);
        setDescription(d.description);
        if (d.teamId) setTeamId(d.teamId);
        try {
          setHistory(createHistory(parseChainSpec(d.yaml)));
          setMode('canvas');
          setYamlText('');
        } catch {
          setYamlText(d.yaml);
          setMode('yaml');
          message.warning('草稿 YAML 解析失败，已留在 YAML 面修复');
        }
        message.success('已恢复上次未保存的草稿');
      },
      onCancel: () => clearChainDraft(draftKey),
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, draftKey]);

  // 校验派生 + 节点预算（保存前预检，v2 树/v3 图双模型）。
  const { problems, nodeCount, nodeBudget } = useMemo(() => deriveSpecValidation(spec), [spec]);
  const selectedGraphNode: GraphNodeVM | null = graphMode && selected ? ((spec.nodes ?? []).find((n) => n.id === selected) ?? null) : null;
  const selectedStep: ChainStepVM | null = !graphMode && selected ? getStep(spec.steps, selected) : null;
  const selectedEdgeVM: GraphEdgeVM | null =
    graphMode && selectedEdgeIdx >= 0 ? (spec.edges ?? [])[selectedEdgeIdx] ?? null : null;
  // 连线端口候选（源节点可用的出边端口；纯计算在 editor/scheduleConn.ts）。
  const connectPortOptions = useMemo(
    () => connectPortOptionsOf(spec.nodes ?? [], conn.connectFrom),
    [spec.nodes, conn.connectFrom],
  );
  // 边重连的候选终点（排除源节点自身；纯计算在 editor/scheduleConn.ts）。
  const reconnectTargetOptions = useMemo(() => {
    if (!graphMode || selectedEdgeIdx < 0) return [];
    return reconnectTargetOptionsOf(spec.nodes ?? [], spec.edges ?? [], selectedEdgeIdx);
  }, [graphMode, selectedEdgeIdx, spec.nodes, spec.edges]);

  // Delete 删除选中节点/边 / Esc 取消选中（输入框聚焦时让位给文本编辑）——经统一注册
  // 中心（批次二百九十九）；open/mode 走 ref 镜像：注册一次的 handler 读现状，
  // 不随渲染重建闭包。
  const hotkeyStateRef = useRef({ open, mode });
  hotkeyStateRef.current = { open, mode };
  const removeSelectionRef = useRef<() => void>(() => {});
  const selectedEdgeRef = useRef<string | null>(null);
  selectedEdgeRef.current = selectedEdge;
  const multiSelectedRef = useRef<string[]>([]);
  multiSelectedRef.current = multiSelected;
  const undoRedoRef = useRef<{ undo: () => void; redo: () => void }>({ undo: () => {}, redo: () => {} });
  useHotkeys(
    {
      id: 'ChainDagEditor',
      keys: ['delete', 'backspace'],
      desc: '删除选中链节点',
      when: () => hotkeyStateRef.current.open && hotkeyStateRef.current.mode === 'canvas',
      handler: (e: KeyboardEvent) => {
        e.preventDefault();
        if (keyRef.current.selected || selectedEdgeRef.current || multiSelectedRef.current.length > 0)
          removeSelectionRef.current();
      },
    },
    {
      id: 'ChainDagEditor',
      keys: ['escape'],
      desc: '取消连线/清除选中',
      when: () => hotkeyStateRef.current.open && hotkeyStateRef.current.mode === 'canvas',
      handler: () => {
        // 批617：连线中按 Esc 先退出连线（否则用户以为取消了、实际仍处连线模式）。
        if (connectRef.current.active) {
          connectRef.current.end();
          return;
        }
        setSelected(null);
        setSelectedEdge(null);
        setMultiSelected([]);
      },
    },
    {
      id: 'ChainDagEditor',
      // 撤销/重做：⌘Z / Ctrl+Z 撤销，⇧⌘Z 重做。快捷键中心不区分 shift，
      // 所以只注册一条 'mod+z'，由 handler 看 e.shiftKey 分流（注册两条的话
      // 'mod+z' 会先命中并吃掉 shift+z —— 组合键匹配不带修饰位是既定行为）。
      // 输入框聚焦时快捷键整体让位（浏览器原生文本撤销优先）；离开输入框后，
      // 属性面板里逐字输入的内容按「连续编辑合并」一次性撤销。
      keys: ['mod+z'],
      desc: '撤销（⇧⌘Z 重做）',
      when: () => hotkeyStateRef.current.open && hotkeyStateRef.current.mode === 'canvas',
      handler: (e: KeyboardEvent) => {
        if (e.shiftKey) undoRedoRef.current.redo();
        else undoRedoRef.current.undo();
      },
    },
  );

  // 画布选中：连线模式下点节点=发起/完成连线，否则=普通选中。
  const onCanvasSelect = (id: string | null): void => {
    if (graphMode && conn.connectMode && id) {
      if (!conn.connectFrom) {
        conn.beginConnect(id);
        return;
      }
      conn.completeConnect(id);
      return;
    }
    setSelected(id);
    setSelectedEdge(null);
    // 单选与框选互斥：点节点即退出多选（否则 Delete 会连着框选一起删）。
    setMultiSelected([]);
  };

  // 框选（Shift+拖拽）：多选集合；单选态清空。
  const onBoxSelect = (ids: string[]): void => {
    setMultiSelected(ids);
    if (ids.length > 0) {
      setSelected(null);
      setSelectedEdge(null);
    }
  };

  // v2 树 → v3 图 迁移：**服务端做迁移**（规则单源 internal/agents.MigrateChainToGraph）。
  // 前端曾自己复刻过一份映射——两份规则必然漂，而迁移规则漂的后果是「用户改了一版
  // 图、引擎跑的是另一版语义」，且极难发现（界面看着对，跑起来不是那回事）。
  const upgradeToGraph = async (): Promise<void> => {
    const yaml = dumpChainSpec(spec);
    const res = await upgradeSpecToGraph(spec.slug, yaml);
    if (!res.ok || !res.spec) {
      message.error(`升级为图模型失败：${res.issues.join('；') || '未知原因'}`);
      return; // 画布保持原样——失败时改画布会丢用户的编辑
    }
    const upgraded = res.spec;
    setHistory((h) => pushHistory(h, upgraded));
    setSelected(null);
    setSelectedEdge(null);
    setMultiSelected([]);
    message.success('已迁成图模型（v3）：请在画布核对边与入口（入口必须唯一）');
  };

  // 键盘操作用 ref 镜像（监听只绑一次，回调永远拿到最新选中态）
  const keyRef = useRef<{ selected: string | null; remove: () => void }>({ selected: null, remove: () => {} });
  keyRef.current = { selected, remove: treeEdit.removeSelected };

  // 图模型：Delete 优先删选中边（边选中态与节点选中态互斥）；框选多选优先批量删。
  const removeSelection = (): void => {
    if (graphMode && multiSelected.length > 0) {
      graphEdit.removeMultiSelected();
      return;
    }
    if (graphMode && selectedEdge) {
      graphEdit.removeSelectedEdge();
      return;
    }
    treeEdit.removeSelected();
  };
  removeSelectionRef.current = removeSelection;

  // 撤销/重做：改的是 spec 内容（保存/运行不改 spec ⇒ 不进历史）。
  const undoSpec = (): void => {
    setHistory((h) => (historyCanUndo(h) ? undoHistory(h) : h));
  };
  const redoSpec = (): void => {
    setHistory((h) => (historyCanRedo(h) ? redoHistory(h) : h));
  };
  undoRedoRef.current = { undo: undoSpec, redo: redoSpec };

  // 选中态自愈：撤销/删节点后，选中的节点/边可能已不存在 ⇒ 清除悬空选中。
  useSelectionHeal({
    graphMode,
    spec,
    selected,
    selectedEdge,
    multiSelected,
    setSelected,
    setSelectedEdge,
    setMultiSelected,
  });

  // ── YAML 双向 ──
  // 顶部 slug/名称/描述为权威面，序列化前合并进 spec，避免两处漂移。
  const mergedSpec = (base: ChainSpecVM): ChainSpecVM => ({
    ...base,
    slug: (creating ? slug.trim() : chain?.slug || base.slug) || base.slug,
    name: name.trim() || base.name,
    description: description.trim() || base.description,
  });

  const switchMode = (m: 'canvas' | 'yaml'): void => {
    if (m === mode) return;
    if (m === 'yaml') {
      setYamlText(dumpChainSpec(mergedSpec(spec)));
      setMode('yaml');
      return;
    }
    try {
      const s = parseChainSpec(yamlText);
      // YAML 面回画布 = 一次内容替换（可撤销：退回上一版画布内容）
      applySpec(s);
      if (s.slug) setSlug(s.slug);
      if (s.name) setName(s.name);
      if (s.description) setDescription(s.description);
      setSelected(null);
      setSelectedEdge(null);
      setMultiSelected([]);
      setMode('canvas');
    } catch (e) {
      message.error(errMsg(e, 'YAML 解析失败'));
    }
  };

  const slugInvalid = creating && !CUSTOM_SLUG_RE.test(slug);
  const canSave = !slugInvalid && problems.length === 0;

  // 关闭脏守卫（批616）：与装载快照比对 slug/名称/描述/spec（统一 dump 归一化口径）。
  // YAML 面编辑以 yamlText 为准（未回画布的编辑也算改动）；Esc/取消/遮罩关闭同走此守卫。
  const closeGuardRef = useRef<{ slug: string; name: string; description: string; yaml: string } | null>(null);
  const editorDirty = (): boolean => {
    const base = closeGuardRef.current;
    if (!base) return false;
    const yamlNow = mode === 'yaml' ? yamlText : dumpChainSpec(spec);
    return slug !== base.slug || name !== base.name || description !== base.description || yamlNow !== base.yaml;
  };
  const attemptClose = () => {
    if (!editorDirty()) {
      onClose();
      return;
    }
    modal.confirm({
      title: '放弃未保存的修改？',
      content: '画布/YAML 的修改尚未保存，关闭后将丢失（也会清掉自动保存的草稿）。',
      okText: '放弃修改',
      okButtonProps: { danger: true },
      cancelText: '继续编辑',
      onOk: () => {
        // 主动放弃 = 草稿也不再需要（批620）
        clearChainDraft(draftKey);
        onClose();
      },
    });
  };
  // 刷新/关标签原生确认（批620）；应用内跳转由草稿自动保存+恢复兜底。
  useDirtyBeforeUnload(open && editorDirty());

  // 内容一动，服务端校验结论即过期（spec 保存前预检：客户端清单即时 + 服务端按需）
  useEffect(() => {
    setServerCheck(null);
  }, [spec, yamlText, slug]);

  // 服务端全量校验+结构回显（不落库；专家注册/路由字段/包链冲突只有服务端知道）
  const serverValidate = async (): Promise<void> => {
    const yaml = mode === 'yaml' ? yamlText : dumpChainSpec(spec);
    setValidating(true);
    try {
      setServerCheck(await chainsApi.validateChain(slug.trim() || chain?.slug || '', yaml));
    } catch (e) {
      message.error(errMsg(e, '校验请求失败'));
    } finally {
      setValidating(false);
    }
  };

  const save = async (): Promise<void> => {
    let final = spec;
    if (mode === 'yaml') {
      try {
        final = parseChainSpec(yamlText);
      } catch (e) {
        message.error(errMsg(e, 'YAML 解析失败'));
        return;
      }
    }
    if (!canSave) {
      message.warning(problems.length > 0 ? `校验未通过（${problems.length} 项），见右侧问题清单` : 'slug 须匹配 workflow/custom/[a-z0-9-]+');
      return;
    }
    setSaving(true);
    try {
      const spec_yaml = dumpChainSpec(mergedSpec(final));
      if (creating) {
        if (!isAdmin && !teamId) {
          message.warning('成员建链须挂本队（团队=资产归属，产出会话落团）');
          setSaving(false);
          return;
        }
        await chainsApi.createChain({ slug: slug.trim(), name: name.trim(), description: description.trim(), spec_yaml, team_id: teamId ?? '' });
        message.success('工作流已创建（默认停用，启用后可触发）');
      } else if (chain) {
        await chainsApi.updateChain(chain.id, { name: name.trim(), description: description.trim(), spec_yaml });
        message.success('工作流已更新');
      }
      clearChainDraft(draftKey); // 保存成功=草稿使命结束（批620）
      onClose();
      onSaved();
    } catch (e) {
      message.error(errMsg(e, '保存失败'));
    } finally {
      setSaving(false);
    }
  };

  return (
    <VarKeysProvider>
    <Drawer
      title={creating ? '新建工作流（画布）' : `编辑工作流：${chain?.slug ?? ''}`}
      width={Math.min(1180, window.innerWidth - 48)}
      open={open}
      destroyOnClose
      onClose={attemptClose}
      extra={
        <Space>
          <Button onClick={attemptClose}>取消</Button>
          <Tooltip title={canSave ? '' : slugInvalid ? 'slug 须匹配 workflow/custom/[a-z0-9-]+' : '存在校验问题，见右侧清单'}>
            <Badge count={problems.length} size="small" style={{ fontSize: 10 }}>
              <Button type="primary" loading={saving} disabled={!canSave} onClick={() => void save()}>
                保存
              </Button>
            </Badge>
          </Tooltip>
        </Space>
      }
    >
      <div style={{ display: 'flex', flexDirection: 'column', gap: 8, height: '100%' }}>
        {creating && (
          <div>
            <Space size={8} align="baseline" wrap>
              <Typography.Text strong style={{ fontSize: 12 }}>
                用一句话创建
              </Typography.Text>
              <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                可跳过——生成草稿回填后可修改，人工确认后才保存；不满意可改话术重新生成
              </Typography.Text>
            </Space>
            <Input.Search
              style={{ marginTop: 4 }}
              enterButton={nl.nlLoading ? '生成中…' : '生成草稿'}
              disabled={nl.nlLoading}
              value={nl.nlText}
              onChange={(e) => nl.setNlText(e.target.value)}
              onSearch={() => nl.generateDraft()}
              maxLength={1000}
              placeholder="例：先做内存分析，发现泄漏就通知我，最后生成一份处置建议"
            />
            {nl.nlIssues && (
              <Alert
                type="error"
                showIcon
                closable
                onClose={() => nl.setNlIssues(null)}
                style={{ marginTop: 6 }}
                message="生成的草稿未过校验"
                description={
                  <ul style={{ margin: 0, paddingLeft: 18 }}>
                    {nl.nlIssues.map((iss, k) => (
                      <li key={k}>{iss}</li>
                    ))}
                  </ul>
                }
              />
            )}
          </div>
        )}
        <Space wrap>
          <Input
            style={{ width: 230 }}
            addonBefore="slug"
            disabled={!creating}
            value={slug}
            placeholder="workflow/custom/disk-triage"
            onChange={(e) => { slugTouchedRef.current = true; setSlug(e.target.value); }}
            status={slugInvalid ? 'error' : undefined}
          />
          <Input
            style={{ width: 180 }}
            addonBefore="名称"
            value={name}
            onChange={(e) => {
              const v = e.target.value;
              setName(v);
              // 新建态且 slug 未被定过：名称→slug 自动派生（只取 ascii，中文名派生空则不动）
              if (creating && !slugTouchedRef.current) {
                const hint = slugHintOf(v);
                if (hint) setSlug(`workflow/custom/${hint}`);
              }
            }}
          />
          {creating && (
            <Select
              style={{ width: 190 }}
              allowClear={isAdmin}
              placeholder={isAdmin ? '团队（空=全局）' : '所属团队（必选）'}
              value={teamId}
              onChange={(v) => setTeamId(v)}
              options={teamOptions}
            />
          )}
          <Input
            style={{ width: 280 }}
            addonBefore="描述"
            value={description}
            placeholder="告警进来自动分诊，低置信才人工介入"
            onChange={(e) => setDescription(e.target.value)}
          />
          <Segmented
            value={mode}
            onChange={(v) => switchMode(v as 'canvas' | 'yaml')}
            options={[
              { value: 'canvas', label: '拓扑画布', icon: <ApartmentOutlined /> },
              { value: 'yaml', label: 'YAML', icon: <CodeOutlined /> },
            ]}
          />
        </Space>

        {mode === 'canvas' ? (
          <div style={{ display: 'flex', gap: 8, flex: 1, minHeight: 0 }}>
            <div style={{ flex: 1, display: 'flex', flexDirection: 'column', gap: 6, minWidth: 0 }}>
              <Space size={4} wrap>
                {graphMode ? (
                  <>
                    <Dropdown
                      menu={{
                        items: GRAPH_TYPE_OPTIONS.map((o) => ({ key: o.value, label: o.label, icon: TYPE_ICONS[o.value as ChainNodeType] })),
                        onClick: ({ key }) => graphEdit.addGraphNodeOfType(key),
                      }}
                    >
                      <Button size="small" type="primary" ghost icon={<PlusOutlined />}>
                        {selected ? '在此之后添加节点' : '添加节点'}
                      </Button>
                    </Dropdown>
                    <Tooltip title="连线模式：点源节点 → 选端口 → 点目标节点（成环的连线会被拒绝）">
                      <Button
                        size="small"
                        type={conn.connectMode ? 'primary' : 'default'}
                        icon={<DeploymentUnitOutlined />}
                        onClick={() => conn.toggleConnectMode()}
                      >
                        连线模式
                      </Button>
                    </Tooltip>
                  </>
                ) : (
                  <>
                    <Dropdown
                      menu={{
                        items: TYPE_OPTIONS.map((o) => ({ key: o.value, label: o.label, icon: TYPE_ICONS[o.value as ChainNodeType] })),
                        onClick: ({ key }) => treeEdit.addNode(key),
                      }}
                    >
                      <Button size="small" type="primary" ghost icon={<PlusOutlined />}>
                        {selected ? '在此之后添加节点' : '添加节点'}
                      </Button>
                    </Dropdown>
                    {selectedStep && (selectedStep.type || 'agent') === 'condition' && (
                      <>
                        <Button size="small" icon={<PlusOutlined />} onClick={() => treeEdit.addToContainer(-1)}>
                          命中分支加步骤
                        </Button>
                        <Button size="small" icon={<PlusOutlined />} onClick={() => treeEdit.addToContainer(-2)}>
                          否则分支加步骤
                        </Button>
                      </>
                    )}
                  </>
                )}
                <span style={{ flex: 1 }} />
                {graphMode && multiSelected.length > 0 && (
                  <>
                    <Tag color="blue">已框选 {multiSelected.length} 个节点</Tag>
                    <Popconfirm title={`删除这 ${multiSelected.length} 个节点（连带摘掉它们的出入边，可撤销）？`} onConfirm={() => graphEdit.removeMultiSelected()}>
                      <Button size="small" danger icon={<DeleteOutlined />}>
                        批量删除
                      </Button>
                    </Popconfirm>
                    <Button size="small" onClick={() => setMultiSelected([])}>
                      取消框选
                    </Button>
                  </>
                )}
                <Tooltip title="撤销（⌘Z / Ctrl+Z；⇧⌘Z 重做）">
                  <Button size="small" icon={<UndoOutlined />} disabled={!historyCanUndo(history)} onClick={undoSpec}>
                    撤销
                  </Button>
                </Tooltip>
                <Tooltip title="重做（⇧⌘Z / Ctrl+Shift+Z）">
                  <Button size="small" icon={<RedoOutlined />} disabled={!historyCanRedo(history)} onClick={redoSpec}>
                    重做
                  </Button>
                </Tooltip>
                <Tag color={nodeCount > nodeBudget ? 'red' : 'default'}>
                  {graphMode ? '节点' : '扁平节点'} {nodeCount}/{nodeBudget}
                </Tag>
                {!graphMode && (
                  <Tooltip title="按 spec §5.9 映射迁成图模型（v3）：顺序节点拆成节点+边，条件拆成 case 分支">
                    <Button size="small" icon={<ApartmentOutlined />} onClick={upgradeToGraph}>
                      升级为图模型 v3
                    </Button>
                  </Tooltip>
                )}
                <Button size="small" icon={<SafetyOutlined />} loading={validating} onClick={() => void serverValidate()}>
                  服务端校验
                </Button>
                <Button size="small" icon={<ReloadOutlined />} onClick={() => canvasRef.current?.fit()}>
                  适应画布
                </Button>
                <Tooltip title="缩小（滚轮同样可缩放）">
                  <Button size="small" aria-label="缩小画布" onClick={() => canvasRef.current?.zoom(1 / 1.2)}>
                    −
                  </Button>
                </Tooltip>
                <Tooltip title="放大（滚轮同样可缩放）">
                  <Button size="small" aria-label="放大画布" onClick={() => canvasRef.current?.zoom(1.2)}>
                    ＋
                  </Button>
                </Tooltip>
              </Space>
              {graphMode && conn.connectMode && (
                <div
                  style={{
                    fontSize: 12,
                    padding: '4px 10px',
                    borderRadius: 6,
                    background: 'rgba(91, 143, 246, 0.08)',
                    display: 'flex',
                    alignItems: 'center',
                    gap: 8,
                  }}
                >
                  <span>
                    {conn.connectFrom
                      ? `连线中：源 ${conn.connectFrom}（端口 ${conn.connectPort}）——点击目标节点完成，成环的连线会被拒绝`
                      : '连线模式：先点源节点；或选中节点后在右侧面板点「从该节点连出」'}
                  </span>
                  <Button size="small" type="link" style={{ padding: 0 }} onClick={() => conn.endConnect()}>
                    取消连线（Esc）
                  </Button>
                </div>
              )}
              <ChainCanvas
                ref={canvasRef}
                spec={spec}
                expertNames={expertNames}
                problems={problems}
                selected={selected}
                onSelect={graphMode ? onCanvasSelect : setSelected}
                selectedEdge={graphMode ? selectedEdge : undefined}
                onSelectEdge={graphMode ? setSelectedEdge : undefined}
                connecting={graphMode ? conn.connectFrom : undefined}
                multiSelected={graphMode ? multiSelected : undefined}
                onBoxSelect={graphMode ? onBoxSelect : undefined}
                connectable={graphMode}
                onConnectDragStart={(id) => conn.beginConnect(id)}
                onConnectDragEnd={(to) => {
                  // 拖到自身/空白=取消；命中别的节点=完成连线（成环由 hook 拒绝并提示）
                  if (to && to !== conn.connectFrom) conn.completeConnect(to);
                  else conn.endConnect();
                }}
                fitKey={open ? (creating ? 'new' : chain?.id ?? '') : 'closed'}
              />
            </div>

            <div className="dag-panel">
              {graphMode ? (
                conn.connectFrom ? (
                  <div className="dag-branches">
                    <Typography.Text strong style={{ fontSize: 12 }}>
                      连线
                    </Typography.Text>
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      源节点 {conn.connectFrom}（端口 {conn.connectPort}）——点击画布上的目标节点完成连线；会成环的连线会被拒绝。
                    </Typography.Text>
                    <Select
                      style={{ width: '100%', marginTop: 4 }}
                      value={conn.connectPort}
                      options={connectPortOptions.map((p) => ({
                        value: p,
                        label: p === GRAPH_PORT_OUT ? 'out（普通出边）' : p === GRAPH_PORT_FAIL ? 'fail（错误分支）' : `${p}（case 分支）`,
                      }))}
                      onChange={conn.setConnectPort}
                    />
                    <Button
                      size="small"
                      block
                      style={{ marginTop: 4 }}
                      onClick={() => conn.endConnect()}
                    >
                      结束连线
                    </Button>
                  </div>
                ) : selectedGraphNode ? (
                  <>
                    <Space size={6} style={{ marginBottom: 8 }}>
                      <Tag color={chainTypeMeta(graphNodeType(selectedGraphNode))?.color} style={{ margin: 0 }}>
                        {chainTypeMeta(graphNodeType(selectedGraphNode))?.label}
                      </Tag>
                      <Typography.Text type="secondary" code style={{ fontSize: 12 }}>
                        {selectedGraphNode.id}
                      </Typography.Text>
                    </Space>
                    <GraphNodePropPanel
                      node={selectedGraphNode}
                      nodes={spec.nodes ?? []}
                      edges={spec.edges ?? []}
                      experts={experts}
                      mcps={mcps}
                      onChange={graphEdit.updateGraphNode}
                      onRename={(newId) => graphEdit.renameGraphNodeById(selectedGraphNode.id, newId)}
                      onRenameCase={(oldCaseId, newCaseId) =>
                        graphEdit.renameGraphCaseById(selectedGraphNode.id, oldCaseId, newCaseId)
                      }
                      onRemoveCase={(caseId) => graphEdit.removeGraphCaseById(selectedGraphNode.id, caseId)}
                    />
                    <Space size={4} style={{ marginTop: 8 }} wrap>
                      <Tooltip title="以该节点为源发起连线（等效：开连线模式后点它）——再点目标节点完成">
                        <Button size="small" icon={<DeploymentUnitOutlined />} onClick={() => conn.beginConnect(selectedGraphNode.id)}>
                          从该节点连出
                        </Button>
                      </Tooltip>
                      <Popconfirm title="删除该节点（连带摘掉它的出入边）？" onConfirm={() => graphEdit.removeGraphNodeById(selectedGraphNode.id)}>
                        <Button size="small" danger icon={<StopOutlined />}>
                          删除
                        </Button>
                      </Popconfirm>
                    </Space>
                  </>
                ) : selectedEdgeVM ? (
                  <div>
                    <Typography.Text strong>边</Typography.Text>
                    <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block' }}>
                      {selectedEdgeVM.from} → {selectedEdgeVM.to}
                      {selectedEdgeVM.port ? `（端口 ${selectedEdgeVM.port}）` : '（端口 out）'}
                    </Typography.Text>
                    <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', marginTop: 6 }}>
                      改终点：重新连到别的节点（成环会被拒绝并说明原因）。
                    </Typography.Text>
                    <Select
                      style={{ width: '100%', marginTop: 4 }}
                      showSearch
                      placeholder="改终点为…"
                      value={null}
                      options={reconnectTargetOptions.map((id) => ({ value: id, label: id }))}
                      onChange={(v) => graphEdit.reconnectEdgeTo(String(v))}
                      popupMatchSelectWidth={false}
                    />
                    <Button size="small" danger icon={<StopOutlined />} style={{ marginTop: 8 }} onClick={() => graphEdit.removeSelectedEdge()}>
                      删除这条边
                    </Button>
                  </div>
                ) : (
                  <>
                    <Typography.Text strong>节点属性</Typography.Text>
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      点击画布节点编辑；点画布上的边可断边/改终点；「连线模式」用来连边；Shift+拖拽可框选多个节点。
                    </Typography.Text>
                  </>
                )
              ) : selectedStep ? (
                <>
                  <Space size={6} style={{ marginBottom: 8 }}>
                    <Tag color={chainTypeMeta(selectedStep.type || 'agent')?.color} style={{ margin: 0 }}>
                      {chainTypeMeta(selectedStep.type || 'agent')?.label}
                    </Tag>
                    <Typography.Text type="secondary" code style={{ fontSize: 12 }}>
                      {selected}
                    </Typography.Text>
                  </Space>
                  <Select style={{ width: '100%' }} value={selectedStep.type || 'agent'} options={TYPE_OPTIONS} onChange={treeEdit.changeType} />
                  <StepPropPanel step={selectedStep} experts={experts} mcps={mcps} onChange={treeEdit.updateSelected} />
                  {(selectedStep.type || 'agent') === 'parallel' && (
                    <div className="dag-branches">
                      <Typography.Text strong style={{ fontSize: 12 }}>
                        并行分支（仅 agent/tool）
                      </Typography.Text>
                      {(selectedStep.branches ?? []).map((b, bi) => (
                        <Space.Compact key={bi} block style={{ marginTop: 4 }}>
                          <Input defaultValue={b.name} placeholder={`分支${bi + 1} 名称`} onBlur={(e) => treeEdit.renameBranchAt(bi, e.target.value)} />
                          <Button icon={<PlusOutlined />} title="分支尾加步骤" onClick={() => treeEdit.addToContainer(bi)} />
                          <Popconfirm title="删除该分支（含分支内步骤）？" onConfirm={() => treeEdit.removeBranchAt(bi)}>
                            <Button danger icon={<DeleteOutlined />} />
                          </Popconfirm>
                        </Space.Compact>
                      ))}
                      <Button size="small" block style={{ marginTop: 4 }} icon={<PlusOutlined />} onClick={treeEdit.addBranchToSelected}>
                        添加分支
                      </Button>
                    </div>
                  )}
                  <Space size={4} style={{ marginTop: 8 }} wrap>
                    <Tooltip title="同层上移">
                      <Button size="small" icon={<ArrowUpOutlined />} onClick={() => treeEdit.moveSelected(-1)} />
                    </Tooltip>
                    <Tooltip title="同层下移">
                      <Button size="small" icon={<ArrowDownOutlined />} onClick={() => treeEdit.moveSelected(1)} />
                    </Tooltip>
                    <Popconfirm title="删除该节点（分支子树一并删除）？" onConfirm={() => treeEdit.removeSelected()}>
                      <Button size="small" danger icon={<StopOutlined />}>
                        删除
                      </Button>
                    </Popconfirm>
                  </Space>
                </>
              ) : (
                <>
                  <Typography.Text strong>节点属性</Typography.Text>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    点击画布节点编辑；选中后可「在此之后添加节点」。
                  </Typography.Text>
                </>
              )}
              <div style={{ marginTop: 12 }}>
                <Typography.Text strong style={{ fontSize: 12 }}>
                  校验清单（保存前预检，服务端仍全量校验）
                </Typography.Text>
                {problems.length === 0 ? (
                  <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block' }}>
                    ✓ 无问题
                  </Typography.Text>
                ) : (
                  <ul className="dag-problems">
                    {problems.map((p, i) => {
                      const loc = issueLocate(p, graphMode);
                      return (
                        <li
                          key={i}
                          style={loc.target ? { cursor: 'pointer' } : undefined}
                          onClick={() => {
                            if (!loc.target) return;
                            if (graphMode) {
                              if (loc.path) setSelected(loc.path);
                              else if (loc.edgeIdx !== null) setSelectedEdge(`e${loc.edgeIdx}`);
                            } else {
                              setSelected(loc.target);
                            }
                          }}
                          title={loc.target ? '点击定位该节点' : undefined}
                        >
                          {p}
                        </li>
                      );
                    })}
                  </ul>
                )}
                {serverCheck &&
                  (serverCheck.ok ? (
                    <Alert
                      type="success"
                      showIcon
                      style={{ marginTop: 8 }}
                      message="服务端校验通过，链结构如下"
                      description={
                        <pre className="mono" style={{ margin: 0, fontSize: 12, whiteSpace: 'pre-wrap' }}>
                          {serverCheck.outline}
                        </pre>
                      }
                    />
                  ) : (
                    <Alert
                      type="error"
                      showIcon
                      style={{ marginTop: 8 }}
                      message="服务端校验未通过"
                      description={
                        <ul style={{ margin: 0, paddingLeft: 18 }}>
                          {serverCheck.issues.map((iss: string, k: number) => {
                            const loc = issueLocate(iss, graphMode);
                            return (
                              <li
                                key={k}
                                style={{ fontSize: 12, ...(loc.target ? { cursor: 'pointer' } : {}) }}
                                onClick={() => {
                                  if (!loc.target) return;
                                  if (graphMode) {
                                    if (loc.path) setSelected(loc.path);
                                    else if (loc.edgeIdx !== null) setSelectedEdge(`e${loc.edgeIdx}`);
                                  } else {
                                    setSelected(loc.target);
                                  }
                                }}
                                title={loc.target ? '点击定位该节点' : undefined}
                              >
                                {iss}
                              </li>
                            );
                          })}
                        </ul>
                      }
                    />
                  ))}
              </div>
            </div>
          </div>
        ) : (
          <>
            <Space size={8} wrap>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                YAML 编辑中：切回「拓扑画布」或点「应用到画布」时解析并作为一步撤销入栈；解析失败会留在本页修复。
              </Typography.Text>
              <Button size="small" onClick={() => switchMode('canvas')}>
                应用到画布
              </Button>
            </Space>
            <Input.TextArea
              style={{ flex: 1, fontFamily: 'monospace', fontSize: 12 }}
              value={yamlText}
              onChange={(e) => setYamlText(e.target.value)}
              placeholder="链定义 YAML（slug/steps）"
            />
          </>
        )}
      </div>
    </Drawer>
    </VarKeysProvider>
  );
}
