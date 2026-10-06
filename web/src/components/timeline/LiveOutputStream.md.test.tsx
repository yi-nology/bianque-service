// LiveOutputStream 流式渲染面测试（jsdom）：XMarkdown 懒挂载 + Think 思考块（批次一百六十六）。
// 旧 deltas.test 覆盖桶选择/stepId 过滤/报告撰写态；这里专证新渲染分支：
// 正文桶走 XMarkdown（懒 chunk 真解析后 markdown 有格式 DOM），思考桶走 Think 折叠块。
// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { cleanup, render, waitFor } from '@testing-library/react';
import { useSessionStore } from '../../store/sessionStore';
import { LiveOutputStream } from './LiveOutputStream';

const deltaKey = (kind: string, step: number, it: number) => `${kind}:${step}:${it}`;

function mountRunning() {
  useSessionStore.setState({
    selectedId: 's1',
    session: { session_id: 's1', status: 'running' } as never,
    events: [],
    deltas: {},
    steps: [],
  });
}

describe('LiveOutputStream 流式渲染分支', () => {
  beforeEach(mountRunning);
  afterEach(() => cleanup());

  it('正文桶：懒 chunk 解析后 XMarkdown 挂载且 markdown 渲染出格式 DOM', async () => {
    useSessionStore.setState({
      deltas: { [deltaKey('text', 7, 1)]: { text: '## 排查结论\n\nCPU **负载偏高**，建议扩容。', lastSeq: 1, agent: 'a' } },
    });
    const { container } = render(<LiveOutputStream />);
    // 懒 import 真解析：fallback（纯文本）被替换为 .live-stream-md 渲染的格式化 DOM
    await waitFor(() => expect(container.querySelector('.live-stream-md')).toBeTruthy(), { timeout: 5000 });
    await waitFor(() => expect(container.querySelector('strong')).toBeTruthy(), { timeout: 5000 });
    expect(container.textContent).toContain('排查结论');
  });

  it('思考桶：Think 折叠块渲染且默认收起（思考文本在展开层）', () => {
    useSessionStore.setState({
      deltas: { [deltaKey('reasoning', 7, 1)]: { text: '正在分析内存水位', lastSeq: 1, agent: 'a' } },
    });
    const { container } = render(<LiveOutputStream />);
    expect(container.textContent).toContain('正在思考');
    expect(container.querySelector('[class*="think"]')).toBeTruthy();
  });
});
