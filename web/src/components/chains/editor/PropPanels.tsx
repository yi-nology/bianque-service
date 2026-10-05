// 链画布节点属性面板分面：按节点类型的纯 props→JSX 展示件（agent/tool/condition/
// approval/notify/execute）+ 面板注册表 TYPE_PANELS + 节点图标表 TYPE_ICONS。
// 编辑器状态（useState 群）与保存/校验编排仍在 ChainDagEditor 主文件。
import { App as AntApp, Button, Input, Select, Space, Switch, Typography } from 'antd';
import {
  AimOutlined,
  ApartmentOutlined,
  BellOutlined,
  ForkOutlined,
  PlusOutlined,
  QuestionCircleOutlined,
  ThunderboltOutlined,
  UserSwitchOutlined,
} from '@ant-design/icons';
import { useState } from 'react';
import * as chainsApi from '../../../api/chains';
import { errMsg } from '../../../api/client';
import type { ExpertView, McpServerView } from '../../../types/api';
import type { ChainNodeType, ChainStepVM } from '../../../utils/chainGraph';
import { tryParse } from './helpers';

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
