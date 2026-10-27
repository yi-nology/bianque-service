// @vitest-environment jsdom
//
// 可见性口径守卫（批次四百五十四）：团队私有链**不能**对外嵌入。
//
// 判据打在**服务端同一份口径**上（ChainSvc.List 对非 admin viewer 用
// TeamRowsVisible 过滤团队行 ⇒ 只有 team_id 为空的链对外可见）⇒
// 这条一旦漂移（服务端改了过滤规则而前端没跟上），这里是唯一能提前报警的地方。
import { describe, expect, it } from 'vitest';
import { chainEmbeddable } from './extapiEmbed';

describe('工作流可对外嵌入判定', () => {
  it('平台全局链（team_id 空）可嵌入', () => {
    expect(chainEmbeddable('')).toBe(true);
    expect(chainEmbeddable(undefined)).toBe(true);
    expect(chainEmbeddable('   ')).toBe(true);
  });

  it('团队私有链不可嵌入', () => {
    expect(chainEmbeddable('team-abc')).toBe(false);
  });
});
