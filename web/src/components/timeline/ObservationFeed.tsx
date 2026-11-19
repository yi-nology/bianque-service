// 执行过程观测流：思考气泡 / 中间答复 / 工具调用与返回 / 执行命令终端块。
// 由 StepNode（单步骤）与 SpecialistGroup（专家组合并流）共用。
// RoundFeed 是 DeepSeek 式"LLM 轮次"视图（思考→工具→答复为一轮），StepNode 专用。
// 行组件带值相等 memo：每条 SSE 事件都会全量重建时间线 VM（行对象引用全变），
// 按字段值比较跳过未变行——高频观测流下这是长会话渲染卡顿的主要缓解。
import { lazy, memo, Suspense, useEffect, useMemo, useRef, useState } from 'react';
import { Button, Tag, Tooltip, Typography } from 'antd';
import { BulbOutlined, ClockCircleOutlined, CodeOutlined, MessageOutlined, ReadOutlined, ToolOutlined } from '@ant-design/icons';
import { PRE_TEXT_STYLE } from '../../theme';
import type { ObservationVM, RoundVM } from '../../types/domain';
import { buildRounds } from '../../runtime/projections/observationRounds';
import { formatTokens } from '../../utils/usage';
import { fmtDateTime } from '../../utils/datetime';
import { switchWorkflowEdit } from '../workflows/workflowTab';
import { SpillViewer } from './SpillViewer';

// Markdown 渲染（与报告卡共用同一懒加载 chunk，不新增包体）：ObsBubble 展开态才挂载——
// 中间答复/思考常含命令、JSON、列表，纯文本展开后代码块与结构全糊成一行。
const Markdown = lazy(() => import('./Markdown'));

const PRE_STYLE: React.CSSProperties = {
  margin: '4px 0 0',
  fontSize: 11,
  color: 'var(--text-secondary)',
  ...PRE_TEXT_STYLE,
};

// 思考/答复气泡的色调对（容器左边框+底色成对出现，单源防漂移）。
const BUBBLE_TONE = {
  thought: { border: 'var(--fn-color-brand)', bg: 'color-mix(in srgb, var(--fn-color-brand) 6%, transparent)' },
  reply: { border: '#3fb950', bg: 'rgba(63,185,80,0.06)' },
} as const;

// ObsBubble 思考/中间答复气泡单源：容器样式 + N 行展开收起段落（三处消费的复制面）。
// 头部内容各视图语义各异（行内「agent·思考」标签 / agent+轮次+时钟的流式头），由调用方
// 以 icon+header 注入；muted=思考（斜体弱化），中间答复正色；rows=收起态行数
// （对标 ZCode reasoning 一行式：思考在观测流里默认收一行，专读思考流仍 6 行）。
// 展示层升级批次：折叠态保持纯文本（ellipsis 测量前提），展开态切 Markdown 渲染
// （受控 expanded——antd 收起按钮仍在，切回时恢复纯文本省渲染）。
export function ObsBubble({ tone, icon, header, text, muted, rows = 6, defaultExpanded = false }: {
  tone: keyof typeof BUBBLE_TONE;
  icon: React.ReactNode;
  header: React.ReactNode;
  text: string;
  muted?: boolean;
  rows?: number;
  defaultExpanded?: boolean; // 初始即展开（测试/深链用；日常交互走 antd 溢出检测的展开钮）
}) {
  const t = BUBBLE_TONE[tone];
  const [expanded, setExpanded] = useState(defaultExpanded);
  return (
    <div style={{ borderLeft: `3px solid ${t.border}`, padding: '4px 10px', background: t.bg, borderRadius: 4 }}>
      <Typography.Text type="secondary" style={{ fontSize: 11 }}>
        {icon}
        {header}
      </Typography.Text>
      <Typography.Paragraph
        italic={muted && !expanded}
        type={muted ? 'secondary' : undefined}
        style={{ marginBottom: 0, fontSize: 12, whiteSpace: expanded ? 'normal' : 'pre-wrap' }}
        ellipsis={{
          rows,
          expandable: 'collapsible',
          expanded,
          onExpand: (_e, info) => setExpanded(info.expanded),
          symbol: (e) => (e ? '收起' : '展开'),
        }}
      >
        {expanded ? (
          // report-md 复用报告卡的全部 markdown 样式（代码块/表格/列表），obs-md 收字号
          <div className="report-md obs-md">
            <Suspense fallback={text}>
              <Markdown text={text} />
            </Suspense>
          </div>
        ) : (
          text
        )}
      </Typography.Paragraph>
    </div>
  );
}

// args 是 JSON 串：能 parse 就美化，不能就原文
function prettyJson(raw: string): string {
  try {
    return JSON.stringify(JSON.parse(raw), null, 2);
  } catch {
    return raw;
  }
}

// 输出视口（对标 ZCode ToolLayout 输出 5 行视口+吸底）：收起态限高、默认吸底显示
// 尾部（排障主证据=最后几行/错误），上滚脱离底部出现渐隐提示「下方还有」；展开看全文。
// 输出本体不截断——视口只是阅读面收敛，展开后全文原样在 DOM（可选中复制）。
function OutputPre({ text }: { text: string }) {
  const boxRef = useRef<HTMLDivElement | null>(null);
  const [open, setOpen] = useState(false);
  const [tail, setTail] = useState(true);
  useEffect(() => {
    const el = boxRef.current;
    if (el && !open) el.scrollTop = el.scrollHeight; // 收起态永远先看尾部
  }, [text, open]);
  const onScroll = () => {
    const el = boxRef.current;
    if (!el) return;
    // 跟随权语义（同 useAutoScroll）：贴底=尾部视图无渐隐；上滚脱离=渐隐提示下方还有
    setTail(el.scrollHeight - el.scrollTop - el.clientHeight < 24);
  };
  return (
    <div>
      <div
        ref={boxRef}
        className={`obs-output${open ? ' open' : ''}${!open && !tail ? ' fade' : ''}`}
        onScroll={onScroll}
      >
        <pre className="mono" style={PRE_STYLE}>{text}</pre>
      </div>
      <Typography.Text
        type="secondary"
        style={{ fontSize: 11, cursor: 'pointer', userSelect: 'none' }}
        onClick={() => setOpen((o) => !o)}
      >
        {open ? '收起输出' : '展开全文'}
      </Typography.Text>
    </div>
  );
}

// args 默认收起为一行摘要（spec 2026-09-20-workbench-round2 M3）：参数体是排障细节
// 而非阅读主路径，常驻 pre 会把观测流撑成长卷；点击展开完整 JSON，再点收起。
// tool-result 输出与执行终端块不收（那是排障主证据），只收调用侧参数。
function ArgsPre({ args }: { args: string }) {
  const [open, setOpen] = useState(false);
  const summary = useMemo(() => {
    const flat = prettyJson(args).replace(/\s+/g, ' ').trim();
    return flat.length > 110 ? `${flat.slice(0, 110)}…` : flat;
  }, [args]);
  if (!open) {
    return (
      <Typography.Text
        className="mono"
        style={{ fontSize: 11, color: 'var(--text-arg)', cursor: 'pointer', userSelect: 'none' }}
        onClick={() => setOpen(true)}
      >
        <span style={{ color: 'var(--text-secondary)' }}>args </span>
        {summary}
        <span style={{ color: 'var(--text-secondary)' }}> · 展开</span>
      </Typography.Text>
    );
  }
  return (
    <div>
      <pre className="mono" style={{ ...PRE_STYLE, color: 'var(--text-arg)' }}>{prettyJson(args)}</pre>
      <Typography.Text
        type="secondary"
        style={{ fontSize: 11, cursor: 'pointer', userSelect: 'none' }}
        onClick={() => setOpen(false)}
      >
        收起参数
      </Typography.Text>
    </div>
  );
}

function ThoughtRow({ obs }: { obs: Extract<ObservationVM, { type: 'thought' }> }) {
  return (
    <ObsBubble
      tone="thought"
      icon={<BulbOutlined style={{ marginRight: 4 }} />}
      header={<>{obs.agent ? `${obs.agent} · ` : ''}思考</>}
      text={obs.text}
      muted
      rows={1}
    />
  );
}

function ReplyRow({ obs }: { obs: Extract<ObservationVM, { type: 'reply' }> }) {
  return (
    <ObsBubble
      tone="reply"
      icon={<MessageOutlined style={{ marginRight: 4 }} />}
      header={<>{obs.agent ? `${obs.agent} · ` : ''}中间答复</>}
      text={obs.text}
    />
  );
}

function ToolCallRow({ obs }: { obs: Extract<ObservationVM, { type: 'tool-call' }> }) {
  if (obs.tool === 'use_skill') return <SkillRow obs={obs} />;
  if (obs.tool === 'run_program' && obs.program) return <ProgramRow obs={obs} />;
  return (
    <div>
      <Typography.Text className="mono" style={{ fontSize: 12 }}>
        <ToolOutlined style={{ color: 'var(--fn-color-brand)', marginRight: 4 }} />
        {obs.tool || 'tool'}
        {obs.agent && <span style={{ color: 'var(--text-secondary)' }}> · {obs.agent}</span>}
      </Typography.Text>
      {obs.args && <ArgsPre args={obs.args} />}
    </div>
  );
}

// ProgramRow 程序卡（批三百零八，PTC P3 程序卡面）：run_program 的程序体折叠代码块
// ——通用 args 原文展示对多行 JS 是噪音；青色系与工具蓝/技能紫三分。展开收起走
// OutputPre 既有折叠（PRE_TEXT_STYLE 同款）。
function ProgramRow({ obs }: { obs: Extract<ObservationVM, { type: 'tool-call' }> }) {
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
function ProgramResultSummary({ output }: { output: string }) {  let ok = false;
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
function skillNameOf(args?: string): string {
  if (!args) return '';
  try {
    const parsed = JSON.parse(args) as { name?: unknown; skill?: unknown };
    const name = parsed.name ?? parsed.skill;
    return typeof name === 'string' ? name : '';
  } catch {
    return '';
  }
}

// SkillRow 技能调用专用行（批次一百八十四，从通用工具行分家——对标 ZCode 技能卡：
// 图标/措辞区分「加载方法论」与「调工具」，紫色系与工具蓝区分）。
function SkillRow({ obs }: { obs: Extract<ObservationVM, { type: 'tool-call' }> }) {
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
function cronResultOf(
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
function CronResultCard({ cron }: { cron: NonNullable<ReturnType<typeof cronResultOf>> }) {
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

function ToolResultRow({ obs }: { obs: Extract<ObservationVM, { type: 'tool-result' }> }) {
  const [viewerOpen, setViewerOpen] = useState(false);
  if (!obs.output) return null;
  const cron = cronResultOf(obs.tool, obs.output);
  return (
    <div>
      <Typography.Text type="secondary" className="mono" style={{ fontSize: 11 }}>
        ↳ {obs.tool || 'result'}
      </Typography.Text>
      {obs.tool === 'run_program' && <ProgramResultSummary output={obs.output} />}
      {obs.spillTruncated && (
        // 溢出徽标（批次二百九十一，dsh spill 面消费端）：解释输出中段省略号从何而来；
        // 有定位符=read_spill 检索闭环在位（模型可自助取回），无定位符=存量落盘路径形态。
        // 取回面（批三百零一）：徽标点开控制台分页取回（与 read_spill 同净化/分页判据）。
        <Tooltip
          title={
            obs.spillLocator
              ? `输出超预算被截断：全文已存档（spill:${obs.spillLocator}），点击取回原文；模型亦可用 read_spill 分页取回`
              : '输出超预算被截断：全文已落盘服务器存档（截断提示含路径），中段为省略形态'
          }
        >
          <Tag
            color={obs.spillLocator ? 'blue' : 'default'}
            style={{ fontSize: 10, lineHeight: '14px', marginInlineStart: 6, padding: '0 4px', cursor: obs.spillLocator ? 'pointer' : undefined }}
            {...(obs.spillLocator
              ? { role: 'button', 'aria-label': '查看溢出存档', onClick: () => setViewerOpen(true) }
              : {})}
          >
            {obs.spillLocator ? '已存档' : '已截断'}
          </Tag>
        </Tooltip>
      )}
      {obs.spillLocator && <SpillViewer locator={obs.spillLocator} open={viewerOpen} onClose={() => setViewerOpen(false)} />}
      {cron ? <div style={{ marginTop: 4 }}><CronResultCard cron={cron} /></div> : <OutputPre text={obs.output} />}
    </div>
  );
}

function ExecutionRow({ obs }: { obs: Extract<ObservationVM, { type: 'execution' }> }) {
  return (
    <div style={{ background: 'var(--bg-terminal)', border: '1px solid var(--border)', borderRadius: 6, padding: '6px 10px' }}>
      <div className="mono" style={{ fontSize: 12 }}>
        <CodeOutlined style={{ color: '#3fb950', marginRight: 6 }} />
        <span style={{ color: '#3fb950' }}>$</span> {obs.cmd}
        {obs.host && (
          <span style={{ color: '#d48806' }}> @ {obs.host}</span>
        )}
        {obs.seq > 0 && <span style={{ color: 'var(--text-secondary)' }}> · 第 {obs.seq} 步</span>}
      </div>
      {obs.output && <OutputPre text={obs.output} />}
      {obs.error && (
        <Typography.Text type="danger" style={{ fontSize: 11 }}>
          ✘ {obs.error}
        </Typography.Text>
      )}
    </div>
  );
}

function ObservationRow({ obs }: { obs: ObservationVM }) {
  switch (obs.type) {
    case 'thought':
      return <ThoughtRow obs={obs} />;
    case 'reply':
      return <ReplyRow obs={obs} />;
    case 'tool-call':
      return <ToolCallRow obs={obs} />;
    case 'tool-result':
      return <ToolResultRow obs={obs} />;
    case 'execution':
      return <ExecutionRow obs={obs} />;
  }
}

// 值相等判定：VM 每次重建引用全变，按展示字段的值比较才能真正跳过未变行。
export function obsEqual(x: ObservationVM, y: ObservationVM): boolean {
  if (x.type !== y.type) return false;
  switch (x.type) {
    case 'thought':
    case 'reply':
      return y.type === x.type && x.text === y.text && x.iteration === y.iteration;
    case 'tool-call':
      return y.type === x.type && x.tool === y.tool && x.args === y.args && x.callId === y.callId;
    case 'tool-result':
      return y.type === x.type && x.output === y.output && x.callId === y.callId;
    case 'execution':
      return (
        y.type === x.type && x.seq === y.seq && x.cmd === y.cmd &&
        x.output === y.output && x.error === y.error && x.host === y.host
      );
  }
  return false;
}

const ObservationRowMemo = memo(ObservationRow, (a, b) => obsEqual(a.obs, b.obs));

// 观测行入场：SSE 新行挂载时淡入一次（历史回放首次渲染整批淡入，250ms 内完成不拖沓）。
function FadeRow({ children }: { children: React.ReactNode }) {
  return <div className="fade-up">{children}</div>;
}

// 相邻工具调用聚组（对标 ZCode「相邻同类 ≥2 才升级父分组」）：连续 tool-call（含配对
// tool-result）≥2 折成一组；组头运行感=最新工具名换条淡入（轮播-lite，无需队列）。
// 单次调用保持原样——不制造只有一个孩子的「组」。
function ToolGroup({ pairs }: { pairs: { call: ObservationVM; result?: ObservationVM }[] }) {
  const [open, setOpen] = useState(false);
  const latest = pairs[pairs.length - 1].call as Extract<ObservationVM, { type: 'tool-call' }>;
  return (
    <div style={{ border: '1px solid var(--border)', borderRadius: 6, padding: '6px 10px' }}>
      <div
        style={{ display: 'flex', alignItems: 'center', gap: 8, cursor: 'pointer', userSelect: 'none' }}
        onClick={() => setOpen((o) => !o)}
      >
        <ToolOutlined style={{ color: 'var(--fn-color-brand)', fontSize: 12 }} />
        <Typography.Text style={{ fontSize: 12 }}>
          工具调用 ×{pairs.length}
        </Typography.Text>
        {/* 最新工具换条：key 变化触发淡入（fade-up 复用），不打扰已读内容 */}
        <span key={latest.tool} className="fade-up" style={{ fontSize: 12, color: 'var(--text-secondary)', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
          最新 {latest.tool}
        </span>
        <Typography.Text type="secondary" style={{ fontSize: 11, marginLeft: 'auto' }}>
          {open ? '收起' : '展开'}
        </Typography.Text>
      </div>
      {open && (
        <div style={{ marginTop: 6, display: 'flex', flexDirection: 'column', gap: 8 }}>
          {pairs.map((p, i) => (
            <FadeRow key={i}>
              <ObservationRowMemo obs={p.call} />
              {p.result && (
                <div style={{ marginTop: 4 }}>
                  <ObservationRowMemo obs={p.result} />
                </div>
              )}
            </FadeRow>
          ))}
        </div>
      )}
    </div>
  );
}

// 聚组扫描：tool-call 开run，配对 result（callId）归入当前对；连续 ≥2 对成组，否则散排。
function groupObservations(items: ObservationVM[]): React.ReactNode[] {
  const out: React.ReactNode[] = [];
  let run: { call: ObservationVM; result?: ObservationVM }[] = [];
  const flushRun = (): void => {
    if (run.length >= 2) {
      out.push(<ToolGroup key={`tg-${out.length}`} pairs={run} />);
    } else {
      run.forEach((p) => {
        out.push(
          <FadeRow key={`t-${out.length}`}>
            <ObservationRowMemo obs={p.call} />
            {p.result && (
              <div style={{ marginTop: 4 }}>
                <ObservationRowMemo obs={p.result} />
              </div>
            )}
          </FadeRow>,
        );
      });
    }
    run = [];
  };
  for (const o of items) {
    if (o.type === 'tool-call') {
      run.push({ call: o });
      continue;
    }
    if (o.type === 'tool-result' && run.length > 0) {
      const pending = run[run.length - 1];
      if (pending.result === undefined) {
        pending.result = o;
        continue;
      }
    }
    flushRun();
    out.push(
      <FadeRow key={`o-${out.length}`}>
        <ObservationRowMemo obs={o} />
      </FadeRow>,
    );
  }
  flushRun();
  return out;
}

export function ObservationFeed({ items }: { items: ObservationVM[] }) {
  return <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>{groupObservations(items)}</div>;
}

// ── 轮次视图（DeepSeek 思维链形态）：思考 → 工具调用/返回 → 中间答复 为一轮 ──

function formatLatency(ms?: number): string | null {
  if (ms === undefined || !Number.isFinite(ms) || ms < 0) return null;
  return ms >= 1000 ? `${(ms / 1000).toFixed(1)}s` : `${ms}ms`;
}

function RoundBlock({ round }: { round: RoundVM }) {
  return (
    <div style={{ border: '1px solid var(--border)', borderRadius: 6, padding: '8px 10px' }}>
      <div style={{ display: 'flex', alignItems: 'center', gap: 8, marginBottom: round.thought || round.calls.length > 0 || round.reply ? 6 : 0 }}>
        <Typography.Text type="secondary" style={{ fontSize: 11 }}>
          第 {round.iteration} 轮
        </Typography.Text>
        {round.calls.length > 0 && (
          <Typography.Text type="secondary" style={{ fontSize: 11 }}>
            <ToolOutlined style={{ marginRight: 2 }} />
            {round.calls.length} 次工具
          </Typography.Text>
        )}
        {round.usage && (
          <Typography.Text type="secondary" style={{ fontSize: 11 }} className="mono">
            {formatTokens(round.usage.prompt)}+{formatTokens(round.usage.completion)} tok
            {round.usage.costUsd !== undefined && round.usage.costUsd > 0 && ` · ≈$${round.usage.costUsd.toFixed(4)}`}
          </Typography.Text>
        )}
      </div>
      <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
        {round.thought && <ThoughtRow obs={{ type: 'thought', agent: '', text: round.thought }} />}
        {round.calls.map((c, i) => (
          <div key={i}>
            <Typography.Text className="mono" style={{ fontSize: 12 }}>
              <ToolOutlined style={{ color: 'var(--fn-color-brand)', marginRight: 4 }} />
              {c.tool}
              {c.latencyMs !== undefined && (
                <span style={{ color: 'var(--text-secondary)', fontSize: 11 }}> · {formatLatency(c.latencyMs)}</span>
              )}
            </Typography.Text>
            {c.args && <ArgsPre args={c.args} />}
            {c.output && <OutputPre text={c.output} />}
          </div>
        ))}
        {round.reply && <ReplyRow obs={{ type: 'reply', agent: '', text: round.reply }} />}
      </div>
    </div>
  );
}

export function RoundFeed({
  items,
  roundUsage,
}: {
  items: ObservationVM[];
  roundUsage?: Record<number, { prompt: number; completion: number; calls: number }>;
}) {
  const { rounds, others } = useMemo(() => buildRounds(items, roundUsage), [items, roundUsage]);
  if (rounds.length === 0) {
    // 无轮次语义（纯执行器观测/老事件）：退回平铺流
    return <ObservationFeed items={items} />;
  }
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
      {rounds.map((r) => (
        <RoundBlock key={r.iteration} round={r} />
      ))}
      {others.length > 0 && <ObservationFeed items={others} />}
    </div>
  );
}
