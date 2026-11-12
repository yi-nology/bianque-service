// Segmented 选中态两层分辨（2026-11-12 实弹；D2 缺陷报告**撤回**的判定性记录）：
// 真机曾用 query dom 读 outerHTML，见 `checked=""` 恒停首项而选中 class 已切 ⇒ 误报
//「a11y 错位」。判定：React 对受控 radio **只维护 DOM property、不回写 attribute** ⇒
// outerHTML 序列化的 checked 是首次渲染的静态残留，**不代表真选中态**（读屏读
// accessibility tree/property，那层正确）。本测试钉住两层事实，防后人再把 attribute
// 残留误报成缺陷：① property 层（input:checked）必须跟随选中项；② attribute 层
// 恒首项（该残留是 React 普遍行为，非 bug）。
// @vitest-environment jsdom
import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { useState } from 'react';
import { Segmented } from 'antd';

function Harness() {
  const [v, setV] = useState('stream');
  return (
    <Segmented
      size="small"
      value={v}
      onChange={(nv) => setV(nv as string)}
      options={[
        { label: '流式', value: 'stream' },
        { label: '树形', value: 'tree' },
        { label: '思维流', value: 'thoughts' },
      ]}
    />
  );
}

describe('Segmented 选中态：property 跟随 + attribute 残留的两层判定（D2 撤回记录）', () => {
  afterEach(() => cleanup());

  it('初始态：checked 落在首项且与 selected 同项', () => {
    render(<Harness />);
    const sel = document.querySelector('.ant-segmented-item-selected');
    expect(sel?.textContent).toContain('流式');
    const checked = document.querySelector('input[type=radio]:checked');
    expect(checked?.closest('.ant-segmented-item')).toBe(sel);
  });

  it('切到第 2/3 项后：checked 跟随（不得恒停首项）', () => {
    render(<Harness />);
    fireEvent.click(screen.getByText('树形'));
    let sel = document.querySelector('.ant-segmented-item-selected');
    expect(sel?.textContent).toContain('树形');
    let checked = document.querySelector('input[type=radio]:checked');
    expect(checked?.closest('.ant-segmented-item')).toBe(sel);

    // 判定性证据（D2 真机观察的分辨）：序列化 HTML 的 checked **attribute** 是否跟随。
    // React 对受控 radio 只维护 DOM property（outerHTML/innerHTML 反映 attribute）——
    // 若此处 attribute 恒首项而 property 跟随，则真机 outerHTML 的「分裂」是 React
    // 普遍行为（attribute 残留），不是选中态错位（读屏读 accessibility tree，不读残留 attribute）。
    fireEvent.click(screen.getByText('思维流'));
    const html = document.querySelector('.ant-segmented')?.innerHTML ?? '';
    const attrChecks = [...html.matchAll(/<input[^>]*checked[^>]*>/g)].map((m) => m[0]);
    const propChecked = document.querySelector('input[type=radio]:checked');
    // property 层（真选中态）必须在思维流项
    expect(propChecked?.closest('.ant-segmented-item')?.textContent).toContain('思维流');
    // attribute 层若恒首项 ⇒ 证实「真机 outerHTML 分裂」= attribute 残留假象（本断言钉住该判定）
    const attrOnFirst = attrChecks.some((t) => t.includes('checked=""'));
    expect(attrOnFirst).toBe(true);

    fireEvent.click(screen.getByText('思维流'));
    sel = document.querySelector('.ant-segmented-item-selected');
    expect(sel?.textContent).toContain('思维流');
    checked = document.querySelector('input[type=radio]:checked');
    expect(checked?.closest('.ant-segmented-item')).toBe(sel);
  });
});
