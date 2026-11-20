// 新建链默认形态（批次四百二十一）——两条用户可感知的判据。
// （运行态 case id 保留用例已随 chainRuntime 删除迁至 components/chains/graphRunStates.test.ts）
import { describe, expect, it } from 'vitest';

import { templateGraphSpec, validateGraphSpec } from './index';

describe('新建链默认形态（修「客户端全绿但服务端必拒 400」的死路）', () => {
  it('出厂模板是 **v3 图模型**（不是 v2 树模型）', () => {
    const spec = templateGraphSpec('workflow/custom/x', '我的工作流', '示例');
    expect(spec.version).toBe(3);
    expect(spec.nodes?.length ?? 0).toBeGreaterThan(0);
    expect(spec.edges?.length ?? 0).toBeGreaterThan(0);
  });

  it('出厂模板**通过图级校验**（含批次四百二十新增的死边规则）', () => {
    // ⭐ 这条钉住「新建即可保存」：v2 出厂模板会被服务端阻断（v2 已退役）⇒
    // 用户点保存必 400；v3 模板若含死边（case 无出边 / fail-branch 无 fail 边）
    // 同样存不进去 ⇒ 出厂模板必须**零问题**。
    const spec = templateGraphSpec('workflow/custom/x', '我的工作流', '示例');
    expect(validateGraphSpec(spec)).toEqual([]);
  });
});

