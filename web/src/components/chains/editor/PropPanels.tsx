// 链画布节点属性面板分面：按节点类型的纯 props→JSX 展示件（agent/tool/condition/
// approval/notify/execute）+ 面板注册表 TYPE_PANELS + 节点图标表 TYPE_ICONS。
// 编辑器状态（useState 群）与保存/校验编排在 ChainDagEditor 主文件（批611 起部分
// 无 JSX 的 handler 簇/hooks 拆至 editor/graphEdit.ts、treeEdit.ts 等分件）。
//
// 两套面板共存：StepPropPanel = v2 树模型（存量路径，一字不改）；
// GraphNodePropPanel = v3 图模型（新增：稳定 id / 错误策略 / 重试超时 / case 分支 /
// 变量选择器——变量只能引上游节点的产出，见 spec §5.3）。
import { App as AntApp, AutoComplete, Button, Input, InputNumber, Popconfirm, Select, Space, Switch, Typography } from 'antd';
import {
  AimOutlined,
  ApartmentOutlined,
  BellOutlined,
  DeleteOutlined,
  ForkOutlined,
  PlusOutlined,
  QuestionCircleOutlined,
  ThunderboltOutlined,
  UserSwitchOutlined,
} from '@ant-design/icons';
import { useEffect, useMemo, useRef, useState } from 'react';
import * as chainsApi from '../../../api/chains';
import { errMsg } from '../../../api/client';
import type { ExpertView, McpServerView } from '../../../types/api';
import {
  DEFAULT_VALUE_KINDS,
  DEFAULT_VALUE_KIND_LABELS,
  GRAPH_CASE_DEFAULT,
  GRAPH_NODE_ID_RE,
  GRAPH_ON_ERRORS,
  chainTypeMeta,
  convertDefaultValue,
  defaultValueFromText,
  defaultValueKind,
  defaultValueToText,
  graphEffectiveOnError,
  graphNodeType,
  insertVarToken,
  upstreamNodeIds,
  whenValueFromText,
  whenValueToText,
} from '../../../utils/chainGraph';
import type {
  ChainNodeType,
  ChainStepVM,
  DefaultValueKind,
  GraphCaseVM,
  GraphEdgeVM,
  GraphNodeVM,
  GraphWhenVM,
} from '../../../utils/chainGraph';
import { useVarKeys } from '../../../utils/chainGraph/varKeysContext';
import { whenFieldOptions } from './whenOptions';
import { tryParse } from './helpers';
import { GRAPH_TYPE_OPTIONS } from './constants';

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

export function StepPropPanel(props: PanelProps): JSX.Element {
  const Panel = TYPE_PANELS[(props.step.type || 'agent') as ChainNodeType];
  return Panel ? <Panel {...props} /> : <Typography.Text type="secondary">未知类型</Typography.Text>;
}

// 图标表键域钉在 ChainNodeType（META 的键全集）：新节点类型漏配图标编译期报错
// （此前与 META 各自枚举，漏一处即画布/添加菜单静默无图标）。
export const TYPE_ICONS: Record<ChainNodeType, JSX.Element> = {
  agent: <UserSwitchOutlined />,
  tool: <ThunderboltOutlined />,
  condition: <ForkOutlined />,
  approval: <QuestionCircleOutlined />,
  notify: <BellOutlined />,
  execute: <AimOutlined />,
  parallel: <ApartmentOutlined />,
};

// ═══════════════ v3 图模型属性面板 ═══════════════

// ⭐ 变量键表**不再手抄**（批次四百二十一）：此前本地一份 GRAPH_VAR_KEYS/GRAPH_SYS_VARS
// 与后端实际写入面**双向漂移** ⇒ 用户插进去的变量运行期可能恒为空（静默空串），
// 而该给的键反而选不到。现在由**后端导出**（单一事实源 agents.GraphVarKeys，
// 端点 GET /api/v1/chains/var-keys），前端经 VarKeysProvider 消费 ⇒ 三处一份。

const ON_ERROR_LABELS: Record<string, string> = {
  terminate: 'terminate（终止整条链）',
  'continue-on-error': 'continue-on-error（降级继续）',
  'default-value': 'default-value（用默认值继续）',
  'fail-branch': 'fail-branch（走 fail 分支）',
};

const WHEN_OPS = [
  { value: 'eq', label: 'eq 等于' },
  { value: 'ne', label: 'ne 不等于' },
  { value: 'in', label: 'in 属于' },
  { value: 'contains', label: 'contains 包含' },
];

// 判定 op 候选：field 含 "." ⇒ 通用词表；不含 ⇒ v2 短名 sugar 的受限词表
// （与 Go ValidateGraphWhen 同款分界——不让受限词表被悄悄放宽）。
function whenOpOptions(field: string): { value: string; label: string }[] {
  if (field.includes('.')) return WHEN_OPS;
  switch (field) {
    case 'confidence':
      return WHEN_OPS.filter((o) => o.value !== 'contains');
    case 'has_exec_advice':
      return WHEN_OPS.filter((o) => o.value === 'eq');
    case 'keyword':
      return WHEN_OPS.filter((o) => o.value === 'contains');
    default:
      return WHEN_OPS;
  }
}

// 取输入框 DOM 节点（antd 的 ref 形状逐版本不同，逐个兜底）。
//
// antd v5 的形状：Input ref 暴露 `.input`（DOM 节点），TextArea ref 暴露
// `.resizableTextArea.textArea`；老形状是 `.inputElement` / `.resizableTextArea.textArea`。
// **漏了 `.input` 就没有光标位置**——变量选择器会退化成「追加到末尾」（此前的老毛病）。
// 导出供单测钉住（形状判错 ⇒ 变量只能追加到末尾，用户看不出差别）。
export function domNodeOf(ref: { current: any }): HTMLInputElement | HTMLTextAreaElement | null {
  const r = ref.current as
    | (HTMLInputElement & {
        inputElement?: HTMLInputElement;
        resizableTextArea?: { textArea?: HTMLTextAreaElement };
      })
    | {
        input?: HTMLInputElement | null;
        inputElement?: unknown;
        resizableTextArea?: { textArea?: HTMLTextAreaElement };
      }
    | null;
  if (!r) return null;
  if (typeof HTMLInputElement !== 'undefined' && r instanceof HTMLInputElement) return r;
  if (typeof HTMLTextAreaElement !== 'undefined' && r instanceof HTMLTextAreaElement) return r;
  const cand = (r as { input?: HTMLInputElement | null }).input ?? r.resizableTextArea?.textArea ?? null;
  if (typeof HTMLInputElement !== 'undefined' && cand instanceof HTMLInputElement) return cand;
  if (typeof HTMLTextAreaElement !== 'undefined' && cand instanceof HTMLTextAreaElement) return cand;
  return null;
}

// 变量选择器：从「上游节点产出 + 系统变量」里选，插入 {{...}} 到目标字段。
function VarPicker({
  value,
  onChange,
  upstream,
  inputRef,
}: {
  value: string;
  onChange: (next: string) => void;
  upstream: GraphNodeVM[];
  inputRef: { current: any };
}): JSX.Element {
  // 键表来自后端导出（Context）；无 Provider / 加载中 ⇒ 空表（选择器不列任何键）。
  const varKeys = useVarKeys();
  const groups = useMemo(() => {
    const nodeGroups = upstream.map((n) => ({
      label: `${n.id}（${chainTypeMeta(graphNodeType(n))?.label ?? graphNodeType(n)}）`,
      // ⭐ 该节点类型的键**以权威表为准**；表里没有 ⇒ **不给键**（不猜）。
      // 此前对未知类型兜底给 ['output'] ⇒ 对 approval/notify/execute（不写任何变量）
      // 也会给 output ⇒ 用户插进去恒为空。
      options: (varKeys.nodeKeys[graphNodeType(n)] ?? []).map((k) => ({
        value: `{{${n.id}.${k}}}`,
        label: `{{${n.id}.${k}}}`,
      })),
    }));
    return [
      ...nodeGroups,
      {
        label: '系统变量',
        options: varKeys.sysVars.map((v) => ({ value: `{{${v}}}`, label: `{{${v}}}` })),
      },
    ];
  }, [upstream, varKeys]);

  const insert = (token: string): void => {
    const el = domNodeOf(inputRef);
    const start = el?.selectionStart ?? value.length;
    const end = el?.selectionEnd ?? start;
    // 插到光标处（拿不到光标才退化成追加到末尾）——纯函数在 chainGraph/edit.ts。
    const next = insertVarToken(value, token, { start, end });
    onChange(next.text);
    requestAnimationFrame(() => {
      const node = domNodeOf(inputRef);
      node?.setSelectionRange(next.caret, next.caret);
      node?.focus();
    });
  };

  return (
    <Select
      size="small"
      style={{ width: '100%' }}
      value={null}
      placeholder="插入变量（上游节点产出 / 系统变量）"
      options={groups}
      onChange={(v) => insert(String(v))}
      popupMatchSelectWidth={false}
    />
  );
}

// 图模型节点属性面板的对外 props（编辑器传这些）。
export interface GraphNodePanelProps {
  node: GraphNodeVM;
  nodes: GraphNodeVM[];
  edges: GraphEdgeVM[];
  experts: ExpertView[];
  mcps: McpServerView[];
  onChange: (patch: Partial<GraphNodeVM>) => void;
  onRename: (newId: string) => void;
  // ⭐ 改/删 case id 走这两个回调（批次四百三十六）：case id 即**出边端口名** ⇒
  // 改名/删除必须**联动边**（否则悬空端口 ⇒ 服务端校验拒 ⇒ 用户「改不动」）。
  onRenameCase?: (oldCaseId: string, newCaseId: string) => void;
  onRemoveCase?: (caseId: string) => void;
}

// 内部分面 props：多带一个 upstream（变量选择器的候选来源，面板内部算好传下去）。
interface GraphPanelProps extends GraphNodePanelProps {
  upstream: GraphNodeVM[]; // 上游节点（变量只能引上游产出）
}

function GraphAgentPanel({ node, experts, upstream, onChange }: GraphPanelProps): JSX.Element {
  const expertOptions = experts
    .filter((e) => !e.slug.startsWith('workflow/') && e.slug !== 'ops-scheduler')
    .map((e) => ({ value: e.slug, label: `${e.name}（${e.slug}）` }));
  const ex = experts.find((e) => e.slug === node.agent);
  const skillOptions = (ex?.skills ?? []).map((sk) => ({
    value: sk.name,
    label: `${sk.name}${sk.version && sk.version !== '0.0.0' ? `@${sk.version}` : ''}`,
  }));
  const instrRef = useRef<any>(null);
  return (
    <>
      <Select
        showSearch
        optionFilterProp="label"
        placeholder="选择叶子专家（禁 workflow/ 前缀）"
        value={node.agent || undefined}
        options={expertOptions}
        onChange={(v) => onChange({ agent: v })}
      />
      <Select
        showSearch
        allowClear
        optionFilterProp="label"
        placeholder="钉扎技能（可选）"
        value={node.skill || undefined}
        options={skillOptions}
        onChange={(v) => onChange(v ? { skill: v } : { skill: undefined, skill_version: undefined })}
      />
      {node.skill && (
        <Input
          placeholder='版本区间（可选，如 ">=1.0.0 <2.0.0"）'
          value={node.skill_version ?? ''}
          onChange={(e) => onChange({ skill_version: e.target.value })}
        />
      )}
      <VarPicker value={node.instruction ?? ''} onChange={(v) => onChange({ instruction: v })} upstream={upstream} inputRef={instrRef} />
      <Input.TextArea
        ref={instrRef}
        rows={3}
        placeholder={node.skill ? '补充指令（可选；已钉技能时技能正文即指令）' : '委派指令模板，{{sys.input}} 占位用户输入'}
        value={node.instruction ?? ''}
        onChange={(e) => onChange({ instruction: e.target.value })}
      />
    </>
  );
}

function GraphToolPanel({ node, mcps, upstream, onChange }: GraphPanelProps): JSX.Element {
  const toolOptions = mcps.flatMap((s) =>
    s.tools.map((tool) => ({ value: tool, label: `${tool}（${s.name}）`, disabled: !s.enabled })),
  );
  const args = node.args ?? {};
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
      <Select
        showSearch
        optionFilterProp="label"
        placeholder="选择只读 MCP 工具（真名）"
        value={node.tool || undefined}
        options={toolOptions}
        onChange={(v) => onChange({ tool: v })}
      />
      {entries.map(([k, v]) => (
        <ArgRow key={k} argKey={k} value={v} upstream={upstream} onChange={(nk, nv) => setArg(k, nk, nv)} />
      ))}
      <Button size="small" block icon={<PlusOutlined />} onClick={() => onChange({ args: { ...args, [`arg${entries.length + 1}`]: '' } })}>
        添加参数
      </Button>
      <ToolProbeButton tool={node.tool} args={node.args} />
    </>
  );
}

// 单个参数行（值支持模板变量 + 变量选择器）。
function ArgRow({
  argKey,
  value,
  upstream,
  onChange,
}: {
  argKey: string;
  value: unknown;
  upstream: GraphNodeVM[];
  onChange: (newKey: string, newValue: string) => void;
}): JSX.Element {
  const valRef = useRef<any>(null);
  const text = typeof value === 'string' ? value : value === undefined ? '' : JSON.stringify(value);
  return (
    <>
      <Space.Compact block>
        <Input style={{ width: '38%' }} defaultValue={argKey} placeholder="参数名" onBlur={(e) => onChange(e.target.value.trim(), text)} />
        <Input ref={valRef} defaultValue={text} placeholder="值（支持 {{sys.input}} 等变量）" onBlur={(e) => onChange(argKey, e.target.value)} />
      </Space.Compact>
      <VarPicker value={text} onChange={(v) => onChange(argKey, v)} upstream={upstream} inputRef={valRef} />
    </>
  );
}

function GraphConditionPanel({ node, upstream, onChange, onRenameCase, onRemoveCase }: GraphPanelProps): JSX.Element {
  const cases = node.cases ?? [];
  // 每个 case 的 value 输入框 ref（变量选择器要拿光标位置 ⇒ 必须真 ref，不是空壳）。
  const valRefs = useRef<{ current: any }[]>([]);
  // case id 的**草稿**（按 case id 存，不用索引——删分支会让索引漂移）。
  //
  // ⭐ 为什么是「草稿 + 提交」而不是「每次击键就改」（批次四百三十六）：
  // case id 改名要**联动边的端口** ⇒ 边到边同步 ⇒ 逐字符击键会把中间态
  // （如清空、只打了一半）也同步到边上 ⇒ 边被改坏。节点 id 改名已是同款形态
  // （GraphIdField：draft + onBlur/onPressEnter 提交）⇒ 这里保持一致。
  const [caseDrafts, setCaseDrafts] = useState<Record<string, string>>({});
  const setCase = (idx: number, patch: Partial<GraphCaseVM>): void => {
    onChange({ cases: cases.map((c, i) => (i === idx ? { ...c, ...patch } : c)) });
  };
  const setWhen = (idx: number, patch: Partial<GraphWhenVM>): void => {
    const cur = cases[idx]?.when ?? { field: '', op: 'eq', value: '' };
    setCase(idx, { when: { ...cur, ...patch } });
  };
  // value 的文本形态：in/contains 是列表（逗号分隔一行编辑），其余是标量。
  const setValueText = (idx: number, text: string): void => {
    const cur = cases[idx]?.when ?? { field: '', op: 'eq', value: '' };
    setWhen(idx, { value: whenValueFromText(cur.op, text) });
  };
  // 判定域候选（批617）：上游节点 × 权威键表 + 系统变量——与后端 ValidateGraphWhen
  // 的合法面同源（head 必须是上游节点；sys 放行），typo 在输入时就收敛。
  const varKeys = useVarKeys();
  const fieldOptions = useMemo(() => whenFieldOptions(upstream, varKeys), [upstream, varKeys]);
  return (
    <>
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        分支判定：case id 即出边端口名；必有 default 兜底分支（校验会拦）。判定对象可以是任意上游节点产出。
      </Typography.Text>
      {cases.map((c, i) => {
        const field = c.when?.field ?? '';
        const op = c.when?.op ?? 'eq';
        const valText = whenValueToText(c.when?.value);
        const holder = valRefs.current[i] ?? (valRefs.current[i] = { current: null });
        return (
          <div key={i} style={{ border: '1px solid var(--border)', borderRadius: 6, padding: 6, marginTop: 6 }}>
            <Space.Compact block>
              <Input
                value={caseDrafts[c.id] ?? c.id}
                placeholder="case id（= 出边端口名）"
                onChange={(e) => setCaseDrafts({ ...caseDrafts, [c.id]: e.target.value })}
                onBlur={() => {
                  const v = (caseDrafts[c.id] ?? c.id).trim();
                  if (v === c.id) return;
                  // ⭐ 改名**联动边的端口**（case id 即端口名）——不改则服务端校验拒
                  // （出边端口未命中任何 case ⇒ 用户改个名字就存不进去）。
                  if (onRenameCase) onRenameCase(c.id, v);
                  else onChange({ cases: cases.map((x, k) => (k === i ? { ...x, id: v } : x)) });
                  // ⭐ **删掉**这条草稿（不是置空串）：取值是 `caseDrafts[c.id] ?? c.id`
                  // ⇒ 置空串会被取到（空串不是 null）⇒ 改名后输入框显示空。
                  setCaseDrafts((prev) => {
                    const next = { ...prev };
                    delete next[c.id];
                    return next;
                  });
                }}
                onPressEnter={(e) => (e.target as HTMLInputElement).blur()}
                disabled={c.id === GRAPH_CASE_DEFAULT}
              />
              <Popconfirm
                title="删除该 case？（连带摘掉指向它的出边）"
                onConfirm={() => {
                  // ⭐ 删 case 必须**摘掉指向它的边**——留着就是悬空端口 ⇒ 保存被拒。
                  if (onRemoveCase) onRemoveCase(c.id);
                  else onChange({ cases: cases.filter((_, k) => k !== i) });
                }}
              >
                <Button danger icon={<DeleteOutlined />} />
              </Popconfirm>
            </Space.Compact>
            {c.id !== GRAPH_CASE_DEFAULT && (
              <>
                <AutoComplete
                  style={{ marginTop: 4 }}
                  value={field}
                  placeholder="判定域（如 n1.output.confidence）"
                  options={fieldOptions}
                  filterOption={(input, opt) =>
                    String(opt?.value ?? '').toLowerCase().includes(input.toLowerCase())
                  }
                  onChange={(v) => setWhen(i, { field: v })}
                  allowClear
                />
                <Space.Compact block style={{ marginTop: 4 }}>
                  <Select
                    style={{ width: 120 }}
                    value={op}
                    options={whenOpOptions(field)}
                    onChange={(v) => setWhen(i, { op: v })}
                  />
                  <Input
                    ref={(el) => {
                      holder.current = el;
                    }}
                    value={valText}
                    placeholder="值（in/contains 用逗号分隔）"
                    onChange={(e) => setValueText(i, e.target.value)}
                  />
                </Space.Compact>
                {/* 变量选择器接到 when.value：可选上游节点产出，插到光标处 */}
                <VarPicker value={valText} onChange={(v) => setValueText(i, v)} upstream={upstream} inputRef={holder} />
              </>
            )}
          </div>
        );
      })}
      <Button
        size="small"
        block
        style={{ marginTop: 6 }}
        icon={<PlusOutlined />}
        onClick={() => onChange({ cases: [...cases, { id: `case${cases.length + 1}`, when: { field: '', op: 'eq', value: '' } }] })}
      >
        添加 case
      </Button>
    </>
  );
}

function GraphApprovalPanel({ node, upstream, onChange }: GraphPanelProps): JSX.Element {
  const ref = useRef<any>(null);
  return (
    <>
      <VarPicker value={node.prompt ?? ''} onChange={(v) => onChange({ prompt: v })} upstream={upstream} inputRef={ref} />
      <Input.TextArea
        ref={ref}
        rows={3}
        placeholder="闸门问语（批准=继续跑链，不是命令执行）"
        value={node.prompt ?? ''}
        onChange={(e) => onChange({ prompt: e.target.value })}
      />
    </>
  );
}

function GraphNotifyPanel({ node, upstream, onChange }: GraphPanelProps): JSX.Element {
  const ref = useRef<any>(null);
  return (
    <>
      <VarPicker value={node.message ?? ''} onChange={(v) => onChange({ message: v })} upstream={upstream} inputRef={ref} />
      <Input.TextArea
        ref={ref}
        rows={3}
        placeholder="通知文案模板"
        value={node.message ?? ''}
        onChange={(e) => onChange({ message: e.target.value })}
      />
    </>
  );
}

function GraphExecutePanel({ node, upstream, onChange }: GraphPanelProps): JSX.Element {
  const ref = useRef<any>(null);
  return (
    <>
      <Input
        placeholder="处置理由（审批卡/审计人读）"
        value={node.reason ?? ''}
        onChange={(e) => onChange({ reason: e.target.value })}
      />
      <VarPicker value={node.reason ?? ''} onChange={(v) => onChange({ reason: v })} upstream={upstream} inputRef={ref} />
      <Input.TextArea
        rows={3}
        placeholder="预置命令（每行一条；执行期逐条过黑名单/审批闸门）"
        value={(node.steps ?? []).join('\n')}
        onChange={(e) => onChange({ steps: e.target.value.split('\n') })}
      />
      <Input placeholder="回退说明（可选）" value={node.rollback ?? ''} onChange={(e) => onChange({ rollback: e.target.value })} />
    </>
  );
}

// 节点 id 字段（改名走 onRename——边上的 from/to 要同步改）。
function GraphIdField({ node, onRename }: { node: GraphNodeVM; onRename: (id: string) => void }): JSX.Element {
  const [draft, setDraft] = useState(node.id);
  useEffect(() => setDraft(node.id), [node.id]);
  const commit = (): void => {
    const v = draft.trim();
    if (!v) {
      setDraft(node.id);
      return;
    }
    if (v !== node.id) onRename(v);
  };
  return (
    <Input
      addonBefore="id"
      value={draft}
      status={GRAPH_NODE_ID_RE.test(draft.trim()) ? undefined : 'error'}
      onChange={(e) => setDraft(e.target.value)}
      onBlur={commit}
      onPressEnter={commit}
    />
  );
}

// default_value 字段（Go 侧 DefaultValue 是 any：字符串/数字/布尔都合法）。
// 面板给类型选择 + 对应输入框，回写时按类型序列化（YAML 里是标量，不是字符串）。
function DefaultValueField({
  nodeId,
  value,
  onChange,
}: {
  nodeId: string;
  value: unknown;
  onChange: (v: unknown) => void;
}): JSX.Element {
  // 类型选择是**面板态**（不从值反推——用户刚切到「数字」还没输入时值仍是字符串，
  // 反推会把选择弹回去）。换节点时按值重置（依赖写全，但只在换节点那一刻生效）。
  const [kind, setKind] = useState<DefaultValueKind>(() => defaultValueKind(value));
  const prevNodeRef = useRef(nodeId);
  useEffect(() => {
    if (prevNodeRef.current === nodeId) return;
    prevNodeRef.current = nodeId;
    setKind(defaultValueKind(value));
  }, [nodeId, value]);
  const pickKind = (k: DefaultValueKind): void => {
    setKind(k);
    onChange(convertDefaultValue(value, k));
  };
  return (
    <Space.Compact block>
      <Select
        style={{ width: 110 }}
        value={kind}
        options={DEFAULT_VALUE_KINDS.map((k) => ({ value: k, label: DEFAULT_VALUE_KIND_LABELS[k] }))}
        onChange={(v) => pickKind(v as DefaultValueKind)}
      />
      {kind === 'number' && (
        <InputNumber
          style={{ width: '60%' }}
          placeholder="失败时写进变量池的数字"
          value={typeof value === 'number' ? value : undefined}
          onChange={(v) => onChange(v === null ? undefined : v)}
        />
      )}
      {kind === 'boolean' && (
        <Select
          style={{ width: '60%' }}
          allowClear
          placeholder="true / false"
          value={typeof value === 'boolean' ? value : undefined}
          options={[
            { value: true, label: 'true' },
            { value: false, label: 'false' },
          ]}
          onChange={(v) => onChange(v === undefined ? undefined : v)}
        />
      )}
      {kind === 'string' && (
        <Input
          style={{ width: '60%' }}
          placeholder="失败时写进变量池的值"
          value={defaultValueToText(value)}
          onChange={(e) => onChange(defaultValueFromText('string', e.target.value))}
        />
      )}
    </Space.Compact>
  );
}

// 图模型节点属性面板（v3）：通用字段 + 类型专属字段 + 错误策略/重试/超时。
export function GraphNodePropPanel(props: GraphNodePanelProps): JSX.Element {
  const { node, nodes, edges, onChange, onRename } = props;
  // 上游集合走 chainGraph 单源（传递闭包；只看直接前驱会把「隔一层的上游」漏掉）。
  const upstream = useMemo(() => {
    const anc = new Set(upstreamNodeIds(nodes, edges, node.id));
    return nodes.filter((n) => anc.has(n.id));
  }, [nodes, edges, node.id]);
  const t = graphNodeType(node);
  const eff = graphEffectiveOnError(node);

  const changeType = (type: string): void => {
    // 换型保留新类型同样暴露的已填字段；skill 仅 agent 支持（带走即报「skill 仅 agent 节点支持」）。
    const patch: Partial<GraphNodeVM> = { type };
    if (type !== 'agent') patch.skill = undefined;
    onChange(patch);
  };

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
      <GraphIdField node={node} onRename={onRename} />
      <Input
        addonBefore="标题"
        placeholder="人读名（画布/事件标题）"
        value={node.title ?? ''}
        onChange={(e) => onChange({ title: e.target.value })}
      />
      <Select
        style={{ width: '100%' }}
        value={t}
        options={GRAPH_TYPE_OPTIONS}
        onChange={changeType}
      />

      {t === 'agent' && <GraphAgentPanel {...props} upstream={upstream} />}
      {t === 'tool' && <GraphToolPanel {...props} upstream={upstream} />}
      {t === 'condition' && <GraphConditionPanel {...props} upstream={upstream} />}
      {t === 'approval' && <GraphApprovalPanel {...props} upstream={upstream} />}
      {t === 'notify' && <GraphNotifyPanel {...props} upstream={upstream} />}
      {t === 'execute' && <GraphExecutePanel {...props} upstream={upstream} />}

      <Typography.Text strong style={{ fontSize: 12, marginTop: 4 }}>
        错误策略与重试
      </Typography.Text>
      <Select
        style={{ width: '100%' }}
        allowClear
        placeholder={`缺省（${eff}）`}
        value={node.on_error ?? undefined}
        options={GRAPH_ON_ERRORS.map((o) => ({ value: o, label: ON_ERROR_LABELS[o] ?? o }))}
        onChange={(v) => onChange({ on_error: v })}
      />
      {eff === 'default-value' && (
        <>
          <Typography.Text type="secondary" style={{ fontSize: 11 }}>
            default_value（失败时写进变量池；后端接受任意 YAML 标量）
          </Typography.Text>
          <DefaultValueField nodeId={node.id} value={node.default_value} onChange={(v) => onChange({ default_value: v })} />
        </>
      )}
      <Space.Compact block>
        <InputNumber
          style={{ width: '55%' }}
          addonBefore="重试次数"
          min={1}
          max={5}
          value={node.retry?.max_attempts ?? 1}
          onChange={(v) => onChange({ retry: { max_attempts: Number(v ?? 1), backoff_ms: node.retry?.backoff_ms ?? 0 } })}
        />
        <InputNumber
          style={{ width: '45%' }}
          addonBefore="退避ms"
          min={0}
          value={node.retry?.backoff_ms ?? 0}
          onChange={(v) => onChange({ retry: { max_attempts: node.retry?.max_attempts ?? 1, backoff_ms: Number(v ?? 0) } })}
        />
      </Space.Compact>
      <InputNumber
        style={{ width: '100%' }}
        addonBefore="超时秒"
        min={0}
        value={node.timeout_sec ?? 0}
        onChange={(v) => onChange({ timeout_sec: Number(v ?? 0) })}
      />
      <Typography.Text type="secondary" style={{ fontSize: 11 }}>
        缺省策略：agent/tool/notify=continue-on-error，condition/approval/execute=terminate（与后端同口径）。
      </Typography.Text>
    </div>
  );
}
