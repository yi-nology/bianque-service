// 工具专用卡面（批次六百四十）：use_skill 技能行 / run_program 程序卡与结果摘要 / cron
// 结果卡逐字迁移自 ObservationFeed（程序化提取防手抄转写错误）；新增 sshx 族执行调用卡。
// 注册表（registry.tsx）按工具名分派到这些卡；迁移卡行为面不变。
import { Button, Tag, Tooltip, Typography } from 'antd';
import {
  ClockCircleOutlined,
  CodeOutlined,
  ReadOutlined,
  ToolOutlined,
} from '@ant-design/icons';
import { fmtDateTime } from '../../../utils/datetime';
import { switchWorkflowEdit } from '../../workflows/workflowTab';
import type { ObservationVM } from '../../../types/domain';
import { OutputPre, PRE_STYLE } from './parts';

export type ToolCallObs = Extract<ObservationVM, { type: 'tool-call' }>;
export type ToolResultObs = Extract<ObservationVM, { type: 'tool-result' }>;
// ProgramRow 程序卡（批三百零八，PTC P3 程序卡面）：run_program 的程序体折叠代码块
// ——通用 args 原文展示对多行 JS 是噪音；青色系与工具蓝/技能紫三分。展开收起走
// OutputPre 既有折叠（PRE_TEXT_STYLE 同款）。
export function ProgramRow({ obs }: { obs: Extract<ObservationVM, { type: 'tool-call' }> }) {
  return (
    <div>
      <Typography.Text className="mono" style={{ fontSize: 12 }}>
        <CodeOutlined style={{ color: '#08979c', marginRight: 4 }} />
        run_program 程序
        {obs.agent && <span style={{ color: 'var(--text-secondary)' }}> · {obs.agent}</span>}
      </Typography.Text>
      <OutputPre text={obs.program || ''} />
    </div>
  );
}
// ProgramResultSummary run_program 结果摘要徽标（批三百零八）：{ok,calls,bytes} /
// {error_kind} 拍成一行状态——程序卡面的另一半（程序体在调用行，账目在结果行）。
export function ProgramResultSummary({ output }: { output: string }) {  let ok = false;
  let calls = 0;
  let bytes = 0;
  let kind = '';
  try {
    const parsed = JSON.parse(output) as { ok?: unknown; calls?: unknown; bytes?: unknown; error_kind?: unknown };
    ok = parsed.ok === true;
    calls = typeof parsed.calls === 'number' ? parsed.calls : 0;
    bytes = typeof parsed.bytes === 'number' ? parsed.bytes : 0;
    kind = typeof parsed.error_kind === 'string' ? parsed.error_kind : '';
  } catch {
    return null;
  }
  return (
    <Tooltip title={`绑定调用 ${calls} 次 · 原始输出累计 ${bytes.toLocaleString()} 字节${kind ? ` · 失败形态 ${kind}` : ''}`}>
      <Tag color={ok ? 'green' : 'red'} style={{ fontSize: 10, lineHeight: '14px', marginInlineStart: 6, padding: '0 4px' }}>
        {ok ? `归并 ${calls} 次调用` : `中断${kind ? ` · ${kind}` : ''}`}
      </Tag>
    </Tooltip>
  );
}
// skillNameOf use_skill 调用参数 → 技能名（{"name":"x"} 形态；解析失败回退原文截断）。
export function skillNameOf(args?: string): string {
  if (!args) return '';
  try {
    const parsed = JSON.parse(args) as { name?: unknown; skill?: unknown };
    const name = parsed.name ?? parsed.skill;
    return typeof name === 'string' ? name : '';
  } catch {
    return '';
  }
}

// 图标/措辞区分「加载方法论」与「调工具」，紫色系与工具蓝区分）。
export function SkillRow({ obs }: { obs: Extract<ObservationVM, { type: 'tool-call' }> }) {
  const name = skillNameOf(obs.args);
  return (
    <Typography.Text className="mono" style={{ fontSize: 12 }}>
      <ReadOutlined style={{ color: '#9254de', marginRight: 4 }} />
      技能{name ? ` ${name}` : ''}
      {obs.agent && <span style={{ color: 'var(--text-secondary)' }}> · {obs.agent}</span>}
    </Typography.Text>
  );
}
// cronResultOf 会话侧定时工具（批609 后端五工具）结果反解：cron_create/cron_update/cron_delete
// 成功出参都带 automation_id（internal/engine/tools/cron.go 的 CronCreated/{ok,automation_id,message}）
// ——反解失败返回 null（回落通用原文渲染，不静默吞）。失败形态（toolFailJSON）无 automation_id，
// 自然走原文面，LLM 自纠看得见错误（errorAsObservation 语义不破）。
export function cronResultOf(
  tool: string | undefined,
  output: string,
): { automationId: string; message: string; title?: string; nextRunAt?: string } | null {
  if (tool !== 'cron_create' && tool !== 'cron_update' && tool !== 'cron_delete') return null;
  try {
    const parsed = JSON.parse(output) as {
      automation_id?: unknown; message?: unknown; title?: unknown; next_run_at?: unknown;
    };
    if (typeof parsed.automation_id !== 'string' || !parsed.automation_id) return null;
    return {
      automationId: parsed.automation_id,
      message: typeof parsed.message === 'string' ? parsed.message : '',
      title: typeof parsed.title === 'string' ? parsed.title : undefined,
      nextRunAt: typeof parsed.next_run_at === 'string' ? parsed.next_run_at : undefined,
    };
  } catch {
    return null;
  }
}
// CronResultCard 定时任务工具结果卡（批610，对标 ZCode 轮尾 cron 卡）：成功创建/更新/删除后
// 时间线显形一张结果卡 + 「去到定时任务」深链（编辑页直达）；卡片替代 JSON 原文阅读面。
export function CronResultCard({ cron }: { cron: NonNullable<ReturnType<typeof cronResultOf>> }) {
  return (
    <div
      style={{
        display: 'inline-flex', alignItems: 'center', gap: 8, flexWrap: 'wrap',
        border: '1px solid var(--border)', borderRadius: 6, padding: '5px 10px',
        background: 'color-mix(in srgb, var(--fn-color-brand) 5%, transparent)',
      }}
    >
      <ClockCircleOutlined style={{ color: 'var(--fn-color-brand)' }} />
      <Typography.Text style={{ fontSize: 12 }}>{cron.message || '已完成'}</Typography.Text>
      {cron.title && (
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>「{cron.title}」</Typography.Text>
      )}
      <Typography.Text type="secondary" className="mono" style={{ fontSize: 11 }}>
        {cron.automationId}
      </Typography.Text>
      {cron.nextRunAt && (
        <Typography.Text type="secondary" style={{ fontSize: 11 }}>
          下次 {fmtDateTime(cron.nextRunAt)}
        </Typography.Text>
      )}
      <Button
        size="small"
        type="link"
        style={{ padding: 0, height: 18, fontSize: 12 }}
        onClick={() => switchWorkflowEdit(cron.automationId)}
      >
        去到定时任务
      </Button>
    </div>
  );
}

// ── 新增：sshx 族执行调用卡（批次六百四十，ZCode ExecuteCommand 渲染器对标）─────────
// run_readonly_command(s)/run_approved_command/ssh_execute 的调用参数不再收进 args JSON
// 折叠行——命令与主机拍成终端形态（$ 前缀 + host 徽标），只读/批量/受审变更分型徽标。
// 参数解析不出命令 ⇒ 返回 null（注册表按「卡返回 null → 通用行」处理，不吞参数）。
export function ExecCallCard({ obs }: { obs: ToolCallObs }) {
  const parsed = execArgsOf(obs.args);
  if (!parsed) return null;
  const kind = execKindOf(obs.tool);
  return (
    <div>
      <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap', marginBottom: 4 }}>
        <Tag color={kind.color} style={{ fontSize: 10, lineHeight: '16px', marginInlineEnd: 0 }}>{kind.label}</Tag>
        {parsed.host && (
          <Typography.Text className="mono" type="secondary" style={{ fontSize: 11 }}>@ {parsed.host}</Typography.Text>
        )}
        {obs.agent && <Typography.Text type="secondary" style={{ fontSize: 11 }}>{obs.agent}</Typography.Text>}
        {parsed.commands.length > 1 && (
          <Typography.Text type="secondary" style={{ fontSize: 11 }}>{parsed.commands.length} 条</Typography.Text>
        )}
      </div>
      <div style={{ background: 'var(--bg-terminal)', border: '1px solid var(--border)', borderRadius: 6, padding: '6px 10px' }}>
        {parsed.commands.map((c, i) => (
          <div key={i} className="mono" style={{ fontSize: 12, whiteSpace: 'pre-wrap', wordBreak: 'break-all' }}>
            <span style={{ color: '#3fb950' }}>$ </span>
            {c}
          </div>
        ))}
      </div>
    </div>
  );
}

export function execArgsOf(args?: string): { host?: string; commands: string[] } | null {
  if (!args) return null;
  try {
    const p = JSON.parse(args) as { host?: unknown; command?: unknown; commands?: unknown };
    const host = typeof p.host === 'string' && p.host ? p.host : undefined;
    const commands: string[] = [];
    if (typeof p.command === 'string' && p.command.trim()) commands.push(p.command);
    if (Array.isArray(p.commands)) {
      for (const c of p.commands) if (typeof c === 'string' && c.trim()) commands.push(c);
    }
    return commands.length > 0 ? { host, commands } : null;
  } catch {
    return null;
  }
}
function execKindOf(tool: string): { label: string; color: string } {
  if (tool === 'run_approved_command' || tool === 'ssh_execute') return { label: '执行·受审变更', color: 'orange' };
  if (tool === 'run_readonly_commands') return { label: '采集·批量只读', color: 'blue' };
  return { label: '采集·只读命令', color: 'blue' };;
}

// ── 注册表槽位适配器（批次六百四十）：ProgramResultSummary/CronResultCard 的 props 是
// 精简形态，注册表槽位统一 {obs}——薄壳转换，判据不复制（cron 解析单源 cronResultOf）。
export function ProgramResultAdorn({ obs }: { obs: ToolResultObs }) {
  return <ProgramResultSummary output={obs.output} />;
}

export function CronResultBody({ obs }: { obs: ToolResultObs }) {
  const cron = cronResultOf(obs.tool, obs.output);
  return cron ? <CronResultCard cron={cron} /> : null;
}
