// 工具卡注册表测试（批次六百四十）：分派/谓词/新卡渲染/JsonCard 形态/latency/轮次视图接线。
// @vitest-environment jsdom
import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { resolveToolCard } from './registry';
import { execArgsOf } from './cards';
import { JsonCard } from './JsonCard';
import { ObservationFeed, RoundFeed } from '../ObservationFeed';
import type { ObservationVM } from '../../../types/domain';

describe('resolveToolCard 查表', () => {
  it('已注册工具出卡；未注册返回空对象（通用面兜底）', () => {
    expect(resolveToolCard('use_skill').Call).toBeTruthy();
    expect(resolveToolCard('run_readonly_command').Call).toBeTruthy();
    expect(resolveToolCard('cron_create').ResultBody).toBeTruthy();
    expect(resolveToolCard('no_such_tool')).toEqual({});
  });

  it('callWhen 谓词：args 解析不出命令 ⇒ 通用行（不吞参数）', () => {
    const parts = resolveToolCard('run_readonly_command');
    const ok = { type: 'tool-call', agent: 'a', tool: 'run_readonly_command', args: '{"host":"h1","command":"df -h"}' } as never;
    const bad = { type: 'tool-call', agent: 'a', tool: 'run_readonly_command', args: 'not-json' } as never;
    expect(parts.callWhen?.(ok)).toBe(true);
    expect(parts.callWhen?.(bad)).toBe(false);
  });

  it('namespaced 工具名按后缀命中（批642 走查实弹：事件工具名带 MCP server 前缀）', () => {
    expect(resolveToolCard('ask-ops.run_readonly_command').Call).toBeTruthy();
    expect(resolveToolCard('ask-ops.cron_create').ResultBody).toBeTruthy();
    expect(resolveToolCard('terminalx.ssh_execute').Call).toBeTruthy();
    // 未注册前缀名仍落空
    expect(resolveToolCard('ask-ops.no_such_tool')).toEqual({});
  });

  it('resultWhen 谓词：cron 失败形态（无 automation_id）不出卡', () => {
    const parts = resolveToolCard('cron_create');
    const ok = { type: 'tool-result', agent: 'a', tool: 'cron_create', output: '{"automation_id":"a1"}' } as never;
    const bad = { type: 'tool-result', agent: 'a', tool: 'cron_create', output: '{"error":"x"}' } as never;
    expect(parts.resultWhen?.(ok)).toBe(true);
    expect(parts.resultWhen?.(bad)).toBe(false);
  });
});

describe('ExecCallCard sshx 族调用卡', () => {
  afterEach(() => cleanup());
  const mk = (tool: string, args: object): ObservationVM => ({ type: 'tool-call', agent: 'main', tool, args: JSON.stringify(args) });

  it('单命令：终端形态（$ 前缀）+ host 徽标 + 只读分型', () => {
    const { container } = render(<ObservationFeed items={[mk('run_readonly_command', { host: 'web-01', command: 'df -h | head -5' })]} />);
    expect(screen.getByText('采集·只读命令')).toBeTruthy();
    expect(container.textContent).toContain('@ web-01');
    expect(container.textContent).toContain('$ df -h | head -5');
    // args JSON 不再以折叠行出现（终端形态整替）
    expect(container.textContent).not.toContain('args {"host"');
  });

  it('批量命令逐行；受审变更分型徽标', () => {
    const { container } = render(<ObservationFeed items={[mk('run_readonly_commands', { host: 'db-01', commands: ['redis-cli ping', 'mysql -e "SHOW SLAVE STATUS\\G" | head -20'] })]} />);
    expect(screen.getByText('采集·批量只读')).toBeTruthy();
    expect(container.textContent).toContain('$ redis-cli ping');
    expect(container.textContent).toContain('$ mysql -e');
    const b = mk('run_approved_command', { host: 'web-01', command: 'systemctl restart nginx' });
    const r2 = render(<ObservationFeed items={[b]} />);
    expect(r2.container.textContent).toContain('执行·受审变更');
  });

  it('args 非命令形态 ⇒ 通用 ArgsPre 行（不吞参数）', () => {
    const { container } = render(<ObservationFeed items={[mk('run_readonly_command', { foo: 1 })]} />);
    expect(container.textContent).toContain('args');
    expect(screen.queryByText('采集·只读命令')).toBeNull();
  });

  it('execArgsOf 纯函数：command/commands 双形态，非法返回 null', () => {
    expect(execArgsOf('{"host":"h","command":"ls"}')).toEqual({ host: 'h', commands: ['ls'] });
    expect(execArgsOf('{"commands":["a","b"]}')).toEqual({ host: undefined, commands: ['a', 'b'] });
    expect(execArgsOf('not json')).toBeNull();
    expect(execArgsOf(undefined)).toBeNull();
  });
});

describe('JsonCard 结构化视图', () => {
  afterEach(() => cleanup());

  it('对象=键值卡：短值内联，无 .obs-output', () => {
    const { container } = render(<JsonCard text='{"ok":true,"error_code":"INVALID_TOKEN","msg":"凭证无效"}' />);
    expect(container.querySelector('.json-card')).not.toBeNull();
    expect(container.textContent).toContain('error_code');
    expect(container.textContent).toContain('INVALID_TOKEN');
    expect(container.querySelector('.obs-output')).toBeNull();
  });

  it('对象数组=迷你表：表头=键并集，>10 行折叠可展开', () => {
    const rows = Array.from({ length: 14 }, (_, i) => ({ name: `p${i}`, cpu: `${i}%` }));
    const { container } = render(<JsonCard text={JSON.stringify(rows)} />);
    expect(container.querySelector('table')).not.toBeNull();
    expect(container.textContent).toContain('p9');
    expect(container.textContent).not.toContain('p13'); // 前 10 行
    fireEvent.click(screen.getByText('展开全部 14 行'));
    expect(container.textContent).toContain('p13');
  });

  it('解析失败/空对象 ⇒ null（通用原文视口兜底，不吞输出）', () => {
    const { container: c1 } = render(<JsonCard text="not json" />);
    expect(c1.querySelector('.json-card')).toBeNull();
    const { container: c2 } = render(<JsonCard text="{}" />);
    expect(c2.querySelector('.json-card')).toBeNull();
  });

  it('标量数组=列表行', () => {
    const { container } = render(<JsonCard text='["a","b"]' />);
    expect(container.textContent).toContain('· a');
  });
});

describe('结果行 latency 与轮次视图接线', () => {
  afterEach(() => cleanup());

  it('tool-result 头部显示 latency（· 350ms）', () => {
    const items: ObservationVM[] = [
      { type: 'tool-call', agent: 'a', tool: 'probe_host', callId: 'c1', args: '{"host":"h"}' },
      { type: 'tool-result', agent: 'a', tool: 'probe_host', callId: 'c1', output: 'plain output', latencyMs: 350 },
    ];
    const { container } = render(<ObservationFeed items={items} />);
    expect(container.textContent).toContain('· 350ms');
  });

  it('轮次视图（RoundFeed）：exec 卡先行 + JSON 输出结构化', () => {
    const items: ObservationVM[] = [
      { type: 'tool-call', agent: 'a', tool: 'run_readonly_command', callId: 'c1', args: '{"host":"h1","command":"uptime"}', iteration: 1 },
      { type: 'tool-result', agent: 'a', tool: 'run_readonly_command', callId: 'c1', output: '{"load":0.5}' },
    ];
    const { container } = render(<RoundFeed items={items} />);
    expect(container.textContent).toContain('$ uptime');
    expect(container.querySelector('.json-card')).not.toBeNull();
  });
});
