// 定时任务编辑页（批610，AutomationFormDrawer 的页内视图升级版，对标 ZCode AutomationEditView
// 的 Settings/History 双 tab——保持 antd 风格）：新建/编辑不再是 Drawer，列表页内切换（带返回），
// 深链 #/workflows?tab=schedules&edit=<id> 可直达。调度行升级为 schedule builder
// （schedule_rule 权威，五段 cron 表达不了的「每 61 分钟/每 29 个月」由此承载），cron 表达式
// 降级为高级切换项。dirty 未保存确认只比较「用户触碰过的字段」（touched 集合，onChange 记录）。
//
// 保存语义（与后端批608 对齐）：
// - builder 形态 → 携带 schedule_rule（anchor_at=提交时刻，后端亦会重锚），cron_expr 清空；
// - cron 形态 → 只发 cron_expr、不带 schedule_rule（后端按「ScheduleRule==nil && CronExpr!=""
//   」判改回 cron-only）；
// - 一次性 → trigger_type=run_at + run_at（RFC3339）。
// 时间线建议卡入口仍走 AutomationFormDrawer（draft 预填），本页只管列表页内的新建/编辑。
import {
  App as AntApp, Alert, Button, Collapse, DatePicker, Form, Input, InputNumber, Segmented, Select,
  Space, Spin, Table, Tabs, Tag, TimePicker, Typography,
} from 'antd';
import { ArrowLeftOutlined, HistoryOutlined } from '@ant-design/icons';
import { useEffect, useMemo, useRef, useState } from 'react';
import dayjs, { type Dayjs } from 'dayjs';
import * as autoApi from '../../api/automations';
import { listCredentials } from '../../api/credentials';
import { errMsg } from '../../api/client';
import { useAuthStore } from '../../store/authStore';
import { useWorkflowsStore } from '../../store/workflowsStore';
import { useAssetNav } from '../../store/assetNavStore';
import { useExpertOptions } from '../../hooks/useExpertNames';
import { toTeamOptions, useTeamInfos } from '../../hooks/useTeamInfos';
import type { AutomationRunView, AutomationView, UpdateAutomationReq } from '../../types/api';
import {
  fromWireScheduleRule,
  humanSummaryScheduleRule,
  toWireScheduleRule,
  validateScheduleRule,
  type ScheduleRuleTS,
} from '../../utils/scheduleRule';
import { fmtDateTime, toLocalRFC3339 } from '../../utils/datetime';
import { AUTOMATION_OUTCOME_TAG, RUN_STATUS_TAG } from '../../utils/vocab';
import { switchWorkflowEdit } from '../workflows/workflowTab';

const { TextArea } = Input;

// 调度行三态：规则生成器（schedule_rule 权威）/ cron 表达式（高级）/ 一次性（run_at）。
type ScheduleMode = 'builder' | 'cron' | 'once';

const UNIT_OPTIONS = [
  { label: '分钟', value: 'minute' },
  { label: '小时', value: 'hourly' },
  { label: '日', value: 'daily' },
  { label: '周', value: 'weekly' },
  { label: '月', value: 'monthly' },
  { label: '年', value: 'yearly' },
  { label: '一次性', value: 'once' },
];

const WEEKDAY_OPTIONS = [
  { label: '周一', value: 1 }, { label: '周二', value: 2 }, { label: '周三', value: 3 },
  { label: '周四', value: 4 }, { label: '周五', value: 5 }, { label: '周六', value: 6 }, { label: '周日', value: 0 },
];
const MONTH_DAY_OPTIONS = Array.from({ length: 31 }, (_, i) => ({ label: `${i + 1}`, value: i + 1 }));
const MONTH_OPTIONS = Array.from({ length: 12 }, (_, i) => ({ label: `${i + 1} 月`, value: i + 1 }));

interface FormValues {
  title: string;
  input: string;
  entry: string;
  expert_slug?: string;
  target_kind: 'host' | 'k8s';
  host?: string;
  cluster?: string;
  policy_mode?: string;
  overlap: string;
  max_runs?: number;
  team_id?: string;
}

// shapeKey → 取值平铺（dirty 只比较用户触碰过的键）。
type Shape = Record<string, unknown>;

// initialShapeOf 从源数据（null=新建默认值）直接算 shape 快照——与组件内 shape() 的
// 布局逐键对齐（dirty 判定的锚点）。不走「setState 后回读」：同 effect 内状态未 flush，
// 回读会拿到陈旧值（setTimeout 锚点在严格测试下也不可靠）。
function initialShapeOf(src: AutomationView | null): Shape {
  if (!src) {
    return {
      title: '', input: '', entry: 'patrol', expert_slug: '',
      host: '', cluster: '', policy_mode: 'confirm', overlap: 'skip',
      max_runs: 0, team_id: '',
      schedule: JSON.stringify({
        unit: 'daily', interval: 1, hour: 9, minute: 0, weekdays: [], month_days: [], months: [],
      }),
    };
  }
  const schedule =
    src.schedule_rule
      ? (() => {
          const r = fromWireScheduleRule(src.schedule_rule);
          return {
            unit: r.unit, interval: r.interval, hour: r.hour ?? 0, minute: r.minute ?? 0,
            weekdays: r.weekdays ?? [], month_days: r.month_days ?? [], months: r.months ?? [],
          };
        })()
      : src.trigger_type !== 'cron'
        ? { run_at: src.run_at || '' }
        : { cron: src.cron_expr || '' };
  return {
    title: src.title,
    input: src.input,
    entry: src.entry,
    expert_slug: src.expert_slug || '',
    host: src.cluster ? '' : src.host || '',
    cluster: src.cluster || '',
    policy_mode: src.policy_mode || 'confirm',
    overlap: src.overlap || 'skip',
    max_runs: src.max_runs ?? 0,
    team_id: src.team_id || '',
    schedule: JSON.stringify(schedule),
  };
}

export function AutomationEditView({
  editingId,
  onExit,
}: {
  /** null=新建；否则=编辑该 id（数据来自 workflowsStore，深链直达面同源） */
  editingId: string | null;
  onExit: () => void;
}) {
  const { message, modal } = AntApp.useApp();
  const automations = useWorkflowsStore((s) => s.automations);
  const loaded = useWorkflowsStore((s) => s.loaded);
  const refreshAll = useWorkflowsStore((s) => s.refreshAll);
  const openSession = useAssetNav((s) => s.openSession);
  const isAdmin = useAuthStore((s) => s.role) === 'admin';
  const teamOptions = toTeamOptions(useTeamInfos(true));
  const { experts } = useExpertOptions();
  const chains = useWorkflowsStore((s) => s.chains);

  const editing = useMemo(
    () => (editingId ? automations.find((a) => a.id === editingId) ?? null : null),
    [editingId, automations],
  );

  const [form] = Form.useForm<FormValues>();
  const [submitting, setSubmitting] = useState(false);
  const [clusters, setClusters] = useState<{ label: string; value: string }[]>([]);

  // ── 调度行状态（builder 直控，不走 antd Form——嵌套结构在 Form 里校验反而绕）──
  const [schedMode, setSchedMode] = useState<ScheduleMode>('builder');
  const [unit, setUnit] = useState('daily');
  const [interval, setInterval] = useState(1);
  const [hm, setHm] = useState<Dayjs>(dayjs().hour(9).minute(0));
  const [weekdays, setWeekdays] = useState<number[]>([]);
  const [monthDays, setMonthDays] = useState<number[]>([]);
  const [months, setMonths] = useState<number[]>([]);
  const [cronExpr, setCronExpr] = useState('');
  const [cronPreview, setCronPreview] = useState<string[]>([]);
  const [runAt, setRunAt] = useState<Dayjs | null>(null);

  // ── dirty（只比较触碰过的字段）：touched 集合 onChange 记录；shape() 平铺当前值 ──
  const touchedRef = useRef<Set<string>>(new Set());
  const initialRef = useRef<Shape>({});
  const [dirtyTick, setDirtyTick] = useState(0); // touched/shape 变化驱动重算
  const touch = (key: string) => {
    touchedRef.current.add(key);
    setDirtyTick((t) => t + 1);
  };
  const scheduleShape = (): Record<string, unknown> =>
    schedMode === 'builder'
      ? { unit, interval, hour: hm.hour(), minute: hm.minute(), weekdays, month_days: monthDays, months }
      : schedMode === 'cron'
        ? { cron: cronExpr }
        : { run_at: runAt ? toLocalRFC3339(runAt.toDate()) : '' };
  const shape = (): Shape => {
    const v = form.getFieldsValue(true);
    return {
      title: v.title ?? '',
      input: v.input ?? '',
      entry: v.entry ?? '',
      expert_slug: v.expert_slug ?? '',
      host: v.target_kind === 'host' ? (v.host ?? '') : '',
      cluster: v.target_kind === 'k8s' ? (v.cluster ?? '') : '',
      policy_mode: v.policy_mode ?? '',
      overlap: v.overlap ?? '',
      max_runs: v.max_runs ?? 0,
      team_id: v.team_id ?? '',
      schedule: JSON.stringify(scheduleShape()),
    };
  };
  const eq = (a: unknown, b: unknown) => JSON.stringify(a ?? null) === JSON.stringify(b ?? null);
  const isDirty = useMemo(() => {
    void dirtyTick; // touched/shape 变化的驱动信号
    const cur = shape();
    const init = initialRef.current;
    for (const k of touchedRef.current) {
      if (!eq(cur[k], init[k])) return true;
    }
    return false;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [dirtyTick, schedMode, unit, interval, hm, weekdays, monthDays, months, cronExpr, runAt, editingId]);

  // ── 回填（editing 变化/loaded 到位时一次）：schedule_rule 权威 → builder；否则 cron/once。
  // initial 不读刚 setState 的活状态（同 effect 内未 flush）——直接从源数据算 shape 快照。──
  const captureInitial = (src: AutomationView | null) => {
    initialRef.current = initialShapeOf(src);
    touchedRef.current = new Set();
    setDirtyTick((t) => t + 1);
  };

  useEffect(() => {
    if (!loaded) return;
    if (!editingId || !editing) return;
    form.setFieldsValue({
      title: editing.title,
      input: editing.input,
      entry: editing.entry,
      expert_slug: editing.expert_slug || undefined,
      target_kind: editing.cluster ? 'k8s' : 'host',
      host: editing.host || '',
      cluster: editing.cluster || '',
      policy_mode: editing.policy_mode || 'confirm',
      overlap: editing.overlap || 'skip',
      max_runs: editing.max_runs ?? 0,
      team_id: editing.team_id || undefined,
    });
    if (editing.schedule_rule) {
      const r = fromWireScheduleRule(editing.schedule_rule);
      setSchedMode('builder');
      setUnit(r.unit);
      setInterval(r.interval);
      setHm(dayjs().hour(r.hour ?? 0).minute(r.minute ?? 0));
      setWeekdays(r.weekdays ?? []);
      setMonthDays(r.month_days ?? []);
      setMonths(r.months ?? []);
      setCronExpr(editing.cron_expr || '');
    } else if (editing.trigger_type !== 'cron') {
      setSchedMode('once');
      setRunAt(editing.run_at ? dayjs(editing.run_at) : null);
    } else {
      setSchedMode('cron');
      setCronExpr(editing.cron_expr || '');
      fetchPreview(editing.cron_expr || '');
    }
    captureInitial(editing);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [editingId, editing, loaded]);

  // 新建态：锚 initial 一次（defaults 即初始值）。
  const anchoredCreateRef = useRef(false);
  useEffect(() => {
    if (editingId || anchoredCreateRef.current) return;
    anchoredCreateRef.current = true;
    captureInitial(null);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    void listCredentials()
      .then((r) =>
        setClusters(
          (r.credentials ?? [])
            .filter((c) => c.type === 'kubeconfig' && c.enabled)
            .map((c) => ({ label: c.name, value: c.name })),
        ),
      )
      .catch(() => setClusters([]));
  }, []);

  const fetchPreview = (expr: string) => {
    setCronPreview([]);
    if (!expr.trim()) return;
    void autoApi
      .previewCron(expr.trim())
      .then((r) => setCronPreview(r.times ?? []))
      .catch(() => {}); // 非法表达式：预览静默，提交时后端给出明确 400
  };

  // ── NL 一句话创建（治理零弱化：草稿不落库，人工确认后才提交；回填 builder/cron/once）──
  const [nlLoading, setNlLoading] = useState(false);
  const [nlText, setNlText] = useState('');
  const [nlIssues, setNlIssues] = useState<string[] | null>(null);
  const nlFill = (text: string) => {
    const trimmed = text.trim();
    if (!trimmed) return;
    setNlLoading(true);
    setNlIssues(null);
    void autoApi
      .nlDraftAutomation(trimmed)
      .then((r) => {
        if (!r.ok) {
          setNlIssues([r.message || '没能从这句话里解析出定时任务，请换个说法重试']);
          return;
        }
        form.setFieldsValue({
          title: r.title || trimmed.slice(0, 30),
          entry: r.entry || 'patrol',
          input: r.input || trimmed,
          host: r.host || '',
        });
        ['title', 'entry', 'input', 'host'].forEach(touch);
        if (r.trigger_type === 'run_at' && r.run_at) {
          setSchedMode('once');
          setRunAt(dayjs(r.run_at));
          touch('schedule');
        } else {
          // NL 抽取产出 cron_expr（无 schedule_rule）——进 cron 高级态直填，可再切 builder 微调。
          setSchedMode('cron');
          setCronExpr(r.cron_expr || '0 9 * * *');
          fetchPreview(r.cron_expr || '0 9 * * *');
          touch('schedule');
        }
        message.success('草稿已回填表单——确认修改后再提交');
      })
      .catch((e) => message.error(errMsg(e, '生成失败')))
      .finally(() => setNlLoading(false));
  };

  // ── 校验 + 提交 ──
  // 判别联合：错误文案 / 一次性 / cron / builder 规则——避免「string 哨兵 vs 对象」收窄歧义。
  type Built =
    | { kind: 'error'; message: string }
    | { kind: 'once' }
    | { kind: 'cron' }
    | { kind: 'builder'; rule: ScheduleRuleTS };

  const buildRule = (): Built => {
    if (schedMode === 'once') {
      if (!runAt) return { kind: 'error', message: '请选择触发时刻' };
      return { kind: 'once' };
    }
    if (schedMode === 'cron') {
      if (!cronExpr.trim()) return { kind: 'error', message: '填写 cron 表达式' };
      return { kind: 'cron' };
    }
    const rule: ScheduleRuleTS = {
      unit,
      interval,
      hour: hm.hour(),
      minute: hm.minute(),
      weekdays,
      month_days: monthDays,
      months,
    };
    const err = validateScheduleRule(rule);
    return err ? { kind: 'error', message: err } : { kind: 'builder', rule };
  };

  const submit = (v: FormValues) => {
    const built = buildRule();
    if (built.kind === 'error') {
      message.error(built.message);
      return;
    }
    const triggerType = built.kind === 'once' ? 'run_at' : 'cron';
    const nowAnchor = Math.floor(Date.now() / 1000);
    setSubmitting(true);
    const done = () => {
      setSubmitting(false);
      void refreshAll();
      onExit();
    };
    if (!editing) {
      const spec: autoApi.AutomationSpecReq = {
        title: v.title,
        trigger_type: triggerType,
        cron_expr: built.kind === 'cron' ? cronExpr.trim() : '',
        run_at: built.kind === 'once' && runAt ? toLocalRFC3339(runAt.toDate()) : '',
        entry: v.entry,
        input: v.input,
        host: v.target_kind === 'host' ? v.host || '' : '',
        cluster: v.target_kind === 'k8s' ? v.cluster || '' : '',
        expert_slug: v.expert_slug || '',
        overlap: v.overlap,
        max_runs: v.max_runs ?? 0,
        policy_mode: v.policy_mode || undefined,
        team_id: v.team_id || '',
        ...(built.kind === 'builder'
          ? { schedule_rule: toWireScheduleRule({ ...built.rule, anchor_at: nowAnchor }) }
          : {}),
      };
      void autoApi
        .createAutomation(spec)
        .then(() => {
          message.success('已创建，到点自动创建会话');
          done();
        })
        .catch((e) => {
          setSubmitting(false);
          message.error(errMsg(e, '保存失败'));
        });
      return;
    }
    // 编辑：部分提交语义；builder 带 schedule_rule（重锚），cron 只发 cron_expr（改回 cron-only）。
    const patch: Partial<Omit<UpdateAutomationReq, 'automation_id'>> = {
      title: v.title,
      trigger_type: triggerType,
      cron_expr: built.kind === 'cron' ? cronExpr.trim() : '',
      run_at: built.kind === 'once' && runAt ? toLocalRFC3339(runAt.toDate()) : '',
      entry: v.entry,
      input: v.input,
      host: v.target_kind === 'host' ? v.host || '' : '',
      cluster: v.target_kind === 'k8s' ? v.cluster || '' : '',
      expert_slug: v.expert_slug || '',
      overlap: v.overlap,
      max_runs: v.max_runs ?? 0,
      policy_mode: v.policy_mode || '',
      team_id: v.team_id || '',
    };
    if (built.kind === 'builder') {
      patch.schedule_rule = toWireScheduleRule({ ...built.rule, anchor_at: nowAnchor });
    }
    void autoApi
      .updateAutomation(editing.id, patch)
      .then(() => {
        message.success('已更新');
        done();
      })
      .catch((e) => {
        setSubmitting(false);
        message.error(errMsg(e, '保存失败'));
      });
  };

  // ── dirty 守卫：返回 / 切 tab ──
  const confirmDiscard = (after: () => void) => {
    if (!isDirty) {
      after();
      return;
    }
    modal.confirm({
      title: '放弃未保存的修改？',
      content: '你对定时任务的修改尚未保存，离开后修改将丢失。',
      okText: '放弃修改',
      okButtonProps: { danger: true },
      cancelText: '继续编辑',
      onOk: after,
    });
  };
  const back = () => confirmDiscard(() => {
    switchWorkflowEdit(null);
    onExit();
  });

  if (editingId && loaded && !editing) {
    return (
      <div style={{ flex: 1, overflowY: 'auto', padding: '12px 16px' }}>
        <Space direction="vertical" size={12}>
          <Button icon={<ArrowLeftOutlined />} onClick={back}>返回定时任务</Button>
          <Alert type="warning" showIcon message="该定时任务不存在或已被删除（列表可能已被他人刷新）。" />
        </Space>
      </div>
    );
  }

  const chainOptions = chains
    .filter((c) => c.enabled)
    .map((c) => ({ label: `${c.name}（${c.slug}）`, value: c.slug }));

  return (
    <div style={{ flex: 1, overflowY: 'auto', padding: '12px 16px' }}>
      <Space direction="vertical" size={12} style={{ width: '100%', maxWidth: 860 }}>
        <Space size={8}>
          <Button icon={<ArrowLeftOutlined />} onClick={back}>返回定时任务</Button>
          <Typography.Title level={5} style={{ margin: 0 }}>
            {editing ? `编辑定时任务：${editing.title}` : '新建定时任务'}
          </Typography.Title>
          {isDirty && <Tag color="orange">未保存</Tag>}
        </Space>

        <Tabs
          // 切 tab 不丢数据（Settings 表单状态在本组件内常驻）——dirty 守卫只管「返回」出口。
          items={[
            {
              key: 'settings',
              label: '设置',
              children: (
                <Form<FormValues>
                  form={form}
                  layout="vertical"
                  onFinish={submit}
                  initialValues={{
                    entry: 'patrol', target_kind: 'host', overlap: 'skip', policy_mode: 'confirm',
                  }}
                  onValuesChange={(changed) => {
                    Object.keys(changed).forEach(touch);
                  }}
                  style={{ maxWidth: 640 }}
                >
                  {/* NL 创建入口（仅新建态；治理零弱化：草稿不落库、人工确认后才提交） */}
                  {!editing && (
                    <div style={{ marginBottom: 16 }}>
                      <Space size={8} align="baseline" wrap>
                        <Typography.Text strong style={{ fontSize: 12 }}>用一句话创建</Typography.Text>
                        <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                          可跳过——生成草稿回填后可修改，人工确认后才保存；不满意可改话术重新生成
                        </Typography.Text>
                      </Space>
                      <Input.Search
                        style={{ marginTop: 4 }}
                        enterButton={nlLoading ? '生成中…' : '生成草稿'}
                        disabled={nlLoading}
                        value={nlText}
                        onChange={(e) => setNlText(e.target.value)}
                        onSearch={() => void nlFill(nlText)}
                        maxLength={1000}
                        placeholder="例：每天早上九点巡检核心机，或 10 分钟后查一次磁盘水位"
                      />
                      {nlIssues && (
                        <Alert
                          type="error" showIcon closable onClose={() => setNlIssues(null)}
                          style={{ marginTop: 6 }} message="未能生成草稿"
                          description={
                            <ul style={{ margin: 0, paddingLeft: 18 }}>
                              {nlIssues.map((iss, k) => (<li key={k}>{iss}</li>))}
                            </ul>
                          }
                        />
                      )}
                    </div>
                  )}

                  <Form.Item name="title" label="名称" rules={[{ required: true, message: '给定时任务起个名字（建议保留排期原话）' }]}>
                    <Input placeholder="如：每天早上9点巡检核心机" maxLength={128} />
                  </Form.Item>
                  <Form.Item
                    name="input" label="任务内容"
                    rules={[{ required: true, message: '填写到点要做的事' }]}
                    extra="到点原样作为会话输入发起完整编排；按执行策略决定审批方式"
                  >
                    <TextArea rows={4} maxLength={8000} showCount placeholder="如：执行全量巡检并输出负载、磁盘与安全日志结论" />
                  </Form.Item>

                  {/* ── 调度行（批610 核心新增：schedule builder；cron 降级为高级切换）── */}
                  <Form.Item label="调度" required>
                    <Space direction="vertical" size={10} style={{ width: '100%' }}>
                      <Segmented
                        value={schedMode === 'builder' ? unit : schedMode}
                        onChange={(v) => {
                          const val = String(v);
                          touch('schedule');
                          if (val === 'cron') {
                            setSchedMode('cron');
                            fetchPreview(cronExpr);
                          } else if (val === 'once') {
                            setSchedMode('once');
                          } else {
                            setSchedMode('builder');
                            setUnit(val);
                          }
                        }}
                        options={[
                          ...UNIT_OPTIONS.filter((u) => u.value !== 'once'),
                          { label: 'cron 表达式', value: 'cron' },
                          { label: '一次性', value: 'once' },
                        ]}
                      />
                      {schedMode === 'builder' && (
                        <>
                          <Space size={12} wrap align="center">
                            {unit === 'minute' || unit === 'hourly' ? (
                              <Space size={4}>
                                <span>每</span>
                                <InputNumber
                                  min={1}
                                  max={200}
                                  value={interval}
                                  onChange={(v) => { setInterval(v ?? 1); touch('schedule'); }}
                                  style={{ width: 90 }}
                                />
                                <span>{unit === 'minute' ? '分钟（从保存时刻起算）' : '小时（从保存时刻起算）'}</span>
                              </Space>
                            ) : (
                              <>
                                {unit !== 'daily' && (
                                  <Space size={4}>
                                    <span>每</span>
                                    <InputNumber
                                      min={1}
                                      max={unit === 'monthly' ? 1200 : 200}
                                      value={interval}
                                      onChange={(v) => { setInterval(v ?? 1); touch('schedule'); }}
                                      style={{ width: 90 }}
                                    />
                                    <span>{{ daily: '天', weekly: '周', monthly: '个月', yearly: '年' }[unit]}</span>
                                  </Space>
                                )}
                                <TimePicker
                                  value={hm}
                                  format="HH:mm"
                                  onChange={(v) => { setHm(v ?? dayjs().hour(9).minute(0)); touch('schedule'); }}
                                  allowClear={false}
                                />
                              </>
                            )}
                          </Space>
                          {unit === 'weekly' && (
                            <Select
                              mode="multiple"
                              placeholder="选择星期（可多选）"
                              value={weekdays}
                              onChange={(v) => { setWeekdays(v); touch('schedule'); }}
                              options={WEEKDAY_OPTIONS}
                              style={{ minWidth: 320 }}
                            />
                          )}
                          {unit === 'monthly' && (
                            <Select
                              mode="multiple"
                              placeholder="选择月内日期（可多选）"
                              value={monthDays}
                              onChange={(v) => { setMonthDays(v); touch('schedule'); }}
                              options={MONTH_DAY_OPTIONS}
                              style={{ minWidth: 320 }}
                            />
                          )}
                          {unit === 'yearly' && (
                            <Space size={8} wrap>
                              <Select
                                mode="multiple"
                                placeholder="选择月份（可多选）"
                                value={months}
                                onChange={(v) => { setMonths(v); touch('schedule'); }}
                                options={MONTH_OPTIONS}
                                style={{ minWidth: 240 }}
                              />
                              <Select
                                mode="multiple"
                                placeholder="选择月内日期（可多选）"
                                value={monthDays}
                                onChange={(v) => { setMonthDays(v); touch('schedule'); }}
                                options={MONTH_DAY_OPTIONS}
                                style={{ minWidth: 240 }}
                              />
                            </Space>
                          )}
                          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                            {humanSummaryScheduleRule({
                              unit, interval, hour: hm.hour(), minute: hm.minute(), weekdays, month_days: monthDays, months,
                            }) || '选择频率生成调度规则'}
                          </Typography.Text>
                        </>
                      )}
                      {schedMode === 'cron' && (
                        <>
                          <Input
                            placeholder="0 9 * * *（分 时 日 月 周 · 本地时区；支持 @daily/@every 30m 简语）"
                            value={cronExpr}
                            onChange={(e) => { setCronExpr(e.target.value); touch('schedule'); }}
                            onBlur={(e) => fetchPreview(e.target.value)}
                          />
                          {cronPreview.length > 0 && (
                            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                              未来触发：
                              {cronPreview.map((t) => (<Tag key={t} style={{ marginInlineEnd: 4 }}>{fmtDateTime(t)}</Tag>))}
                            </Typography.Text>
                          )}
                        </>
                      )}
                      {schedMode === 'once' && (
                        <DatePicker
                          showTime
                          style={{ width: 240 }}
                          format="YYYY-MM-DD HH:mm"
                          value={runAt}
                          onChange={(v) => { setRunAt(v); touch('schedule'); }}
                          placeholder="选择触发时刻"
                        />
                      )}
                    </Space>
                  </Form.Item>

                  <Form.Item name="entry" label="入口">
                    <Select
                      options={[
                        { label: '巡检', value: 'patrol' },
                        { label: '报障', value: 'incident' },
                        { label: '查询', value: 'query' },
                        { label: '工作流', value: 'chain' },
                      ]}
                      // 换入口清执行者：专家 slug 与链 slug 同字段不同族，跨族残留会被服务端拒绝
                      onChange={() => form.setFieldValue('expert_slug', undefined)}
                    />
                  </Form.Item>
                  <Form.Item
                    noStyle
                    shouldUpdate={(a, b) => a.entry !== b.entry}
                  >
                    {({ getFieldValue }) =>
                      getFieldValue('entry') === 'chain' ? (
                        <Form.Item
                          name="expert_slug" label="工作流"
                          rules={[{ required: true, message: '选择要派发的工作流' }]}
                          extra="到点以 entry=chain 建会话、按工作流节点编排；工作流停用时触发被 409 拦截"
                        >
                          <Select
                            showSearch optionFilterProp="label"
                            placeholder="选择启用的工作流（工作流页维护）"
                            options={chainOptions}
                            notFoundContent="暂无启用的工作流：先到「工作流」页新建并启用"
                          />
                        </Form.Item>
                      ) : (
                        <Form.Item
                          name="expert_slug" label="执行专家"
                          extra="到点会话直接交给该专家处理（跳过自动分诊）；专家停用时该任务自动改回自动分诊"
                        >
                          <Select
                            allowClear
                            placeholder="自动路由（按入口决策链选专家）"
                            options={experts
                              .filter((e) => e.enabled)
                              .map((e) => ({ label: `${e.name}（${e.slug}）`, value: e.slug }))}
                          />
                        </Form.Item>
                      )
                    }
                  </Form.Item>
                  <Form.Item
                    name="team_id" label="所属团队"
                    rules={isAdmin ? [] : [{ required: true, message: '成员建规则须挂本队' }]}
                    extra={isAdmin
                      ? '留空=全局规则（仅管理员可管）；挂团队后成员可管理本队规则，到点产出的会话归属该团队'
                      : '成员建规则须挂本队：到点产出的会话归属该团队（本队成员可见）'}
                  >
                    <Select allowClear={isAdmin} placeholder={isAdmin ? '留空=全局规则' : '选择本队（必选）'} options={teamOptions} />
                  </Form.Item>
                  <Form.Item name="target_kind" label="诊断目标">
                    <Segmented
                      block
                      options={[
                        { value: 'host', label: '主机（SSH，空 = localhost）' },
                        { value: 'k8s', label: 'K8s 集群' },
                      ]}
                    />
                  </Form.Item>
                  <Form.Item noStyle shouldUpdate={(a, b) => a.target_kind !== b.target_kind}>
                    {({ getFieldValue }) =>
                      getFieldValue('target_kind') === 'k8s' ? (
                        <Form.Item
                          name="cluster" label="K8s 集群"
                          rules={[{ required: true, message: '选择目标集群（凭证「配置」页维护）' }]}
                          extra="经 k8sgpt 对该集群做只读诊断；到点会话自动绑定 K8s 健康分析面"
                        >
                          <Select
                            placeholder="选择目标集群" options={clusters}
                            notFoundContent="暂无启用的 kubeconfig 凭证：先到「配置」页添加"
                          />
                        </Form.Item>
                      ) : (
                        <Form.Item name="host" label="目标主机">
                          <Input placeholder="主机名 / IP / SSH 别名（留空 = localhost）" />
                        </Form.Item>
                      )
                    }
                  </Form.Item>
                  <Collapse
                    size="small" ghost
                    items={[
                      {
                        key: 'adv',
                        label: '高级选项（执行策略 / 重叠 / 次数上限）',
                        forceRender: true,
                        children: (
                          <>
                            <Form.Item
                              name="policy_mode" label="执行策略"
                              extra="无人值守场景建议按需放宽：系统代批同样全额留痕，灾难命令与 L4 双确认任何模式不豁免"
                            >
                              <Select
                                options={[
                                  { value: 'confirm', label: '执行前需我确认（默认）：到点方案需人工审批，超时不执行' },
                                  { value: 'auto', label: '低风险自动执行：L1/L2 到点自动闭环，中高风险转人工' },
                                  { value: 'plan', label: '只出方案不执行：仅产出方案与审批单' },
                                  { value: 'full', label: '仅高危需确认：≤L3 到点自动闭环，L4 人工双确认' },
                                ]}
                              />
                            </Form.Item>
                            <Space size={16} wrap>
                              <Form.Item name="overlap" label="重叠策略" extra="上一拍未结束时下一拍如何处理">
                                <Segmented options={[{ label: '跳过（推荐）', value: 'skip' }, { label: '并行', value: 'parallel' }]} />
                              </Form.Item>
                              <Form.Item name="max_runs" label="次数上限" extra="0 = 不限；达到后自动完结">
                                <InputNumber min={0} style={{ width: 110 }} />
                              </Form.Item>
                            </Space>
                          </>
                        ),
                      },
                    ]}
                  />
                  <Space>
                    <Button type="primary" htmlType="submit" loading={submitting}>
                      {editing ? '保存' : '创建'}
                    </Button>
                    <Button onClick={back}>取消</Button>
                  </Space>
                </Form>
              ),
            },
            {
              key: 'history',
              label: (
                <span>
                  <HistoryOutlined /> 运行历史
                </span>
              ),
              disabled: !editing,
              children: editing ? <RunHistory automation={editing} onOpenSession={openSession} /> : null,
            },
          ]}
        />
      </Space>
    </div>
  );
}

// RunHistory 编辑页 History tab：该规则的运行历史（store.loadRuns 透传后端分页）。
function RunHistory({
  automation,
  onOpenSession,
}: {
  automation: AutomationView;
  onOpenSession: (sessionId: string) => void;
}) {
  const { message } = AntApp.useApp();
  const loadRuns = useWorkflowsStore((s) => s.loadRuns);
  const [runs, setRuns] = useState<AutomationRunView[]>([]);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    setLoading(true);
    void loadRuns(automation.id)
      .then(setRuns)
      .catch((e) => message.error(errMsg(e, '运行历史加载失败')))
      .finally(() => setLoading(false));
  }, [automation.id, loadRuns, message]);

  return (
    <Spin spinning={loading}>
      <Table<AutomationRunView>
        size="small"
        rowKey="id"
        dataSource={runs}
        pagination={{ pageSize: 15 }}
        columns={[
          { title: '登记时间', dataIndex: 'created_at', width: 165, render: (v: string) => fmtDateTime(v) },
          {
            title: '拍',
            dataIndex: 'fire_ts',
            width: 150,
            render: (v: string, r) => (r.manual ? <Tag color="geekblue">手动</Tag> : fmtDateTime(v)),
          },
          {
            title: '状态',
            dataIndex: 'status',
            width: 110,
            render: (v: string) => {
              const m = RUN_STATUS_TAG[v];
              return m ? <Tag color={m.color}>{m.label}</Tag> : <Tag>{v}</Tag>;
            },
          },
          {
            // 会话终态回写（批608 FR-12）：空=未回写，不显形误导。
            title: '结果',
            dataIndex: 'outcome',
            width: 100,
            render: (v: string) => {
              const m = AUTOMATION_OUTCOME_TAG[v];
              return m ? <Tag color={m.color}>{m.label}</Tag> : <Typography.Text type="secondary" style={{ fontSize: 12 }}>未回写</Typography.Text>;
            },
          },
          {
            title: '会话',
            dataIndex: 'session_id',
            render: (v: string) =>
              v ? (
                <Button size="small" type="link" style={{ padding: 0 }} onClick={() => onOpenSession(v)}>
                  {v}
                </Button>
              ) : (
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>-</Typography.Text>
              ),
          },
          { title: '说明', dataIndex: 'error', ellipsis: true, render: (v: string) => v || '-' },
        ]}
      />
    </Spin>
  );
}
