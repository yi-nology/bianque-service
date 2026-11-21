// ObservationFeed 观测流阅读面测试（jsdom）：输出视口收起/展开切换、思考气泡一行收起。
// jsdom 无布局（scrollHeight 恒 0 → tail 恒 true 无渐隐类），只断言类切换与展开态。
// @vitest-environment jsdom
import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { ObsBubble, ObservationFeed } from './ObservationFeed';
import type { ObservationVM } from '../../types/domain';

const longOutput = Array.from({ length: 60 }, (_, i) => `line-${i}`).join('\n');

const items: ObservationVM[] = [
  { type: 'tool-result', agent: '日志分析', tool: 'disk_usage', callId: 'c1', output: longOutput },
  { type: 'thought', agent: '日志分析', iteration: 1, text: '一条很短的思考' },
];

describe('观测输出视口', () => {
  afterEach(() => cleanup());

  it('tool-result 输出默认收进视口（.obs-output 无 open），可展开/收起', () => {
    const { container } = render(<ObservationFeed items={items} />);
    const box = container.querySelector('.obs-output');
    expect(box).not.toBeNull();
    expect(box?.classList.contains('open')).toBe(false);
    expect(screen.getByText('展开全文')).toBeTruthy();
    fireEvent.click(screen.getByText('展开全文'));
    expect(container.querySelector('.obs-output')?.classList.contains('open')).toBe(true);
    expect(screen.getByText('收起输出')).toBeTruthy();
    fireEvent.click(screen.getByText('收起输出'));
    expect(container.querySelector('.obs-output')?.classList.contains('open')).toBe(false);
  });

  it('上滚脱离底部挂渐隐类（.fade），贴底不挂', () => {
    const { container } = render(<ObservationFeed items={items} />);
    const box = container.querySelector('.obs-output') as HTMLElement;
    // jsdom 无布局：scrollHeight/clientHeight/scrollTop 全 0 → 差值 0 < 24 → tail=true 无渐隐
    expect(box.classList.contains('fade')).toBe(false);
    // 模拟用户上滚：桩 scroll 几何让差值超过阈值
    Object.defineProperty(box, 'scrollHeight', { configurable: true, value: 500 });
    Object.defineProperty(box, 'clientHeight', { configurable: true, value: 100 });
    Object.defineProperty(box, 'scrollTop', { configurable: true, value: 0 });
    fireEvent.scroll(box);
    expect(box.classList.contains('fade')).toBe(true);
    // 滚回底部：渐隐撤掉（尾部视图不需要遮）
    Object.defineProperty(box, 'scrollTop', { configurable: true, value: 400 });
    fireEvent.scroll(box);
    expect(box.classList.contains('fade')).toBe(false);
  });
});

describe('技能卡分家（批次一百八十四）', () => {
  afterEach(() => cleanup());

  it('use_skill 调用渲染为专用技能行（技能名+措辞），不显示原始 JSON 参数', () => {
    const items: ObservationVM[] = [
      { type: 'tool-call', agent: 'platform/generalist', tool: 'use_skill', callId: 'sk1', args: '{"name":"brainstorming"}' },
    ];
    render(<ObservationFeed items={items} />);
    expect(screen.getByText(/技能 brainstorming/)).toBeTruthy();
    expect(screen.queryByText(/brainstorming\{\}|\{"name"/)).toBeNull();
    // 不走通用工具行形态（无 args JSON 展示）
    expect(screen.queryByText('use_skill')).toBeNull();
  });

  it('非技能工具照旧走通用工具行', () => {
    const items: ObservationVM[] = [
      { type: 'tool-call', agent: 'a', tool: 'web_search', callId: 'w1', args: '{"query":"x"}' },
    ];
    render(<ObservationFeed items={items} />);
    expect(screen.getByText('web_search')).toBeTruthy();
    expect(screen.queryByText(/技能 /)).toBeNull();
  });
});

describe('观测流同类聚组', () => {
  afterEach(() => cleanup());

  it('连续 2+ 工具调用折叠成组（默认收起），散件不受影响', async () => {
    const items: ObservationVM[] = [
      { type: 'thought', agent: 'a', iteration: 1, text: '想一想' },
      { type: 'tool-call', agent: 'a', tool: 'sysprobe.a', callId: 'c1', args: '{}' },
      { type: 'tool-result', agent: 'a', tool: 'sysprobe.a', callId: 'c1', output: 'r1' },
      { type: 'tool-call', agent: 'a', tool: 'sysprobe.b', callId: 'c2', args: '{}' },
      { type: 'tool-result', agent: 'a', tool: 'sysprobe.b', callId: 'c2', output: 'r2' },
    ];
    render(<ObservationFeed items={items} />);
    // 组头存在且显示次数+最新工具
    expect(screen.getByText('工具调用 ×2')).toBeTruthy();
    expect(screen.getByText(/最新 sysprobe\.b/)).toBeTruthy();
    // 收起态：不渲染工具行（只有组头）；思考行照常
    expect(screen.queryByText('sysprobe.a')).toBeNull();
    // 展开后工具行回来
    fireEvent.click(screen.getByText(/最新 sysprobe\.b/).closest('div') ?? screen.getByText('工具调用 ×2'));
    expect(document.querySelectorAll('.obs-output').length).toBeGreaterThanOrEqual(1);
  });

  it('单个工具调用不聚组（不制造单孩子组）', () => {
    const items: ObservationVM[] = [
      { type: 'tool-call', agent: 'a', tool: 'sysprobe.solo', callId: 'c9', args: '{}' },
      { type: 'thought', agent: 'a', iteration: 1, text: '隔断' },
    ];
    render(<ObservationFeed items={items} />);
    expect(screen.queryByText(/工具调用 ×/)).toBeNull();
    expect(screen.getByText('sysprobe.solo')).toBeTruthy();
  });
});

// 展示层升级批次：ObsBubble 展开态切 Markdown 渲染（折叠态保持纯文本 ellipsis 前提）。
// antd 展开钮依赖真实溢出检测（jsdom 无布局不渲染），故用 defaultExpanded 驱动两态断言。
describe('ObsBubble 展开态 Markdown', () => {
  afterEach(() => cleanup());

  const replyText = ['结论如下：', '', '```bash', 'df -h | grep /data', '```', '', '- 磁盘水位 78%'].join('\n');

  it('折叠态纯文本：整段文本在、无 markdown 结构（ellipsis 测量前提）', () => {
    render(<ObsBubble tone="reply" icon={null} header="日志分析 · 中间答复" text={replyText} />);
    expect(screen.getByText(/df -h \| grep/)).toBeTruthy();
    expect(document.querySelector('.report-md pre')).toBeNull();
    expect(document.querySelector('.report-md li')).toBeNull();
  });

  it('展开态切 Markdown：围栏代码块出 pre 容器与复制钮，列表出 <li>', async () => {
    render(<ObsBubble tone="reply" icon={null} header="日志分析 · 中间答复" text={replyText} defaultExpanded />);
    expect(await screen.findByText('复制', {}, { timeout: 8000 })).toBeTruthy(); // 懒 chunk（react-markdown+高亮）并发下加载可超默认 1s
    const pre = document.querySelector('.report-md pre');
    expect(pre?.textContent).toContain('df -h | grep /data');
    expect(document.querySelector('.report-md li')?.textContent).toContain('磁盘水位 78%');
  });
});

// cron 工具结果卡（批610）：cron_create/cron_update/cron_delete 成功出参带 automation_id——
// 时间线渲染结果卡 + 「去到定时任务」深链（hash 编辑态）；无 automation_id 的失败形态回落原文。
describe('cron 工具结果卡（批610）', () => {
  afterEach(() => cleanup());

  const created: ObservationVM[] = [
    {
      type: 'tool-result', agent: '日志分析', tool: 'cron_create', callId: 'c9',
      output: JSON.stringify({
        automation_id: 'auto-xyz', title: '每天巡检', status: 'active',
        next_run_at: '2026-11-20T09:00:00+08:00', message: '已创建定时任务',
      }),
    },
  ];

  it('cron_create 成功出参渲染结果卡（消息/标题/ID/下次）与深链钮', () => {
    window.location.hash = '#/session';
    render(<ObservationFeed items={created} />);
    expect(screen.getByText('已创建定时任务')).toBeTruthy();
    expect(screen.getByText('「每天巡检」')).toBeTruthy();
    expect(screen.getByText('auto-xyz')).toBeTruthy();
    fireEvent.click(screen.getByText('去到定时任务'));
    expect(window.location.hash).toBe('#/workflows?tab=schedules&edit=auto-xyz');
  });

  it('cron_delete 出参同样成卡；失败形态（无 automation_id）回落原文视口', () => {
    const deleted: ObservationVM[] = [
      {
        type: 'tool-result', agent: '', tool: 'cron_delete', callId: 'c10',
        output: JSON.stringify({ ok: true, automation_id: 'auto-del', message: '已删除' }),
      },
    ];
    const failed: ObservationVM[] = [
      { type: 'tool-result', agent: '', tool: 'cron_create', callId: 'c11', output: '{"error":"配额已达上限"}' },
    ];
    const { container, unmount } = render(<ObservationFeed items={deleted} />);
    expect(screen.getByText('已删除')).toBeTruthy();
    unmount();
    const { container: c2 } = render(<ObservationFeed items={failed} />);
    // 批次六百四十判据变更：失败形态无 automation_id ⇒ cron 卡不落（resultWhen 谓词），
    // 但通用层已升级——JSON 输出走 JsonCard 结构化键值卡（比原文视口可读，错误信息
    // 直接可见），不再是裸 pre。
    expect(c2.querySelector('.json-card')).not.toBeNull();
    expect(c2.textContent).toContain('配额已达上限');
  });

  it('非 cron 工具结果不成卡（原文视口）', () => {
    const other: ObservationVM[] = [
      { type: 'tool-result', agent: '', tool: 'disk_usage', callId: 'c12', output: '{"automation_id":"not-a-cron"}' },
    ];
    const { container } = render(<ObservationFeed items={other} />);
    expect(screen.queryByText('去到定时任务')).toBeNull();
    // 批次六百四十判据变更：非 cron 工具的 JSON 输出 ⇒ JsonCard 结构化卡（通用层升级）；
    // cron 深链钮不出（注册表按工具名分派，disk_usage 无卡）。
    expect(container.querySelector('.json-card')).not.toBeNull();
    expect(container.textContent).toContain('automation_id');
  });
});
