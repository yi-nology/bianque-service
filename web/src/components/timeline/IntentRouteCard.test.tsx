// 意图路由卡组件测试（批次二百四十一补位：track 徽标显形；该卡此前只有 VM 层用例）。
// render 查询器默认作用 baseElement=document.body——同文件多用例须显式 cleanup 防残留串扰。
// @vitest-environment jsdom
import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, render } from '@testing-library/react';
import { IntentRouteCard } from './IntentRouteCard';

const base = { target: 'specialists/io-analysis', priority: 'P2', source: 'keyword', reason: '命中「IO」', question: '' };

afterEach(cleanup);

describe('IntentRouteCard 轨道徽标', () => {
  it('track=deterministic → 「确定性轨」Tag；track=general → 「通用轨」Tag', () => {
    expect(render(<IntentRouteCard {...base} track="deterministic" />).getByText('确定性轨')).toBeTruthy();
    expect(render(<IntentRouteCard {...base} track="general" />).getByText('通用轨')).toBeTruthy();
  });

  it('无 track（批 196 前存量/异常 payload）不出徽标不报错；未知值原样显形', () => {
    const none = render(<IntentRouteCard {...base} />);
    expect(none.queryByText('确定性轨')).toBeNull();
    expect(none.queryByText('通用轨')).toBeNull();
    expect(render(<IntentRouteCard {...base} track="gray" />).getByText('gray')).toBeTruthy();
  });
});
