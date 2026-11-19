// 图模型属性面板接线测试（v3）：变量选择器接到 when.value + default_value 类型化 +
// antd v5 ref 形状（光标位置判据）。
//
// 为什么要有这层用例：变量选择器「插到光标处」这件事，判据面在 DOM ref 形状上
// ——antd v5 的 Input ref 暴露 `.input`（不是老版的 `.inputElement`），判错就静默
// 退化成「追加到末尾」。纯函数用例测不到这层（那是接线，不是算法）。
// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';

// 变量键表 Context 桩（批617）：判定域 AutoComplete 的候选面来自后端键表单源；
// 测试给一份与 FALLBACK 同形的保守表（agent 有三键、sys 两键）即可断言候选逻辑。
vi.mock('../../../utils/chainGraph/varKeysContext', () => ({
  useVarKeys: () => ({
    nodeKeys: {
      agent: ['output', 'output.summary', 'output.confidence'],
      tool: ['output', 'output.snippet'],
      condition: ['output.case'],
      approval: [],
      notify: [],
      execute: [],
    },
    sysVars: ['sys.input', 'sys.host'],
  }),
}));
import { GraphNodePropPanel, domNodeOf } from './PropPanels';
import type { GraphNodeVM } from '../../../utils/chainGraph';

afterEach(cleanup);

const conditionNode: GraphNodeVM = {
  id: 'n2',
  type: 'condition',
  cases: [
    { id: 'low', when: { field: 'n1.output.confidence', op: 'eq', value: 'low' } },
    { id: 'default' },
  ],
};

const upstreamNodes: GraphNodeVM[] = [
  { id: 'n1', type: 'agent', agent: 'specialists/io', instruction: 'x' },
  conditionNode,
];

function renderPanel(node: GraphNodeVM, onChange = vi.fn()): { onChange: ReturnType<typeof vi.fn> } {
  render(
    <GraphNodePropPanel
      node={node}
      nodes={upstreamNodes}
      edges={[{ from: 'n1', to: 'n2' }]}
      experts={[]}
      mcps={[]}
      onChange={onChange}
      onRename={() => {}}
    />,
  );
  return { onChange };
}

describe('when.value 的变量选择器接线', () => {
  it('条件节点的每个可编辑 case 都有变量选择器（default 兜底 case 没有）', () => {
    renderPanel(conditionNode);
    // 变量选择器是 antd Select，占位文案渲染在 selection-placeholder 里（不是 input placeholder）
    expect(screen.getAllByText('插入变量（上游节点产出 / 系统变量）').length).toBe(1);
  });

  it('没有可编辑 case 时不出变量选择器', () => {
    renderPanel({ id: 'n3', type: 'condition', cases: [{ id: 'default' }] });
    expect(screen.queryAllByText('插入变量（上游节点产出 / 系统变量）').length).toBe(0);
  });

  it('判定值输入框存在（变量插进去的落点）', () => {
    renderPanel(conditionNode);
    expect(screen.getByPlaceholderText('值（in/contains 用逗号分隔）')).toBeTruthy();
  });
});

describe('antd v5 ref 形状 ⇒ 能拿到光标位置', () => {
  it('Input ref（.input）能解析出 DOM 节点', () => {
    const input = document.createElement('input');
    expect(domNodeOf({ current: { input } })).toBe(input);
  });

  it('TextArea ref（.resizableTextArea.textArea）能解析出 DOM 节点', () => {
    const ta = document.createElement('textarea');
    expect(domNodeOf({ current: { resizableTextArea: { textArea: ta } } })).toBe(ta);
  });

  it('空 ref / 认不出的形状 ⇒ null（退化成追加到末尾，不崩）', () => {
    expect(domNodeOf({ current: null })).toBeNull();
    expect(domNodeOf({ current: {} })).toBeNull();
  });
});

describe('default_value 类型化面板', () => {
  it('on_error=default-value 时出类型选择（字符串/数字/布尔）', () => {
    renderPanel({ id: 'n4', type: 'agent', agent: 'x', instruction: 'y', on_error: 'default-value' });
    expect(screen.getByText('字符串')).toBeTruthy();
  });

  it('不是 default-value 策略时不露出默认值编辑面', () => {
    renderPanel({ id: 'n4', type: 'agent', agent: 'x', instruction: 'y' });
    expect(screen.queryByText('字符串')).toBeNull();
  });
});

// 批617：判定域从自由 Input 升级为 AutoComplete（候选=上游节点×权威键表+系统变量）。
// 候选集算法由 whenOptions.test.ts 全量钉住；这里钉**接线形态**：控件已是 combobox
// （可下拉）而非裸 textbox——此前是自由文本，typo 要等运行期「变量未解析」才显形。
// （jsdom 下 rc-select 下拉展开不可靠，仓内无先例；不在此断言下拉项，避免脆测。）
describe('判定域 AutoComplete（批617）', () => {
  it('判定域控件是 combobox 形态且显示当前值', () => {
    renderPanel(conditionNode);
    const input = screen.getByDisplayValue('n1.output.confidence') as HTMLInputElement;
    expect(input.getAttribute('role')).toBe('combobox');
    expect(input.className).toContain('ant-select-selection-search-input');
  });
});
