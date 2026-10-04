// 链模板画布编辑器（spec 2026-09-18-chain-v2-workflow §9 画布补课）：DAG 拓扑 +
// 节点属性面板 + 结构编辑（增删/移位/分支管理）+ YAML 直编双 Tab 双向同步。
// 序列化口径 spec_yaml 直取直存不变（后端保存期全量校验是唯一法律，画布校验只是预检）。
// 语义提醒：链可派发不可路由——分支/并行只改变执行形状，治理闸门全程串行。
import { App as AntApp, Alert, Button, Drawer, Dropdown, Input, Popconfirm, Segmented, Select, Space, Switch, Tag, Tooltip, Typography } from 'antd';
import {
  AimOutlined,
  ApartmentOutlined,
  ArrowDownOutlined,
  ArrowUpOutlined,
  BellOutlined,
  CodeOutlined,
  DeleteOutlined,
  ForkOutlined,
  PlusOutlined,
  QuestionCircleOutlined,
  ReloadOutlined,
  SafetyOutlined,
  StopOutlined,
  ThunderboltOutlined,
  UserSwitchOutlined,
} from '@ant-design/icons';
import { useEffect, useMemo, useRef, useState } from 'react';
import * as chainsApi from '../../api/chains';
import { listMcp } from '../../api/inventory';
import { errMsg } from '../../api/client';
import type { ChainTemplateView, ChainValidateResult, ExpertView, McpServerView } from '../../types/api';
import {
  CHAIN_NODE_MAX,
  CHAIN_TYPE_META,
  chainTypeMeta,
  cloneSteps,
  dumpChainSpec,
  flattenCount,
  getStep,
  insertAfter,
  appendBranch,
  appendIntoBranch,
  moveStep,
  newStep,
  parseChainSpec,
  removeBranch,
  removeStep,
  replaceStep,
  templateChainSpec,
  validateChainSteps,
  issuePathOf,
} from '../../utils/chainGraph';
import type { ChainNodeType, ChainSpecVM, ChainStepVM } from '../../utils/chainGraph';
import { ChainCanvas } from './ChainCanvas';
import type { ChainCanvasHandle } from './ChainCanvas';
import { useExpertOptions } from '../../hooks/useExpertNames';
import { useAuthStore } from '../../store/authStore';
import { listTeams, myTeams } from '../../api/teams';

const TYPE_OPTIONS = Object.entries(CHAIN_TYPE_META).map(([value, m]) => ({ value, label: `${m.label}·${m.desc}` }));

const CUSTOM_SLUG_RE = /^workflow\/custom\/[a-z0-9-]+$/;

// "1/then/0" → { prefix: "1/then", index: 1 }；顶层 "0" → { prefix: "", index: 1 }
function siblingInsert(path: string): { prefix: string; index: number } {
  const segs = path.split('/');
  const index = Number(segs.pop()) + 1;
  return { prefix: segs.join('/'), index };
}

function joinPath(prefix: string, index: number): string {
  return prefix ? `${prefix}/${index}` : `${index}`;
}

// ── 属性面板按节点类型分面 ──

interface PanelProps {
  step: ChainStepVM;
  experts: ExpertView[];
  mcps: McpServerView[];
  onChange: (patch: Partial<ChainStepVM>) => void;
}

function whenValueEditor(step: ChainStepVM, onChange: (patch: Partial<ChainStepVM>) => void): JSX.Element {
  const w = step.when ?? { field: 'confidence', op: 'eq', value: '' };
  const setWhen = (patch: Partial<typeof w>): void => onChange({ when: { ...w, ...patch } });
  const opOptions: Record<string, { value: string; label: string }[]> = {
    confidence: [
      { value: 'eq', label: 'eq 等于' },
      { value: 'ne', label: 'ne 不等于' },
      { value: 'in', label: 'in 属于' },
    ],
    has_exec_advice: [{ value: 'eq', label: 'eq 等于' }],
    keyword: [{ value: 'contains', label: 'contains 包含' }],
  };
  return (
    <>
      <Space.Compact block>
        <Select
          style={{ width: 132 }}
          value={w.field}
          options={[
            { value: 'confidence', label: 'confidence 置信度' },
            { value: 'has_exec_advice', label: 'has_exec_advice 有执行建议' },
            { value: 'keyword', label: 'keyword 关键词' },
          ]}
          onChange={(v) => {
            const op = v === 'confidence' ? 'eq' : v === 'has_exec_advice' ? 'eq' : 'contains';
            setWhen({ field: v, op, value: v === 'has_exec_advice' ? true : w.value });
          }}
        />
        <Select style={{ width: 110 }} value={w.op} options={opOptions[w.field] ?? opOptions.confidence} onChange={(v) => setWhen({ op: v })} />
      </Space.Compact>
      {w.field === 'has_exec_advice' ? (
        <Space>
          <span style={{ fontSize: 12 }}>value</span>
          <Switch
            checked={w.value === true}
            onChange={(v) => setWhen({ value: v })}
            checkedChildren="true"
            unCheckedChildren="false"
          />
        </Space>
      ) : w.op === 'in' || w.field === 'keyword' ? (
        <Select
          mode="tags"
          tokenSeparators={[',', '，']}
          placeholder="值列表（回车分隔）"
          value={Array.isArray(w.value) ? w.value.map(String) : w.value ? [String(w.value)] : []}
          onChange={(v) => setWhen({ value: v })}
        />
      ) : (
        <Input placeholder="value" value={typeof w.value === 'string' ? w.value : String(w.value ?? '')} onChange={(e) => setWhen({ value: e.target.value })} />
      )}
    </>
  );
}

function argsEditor(step: ChainStepVM, onChange: (patch: Partial<ChainStepVM>) => void): JSX.Element {
  const args = step.args ?? {};
  const entries = Object.entries(args);
  const setArg = (oldKey: string, newKey: string, value: string): void => {
    const next: Record<string, unknown> = {};
    for (const [k, v] of entries) {
      if (k === oldKey) next[newKey || k] = tryParse(value, v);
      else next[k] = v;
    }
    onChange({ args: next });
  };
  return (
    <>
      {entries.map(([k, v]) => (
        <Space.Compact key={k} block style={{ marginBottom: 4 }}>
          <Input style={{ width: '38%' }} defaultValue={k} placeholder="参数名" onBlur={(e) => setArg(k, e.target.value.trim(), String(v))} />
          <Input defaultValue={typeof v === 'string' ? v : JSON.stringify(v)} placeholder="值（支持 {{input}}/{{host}}）" onBlur={(e) => setArg(k, k, e.target.value)} />
        </Space.Compact>
      ))}
      <Button
        size="small"
        block
        icon={<PlusOutlined />}
        onClick={() => {
          const key = `arg${entries.length + 1}`;
          onChange({ args: { ...args, [key]: '' } });
        }}
      >
        添加参数
      </Button>
    </>
  );
}

function tryParse(raw: string, fallback: unknown): unknown {
  const t = raw.trim();
  if (t === '') return '';
  try {
    return JSON.parse(t) as unknown;
  } catch {
    return typeof fallback === 'string' || fallback === undefined ? raw : fallback;
  }
}

// 工具节点试调（单节点 dry-run）：以当前参数真调一次（只读面直接出结果；变异工具被
// 审计门按 confirm 策略拦成待批文案不执行）——保存前验证工具引用与参数形态。
function ToolProbeButton({ tool, args }: { tool?: string; args?: Record<string, unknown> }): JSX.Element {
  const { message } = AntApp.useApp();
  const [busy, setBusy] = useState(false);
  const [output, setOutput] = useState<string | null>(null);
  const probe = (): void => {
    if (!tool) {
      message.warning('先选择工具');
      return;
    }
    setBusy(true);
    setOutput(null);
    void chainsApi
      .probeChainNode(tool, JSON.stringify(args ?? {}))
      .then((r) => setOutput(r.output ?? '（空输出）'))
      .catch((e) => message.error(errMsg(e, '试调失败')))
      .finally(() => setBusy(false));
  };
  return (
    <div>
      <Space size={6}>
        <Button size="small" loading={busy} onClick={probe}>
          试调一次
        </Button>
        <Typography.Text type="secondary" style={{ fontSize: 11 }}>
          只读直调；变异工具会被审计门拦截（不执行）
        </Typography.Text>
      </Space>
      {output !== null && (
        <pre className="mono obs-output" style={{ marginTop: 6, fontSize: 11, color: 'var(--text-secondary)', whiteSpace: 'pre-wrap', wordBreak: 'break-all' }}>
          {output}
        </pre>
      )}
    </div>
  );
}

type PanelComponent = (props: PanelProps) => JSX.Element;

function AgentPanel({ step, experts, onChange }: PanelProps): JSX.Element {
  // 三段式（spec 2026-09-30-chain-skill-pin §4.3）：选专家 → 钉技能（可选，下拉=该
  // 专家有效技能）→ 补充指令（钉技能时可选，技能即指令）。钉扎不强制挂摘在位——
  // 未挂仍可钉（执行照注入，服务端 ⚠ 提示对齐）。
  const expertOptions = experts
    .filter((e) => !e.slug.startsWith('workflow/') && e.slug !== 'ops-scheduler')
    .map((e) => ({ value: e.slug, label: `${e.name}（${e.slug}）` }));
  const ex = experts.find((e) => e.slug === step.agent);
  const skillOptions = (ex?.skills ?? []).map((sk) => ({
    value: sk.name,
    label: `${sk.name}${sk.version && sk.version !== '0.0.0' ? `@${sk.version}` : ''}`,
  }));
  const unattached = !!step.skill && !skillOptions.some((o) => o.value === step.skill);
  return (
    <>
      <Select
        showSearch
        optionFilterProp="label"
        placeholder="选择叶子专家（禁 workflow/ 前缀）"
        value={step.agent || undefined}
        options={expertOptions}
        onChange={(v) => onChange({ agent: v })}
      />
      <Select
        showSearch
        allowClear
        optionFilterProp="label"
        placeholder="钉扎技能（可选）：本步强制按该技能流程执行"
        value={step.skill || undefined}
        options={skillOptions}
        onChange={(v) =>
          onChange(v ? { skill: v } : { skill: undefined, skill_version: undefined })
        }
        notFoundContent={
          step.agent ? '该专家暂无挂载技能；仍可手输 slug 后在 YAML 面钉扎' : '请先选择专家'
        }
      />
      {step.skill && (
        <Input
          placeholder='版本区间（可选，如 ">=1.0.0 <2.0.0"）'
          value={step.skill_version ?? ''}
          onChange={(e) => onChange({ skill_version: e.target.value })}
        />
      )}
      {unattached && (
        <Typography.Text type="warning" style={{ fontSize: 11 }}>
          所钉技能未挂在该专家技能集（保存时服务端 ⚠ 提示；执行仍会注入，可在专家页挂摘对齐）
        </Typography.Text>
      )}
      <Input.TextArea
        rows={3}
        placeholder={
          step.skill
            ? '补充指令（可选；已钉技能时技能正文即指令）'
            : '委派指令模板，{{input}} 占位用户输入'
        }
        value={step.instruction ?? ''}
        onChange={(e) => onChange({ instruction: e.target.value })}
      />
    </>
  );
}

function ToolPanel({ step, mcps, onChange }: PanelProps): JSX.Element {
  const toolOptions = mcps.flatMap((s) =>
    s.tools.map((tool) => ({ value: tool, label: `${tool}（${s.name}）`, disabled: !s.enabled })),
  );
  return (
    <>
      <Select
        showSearch
        optionFilterProp="label"
        placeholder="选择只读 MCP 工具（真名）"
        value={step.tool || undefined}
        options={toolOptions}
        onChange={(v) => onChange({ tool: v })}
      />
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        参数模板（值支持 {'{{input}}'} / {'{{host}}'}）
      </Typography.Text>
      {argsEditor(step, onChange)}
      <ToolProbeButton tool={step.tool} args={step.args} />
    </>
  );
}

function ConditionPanel({ step, onChange }: PanelProps): JSX.Element {
  return (
    <>
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        判定对象=最近一份产出报告的节点；判定是确定性代码（engine 侧执行，非 LLM）
      </Typography.Text>
      {whenValueEditor(step, onChange)}
    </>
  );
}

function ApprovalPanel({ step, onChange }: PanelProps): JSX.Element {
  return (
    <Input.TextArea
      rows={3}
      placeholder="闸门问语（批准=继续跑链，不是命令执行）"
      value={step.prompt ?? ''}
      onChange={(e) => onChange({ prompt: e.target.value })}
    />
  );
}

function NotifyPanel({ step, onChange }: PanelProps): JSX.Element {
  return (
    <Input.TextArea
      rows={3}
      placeholder="通知文案模板"
      value={step.message ?? ''}
      onChange={(e) => onChange({ message: e.target.value })}
    />
  );
}

function ExecutePanel({ step, onChange }: PanelProps): JSX.Element {
  return (
    <>
      <Input
        placeholder="处置理由（审批卡/审计人读）"
        value={step.reason ?? ''}
        onChange={(e) => onChange({ reason: e.target.value })}
      />
      <Input.TextArea
        rows={3}
        placeholder={'预置命令（每行一条；执行期逐条过黑名单/审批闸门）'}
        value={(step.steps ?? []).join('\n')}
        onChange={(e) => onChange({ steps: e.target.value.split('\n') })}
      />
      <Input placeholder="回退说明（可选）" value={step.rollback ?? ''} onChange={(e) => onChange({ rollback: e.target.value })} />
    </>
  );
}

// 节点属性面板分发表：键域=ChainNodeType（键拼错编译期报错）。parallel 无属性面板
// （分支结构在画布编排）→ 查表 miss 走「未知类型」兜底，与历史 switch default 同行为。
const TYPE_PANELS: Partial<Record<ChainNodeType, PanelComponent>> = {
  agent: AgentPanel,
  tool: ToolPanel,
  condition: ConditionPanel,
  approval: ApprovalPanel,
  notify: NotifyPanel,
  execute: ExecutePanel,
};

function StepPropPanel(props: PanelProps): JSX.Element {
  const Panel = TYPE_PANELS[(props.step.type || 'agent') as ChainNodeType];
  return Panel ? <Panel {...props} /> : <Typography.Text type="secondary">未知类型</Typography.Text>;
}

// 图标表键域钉在 ChainNodeType（META 的键全集）：新节点类型漏配图标编译期报错
// （此前与 META 各自枚举，漏一处即画布/添加菜单静默无图标）。
const TYPE_ICONS: Record<ChainNodeType, JSX.Element> = {
  agent: <UserSwitchOutlined />,
  tool: <ThunderboltOutlined />,
  condition: <ForkOutlined />,
  approval: <QuestionCircleOutlined />,
  notify: <BellOutlined />,
  execute: <AimOutlined />,
  parallel: <ApartmentOutlined />,
};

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
  const { message } = AntApp.useApp();
  const [mode, setMode] = useState<'canvas' | 'yaml'>('canvas');
  const [slug, setSlug] = useState('');
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  // 团队作用域（批次一百一十六，链=资产）：creating 时可选挂本队（空=全局仅 admin）。
  const isAdmin = useAuthStore((s) => s.role) === 'admin';
  const [teamId, setTeamId] = useState<string | undefined>(undefined);
  const [teamOptions, setTeamOptions] = useState<{ label: string; value: string }[]>([]);
  const [spec, setSpec] = useState<ChainSpecVM>(() => templateChainSpec('', '', ''));
  const [yamlText, setYamlText] = useState('');
  const [selected, setSelected] = useState<string | null>(null);
  const { experts, bySlug: expertNames } = useExpertOptions();
  const [mcps, setMcps] = useState<McpServerView[]>([]);
  const [saving, setSaving] = useState(false);
  const [validating, setValidating] = useState(false);
  const [serverCheck, setServerCheck] = useState<ChainValidateResult | null>(null);
  const canvasRef = useRef<ChainCanvasHandle | null>(null);

  // 打开时装载初始内容；YAML 脏数据兜底：解析失败留在 YAML 面修复。
  // creating 时优先消费 initialSpec 草稿（专家页生成链 P3——slug/名称/步骤全预填，
  // 技能钉扎节点直接可校验保存）；无草稿回出厂模板。
  useEffect(() => {
    if (!open || !creating) return;
    if (isAdmin) {
      void listTeams()
        .then((r) => setTeamOptions((r.items ?? []).map((t) => ({ label: t.name ? `${t.name}（${t.slug}）` : t.slug, value: t.slug }))))
        .catch(() => setTeamOptions([]));
    } else {
      void myTeams()
        .then((r) => setTeamOptions((r.slugs ?? []).map((slug) => ({ label: slug, value: slug }))))
        .catch(() => setTeamOptions([]));
    }
  }, [open, creating, isAdmin]);

  useEffect(() => {
    if (!open) return;
    setSelected(null);
    setMode('canvas');
    if (creating) {
      if (initialSpec) {
        setSlug(initialSpec.slug || 'workflow/custom/');
        setName(initialSpec.name ?? '');
        setDescription(initialSpec.description ?? '');
        setSpec(initialSpec);
        setYamlText('');
      } else {
        setSlug('workflow/custom/');
        setName('');
        setDescription('');
        const s = templateChainSpec('', '我的诊断链', '示例：内存分析 → 低置信转人工闸门');
        setSpec(s);
        setYamlText('');
      }
    } else if (chain) {
      setSlug(chain.slug);
      setName(chain.name);
      setDescription(chain.description);
      setYamlText(chain.spec_yaml);
      try {
        setSpec(parseChainSpec(chain.spec_yaml));
      } catch {
        setSpec(templateChainSpec(chain.slug, chain.name, chain.description));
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

  const problems = useMemo(() => validateChainSteps(spec.steps), [spec.steps]);
  const nodeCount = useMemo(() => flattenCount(spec.steps), [spec.steps]);
  const selectedStep = selected ? getStep(spec.steps, selected) : null;

  // Delete 删除选中节点 / Esc 取消选中（输入框聚焦时让位给文本编辑）
  useEffect(() => {
    if (!open || mode !== 'canvas') return;
    const onKey = (e: KeyboardEvent): void => {
      const el = e.target as HTMLElement | null;
      if (el && (el.tagName === 'INPUT' || el.tagName === 'TEXTAREA' || el.isContentEditable)) return;
      if ((e.key === 'Delete' || e.key === 'Backspace') && keyRef.current.selected) {
        e.preventDefault();
        keyRef.current.remove();
      } else if (e.key === 'Escape') {
        setSelected(null);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [open, mode]);

  // ── 结构编辑（clone → mutate → set）──
  const mutate = (fn: (steps: ChainStepVM[]) => string | null): void => {
    setSpec((prev) => {
      const steps = cloneSteps(prev.steps);
      const np = fn(steps);
      if (np !== null) setSelected(np);
      return { ...prev, steps };
    });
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
    setSpec((prev) => {
      const steps = cloneSteps(prev.steps);
      const node = getStep(steps, selected);
      if (node?.branches?.[bi]) node.branches[bi] = { ...node.branches[bi], name: branchName.trim() || undefined };
      return { ...prev, steps };
    });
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
    setSpec((prev) => {
      const steps = cloneSteps(prev.steps);
      const node = getStep(steps, selected);
      if (node) Object.assign(node, patch);
      return { ...prev, steps };
    });
  };

  const removeSelected = (): void => {
    if (!selected) return;
    mutate((steps) => {
      removeStep(steps, selected);
      return null;
    });
    setSelected(null);
  };

  // 键盘操作用 ref 镜像（监听只绑一次，回调永远拿到最新选中态）
  const keyRef = useRef<{ selected: string | null; remove: () => void }>({ selected: null, remove: () => {} });
  keyRef.current = { selected, remove: removeSelected };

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
      setSpec(s);
      if (s.slug) setSlug(s.slug);
      if (s.name) setName(s.name);
      if (s.description) setDescription(s.description);
      setSelected(null);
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
        await chainsApi.createChain({ slug: slug.trim(), name: name.trim(), description: description.trim(), spec_yaml, team_id: teamId });
        message.success('链模板已创建（默认停用，启用后可触发）');
      } else if (chain) {
        await chainsApi.updateChain(chain.id, { name: name.trim(), description: description.trim(), spec_yaml });
        message.success('链模板已更新');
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
    <Drawer
      title={creating ? '新建链模板（画布）' : `编辑链模板：${chain?.slug ?? ''}`}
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
                <span style={{ flex: 1 }} />
                <Tag color={nodeCount > CHAIN_NODE_MAX ? 'red' : 'default'}>
                  扁平节点 {nodeCount}/{CHAIN_NODE_MAX}
                </Tag>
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
                onSelect={setSelected}
                fitKey={open ? (creating ? 'new' : chain?.id ?? '') : 'closed'}
              />
            </div>

            <div className="dag-panel">
              {selectedStep ? (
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
                      const path = issuePathOf(p);
                      return (
                        <li
                          key={i}
                          style={path ? { cursor: 'pointer' } : undefined}
                          onClick={() => path && setSelected(path)}
                          title={path ? '点击定位该节点' : undefined}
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
                            const path = issuePathOf(iss);
                            return (
                              <li
                                key={k}
                                style={{ fontSize: 12, ...(path ? { cursor: 'pointer' } : {}) }}
                                onClick={() => path && setSelected(path)}
                                title={path ? '点击定位该节点' : undefined}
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
  );
}
