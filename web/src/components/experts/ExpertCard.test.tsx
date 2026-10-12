// ExpertCard 组件测试（jsdom，批次三百二十五）：工具级授权正查——grants 芯片带
// 白名单计数、hover Popover 展开 allow 明细 / unlimited 显式语义。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { ExpertCard } from './ExpertCard';
import type { ExpertView } from '../../types/api';

beforeAll(() => {
  window.matchMedia = ((q: string) => ({
    matches: false, media: q, onchange: null,
    addListener: () => {}, removeListener: () => {},
    addEventListener: () => {}, removeEventListener: () => {},
    dispatchEvent: () => false,
  })) as unknown as typeof window.matchMedia;
});

afterEach(() => {
  cleanup();
});

const base: ExpertView = {
  slug: 'specialists/io-analysis',
  name: 'IO 分析',
  pack: 'os-basics',
  layer: 'expert',
  kind: 'llm',
  route_priority: '',
  route_group: 'system',
  route_keywords: [],
  domain: [],
  symptoms: [],
  route_desc: '',
  enabled: true,
  locked: false,
  extras: {},
  skills: [],
  file_skills: [],
  overridden: false,
  grants: ['sysprobe', 'webmcp'],
  grant_tools: [
    { server: 'sysprobe', tools: ['collect', 'grep'], unlimited: false },
    { server: 'webmcp', tools: [], unlimited: true },
  ],
  runs: 0,
  success_rate: 0,
  chain_refs: [],
};

describe('ExpertCard 工具级授权正查（批次三百二十五）', () => {
  it('限定白名单的 server 芯片带计数，hover 展开 allow 明细', async () => {
    render(<ExpertCard expert={base} onToggle={() => {}} />);
    const chip = screen.getByRole('button', { name: /sysprobe·2/ });
    fireEvent.mouseEnter(chip);
    expect(await screen.findByText('collect')).toBeTruthy();
    expect(screen.getByText('grep')).toBeTruthy();
    expect(screen.getByText(/工具授权 · sysprobe/)).toBeTruthy();
  });

  it('allow 空=全部工具：芯片无计数，hover 显式 unlimited 语义', async () => {
    render(<ExpertCard expert={base} onToggle={() => {}} />);
    const chip = screen.getByRole('button', { name: /webmcp/ });
    fireEvent.mouseEnter(chip);
    expect(await screen.findByText('全部工具（allow 未限定）')).toBeTruthy();
  });

  it('grant_tools 缺席（旧后端形态）不崩：芯片照常渲染', async () => {
    render(<ExpertCard expert={{ ...base, grant_tools: undefined as unknown as ExpertView['grant_tools'] }} onToggle={() => {}} />);
    expect(screen.getByRole('button', { name: /sysprobe/ })).toBeTruthy();
    const chip = screen.getByRole('button', { name: /sysprobe/ });
    fireEvent.mouseEnter(chip);
    await waitFor(() => expect(screen.getByText(/明细未随名册下发/)).toBeTruthy());
  });
});
