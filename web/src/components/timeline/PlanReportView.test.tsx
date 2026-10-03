// 编目处方标记（批次九十五二阶段「受审执行」，jsdom）：PlanReportView 的执行步骤段按
// recommendation.change_ref 呈现「编目处方 · <slug>」Tag；无 change_ref 且执行类
// @vitest-environment jsdom
// 处方呈现「未编目」——审批人一眼分辨命令本体来自受审编目还是模型自由生成。
import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { PlanReportView } from './PlanReportView';

const curatedReport = JSON.stringify({
  agent_name: '自愈方案Agent',
  conclusion: 'sysctl 调参',
  recommendation: {
    action: 'tune',
    steps: ['sysctl -w kernel.printk=4 4 1 7'],
    requires_execution: true,
    requires_approval: true,
    change_ref: 'sysctl-kv-tune',
  },
  request_type: 'tune',
  confidence: 'high',
  summary: '编目调参方案',
});

const adhocReport = JSON.stringify({
  agent_name: '自愈方案Agent',
  conclusion: '重启服务',
  recommendation: {
    action: 'kill_and_restart',
    steps: ['systemctl restart nginx'],
    requires_execution: true,
    requires_approval: true,
  },
  request_type: 'restart',
  confidence: 'high',
  summary: '自由处方',
});

describe('PlanReportView 编目处方标记', () => {
  it('change_ref 在位：编目处方 Tag 带 slug', () => {
    render(<PlanReportView raw={curatedReport} />);
    expect(screen.getByText(/编目处方/)).toBeTruthy();
    expect(screen.getByText(/sysctl-kv-tune/)).toBeTruthy();
  });

  it('无 change_ref 的执行类处方：未编目 Tag', () => {
    render(<PlanReportView raw={adhocReport} />);
    expect(screen.getByText('未编目')).toBeTruthy();
  });
});
