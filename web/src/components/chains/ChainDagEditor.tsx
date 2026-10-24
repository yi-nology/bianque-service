// 工作流画布编辑器（spec 2026-09-18-chain-v2-workflow §9 画布补课）：DAG 拓扑 +
// 节点属性面板 + 结构编辑（增删/移位/分支管理）+ YAML 直编双 Tab 双向同步。
// 自然语言一句话生成草稿内嵌新建态（批次一百八十由独立入口收敛进来，对齐定时任务
// 「用一句话创建」形态）：LLM 产 YAML→服务端 ValidateSpec→画布预填，人工审阅才保存。
// 序列化口径 spec_yaml 直取直存不变（后端保存期全量校验是唯一法律，画布校验只是预检）。
// 语义提醒：链可派发不可路由——分支/并行只改变执行形状，治理闸门全程串行。
import { App as AntApp, Alert, Button, Drawer, Dropdown, Input, Popconfirm, Segmented, Select, Space, Tag, Tooltip, Typography } from 'antd';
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
import type { ChainNlDraftView, ChainTemplateView, ChainValidateView, McpServerView } from '../../types/api';
import {
  CHAIN_NODE_MAX,
  GRAPH_NODE_MAX,
  GRAPH_PORT_FAIL,
  GRAPH_PORT_OUT,
  GRAPH_VERSION,
  chainTypeMeta,
  cloneGraph,
  cloneSteps,
  connectGraphEdge,
  createHistory,
  disconnectGraphEdge,
  dumpChainSpec,
  flattenCount,
  getStep,
  graphIssueEdgeIndex,
  graphIssueNodeId,
  graphNodePorts,
  graphNodeType,
  historyCanRedo,
  historyCanUndo,
  insertAfter,
  appendBranch,
  appendIntoBranch,
  moveStep,
  newGraphNode,
  newStep,
  nextGraphNodeId,
  parseChainSpec,
  pushHistory,
  reconnectCandidates,
  reconnectGraphEdge,
  redoHistory,
  removeBranch,
  removeGraphNode,
  removeStep,
  removeGraphCase,
  renameGraphCase,
  renameGraphNode,
  replaceStep,
  templateGraphSpec,
  undoHistory,
  validateChainSteps,
  validateGraphSpec,
  issuePathOf,
  isGraphSpec,
} from '../../utils/chainGraph';
import { upgradeSpecToGraph } from './upgrade';
import type {
  ChainNodeType,
  ChainSpecVM,
  ChainStepVM,
  GraphEdgeVM,
  GraphNodeVM,
  GraphOpResult,
  HistoryState,
} from '../../utils/chainGraph';
import { ChainCanvas } from './ChainCanvas';
import type { ChainCanvasHandle } from './ChainCanvas';
import { useExpertOptions } from '../../hooks/useExpertNames';
import { useHotkeys } from '../../hooks/useHotkeys';
import { useAuthStore } from '../../store/authStore';
import { toTeamOptions, useTeamInfos } from '../../hooks/useTeamInfos';
import { CUSTOM_SLUG_RE, TYPE_OPTIONS, GRAPH_TYPE_OPTIONS } from './editor/constants';
import { GraphNodePropPanel, StepPropPanel, TYPE_ICONS } from './editor/PropPanels';
import { joinPath, siblingInsert } from './editor/helpers';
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
  // 图模型编辑态（v3）：选中边 / 连线模式 / 连线源节点 / 连线端口。
  const [selectedEdge, setSelectedEdge] = useState<string | null>(null);
  const [connectMode, setConnectMode] = useState(false);
  const [connectFrom, setConnectFrom] = useState<string | null>(null);
  const [connectPort, setConnectPort] = useState(GRAPH_PORT_OUT);
  // 框选多选（v3）：Shift+拖拽命中的节点 id 集合（批量删除用）。
  const [multiSelected, setMultiSelected] = useState<string[]>([]);
  const { experts, bySlug: expertNames } = useExpertOptions();
  const [mcps, setMcps] = useState<McpServerView[]>([]);
  const [saving, setSaving] = useState(false);
  const [validating, setValidating] = useState(false);
  const [serverCheck, setServerCheck] = useState<ChainValidateView | null>(null);
  // 自然语言生成草稿（仅新建态显形）：一句话→LLM 产 YAML→服务端 ValidateSpec→
  // 画布预填人工审阅。issues 内联回显（改话术原地重试），生成覆盖前有确认防手搭内容被冲。
  const [nlText, setNlText] = useState('');
  const [nlLoading, setNlLoading] = useState(false);
  const [nlIssues, setNlIssues] = useState<string[] | null>(null);
  const canvasRef = useRef<ChainCanvasHandle | null>(null);

  // 打开时装载初始内容；YAML 脏数据兜底：解析失败留在 YAML 面修复。
  // creating 时优先消费 initialSpec 草稿（专家页生成链 P3——slug/名称/步骤全预填，
  // 技能钉扎节点直接可校验保存）；无草稿回出厂模板。
  useEffect(() => {
    if (!open) return;
    setSelected(null);
    setSelectedEdge(null);
    setMultiSelected([]);
    setMode('canvas');
    setNlText('');
    setNlIssues(null);
    if (creating) {
      if (initialSpec) {
        setSlug(initialSpec.slug || 'workflow/custom/');
        setName(initialSpec.name ?? '');
        setDescription(initialSpec.description ?? '');
        setHistory(createHistory(initialSpec));
        setYamlText('');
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
      }
    } else if (chain) {
      setSlug(chain.slug);
      setName(chain.name);
      setDescription(chain.description);
      setYamlText(chain.spec_yaml);
      try {
        setHistory(createHistory(parseChainSpec(chain.spec_yaml)));
      } catch {
        setHistory(createHistory(templateGraphSpec(chain.slug, chain.name, chain.description)));
        setMode('yaml');
        message.warning('存量 spec_yaml 解析失败，请在 YAML 面修复后保存');
      }
    }
    // 画布视图由 ChainCanvas 的 fitKey 机制复位（打开/切换链自动适应）
    // MCP 工具面（tool 节点选择器）；专家名册经 useExpertOptions 单源懒拉
    void listMcp()
      .then((r) => setMcps(r.servers ?? []))
      .catch(() => {});
  }, [open, creating, chain, initialSpec, message]);

  const graphMode = isGraphSpec(spec);
  const problems = useMemo(
    () => (graphMode ? validateGraphSpec(spec) : validateChainSteps(spec.steps)),
    [graphMode, spec],
  );
  const nodeCount = useMemo(
    () => (graphMode ? (spec.nodes ?? []).length : flattenCount(spec.steps)),
    [graphMode, spec],
  );
  const nodeBudget = graphMode ? GRAPH_NODE_MAX : CHAIN_NODE_MAX;
  const selectedGraphNode: GraphNodeVM | null = graphMode && selected ? ((spec.nodes ?? []).find((n) => n.id === selected) ?? null) : null;
  const selectedStep: ChainStepVM | null = !graphMode && selected ? getStep(spec.steps, selected) : null;
  const selectedEdgeIdx = selectedEdge && /^e\d+$/.test(selectedEdge) ? Number(selectedEdge.slice(1)) : -1;
  const selectedEdgeVM: GraphEdgeVM | null =
    graphMode && selectedEdgeIdx >= 0 ? (spec.edges ?? [])[selectedEdgeIdx] ?? null : null;
  // 连线端口候选：源节点可用的出边端口（condition=case id，其它=out/fail）。
  const connectPortOptions = useMemo(() => {
    const src = (spec.nodes ?? []).find((n) => n.id === connectFrom);
    return src ? graphNodePorts(src) : [GRAPH_PORT_OUT];
  }, [spec.nodes, connectFrom]);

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
      desc: '取消链节点选中',
      when: () => hotkeyStateRef.current.open && hotkeyStateRef.current.mode === 'canvas',
      handler: () => {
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

  // ── 结构编辑（clone → mutate → set）──
  //
  // 提交面唯一：applySpec 把新状态压进历史栈（⇒ 可撤销）。
  // coalesceKey 相同且在时间窗内的连续编辑合成一次撤销（属性面板逐字输入不会
  // 把撤销栈打成逐字符）；结构性编辑不带 key ⇒ 永远独立成步。
  const applySpec = (next: ChainSpecVM | ((prev: ChainSpecVM) => ChainSpecVM), opts?: { coalesceKey?: string }): void => {
    setHistory((h) => {
      const nxt = typeof next === 'function' ? next(h.current) : next;
      return pushHistory(h, nxt, opts);
    });
  };

  const mutate = (fn: (steps: ChainStepVM[]) => string | null): void => {
    const steps = cloneSteps(spec.steps);
    const np = fn(steps);
    if (np !== null) setSelected(np);
    applySpec({ ...spec, steps });
  };

  // ── 图模型编辑（v3）：增删节点 / 连边 / 断边 / 改 id ──
  //
  // 失败即不改数据（返回 {ok:false, reason}）：半截写入比拒绝更坏——用户看到的是
  // 「连上了」但图是坏的。
  const mutateGraph = (fn: (nodes: GraphNodeVM[], edges: GraphEdgeVM[]) => GraphOpResult | void): GraphOpResult | void => {
    const { nodes, edges } = cloneGraph(spec.nodes ?? [], spec.edges ?? []);
    const res = fn(nodes, edges);
    if (res === undefined || res.ok) {
      applySpec({ ...spec, version: spec.version ?? GRAPH_VERSION, nodes, edges });
    }
    return res;
  };

  const addGraphNodeOfType = (type: string): void => {
    const id = nextGraphNodeId(spec.nodes ?? []);
    const node = newGraphNode(type, id);
    const from = selected && selected !== id ? selected : null;
    mutateGraph((nodes, edges) => {
      nodes.push(node);
      // 选中节点时默认接在它下游（与 v2「在此之后添加节点」同款手感）；
      // 源是 condition 节点时端口取它的首个 case（case id 即端口名）。
      if (from && nodes.some((n) => n.id === from)) {
        const src = nodes.find((n) => n.id === from);
        const port =
          src && graphNodeType(src) === 'condition'
            ? (src.cases ?? []).map((c) => c.id).find((c) => !!c) ?? GRAPH_PORT_OUT
            : GRAPH_PORT_OUT;
        connectGraphEdge(nodes, edges, from, id, port);
      }
    });
    setSelected(id);
    setSelectedEdge(null);
  };

  const removeGraphNodeById = (id: string): void => {
    mutateGraph((nodes, edges) => {
      removeGraphNode(nodes, edges, id);
    });
    if (selected === id) setSelected(null);
    setSelectedEdge(null);
  };

  const removeSelectedEdge = (): void => {
    if (selectedEdgeIdx < 0) return;
    mutateGraph((_nodes, edges) => {
      disconnectGraphEdge(edges, selectedEdgeIdx);
    });
    setSelectedEdge(null);
  };

  // 边重连：改这条边的终点（源与端口不动）。防环判据在算子里（摘边后判），
  // 成环即拒并提示原因——与连边同款纪律。
  const reconnectEdgeTo = (newTo: string): void => {
    if (selectedEdgeIdx < 0) return;
    const res = mutateGraph((nodes, edges) => reconnectGraphEdge(nodes, edges, selectedEdgeIdx, newTo));
    if (res && !res.ok) {
      message.warning(res.reason ?? '改终点失败');
      return;
    }
    message.success(`边终点已改为 ${newTo}`);
  };

  // 边重连的候选终点（排除源节点自身）。
  const reconnectTargetOptions = useMemo(() => {
    if (!graphMode || selectedEdgeIdx < 0) return [];
    return reconnectCandidates(spec.nodes ?? [], spec.edges ?? [], selectedEdgeIdx);
  }, [graphMode, selectedEdgeIdx, spec.nodes, spec.edges]);

  const startConnect = (from: string): void => {
    const node = (spec.nodes ?? []).find((n) => n.id === from);
    const ports = node ? graphNodePorts(node) : [GRAPH_PORT_OUT];
    setConnectMode(true);
    setConnectFrom(from);
    setConnectPort(ports[0]);
  };

  const completeConnect = (to: string): void => {
    const from = connectFrom;
    if (!from || from === to) return;
    const res = mutateGraph((nodes, edges) => connectGraphEdge(nodes, edges, from, to, connectPort));
    if (res && !res.ok) {
      message.warning(res.reason ?? '连线被拒');
      return;
    }
    message.success(`已连接 ${from} → ${to}${connectPort && connectPort !== GRAPH_PORT_OUT ? `（端口 ${connectPort}）` : ''}`);
  };

  // 画布选中：连线模式下点节点=发起/完成连线，否则=普通选中。
  const onCanvasSelect = (id: string | null): void => {
    if (graphMode && connectMode && id) {
      if (!connectFrom) {
        startConnect(id);
        return;
      }
      completeConnect(id);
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

  const addNode = (type: string): void => {
    const node = newStep(type);
    if (!selected) {
      mutate((steps) => {
        steps.push(node);
        return `${steps.length - 1}`;
      });
      return;
    }
    const { prefix, index } = siblingInsert(selected);
    mutate((steps) => (insertAfter(steps, selected, node) ? joinPath(prefix, index) : null));
  };

  const addToContainer = (branchIdx: number): void => {
    if (!selected) return;
    const step = getStep(spec.steps, selected);
    if (!step) return;
    const key = branchIdx === -1 ? 'then' : branchIdx === -2 ? 'else' : `branch/${branchIdx}`;
    const len = branchIdx === -1 ? (step.then ?? []).length : branchIdx === -2 ? (step.else ?? []).length : (step.branches?.[branchIdx]?.steps ?? []).length;
    // 并行分支内仅 agent/tool 合法，出厂给 tool；then/else 通用，出厂给 agent
    const node = newStep(branchIdx >= 0 ? 'tool' : 'agent');
    mutate((steps) => (appendIntoBranch(steps, selected, branchIdx, node) ? `${selected}/${key}/${len}` : null));
  };

  const addBranchToSelected = (): void => {
    if (!selected) return;
    mutate((steps) => {
      const n = (getStep(steps, selected)?.branches?.length ?? 0) + 1;
      return appendBranch(steps, selected, `分支${n}`) ? selected : null;
    });
  };

  const removeBranchAt = (bi: number): void => {
    if (!selected) return;
    mutate((steps) => {
      removeBranch(steps, selected, bi);
      return null;
    });
  };

  const renameBranchAt = (bi: number, branchName: string): void => {
    if (!selected) return;
    const steps = cloneSteps(spec.steps);
    const node = getStep(steps, selected);
    if (node?.branches?.[bi]) node.branches[bi] = { ...node.branches[bi], name: branchName.trim() || undefined };
    applySpec({ ...spec, steps }, { coalesceKey: `step:${selected}:branch${bi}` });
  };

  const changeType = (type: string): void => {
    if (!selected) return;
    mutate((steps) => {
      const old = getStep(steps, selected);
      const node = newStep(type);
      // 换型保留新类型同样暴露的已填字段（误触换型不再清空 agent/tool 配置；
      // 类型专属字段如 condition.when/parallel.branches 不跨型搬运）
      if (old) {
        if (node.agent !== undefined && old.agent) node.agent = old.agent;
        if (node.instruction !== undefined && old.instruction) node.instruction = old.instruction;
        // 钉扎技能随 agent 语义保属性（agent→其它→agent 往返不丢）
        if (node.agent !== undefined && old.skill) {
          node.skill = old.skill;
          if (old.skill_version) node.skill_version = old.skill_version;
        }
        if (node.tool !== undefined && old.tool) node.tool = old.tool;
        if (node.args !== undefined && old.args && Object.keys(old.args).length > 0) node.args = old.args;
      }
      return replaceStep(steps, selected, node) ? selected : null;
    });
  };

  const updateSelected = (patch: Partial<ChainStepVM>): void => {
    if (!selected) return;
    const steps = cloneSteps(spec.steps);
    const node = getStep(steps, selected);
    if (node) Object.assign(node, patch);
    applySpec({ ...spec, steps }, { coalesceKey: `step:${selected}:${Object.keys(patch).join(',')}` });
  };

  // 图模型节点属性改写（v3）：只改选中节点，id 变更走 onRename（要同步边）。
  const updateGraphNode = (patch: Partial<GraphNodeVM>): void => {
    if (!selected) return;
    const nodes = cloneGraph(spec.nodes ?? [], spec.edges ?? []).nodes;
    const node = nodes.find((n) => n.id === selected);
    if (!node) return;
    Object.assign(node, patch);
    applySpec({ ...spec, nodes }, { coalesceKey: `node:${selected}:${Object.keys(patch).join(',')}` });
  };

  // 改节点 id：id 是事件/续跑/变量引用的锚点，边上的 from/to 必须同步改。
  const renameGraphNodeById = (oldId: string, newId: string): void => {
    const trimmed = newId.trim();
    if (!trimmed || trimmed === oldId) return;
    const res = mutateGraph((nodes, edges) => renameGraphNode(nodes, edges, oldId, trimmed));
    if (res && !res.ok) {
      message.warning(res.reason ?? '改 id 失败');
      return;
    }
    setSelected(trimmed);
  };

  // 改 case id：case id 即**出边端口名** ⇒ 改名必须**同步改边**，
  // 否则边的端口指向不存在的 case ⇒ 服务端校验报「出边端口未命中任何 case」
  // ⇒ **用户改个名字就存不进去**（批次四百三十六）。
  const renameGraphCaseById = (nodeId: string, oldCaseId: string, newCaseId: string): void => {
    const trimmed = newCaseId.trim();
    if (!trimmed || trimmed === oldCaseId) return;
    const res = mutateGraph((nodes, edges) => renameGraphCase(nodes, edges, nodeId, oldCaseId, trimmed));
    if (res && !res.ok) {
      message.warning(res.reason ?? '改分支 id 失败');
    }
  };

  // 删 case：连带摘掉指向它的边（留着就是悬空端口 ⇒ 保存被拒）。
  const removeGraphCaseById = (nodeId: string, caseId: string): void => {
    const res = mutateGraph((nodes, edges) => removeGraphCase(nodes, edges, nodeId, caseId));
    if (res && !res.ok) {
      message.warning(res.reason ?? '删除分支失败');
    }
  };

  const removeSelected = (): void => {
    if (!selected) return;
    if (graphMode) {
      removeGraphNodeById(selected);
      return;
    }
    mutate((steps) => {
      removeStep(steps, selected);
      return null;
    });
    setSelected(null);
  };

  // 键盘操作用 ref 镜像（监听只绑一次，回调永远拿到最新选中态）
  const keyRef = useRef<{ selected: string | null; remove: () => void }>({ selected: null, remove: () => {} });
  keyRef.current = { selected, remove: removeSelected };

  // 框选批量删除（v3）：一次编辑 ⇒ 一次撤销（整批一起回来）。
  const removeMultiSelected = (): void => {
    if (!graphMode || multiSelected.length === 0) return;
    const { nodes, edges } = cloneGraph(spec.nodes ?? [], spec.edges ?? []);
    let removed = 0;
    for (const id of multiSelected) {
      if (removeGraphNode(nodes, edges, id).ok) removed++;
    }
    if (removed === 0) {
      setMultiSelected([]);
      return;
    }
    applySpec({ ...spec, version: spec.version ?? GRAPH_VERSION, nodes, edges });
    setMultiSelected([]);
    setSelected(null);
    setSelectedEdge(null);
    message.success(`已删除 ${removed} 个节点（可撤销）`);
  };

  // 图模型：Delete 优先删选中边（边选中态与节点选中态互斥）；框选多选优先批量删。
  const removeSelection = (): void => {
    if (graphMode && multiSelected.length > 0) {
      removeMultiSelected();
      return;
    }
    if (graphMode && selectedEdge) {
      removeSelectedEdge();
      return;
    }
    removeSelected();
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
  useEffect(() => {
    if (graphMode) {
      if (selected && !(spec.nodes ?? []).some((n) => n.id === selected)) setSelected(null);
      if (selectedEdge) {
        const m = /^e(\d+)$/.exec(selectedEdge);
        if (!m || !(spec.edges ?? [])[Number(m[1])]) setSelectedEdge(null);
      }
      if (multiSelected.length > 0) {
        const alive = multiSelected.filter((id) => (spec.nodes ?? []).some((n) => n.id === id));
        if (alive.length !== multiSelected.length) setMultiSelected(alive);
      }
    } else if (selected && !getStep(spec.steps, selected)) {
      setSelected(null);
    }
  }, [spec, graphMode, selected, selectedEdge, multiSelected]);

  const moveSelected = (delta: -1 | 1): void => {
    if (!selected) return;
    const segs = selected.split('/');
    const idx = Number(segs[segs.length - 1]);
    mutate((steps) => (moveStep(steps, selected, delta) ? joinPath(segs.slice(0, -1).join('/'), idx + delta) : null));
  };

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

  // 自然语言生成草稿：LLM 产 YAML 已过服务端全量校验，这里解析后整卡预填（slug/名称/
  // 描述/步骤），切回画布态供审阅。画布已有手搭内容（步骤偏离出厂模板或有命名）先确认，
  // 防一句话生成静默冲掉人工成果。
  const applyNlDraft = (r: ChainNlDraftView): void => {
    let parsed: ChainSpecVM;
    try {
      parsed = parseChainSpec(r.spec_yaml);
    } catch {
      setNlIssues(['草稿解析失败，请调整描述重试，或直接在画布手动搭建']);
      return;
    }
    const touched =
      name.trim() !== '' ||
      slug.trim() !== 'workflow/custom/' ||
      // ⭐ 判「用户没动过出厂模板」：v3 图模型下看 nodes+edges（v2 的 steps 恒空）
      JSON.stringify(spec.nodes ?? []) !== JSON.stringify(templateGraphSpec('', '', '').nodes ?? []) ||
      JSON.stringify(spec.edges ?? []) !== JSON.stringify(templateGraphSpec('', '', '').edges ?? []);
    const fill = (): void => {
      setSlug(parsed.slug || 'workflow/custom/');
      setName(parsed.name ?? '');
      setDescription(parsed.description ?? '');
      applySpec(parsed);
      setYamlText('');
      setSelected(null);
      setSelectedEdge(null);
      setMultiSelected([]);
      setNlIssues(null);
      setMode('canvas');
      message.success('草稿已预填画布——审阅修改后再保存');
    };
    if (touched) {
      modal.confirm({
        title: '覆盖当前内容？',
        content: '画布里已有手动编辑的内容，用生成的草稿替换会一并覆盖（含名称/slug/步骤）。',
        okText: '覆盖',
        cancelText: '取消',
        onOk: fill,
      });
      return;
    }
    fill();
  };

  const generateDraft = (): void => {
    const trimmed = nlText.trim();
    if (!trimmed) {
      message.warning('先用一句话描述要编排的工作流');
      return;
    }
    setNlLoading(true);
    setNlIssues(null);
    void chainsApi
      .nlDraftChain(trimmed)
      .then((r) => {
        if (!r.ok) {
          setNlIssues(r.issues?.length ? r.issues : [r.message || '生成的草稿未过校验，请调整描述重试']);
          return;
        }
        applyNlDraft(r);
      })
      .catch((e) => message.error(errMsg(e, '生成失败')))
      .finally(() => setNlLoading(false));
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
      onClose={onClose}
      extra={
        <Space>
          <Button onClick={onClose}>取消</Button>
          <Tooltip title={canSave ? '' : slugInvalid ? 'slug 须匹配 workflow/custom/[a-z0-9-]+' : '存在校验问题，见右侧清单'}>
            <Button type="primary" loading={saving} disabled={!canSave} onClick={() => void save()}>
              保存
            </Button>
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
              enterButton={nlLoading ? '生成中…' : '生成草稿'}
              disabled={nlLoading}
              value={nlText}
              onChange={(e) => setNlText(e.target.value)}
              onSearch={() => generateDraft()}
              maxLength={1000}
              placeholder="例：先做内存分析，发现泄漏就通知我，最后生成一份处置建议"
            />
            {nlIssues && (
              <Alert
                type="error"
                showIcon
                closable
                onClose={() => setNlIssues(null)}
                style={{ marginTop: 6 }}
                message="生成的草稿未过校验"
                description={
                  <ul style={{ margin: 0, paddingLeft: 18 }}>
                    {nlIssues.map((iss, k) => (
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
            onChange={(e) => setSlug(e.target.value)}
            status={slugInvalid ? 'error' : undefined}
          />
          <Input style={{ width: 180 }} addonBefore="名称" value={name} onChange={(e) => setName(e.target.value)} />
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
                        onClick: ({ key }) => addGraphNodeOfType(key),
                      }}
                    >
                      <Button size="small" type="primary" ghost icon={<PlusOutlined />}>
                        {selected ? '在此之后添加节点' : '添加节点'}
                      </Button>
                    </Dropdown>
                    <Tooltip title="连线模式：点源节点 → 选端口 → 点目标节点（成环的连线会被拒绝）">
                      <Button
                        size="small"
                        type={connectMode ? 'primary' : 'default'}
                        icon={<DeploymentUnitOutlined />}
                        onClick={() => {
                          if (connectMode) {
                            setConnectMode(false);
                            setConnectFrom(null);
                          } else {
                            setConnectMode(true);
                          }
                        }}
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
                        onClick: ({ key }) => addNode(key),
                      }}
                    >
                      <Button size="small" type="primary" ghost icon={<PlusOutlined />}>
                        {selected ? '在此之后添加节点' : '添加节点'}
                      </Button>
                    </Dropdown>
                    {selectedStep && (selectedStep.type || 'agent') === 'condition' && (
                      <>
                        <Button size="small" icon={<PlusOutlined />} onClick={() => addToContainer(-1)}>
                          命中分支加步骤
                        </Button>
                        <Button size="small" icon={<PlusOutlined />} onClick={() => addToContainer(-2)}>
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
                    <Popconfirm title={`删除这 ${multiSelected.length} 个节点（连带摘掉它们的出入边，可撤销）？`} onConfirm={removeMultiSelected}>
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
                <Button size="small" onClick={() => canvasRef.current?.zoom(1 / 1.2)}>
                  −
                </Button>
                <Button size="small" onClick={() => canvasRef.current?.zoom(1.2)}>
                  ＋
                </Button>
              </Space>
              <ChainCanvas
                ref={canvasRef}
                spec={spec}
                expertNames={expertNames}
                problems={problems}
                selected={selected}
                onSelect={graphMode ? onCanvasSelect : setSelected}
                selectedEdge={graphMode ? selectedEdge : undefined}
                onSelectEdge={graphMode ? setSelectedEdge : undefined}
                connecting={graphMode ? connectFrom : undefined}
                multiSelected={graphMode ? multiSelected : undefined}
                onBoxSelect={graphMode ? onBoxSelect : undefined}
                fitKey={open ? (creating ? 'new' : chain?.id ?? '') : 'closed'}
              />
            </div>

            <div className="dag-panel">
              {graphMode ? (
                connectFrom ? (
                  <div className="dag-branches">
                    <Typography.Text strong style={{ fontSize: 12 }}>
                      连线
                    </Typography.Text>
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      源节点 {connectFrom}（端口 {connectPort}）——点击画布上的目标节点完成连线；会成环的连线会被拒绝。
                    </Typography.Text>
                    <Select
                      style={{ width: '100%', marginTop: 4 }}
                      value={connectPort}
                      options={connectPortOptions.map((p) => ({
                        value: p,
                        label: p === GRAPH_PORT_OUT ? 'out（普通出边）' : p === GRAPH_PORT_FAIL ? 'fail（错误分支）' : `${p}（case 分支）`,
                      }))}
                      onChange={setConnectPort}
                    />
                    <Button
                      size="small"
                      block
                      style={{ marginTop: 4 }}
                      onClick={() => {
                        setConnectFrom(null);
                        setConnectMode(false);
                      }}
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
                      onChange={updateGraphNode}
                      onRename={(newId) => renameGraphNodeById(selectedGraphNode.id, newId)}
                      onRenameCase={(oldCaseId, newCaseId) =>
                        renameGraphCaseById(selectedGraphNode.id, oldCaseId, newCaseId)
                      }
                      onRemoveCase={(caseId) => removeGraphCaseById(selectedGraphNode.id, caseId)}
                    />
                    <Space size={4} style={{ marginTop: 8 }} wrap>
                      <Popconfirm title="删除该节点（连带摘掉它的出入边）？" onConfirm={() => removeGraphNodeById(selectedGraphNode.id)}>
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
                      placeholder="选择新的终点节点"
                      value={null}
                      options={reconnectTargetOptions.map((id) => ({ value: id, label: id }))}
                      onChange={(v) => reconnectEdgeTo(String(v))}
                      popupMatchSelectWidth={false}
                    />
                    <Button size="small" danger icon={<StopOutlined />} style={{ marginTop: 8 }} onClick={removeSelectedEdge}>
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
                  <Select style={{ width: '100%' }} value={selectedStep.type || 'agent'} options={TYPE_OPTIONS} onChange={changeType} />
                  <StepPropPanel step={selectedStep} experts={experts} mcps={mcps} onChange={updateSelected} />
                  {(selectedStep.type || 'agent') === 'parallel' && (
                    <div className="dag-branches">
                      <Typography.Text strong style={{ fontSize: 12 }}>
                        并行分支（仅 agent/tool）
                      </Typography.Text>
                      {(selectedStep.branches ?? []).map((b, bi) => (
                        <Space.Compact key={bi} block style={{ marginTop: 4 }}>
                          <Input defaultValue={b.name} placeholder={`分支${bi + 1} 名称`} onBlur={(e) => renameBranchAt(bi, e.target.value)} />
                          <Button icon={<PlusOutlined />} title="分支尾加步骤" onClick={() => addToContainer(bi)} />
                          <Popconfirm title="删除该分支（含分支内步骤）？" onConfirm={() => removeBranchAt(bi)}>
                            <Button danger icon={<DeleteOutlined />} />
                          </Popconfirm>
                        </Space.Compact>
                      ))}
                      <Button size="small" block style={{ marginTop: 4 }} icon={<PlusOutlined />} onClick={addBranchToSelected}>
                        添加分支
                      </Button>
                    </div>
                  )}
                  <Space size={4} style={{ marginTop: 8 }} wrap>
                    <Tooltip title="同层上移">
                      <Button size="small" icon={<ArrowUpOutlined />} onClick={() => moveSelected(-1)} />
                    </Tooltip>
                    <Tooltip title="同层下移">
                      <Button size="small" icon={<ArrowDownOutlined />} onClick={() => moveSelected(1)} />
                    </Tooltip>
                    <Popconfirm title="删除该节点（分支子树一并删除）？" onConfirm={removeSelected}>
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
                      const path = graphMode ? graphIssueNodeId(p) : issuePathOf(p);
                      const edgeIdx = graphMode ? graphIssueEdgeIndex(p) : null;
                      const target = path ?? (edgeIdx !== null ? `e${edgeIdx}` : null);
                      return (
                        <li
                          key={i}
                          style={target ? { cursor: 'pointer' } : undefined}
                          onClick={() => {
                            if (!target) return;
                            if (graphMode) {
                              if (path) setSelected(path);
                              else if (edgeIdx !== null) setSelectedEdge(`e${edgeIdx}`);
                            } else {
                              setSelected(target);
                            }
                          }}
                          title={target ? '点击定位该节点' : undefined}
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
                            const path = graphMode ? graphIssueNodeId(iss) : issuePathOf(iss);
                            const edgeIdx = graphMode ? graphIssueEdgeIndex(iss) : null;
                            const target = path ?? (edgeIdx !== null ? `e${edgeIdx}` : null);
                            return (
                              <li
                                key={k}
                                style={{ fontSize: 12, ...(target ? { cursor: 'pointer' } : {}) }}
                                onClick={() => {
                                  if (!target) return;
                                  if (graphMode) {
                                    if (path) setSelected(path);
                                    else if (edgeIdx !== null) setSelectedEdge(`e${edgeIdx}`);
                                  } else {
                                    setSelected(target);
                                  }
                                }}
                                title={target ? '点击定位该节点' : undefined}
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
          <Input.TextArea
            style={{ flex: 1, fontFamily: 'monospace', fontSize: 12 }}
            value={yamlText}
            onChange={(e) => setYamlText(e.target.value)}
            placeholder="链定义 YAML（slug/steps）"
          />
        )}
      </div>
    </Drawer>
    </VarKeysProvider>
  );
}
