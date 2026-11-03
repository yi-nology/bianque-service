// 内置工作流卡（批次一百七十四挂账清偿）：fault/patrol 等引擎代码流以只读卡态在工作流
// 面显形——它们是会话入口自动路由的引擎编排（非画布链，不可编辑），如实标注防止
// 「为什么列表里没有巡检链」的误导。定时任务计数与跳转复用 automation 清单视图。
import { App as AntApp, Button, Card, Space, Tag, Typography } from 'antd';
import { ClockCircleOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { useState } from 'react';
import type { AutomationView } from '../../types/api';
import { createSession } from '../../api/sessions';
import { useAssetNav } from '../../store/assetNavStore';
import { useCreateSessionStore } from '../../store/createSessionStore';
import { errMsg } from '../../api/client';

export interface BuiltinFlowDef {
  entry: string;
  name: string;
  desc: string;
  // action=compose 人工语义卡：入口=「新会话」表单弹窗（意图路由决定业务类型）；
  // action=launch 机器语义卡：以机器 entry 直建一次会话（预置输入+本机），与自动化
  // 立即执行同语义。批次一百七十七。
  action: 'compose' | 'launch';
  launchInput?: string;
}

// 引擎内置流（三平面勘探在案：fault/patrol=代码流非链；编排定义在 scheduler，
// 无画布不可编辑）。query=轻量单问快答；healthcheck=主机/K8s 只读体检。
export const BUILT_IN_FLOWS: BuiltinFlowDef[] = [
  { entry: 'incident', name: '报障诊断', desc: '故障链：症状定位 → 证据采集 → 结论合议 → 处置建议，审批闸门全程生效', action: 'compose' },
  // 场景卡（批次二百七十）：引擎既有场景流的直达入口，launchInput 命中目标流 route_keywords
  // 确定性路由（golden 锁），与报障诊断同用 incident 入口（entry 不锁死目标，input 意图路由决定）。
  { entry: 'incident', name: '根因分析', desc: '问题根因深挖与归因（为什么/原因分析），产出根因结论', action: 'launch', launchInput: '根因分析：深入分析问题根本原因并给出结论' },
  { entry: 'incident', name: '日志分析', desc: '日志域分析：journal/dmesg/应用日志检索解读、时间线还原（全面排障走报障诊断）', action: 'launch', launchInput: '日志分析：检索并解读近期系统日志' },
  { entry: 'incident', name: '性能调优', desc: '性能瓶颈定位与调优建议（CPU/内存/IO/负载）；执行需审批', action: 'launch', launchInput: '性能调优：分析系统性能瓶颈并给出调优建议' },
  { entry: 'incident', name: '安全审计', desc: '安全基线与合规核查、入侵痕迹排查（SSH/提权/漏洞/等保）', action: 'launch', launchInput: '安全基线审计：核查主机安全合规与入侵痕迹' },
  { entry: 'patrol', name: '例行巡检', desc: '多域确定性检查 + 分析器结论；全域编排版见包链 workflow/system-patrol', action: 'launch', launchInput: '执行例行巡检：负载、磁盘、内存与安全日志' },
  { entry: 'query', name: '快速查询', desc: '轻量单问快答，不出全域诊断报告', action: 'compose' },
  { entry: 'healthcheck', name: '健康检查', desc: '主机 / K8s 集群只读体检', action: 'launch', launchInput: '执行本机健康检查' },
];

export function BuiltinFlowsStrip({
  automations,
  onOpenSchedules,
}: {
  automations: AutomationView[];
  onOpenSchedules: () => void;
}) {
  const { message } = AntApp.useApp();
  const openCreate = useCreateSessionStore((s) => s.openWith);
  const openSession = useAssetNav((s) => s.openSession);
  const [launching, setLaunching] = useState<string | null>(null);

  const launch = (f: BuiltinFlowDef) => {
    if (!f.launchInput) return;
    setLaunching(f.entry);
    // host 显式传 localhost：空 host=无显式目标会进目标反问（target_pending），与
    // 「立即发起（本机）」按钮语义不符——215 真机实弹抓到（批次一百七十七追加）。
    void createSession(f.launchInput, 'localhost', f.entry)
      .then((r) => {
        message.success('已发起，正在分诊');
        openSession(r.session_id);
      })
      .catch((e) => message.error(errMsg(e, '发起失败')))
      .finally(() => setLaunching(null));
  };
  return (
    <Card
      size="small"
      title={
        <Typography.Text style={{ fontSize: 13 }}>
          内置工作流
          <Typography.Text type="secondary" style={{ fontSize: 11, marginLeft: 8 }}>
            引擎代码流（非画布编排，随会话入口自动路由）——自定义画布工作流见下表
          </Typography.Text>
        </Typography.Text>
      }
    >
      {/* 内置流程卡栅格（批次四百六十九）：
          缺陷本体：Row/Col 固定 md={6}（1/4 宽）⇒ 1280px 视口下每卡仅 ~150px，
          而标题「故障诊断」（4 字）+「内置·代码流」标签并排占满一行 ⇒ **标题被 antd
          逐字竖排**（实弹：「故/障/诊/断」四行），且描述被挤成窄条。
          ⇒ 改 flex 自适应栅格（基准 240px）：宽视口 3 列、窄视口 2/1 列，
             标题与标签不再被挤到竖排。 */}
      <div className="bq-flow-grid">
        {BUILT_IN_FLOWS.map((f) => {
          const schedules = automations.filter((a) => a.entry === f.entry && a.enabled).length;
          return (
            <div className="bq-flow-cell" key={f.entry}>
              {/* 等高 + 底部按钮行对齐（批次四百四五十）：各内置流程的描述长短不一
                  （有的两行、有的三行）⇒ 卡体等高后底部按钮行错位 ⇒ body 撑满 +
                  按钮行 `marginTop:'auto'` 贴底。 */}
              <Card
                size="small"
                style={{ height: '100%', display: 'flex', flexDirection: 'column' }}
                styles={{ body: { flex: 1, display: 'flex', flexDirection: 'column' } }}
              >
                <Space direction="vertical" size={4} style={{ width: '100%' }}>
                  {/* 标题行：标题不换行（nowrap）+ 标签可收缩 ⇒ 窄列下标题保持
                      整词一行，标签被压缩而不是把标题挤成竖排。 */}
                  <Space size={6} style={{ width: '100%', flexWrap: 'nowrap' }}>
                    <b style={{ fontSize: 13, whiteSpace: 'nowrap', flexShrink: 0 }}>{f.name}</b>
                    <Tag
                      color="default"
                      style={{ marginInlineEnd: 0, fontSize: 11, lineHeight: '16px', minWidth: 0, overflow: 'hidden' }}
                    >
                      内置 · 代码流
                    </Tag>
                  </Space>
                  <Typography.Text type="secondary" style={{ fontSize: 11 }}>{f.desc}</Typography.Text>
                  <Space size={8} wrap style={{ marginTop: 'auto' }}>
                    <Button
                      size="small"
                      type="link"
                      style={{ padding: 0, height: 20 }}
                      icon={<ClockCircleOutlined />}
                      onClick={onOpenSchedules}
                    >
                      定时任务 {schedules} 个
                    </Button>
                    {f.action === 'launch' ? (
                      <Button
                        size="small"
                        type="link"
                        style={{ padding: 0, height: 20 }}
                        icon={<ThunderboltOutlined />}
                        loading={launching === f.entry}
                        onClick={() => launch(f)}
                      >
                        立即发起（本机）
                      </Button>
                    ) : (
                      <Button
                        size="small"
                        type="link"
                        style={{ padding: 0, height: 20 }}
                        icon={<ThunderboltOutlined />}
                        onClick={openCreate}
                      >
                        发起新建
                      </Button>
                    )}
                  </Space>
                </Space>
              </Card>
            </div>
          );
        })}
      </div>
    </Card>
  );
}
