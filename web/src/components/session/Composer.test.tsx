// @vitest-environment jsdom
// 输入台批次二百五十四单测：斜杠命令面板（/ 前缀弹白名单匹配项、点击执行模式切换、
// 精确匹配发送=本地动作不发送文本）+会话草稿持久化（敲入即落盘、重挂载恢复）。
// api 全 mock（retryDetail 走真 store 需 getSession——缺 mock 会崩 promise 并级联
// 后续用例，串扰实证于逐例隔离全绿/全量连跑互踩）；DOM 查询一律 container 域内，
// document 全局查会命中上一用例 message/modal 容器残留。
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import type { RenderResult } from '@testing-library/react';
import { App as AntApp } from 'antd';
import { Composer } from './Composer';
import * as sessionsApi from '../../api/sessions';
import { uploadFile } from '../../api/files';
import { useComposerDraftStore } from '../../store/composerDraftStore';

// jsdom 没有 ResizeObserver：上传成功后待发附件芯片（@ant-design/x Attachments）
// 会触发 rc-resize-observer，缺桩会在测试结束后抛 unhandled error。
if (!('ResizeObserver' in globalThis)) {
  (globalThis as unknown as { ResizeObserver: unknown }).ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
}

vi.mock('../../api/sessions', () => ({
  setSessionMode: vi.fn(() => Promise.resolve({ session_id: 's1', mode: 'quick' })),
  setSessionPolicyMode: vi.fn(() => Promise.resolve({ session_id: 's1', mode: 'plan' })),
  setSessionPinned: vi.fn(() => Promise.resolve({ session_id: 's1', pinned_expert: '' })),
  getSession: vi.fn(() => Promise.resolve({})),
}));

vi.mock('../../api/experts', () => ({
  listExperts: vi.fn(() => Promise.resolve({ experts: [
    { slug: 'specialists/io-analysis', name: 'IO 分析', pack: '_shared', layer: '', kind: 'llm', enabled: true, route_priority: '', route_group: '', route_keywords: [] },
  ], groups: [], all_skills: [] })),
}));

vi.mock('../../api/files', () => ({
  uploadFile: vi.fn(),
  downloadFile: vi.fn(),
  humanSize: (n: number) => String(n),
}));

function mount(props?: Partial<React.ComponentProps<typeof Composer>>): { r: RenderResult; onSubmit: ReturnType<typeof vi.fn> } {
  const onSubmit = vi.fn(() => undefined);
  const r = render(
    <AntApp>
      <Composer sessionID="s1" onSubmit={onSubmit} {...props} />
    </AntApp>,
  );
  return { r, onSubmit };
}

function box(r: RenderResult): HTMLTextAreaElement {
  const el = r.container.querySelector('textarea') as HTMLTextAreaElement | null;
  if (!el) throw new Error('textarea 未挂载');
  return el;
}

// Sender 发送钮（@ant-design/x actions 区主按钮）——jsdom 下 Enter 合成事件不经其
// 内部键盘管线，点按钮走同一 onSubmit 回调链。
function clickSend(r: RenderResult) {
  const btn = r.container.querySelector('.ant-sender-actions-btn') as HTMLElement | null;
  if (!btn) throw new Error('Sender 发送钮未挂载');
  fireEvent.click(btn);
}

afterEach(() => {
  cleanup();
  localStorage.clear();
  useComposerDraftStore.setState({ draft: '', seq: 0 });
  vi.clearAllMocks();
});

describe('Composer 斜杠命令（批次二百五十四）', () => {
  it('/快 弹匹配命令；点击执行模式切换且清空输入', async () => {
    const { r } = mount();
    fireEvent.change(box(r), { target: { value: '/快' } });
    const opt = await screen.findByRole('option', { name: /快答/ });
    fireEvent.click(opt);
    expect(sessionsApi.setSessionMode).toHaveBeenCalledWith('s1', 'quick');
    expect(box(r).value).toBe('');
  });

  it('精确命令点发送=本地动作不发送文本', async () => {
    const { r, onSubmit } = mount();
    fireEvent.change(box(r), { target: { value: '/深诊' } });
    clickSend(r);
    await waitFor(() => {
      expect(sessionsApi.setSessionMode).toHaveBeenCalledWith('s1', 'deep');
    });
    expect(onSubmit).not.toHaveBeenCalled();
  });

  it('非命令文本发送照常规', async () => {
    const { r, onSubmit } = mount();
    fireEvent.change(box(r), { target: { value: '磁盘满了怎么办' } });
    clickSend(r);
    await waitFor(() => expect(onSubmit).toHaveBeenCalledWith('磁盘满了怎么办', []));
  });
});

describe('Composer @专家提及（批次二百五十五）', () => {
  it('@io 弹候选，点击钉扎=SetSessionPinned+剥 token', async () => {
    const { r } = mount();
    fireEvent.change(box(r), { target: { value: '@io' } });
    const opt = await screen.findByRole('option', { name: /io-analysis/ });
    fireEvent.click(opt);
    expect(sessionsApi.setSessionPinned).toHaveBeenCalledWith('s1', 'specialists/io-analysis');
    expect(box(r).value).toBe('');
  });
});

describe('Composer 目标占位符显示契约（批次二百六十一）', () => {
  it('非终端态+目标待确认：占位符索取目标', () => {
    const { r } = mount({ targetPending: true, terminal: false });
    expect(box(r).placeholder).toContain('回复选项序号，或直接输入目标');
  });

  it('终端态 target_pending 是潜伏位：占位符不索目标（实弹 sess-1010-akyekwwv）', () => {
    const { r } = mount({ targetPending: true, terminal: true });
    expect(box(r).placeholder).toContain('这台机器有新问题？');
    expect(box(r).placeholder).not.toContain('回复选项序号');
  });
});

describe('Composer 候选键盘导航（批次623）', () => {
  it('斜杠面板：↑/↓ 移动高亮，Enter 执行当前项且不发消息', async () => {
    const { r, onSubmit } = mount();
    fireEvent.change(box(r), { target: { value: '/' } });
    expect(await screen.findByRole('listbox', { name: '斜杠命令' })).toBeTruthy();
    fireEvent.keyDown(box(r), { key: 'ArrowDown' }); // 第 2 项=/快答
    fireEvent.keyDown(box(r), { key: 'Enter' });
    await waitFor(() => expect(sessionsApi.setSessionMode).toHaveBeenCalledWith('s1', 'quick'));
    expect(onSubmit).not.toHaveBeenCalled();
    expect(box(r).value).toBe('');
  });

  it('@ 面板：Enter 选中当前候选=钉扎并剥 token，不发消息', async () => {
    const { r, onSubmit } = mount();
    fireEvent.change(box(r), { target: { value: '@io' } });
    expect(await screen.findByRole('listbox', { name: '钉扎专家候选' })).toBeTruthy();
    fireEvent.keyDown(box(r), { key: 'Enter' });
    await waitFor(() => expect(sessionsApi.setSessionPinned).toHaveBeenCalledWith('s1', 'specialists/io-analysis'));
    expect(onSubmit).not.toHaveBeenCalled();
    expect(box(r).value).toBe('');
  });

  it('Esc 收起候选面板（不改已输入文本）', async () => {
    const { r } = mount();
    fireEvent.change(box(r), { target: { value: '/快' } });
    expect(await screen.findByRole('listbox', { name: '斜杠命令' })).toBeTruthy();
    fireEvent.keyDown(box(r), { key: 'Escape' });
    expect(screen.queryByRole('listbox', { name: '斜杠命令' })).toBeNull();
    expect(box(r).value).toBe('/快');
  });
});

describe('Composer 拖拽/粘贴上传（批次628）', () => {
  const att = { file_id: 'f1', filename: 'a.log', size: 3 } as never;

  it('拖入文件走同一上传通道', async () => {
    vi.mocked(uploadFile).mockResolvedValue(att);
    const { r } = mount();
    const file = new File(['log'], 'a.log', { type: 'text/plain' });
    fireEvent.drop(r.container.querySelector('.composer-dock')!, { dataTransfer: { files: [file] } });
    await waitFor(() => expect(uploadFile).toHaveBeenCalledWith(file));
  });

  it('粘贴文件同样上传', async () => {
    vi.mocked(uploadFile).mockResolvedValue(att);
    const { r } = mount();
    const file = new File(['log'], 'a.log', { type: 'text/plain' });
    fireEvent.paste(box(r), { clipboardData: { files: [file], getData: () => '' } });
    await waitFor(() => expect(uploadFile).toHaveBeenCalledWith(file));
  });

  it('文件悬停显示「松开上传」覆盖提示', () => {
    const { r } = mount();
    fireEvent.dragOver(r.container.querySelector('.composer-dock')!, { dataTransfer: { types: ['Files'] } });
    expect(screen.getByText('松开上传文件')).toBeTruthy();
  });
});

describe('Composer 会话草稿（批次二百五十四）', () => {
  it('敲入即落盘、重挂载恢复', async () => {
    const { r } = mount();
    fireEvent.change(box(r), { target: { value: '一半的故障描述' } });
    expect(localStorage.getItem('bq-composer-draft:s1')).toBe('一半的故障描述');
    cleanup();
    const again = mount();
    await waitFor(() => expect(box(again.r).value).toBe('一半的故障描述'));
  });

  it('发送成功清空草稿', async () => {
    const { r } = mount();
    fireEvent.change(box(r), { target: { value: '发掉我' } });
    clickSend(r);
    await waitFor(() => expect(localStorage.getItem('bq-composer-draft:s1')).toBeNull());
  });
});

describe('Composer 输入历史与字数提示（批三百，octop 对标）', () => {  it('空输入 ↑/↓ 翻查历史：↑最近→更早，↓前翻，过最新一档退出回空', () => {
    localStorage.setItem('bq-composer-hist:s1', JSON.stringify(['第一条排查', '第二条排查']));
    const { r } = mount();
    const ta = box(r);
    fireEvent.keyDown(ta, { key: 'ArrowUp' });
    expect(ta.value).toBe('第二条排查');
    fireEvent.keyDown(ta, { key: 'ArrowUp' });
    expect(ta.value).toBe('第一条排查');
    fireEvent.keyDown(ta, { key: 'ArrowDown' });
    expect(ta.value).toBe('第二条排查');
    fireEvent.keyDown(ta, { key: 'ArrowDown' });
    expect(ta.value).toBe(''); // 过最新一档=退出翻查回空
  });

  it('非空输入不启动翻查（编辑中草稿不被翻查顶掉）', () => {
    localStorage.setItem('bq-composer-hist:s1', JSON.stringify(['旧输入']));
    const { r } = mount();
    fireEvent.change(box(r), { target: { value: '正在打的字' } });
    fireEvent.keyDown(box(r), { key: 'ArrowUp' });
    expect(box(r).value).toBe('正在打的字');
  });

  it('成功发送入史（相邻重复去重）；字数提示随输入非空显形', async () => {
    const { r, onSubmit } = mount();
    fireEvent.change(box(r), { target: { value: '内存排查' } });
    expect(r.container.textContent).toContain('4 字');
    clickSend(r);
    await waitFor(() => expect(onSubmit).toHaveBeenCalledWith('内存排查', []));
    await waitFor(() =>
      expect(JSON.parse(localStorage.getItem('bq-composer-hist:s1') ?? '[]')).toEqual(['内存排查']),
    );
    fireEvent.change(box(r), { target: { value: '内存排查' } });
    clickSend(r);
    await waitFor(() => expect(onSubmit).toHaveBeenCalledTimes(2));
    expect(JSON.parse(localStorage.getItem('bq-composer-hist:s1') ?? '[]')).toEqual(['内存排查']); // 相邻重复不入史
    expect(within(r.container).queryByText(/\d+ 字$/)).toBeNull(); // 发送清空后计数隐去
  });
});

describe('Composer Esc 中断快捷键（批次六百三十九，ZCode escapeStop 对标）', () => {
  it('运行中+输入空+面板关 ⇒ Esc=停止编排', () => {
    const onStop = vi.fn();
    const { r } = mount({ running: true, onStop });
    fireEvent.keyDown(box(r), { key: 'Escape' });
    expect(onStop).toHaveBeenCalledTimes(1);
  });

  it('输入非空不触发（误停守卫：有字时 Esc 不停轮）', () => {
    const onStop = vi.fn();
    const { r } = mount({ running: true, onStop });
    fireEvent.change(box(r), { target: { value: '补充信息' } });
    fireEvent.keyDown(box(r), { key: 'Escape' });
    expect(onStop).not.toHaveBeenCalled();
  });

  it('非运行态 Esc 不停止', () => {
    const onStop = vi.fn();
    const { r } = mount({ running: false, onStop });
    fireEvent.keyDown(box(r), { key: 'Escape' });
    expect(onStop).not.toHaveBeenCalled();
  });

  it('斜杠面板打开时 Esc 只收面板不停轮（面板语义优先）', async () => {
    const onStop = vi.fn();
    const { r } = mount({ running: true, onStop });
    fireEvent.change(box(r), { target: { value: '/快' } });
    expect(await screen.findByRole('listbox', { name: '斜杠命令' })).toBeTruthy();
    fireEvent.keyDown(box(r), { key: 'Escape' });
    expect(screen.queryByRole('listbox', { name: '斜杠命令' })).toBeNull();
    expect(onStop).not.toHaveBeenCalled();
  });
});
