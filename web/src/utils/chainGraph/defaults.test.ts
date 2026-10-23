// 新建链默认形态 + 运行态 case id 保留（批次四百二十一）——两条用户可感知的判据。
import { describe, expect, it } from 'vitest';

import { templateGraphSpec, validateGraphSpec } from './index';
import { chainRunStates } from '../chainRuntime';
import type { WireEvent } from '../../types/domain';

describe('新建链默认形态（修「客户端全绿但服务端必拒 400」的死路）', () => {
  it('出厂模板是 **v3 图模型**（不是 v2 树模型）', () => {
    const spec = templateGraphSpec('workflow/custom/x', '我的工作流', '示例');
    expect(spec.version).toBe(3);
    expect(spec.nodes?.length ?? 0).toBeGreaterThan(0);
    expect(spec.edges?.length ?? 0).toBeGreaterThan(0);
    // v2 树面恒空（单表示）。
    expect(spec.steps ?? []).toHaveLength(0);
  });

  it('出厂模板**通过图级校验**（含批次四百二十新增的死边规则）', () => {
    // ⭐ 这条钉住「新建即可保存」：v2 出厂模板会被服务端阻断（v2 已退役）⇒
    // 用户点保存必 400；v3 模板若含死边（case 无出边 / fail-branch 无 fail 边）
    // 同样存不进去 ⇒ 出厂模板必须**零问题**。
    const spec = templateGraphSpec('workflow/custom/x', '我的工作流', '示例');
    expect(validateGraphSpec(spec)).toEqual([]);
  });
});

describe('运行态：condition 命中的 case id 不被丢弃', () => {
  const ev = (id: number, payload: Record<string, unknown>): WireEvent =>
    ({ id, type: 'chain_node', payload }) as unknown as WireEvent;

  it('图模型下 branch=case id 原样保留（此前只认 then/else ⇒ 被静默丢弃）', () => {
    const states = chainRunStates([
      ev(1, { path: 'n1', node_type: 'condition', status: 'succeeded', branch: 'low' }),
    ]);
    // ⭐ 断言的是「case id 原样保留」——v2 时代只认 'then'/'else'，图模型的
    // case id（形如 low / default）会被静默扔掉 ⇒ 用户看不出走了哪条边。
    expect(states.n1?.branch).toBe('low');
  });

  it('v2 的 then/else 仍保留（兼容面不破）', () => {
    const states = chainRunStates([
      ev(1, { path: 'n1', node_type: 'condition', status: 'succeeded', branch: 'then' }),
    ]);
    expect(states.n1?.branch).toBe('then');
  });

  it('无 branch 的事件不产生 branch 字段（不猜）', () => {
    const states = chainRunStates([ev(1, { path: 'n1', node_type: 'agent', status: 'succeeded' })]);
    expect(states.n1?.branch).toBeUndefined();
  });
});
