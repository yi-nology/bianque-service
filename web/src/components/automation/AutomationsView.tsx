// 定时任务页（spec 2026-09-11-automation；批610 卡片化，批616 打磨）：状态筛选胶囊四态
// （全部/运行中/已暂停/已完结/失败，基于 status 单源）；卡片承载标题/指令摘要/状态胶囊/
// 调度摘要/下次运行（批616 相对时间「3 小时后」，过期回退绝对时间）；立即运行在途 spinner
// （批616：此前点击到跳会话之间无任何反馈）；操作收敛进「更多」Dropdown。新建/编辑页内
// 切 AutomationEditView，深链 #/workflows?tab=schedules&edit=<id> 直达。
// 数据面：workflowsStore（mount 无 loaded 则 loadAll；写操作 refreshAll 全量重拉）。
import {
  App as AntApp, Button, Card, Dropdown, Segmented, Space, Spin, Tag, Tooltip, Typography,
} from 'antd';
import {
  CaretRightOutlined, ClockCircleOutlined, DownOutlined, MoreOutlined, PlusOutlined, ReloadOutlined,
} from '@ant-design/icons';
import { useEffect, useMemo, useState } from 'react';
import * as autoApi from '../../api/automations';
import type { AutomationView } from '../../types/api';
import { useWorkflowsStore } from '../../store/workflowsStore';
import { useAssetNav } from '../../store/assetNavStore';
import { errMsg } from '../../api/client';
import { confirmOnDisable } from '../shared/confirmOnDisable';
import { AUTOMATION_STATUS_TAG, entryPlain } from '../../utils/vocab';
import { fmtDateTime } from '../../utils/datetime';
import { summarizeAutomationSchedule } from '../../utils/scheduleRule';
import { describeCron } from '../../utils/cron';
import { fmtRelativeFuture } from '../../utils/datetime';
import { useWorkflowEditId } from '../workflows/workflowTab';
import { useAutomationDraftStore } from '../../store/automationDraftStore';
import { AutomationEditView } from './AutomationEditView';
import { AUTOMATION_TEMPLATES } from './automationTemplates';
import { BianqueEmpty } from '../shared/BianqueEmpty';

type StatusFilter = 'all' | 'active' | 'paused' | 'completed' | 'failed';

// 模块级运行中集合（批610）：防连点跨卡片共享——trigger 请求在途时重复点击直接忽略，
// 成功/失败后移除；后端 duplicate 语义经 errMsg 原样透出（toast 提示）。
const runningNow = new Set<string>();

export function AutomationsView() {
  const { message, modal } = AntApp.useApp();
  const [editId, setEditId] = useWorkflowEditId();
  const [creating, setCreating] = useState(false);
  // 建议卡/链触发器草稿在途：进入新建编辑页（AutomationEditView mount 消费预填后 clear）。
  const draftExists = useAutomationDraftStore((s) => s.draft !== null);
  const showDraft = useAutomationDraftStore((s) => s.show);
  useEffect(() => {
    if (draftExists) setCreating(true);
  }, [draftExists]);
  // 状态筛选胶囊（批610 四态，status 单源；不再用 enabled 布尔）
  const [statusFilter, setStatusFilter] = useState<StatusFilter>('all');
  // 立即运行在途镜像（批616）。⚠️ 必须声明在「切编辑页早退」之前：hooks 顺序固定，
  // 早退后新增 hook = 列表→编辑页切换时少跑 hook ⇒ React「Rendered fewer hooks」崩。
  const [runPending, setRunPending] = useState<string[]>([]);

  const automations = useWorkflowsStore((s) => s.automations);
  const loading = useWorkflowsStore((s) => s.loading);
  const loaded = useWorkflowsStore((s) => s.loaded);
  const loadAll = useWorkflowsStore((s) => s.loadAll);
  const refreshAll = useWorkflowsStore((s) => s.refreshAll);
  const openSession = useAssetNav((s) => s.openSession);

  useEffect(() => {
    if (!loaded) void loadAll();
  }, [loaded, loadAll]);

  const counts = useMemo(() => {
    const c: Record<Exclude<StatusFilter, 'all'>, number> = { active: 0, paused: 0, completed: 0, failed: 0 };
    for (const a of automations) {
      if (a.status === 'active') c.active += 1;
      else if (a.status === 'paused') c.paused += 1;
      else if (a.status === 'completed') c.completed += 1;
      else if (a.status === 'failed') c.failed += 1;
    }
    return c;
  }, [automations]);

  const filtered = useMemo(
    () => (statusFilter === 'all' ? automations : automations.filter((a) => a.status === statusFilter)),
    [automations, statusFilter],
  );

  // ── 页内编辑视图（新建=本地态不占 edit 参；编辑=hash edit 参驱动，深链可直达/后退）──
  if (creating || editId) {
    return (
      <AutomationEditView
        editingId={editId}
        onExit={() => {
          setCreating(false);
          if (editId) setEditId(null);
        }}
      />
    );
  }

  const runNow = (a: AutomationView) => {
    if (runningNow.has(a.id)) return;
    runningNow.add(a.id);
    // 在途镜像（批616）：Set 是同步去重，state 镜像驱动 spinner——点击立刻有视觉反馈。
    setRunPending((p) => (p.includes(a.id) ? p : [...p, a.id]));
    void autoApi
      .triggerAutomation(a.id)
      .then((res) => {
        message.success('已触发，正在编排');
        void refreshAll();
        openSession(res.session_id);
      })
      .catch((e) => message.error(errMsg(e, '触发失败'))) // duplicate/状态冲突：后端文案原样透出
      .finally(() => {
        runningNow.delete(a.id);
        setRunPending((p) => p.filter((x) => x !== a.id));
      });
  };

  const toggle = (a: AutomationView, enabled: boolean) => {
    const apply = () =>
      void autoApi
        .setAutomationEnabled(a.id, enabled)
        .then(() => {
          message.success(enabled ? `已启用「${a.title}」` : `已暂停「${a.title}」（已挂任务到点自动丢弃）`);
          void refreshAll();
        })
        .catch((e) => message.error(errMsg(e, '操作失败')));
    confirmOnDisable(modal, enabled, {
      title: `暂停「${a.title}」？`,
      content: '暂停后不再到点触发；历史保留，可随时恢复。',
      okText: '暂停',
    }, apply);
  };

  const remove = (a: AutomationView) => {
    modal.confirm({
      title: `删除「${a.title}」？`,
      content: '规则将被删除（运行历史保留可追溯）。此操作不可恢复。',
      okText: '删除',
      okButtonProps: { danger: true },
      cancelText: '取消',
      onOk: () =>
        void autoApi
          .deleteAutomation(a.id)
          .then(() => {
            message.success('已删除');
            void refreshAll();
          })
          .catch((e) => message.error(errMsg(e, '删除失败'))),
    });
  };

  const statusMeta = (a: AutomationView) =>
    AUTOMATION_STATUS_TAG[a.status] ?? { color: 'default', label: a.status || '未知' };

  const openEdit = (a: AutomationView) => setEditId(a.id);

  return (
    <div style={{ flex: 1, overflowY: 'auto', padding: '12px 16px' }}>
      <Space direction="vertical" size={10} style={{ width: '100%' }}>
        {/* 教育文案收敛为一行次级文字（批616）：治理承诺保留，不再占一整个 Alert 框 */}
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          到点自动创建会话（报障/巡检/查询/工作流）；编排、风险守门与审批链与手动发起完全一致——高危变更仍需人工批准。调度按服务器本地时区。
        </Typography.Text>
        <Space wrap>
          <Button type="primary" icon={<PlusOutlined />} onClick={() => setCreating(true)}>
            新建定时任务
          </Button>
          {/* 从模板新建（批620）：非空列表的模板入口——经草稿预填进编辑页，人工确认后才保存 */}
          <Dropdown
            trigger={['click']}
            menu={{
              items: AUTOMATION_TEMPLATES.map((t) => ({ key: t.key, label: t.title })),
              onClick: ({ key }) => {
                const t = AUTOMATION_TEMPLATES.find((x) => x.key === key);
                if (t) showDraft(t.draft);
              },
            }}
          >
            <Button icon={<DownOutlined />}>从模板新建</Button>
          </Dropdown>
          <Button icon={<ReloadOutlined />} onClick={() => void refreshAll()}>
            刷新
          </Button>
          <Segmented<StatusFilter>
            size="small"
            value={statusFilter}
            onChange={(v) => setStatusFilter(v)}
            options={[
              { label: `全部 ${automations.length}`, value: 'all' },
              { label: `运行中 ${counts.active}`, value: 'active' },
              { label: `已暂停 ${counts.paused}`, value: 'paused' },
              { label: `已完结 ${counts.completed}`, value: 'completed' },
              { label: `失败 ${counts.failed}`, value: 'failed' },
            ]}
          />
        </Space>
        <Spin spinning={loading && !loaded}>
          {filtered.length === 0 ? (
            <div style={{ padding: '24px 8px' }}>
              <div style={{ display: 'grid', placeItems: 'center', gap: 4, marginBottom: automations.length === 0 ? 16 : 0 }}>
                <BianqueEmpty />
                <Typography.Text type="secondary">
                  {automations.length === 0 ? '还没有定时任务——从模板开始，或点「新建定时任务」' : '该状态下暂无定时任务'}
                </Typography.Text>
              </div>
              {/* 模板目录（批618，对标 ZCode 模板区）：空态一键预填，人工确认后才保存 */}
              {automations.length === 0 && (
                <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(250px, 1fr))', gap: 10 }}>
                  {AUTOMATION_TEMPLATES.map((t) => (
                    <Card
                      key={t.key}
                      size="small"
                      hoverable
                      data-testid="automation-template"
                      styles={{ body: { padding: '10px 12px' } }}
                      onClick={() => showDraft(t.draft)}
                    >
                      <Space direction="vertical" size={4}>
                        <b style={{ fontSize: 13 }}>{t.title}</b>
                        <Typography.Text type="secondary" style={{ fontSize: 12 }}>{t.summary}</Typography.Text>
                        <Tag icon={<ClockCircleOutlined />} color="blue" style={{ marginInlineEnd: 0, width: 'fit-content' }}>
                          {describeCron(t.draft.cron_hint) ?? t.draft.cron_hint}
                        </Tag>
                      </Space>
                    </Card>
                  ))}
                </div>
              )}
            </div>
          ) : (
            <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(340px, 1fr))', gap: 10 }}>
              {filtered.map((a) => {
                const st = statusMeta(a);
                const isActive = a.status === 'active';
                return (
                  <Card
                    key={a.id}
                    size="small"
                    styles={{ body: { padding: '10px 12px' } }}
                  >
                    <Space direction="vertical" size={6} style={{ width: '100%' }}>
                      {/* 标题行：状态胶囊 + 标题 + 团队/全局 + 操作 */}
                      <Space size={6} style={{ width: '100%', justifyContent: 'space-between' }}>
                        <Space size={6} wrap>
                          <Tag color={st.color} style={{ marginInlineEnd: 0 }}>{st.label}</Tag>
                          <b style={{ fontSize: 13 }}>{a.title}</b>
                          {a.team_id ? (
                            <Tooltip title="团队规则：本队成员可管理，到点产出的会话归属该团队">
                              <Tag color="geekblue" style={{ fontSize: 11, lineHeight: '16px' }}>团队 {a.team_id}</Tag>
                            </Tooltip>
                          ) : (
                            <Tooltip title="全局规则：仅管理员可管理，产出的会话为全局机器会话">
                              <Tag style={{ fontSize: 11, lineHeight: '16px' }}>全局</Tag>
                            </Tooltip>
                          )}
                        </Space>
                        <Space size={2}>
                          <Tooltip title={isActive ? '立即运行一拍' : '非运行中状态也可手动补一拍'}>
                            <Button
                              size="small"
                              type="text"
                              icon={<CaretRightOutlined />}
                              loading={runPending.includes(a.id)}
                              aria-label="立即运行"
                              onClick={() => runNow(a)}
                            />
                          </Tooltip>
                          <Dropdown
                            trigger={['click']}
                            menu={{
                              items: [
                                a.status === 'active'
                                  ? { key: 'pause', label: '暂停', onClick: () => toggle(a, false) }
                                  : {
                                      key: 'resume',
                                      label: a.status === 'failed' ? '重启（清失败留痕）' : '恢复',
                                      disabled: a.status === 'completed',
                                      onClick: () => toggle(a, true),
                                    },
                                { key: 'edit', label: '编辑', onClick: () => openEdit(a) },
                                { key: 'delete', label: '删除', danger: true, onClick: () => remove(a) },
                              ],
                            }}
                          >
                            <Button size="small" type="text" icon={<MoreOutlined />} aria-label="更多操作" />
                          </Dropdown>
                        </Space>
                      </Space>
                      {/* 指令摘要（~80 字截断） */}
                      <Typography.Text type="secondary" style={{ fontSize: 12 }} ellipsis={{ tooltip: a.input }}>
                        {(a.input || '').length > 80 ? `${a.input.slice(0, 80)}…` : a.input || '（无指令）'}
                      </Typography.Text>
                      {/* 失败留痕（批608 last_error）：失败卡显形错误，不静默 */}
                      {a.status === 'failed' && a.last_error && (
                        <Typography.Text type="danger" style={{ fontSize: 12 }} ellipsis={{ tooltip: a.last_error }}>
                          {a.last_error}
                        </Typography.Text>
                      )}
                      {/* 调度摘要 + 目标/入口 */}
                      <Space size={6} wrap>
                        <Tooltip title={a.schedule_rule ? 'schedule_rule 权威调度（cron 为兼容展示）' : ''}>
                          <Tag icon={<ClockCircleOutlined />} color="blue" style={{ cursor: 'default', marginInlineEnd: 0 }}>
                            {summarizeAutomationSchedule(a)}
                          </Tag>
                        </Tooltip>
                        <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                          {entryPlain(a.entry, '巡检')}
                          {a.cluster ? ` @ K8s·${a.cluster}` : a.host ? ` @ ${a.host}` : ' @ localhost'}
                        </Typography.Text>
                      </Space>
                      {/* 底部簿记：下次运行 / 已跑次数 / 最近会话 */}
                      <Space size={12} wrap style={{ fontSize: 11 }}>
                        <Tooltip title={a.next_run_at ? `绝对时间 ${fmtDateTime(a.next_run_at)}` : ''}>
                          <Typography.Text type="secondary">
                            下次运行：
                            {a.status === 'active' && a.next_run_at
                              ? fmtRelativeFuture(a.next_run_at) || fmtDateTime(a.next_run_at)
                              : '—'}
                          </Typography.Text>
                        </Tooltip>
                        <Typography.Text type="secondary">
                          已跑 {a.run_count}
                          {a.max_runs > 0 ? ` / ${a.max_runs}` : ''} 次
                        </Typography.Text>
                        {a.last_session_id && (
                          <Button
                            size="small"
                            type="link"
                            style={{ padding: 0, height: 16, fontSize: 11 }}
                            onClick={() => openSession(a.last_session_id)}
                          >
                            最近会话
                          </Button>
                        )}
                      </Space>
                    </Space>
                  </Card>
                );
              })}
            </div>
          )}
        </Spin>
      </Space>
    </div>
  );
}
