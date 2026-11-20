// 定时任务编辑页（批610 建，批616 重排）：新建/编辑不再是 Drawer，列表页内切换（带返回），
// 深链 #/workflows?tab=schedules&edit=<id> 可直达。批616 对标 ZCode AutomationEditView：
// ① 调度行改「句式条」——「每 [N] [天] 的 [09:00] …」按句子语序排布在同一个容器里，
//    行尾实时人话摘要 + 下次触发预览（nextRunAfter 纯函数），错误内联显形不再 toast-only；
// ② cron 态显形校验：非法表达式不再静默（预览接口失败=红边+错误文案）；
// ③ 「保存并立即运行」复合动作（编辑态）；
// ④ 建议卡/链触发器草稿经 automationDraftStore 预填（AutomationFormDrawer 退役后唯一预填面，
//    读后即清防残留）；⑤ dirty 同步进 automationEditDirtyStore——Tab 切换守卫消费（WorkflowsView）。
//
// 保存语义（与后端批608 对齐，批616 修复 builder 分钟/小时档保存死路）：
// - builder 形态 → 携带 schedule_rule（anchor_at=提交时刻，后端亦会重锚），cron_expr 清空；
//   分钟/小时单位按锚点步进：hour/minute 必须清零（旧版漏清 → validate 必拒 → 保存必失败）；
// - cron 形态 → 只发 cron_expr、不带 schedule_rule（后端按「ScheduleRule==nil && CronExpr!=""
//   」判改回 cron-only）；
// - 一次性 → trigger_type=run_at + run_at（RFC3339）。
import {
  App as AntApp, Alert, Button, Collapse, DatePicker, Dropdown, Form, Input, InputNumber, Segmented,
  Select, Space, Spin, Table, Tabs, Tag, TimePicker, Typography,
} from 'antd';
import { ArrowLeftOutlined, HistoryOutlined, MoreOutlined } from '@ant-design/icons';
import { useEffect, useMemo, useRef, useState } from 'react';
import dayjs, { type Dayjs } from 'dayjs';
import * as autoApi from '../../api/automations';
import { listCredentials } from '../../api/credentials';
import { errMsg } from '../../api/client';
import { useAuthStore } from '../../store/authStore';
import { useWorkflowsStore } from '../../store/workflowsStore';
import { useAssetNav } from '../../store/assetNavStore';
import { useAutomationDraftStore } from '../../store/automationDraftStore';
import { useAutomationEditDirty } from '../../store/automationEditDirtyStore';
import { useExpertOptions } from '../../hooks/useExpertNames';
import { toTeamOptions, useTeamInfos } from '../../hooks/useTeamInfos';
import type { AutomationRunView, AutomationView, UpdateAutomationReq } from '../../types/api';
import {
  fromWireScheduleRule,
  humanSummaryScheduleRule,
  nextRunAfter,
  toWireScheduleRule,
  validateScheduleRule,
  type ScheduleRuleTS,
} from '../../utils/scheduleRule';
import { fmtDateTime, fmtRelativeFuture, toLocalRFC3339 } from '../../utils/datetime';
import { AUTOMATION_OUTCOME_TAG, RUN_STATUS_TAG } from '../../utils/vocab';
import { switchWorkflowEdit } from '../workflows/workflowTab';
import { confirmOnDisable } from '../shared/confirmOnDisable';
import {
  automationDraftKey,
  clearAutomationDraft,
  loadAutomationDraft,
  saveAutomationDraft,
  type AutomationScheduleDraft,
} from './automationEditDraft';
import { useDirtyBeforeUnload } from '../../hooks/useDirtyBeforeUnload';

const { TextArea } = Input;

// 调度行三态：规则生成器（schedule_rule 权威）/ cron 表达式（高级）/ 一次性（run_at）。
type ScheduleMode = 'builder' | 'cron' | 'once';

// 句式条单位名词（与 glue word 组句：每 [N] [名词] 的 [时刻]…）。
const UNIT_NOUN: Record<string, string> = {
  minute: '分钟', hourly: '小时', daily: '天', weekly: '周', monthly: '个月', yearly: '年',
};

const UNIT_OPTIONS = [
  { label: '分钟', value: 'minute' },
  { label: '小时', value: 'hourly' },
  { label: '天', value: 'daily' },
  { label: '周', value: 'weekly' },
  { label: '个月', value: 'monthly' },
  { label: '年', value: 'yearly' },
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
  // cron 态显形校验（批616）：预览接口失败=表达式非法，红边+文案，不再静默。
  const [cronErr, setCronErr] = useState(false);
  const [runAt, setRunAt] = useState<Dayjs | null>(null);
  // 提交期调度错误（cron/once 态无实时校验面，submit 时落这里内联显形）。
  const [schedError, setSchedError] = useState('');

  // ── dirty（只比较触碰过的字段）：touched 集合 onChange 记录；shape() 平铺当前值 ──
  const touchedRef = useRef<Set<string>>(new Set());
  const initialRef = useRef<Shape>({});
  const [dirtyTick, setDirtyTick] = useState(0); // touched/shape 变化驱动重算
  const touch = (key: string) => {
    touchedRef.current.add(key);
    setDirtyTick((t) => t + 1);
  };
  // 调度行触碰 + 清提交期错误（schedule 面统一出口，别在 N 个 handler 里散落 setState）。
  const touchSched = () => {
    touch('schedule');
    setSchedError('');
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

  // dirty → 全局 store（Tab 切换守卫消费；卸载即清）。
  const setEditDirty = useAutomationEditDirty((s) => s.setDirty);
  useEffect(() => {
    setEditDirty(isDirty);
    return () => setEditDirty(false);
  }, [isDirty, setEditDirty]);

  // ── 草稿自动保存与恢复（批620）：hash 跳走即销毁编辑树，拦跳转救不回状态——
  // 自动存 localStorage，回到编辑页时提示一键恢复；刷新/关标签另由 beforeunload 兜。──
  const draftStoreKey = automationDraftKey(editingId);
  const draftReadyRef = useRef(false);
  const draftRestoreCheckedRef = useRef(false);
  useDirtyBeforeUnload(isDirty);

  // ── 回填（editing 变化/loaded 到位时一次）：schedule_rule 权威 → builder；否则 cron/once。
  // initial 不读刚 setState 的活状态（同 effect 内未 flush）——直接从源数据算 shape 快照。──
  const captureInitial = (src: AutomationView | null) => {
    initialRef.current = initialShapeOf(src);
    touchedRef.current = new Set();
    setDirtyTick((t) => t + 1);
  };

  // 回填只按 editingId 一次（批622）：暂停/恢复/删除等动作 refreshAll 会让 editing 对象
  // 身份变化，若每次重跑回填会**静默覆盖用户正在编辑的表单**并重置 dirty 基线。
  const filledRef = useRef<string | null>(null);
  useEffect(() => {
    if (!loaded) return;
    if (!editingId || !editing) return;
    if (filledRef.current === editingId) return;
    filledRef.current = editingId;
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

  // 建议卡/链触发器草稿预填（批616：AutomationFormDrawer 退役后唯一预填面）：
  // 新建态 mount 消费 draft store——读后即清，防残留污染后续手动新建。
  // 预填即「未保存修改」（touch 全字段）：返回/切 Tab 走放弃确认，与人工填写同语义。
  const draft = useAutomationDraftStore((s) => s.draft);
  const clearDraft = useAutomationDraftStore((s) => s.clear);
  const draftConsumedRef = useRef(false);
  useEffect(() => {
    if (editingId || !draft || draftConsumedRef.current) return;
    draftConsumedRef.current = true;
    const d = draft;
    clearDraft();
    form.setFieldsValue({
      title: d.title,
      entry: d.entry || 'patrol',
      input: d.input || '',
      host: d.host || '',
      ...(d.expert_slug ? { expert_slug: d.expert_slug } : {}),
    });
    ['title', 'entry', 'input', 'host'].forEach(touch);
    // 调度预填走 cron 态（draft 只有 cron_hint；builder 化是 NL 抽取接口的职责面）
    setSchedMode('cron');
    setCronExpr(d.cron_hint || '0 9 * * *');
    fetchPreview(d.cron_hint || '0 9 * * *');
    touchSched();
    message.success('已按建议预填——确认修改后再保存');
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [draft, editingId]);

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

  // cron 未来触发预览；失败=表达式非法 → 显形（批616：不再静默吃掉）。
  const fetchPreview = (expr: string) => {
    setCronPreview([]);
    setCronErr(false);
    if (!expr.trim()) return;
    void autoApi
      .previewCron(expr.trim())
      .then((r) => setCronPreview(r.times ?? []))
      .catch(() => setCronErr(true));
  };

  // ── 草稿自动保存与恢复（批620）──
  const draftShapeOf = (d: { form: Record<string, unknown>; schedule: AutomationScheduleDraft }): Shape => {
    const sc = d.schedule;
    const scheduleShape =
      sc.mode === 'builder'
        ? {
            unit: sc.unit, interval: sc.interval, hour: sc.hour ?? 0, minute: sc.minute ?? 0,
            weekdays: sc.weekdays ?? [], month_days: sc.month_days ?? [], months: sc.months ?? [],
          }
        : sc.mode === 'cron'
          ? { cron: sc.cron ?? '' }
          : { run_at: sc.run_at ?? '' };
    const f = d.form;
    const kind = String(f.target_kind ?? 'host');
    return {
      title: String(f.title ?? ''),
      input: String(f.input ?? ''),
      entry: String(f.entry ?? 'patrol'),
      expert_slug: String(f.expert_slug ?? ''),
      host: kind === 'host' ? String(f.host ?? '') : '',
      cluster: kind === 'k8s' ? String(f.cluster ?? '') : '',
      policy_mode: String(f.policy_mode ?? 'confirm'),
      overlap: String(f.overlap ?? 'skip'),
      max_runs: Number(f.max_runs ?? 0),
      team_id: String(f.team_id ?? ''),
      schedule: JSON.stringify(scheduleShape),
    };
  };

  const applyDraft = (d: { form: Record<string, unknown>; schedule: AutomationScheduleDraft }): void => {
    const f = d.form;
    form.setFieldsValue({
      title: String(f.title ?? ''),
      input: String(f.input ?? ''),
      entry: String(f.entry ?? 'patrol'),
      expert_slug: f.expert_slug ? String(f.expert_slug) : undefined,
      target_kind: String(f.target_kind ?? 'host') === 'k8s' ? 'k8s' : 'host',
      host: String(f.host ?? ''),
      cluster: String(f.cluster ?? ''),
      policy_mode: String(f.policy_mode ?? 'confirm'),
      overlap: String(f.overlap ?? 'skip'),
      max_runs: Number(f.max_runs ?? 0),
      team_id: f.team_id ? String(f.team_id) : undefined,
    });
    const sc = d.schedule;
    if (sc.mode === 'builder') {
      setSchedMode('builder');
      setUnit(String(sc.unit ?? 'daily'));
      setInterval(Number(sc.interval ?? 1));
      setHm(dayjs().hour(Number(sc.hour ?? 0)).minute(Number(sc.minute ?? 0)));
      setWeekdays(sc.weekdays ?? []);
      setMonthDays(sc.month_days ?? []);
      setMonths(sc.months ?? []);
    } else if (sc.mode === 'cron') {
      setSchedMode('cron');
      setCronExpr(String(sc.cron ?? ''));
      fetchPreview(String(sc.cron ?? ''));
    } else {
      setSchedMode('once');
      setRunAt(sc.run_at ? dayjs(sc.run_at) : null);
    }
    ['title', 'input', 'entry', 'expert_slug', 'host', 'cluster', 'policy_mode', 'overlap', 'max_runs', 'team_id', 'schedule'].forEach(touch);
    message.success('已恢复未保存的草稿');
  };

  // 恢复检查：装载完成且建议卡预填未发生时才读旧草稿（建议卡本次优先，旧草稿清掉）。
  useEffect(() => {
    if (!loaded) return;
    if (editingId && !editing) return;
    if (draftRestoreCheckedRef.current) return;
    draftRestoreCheckedRef.current = true;
    draftReadyRef.current = true;
    if (draftConsumedRef.current) {
      clearAutomationDraft(draftStoreKey);
      return;
    }
    const saved = loadAutomationDraft(draftStoreKey);
    if (!saved) return;
    const init = initialRef.current;
    const cur = draftShapeOf(saved);
    const same = Object.keys(init).every((k) => JSON.stringify(cur[k] ?? null) === JSON.stringify(init[k] ?? null));
    if (same) {
      clearAutomationDraft(draftStoreKey);
      return;
    }
    modal.confirm({
      title: '恢复未保存的草稿？',
      content: `上次离开编辑页时自动保存于 ${fmtDateTime(new Date(saved.savedAt).toISOString())}。点「丢弃草稿」从当前数据开始。`,
      okText: '恢复草稿',
      cancelText: '丢弃草稿',
      onOk: () => applyDraft(saved),
      onCancel: () => clearAutomationDraft(draftStoreKey),
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [loaded, editing, editingId, draftStoreKey]);

  // 自动保存：偏离初始即存（400ms 去抖）；回基线即清。恢复检查前不写（防覆盖待恢复草稿）。
  useEffect(() => {
    if (!loaded || !draftReadyRef.current) return;
    const t = setTimeout(() => {
      if (!isDirty) {
        clearAutomationDraft(draftStoreKey);
        return;
      }
      const v = form.getFieldsValue(true) as Partial<FormValues>;
      saveAutomationDraft(draftStoreKey, {
        v: 1,
        savedAt: Date.now(),
        form: {
          title: v.title ?? '', input: v.input ?? '', entry: v.entry ?? '',
          expert_slug: v.expert_slug ?? '', target_kind: v.target_kind ?? 'host',
          host: v.host ?? '', cluster: v.cluster ?? '', policy_mode: v.policy_mode ?? '',
          overlap: v.overlap ?? '', max_runs: v.max_runs ?? 0, team_id: v.team_id ?? '',
        },
        schedule:
          schedMode === 'builder'
            ? { mode: 'builder', unit, interval, hour: hm.hour(), minute: hm.minute(), weekdays, month_days: monthDays, months }
            : schedMode === 'cron'
              ? { mode: 'cron', cron: cronExpr }
              : { mode: 'once', run_at: runAt ? toLocalRFC3339(runAt.toDate()) : '' },
      });
    }, 400);
    return () => clearTimeout(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [loaded, draftStoreKey, isDirty, dirtyTick, schedMode, unit, interval, hm, weekdays, monthDays, months, cronExpr, runAt]);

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
          touchSched();
        } else {
          // NL 抽取产出 cron_expr（无 schedule_rule）——进 cron 态直填，可再切 builder 微调。
          setSchedMode('cron');
          setCronExpr(r.cron_expr || '0 9 * * *');
          fetchPreview(r.cron_expr || '0 9 * * *');
          touchSched();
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
    // 分钟/小时单位按锚点步进：hour/minute 必须清零（批616 修复：旧版漏清 → validate 必拒
    // → builder 分钟/小时档保存必失败）；interval>1 与分钟/小时的锚点在提交时注入 now。
    const rule: ScheduleRuleTS = {
      unit,
      interval,
      hour: unit === 'minute' || unit === 'hourly' ? 0 : hm.hour(),
      minute: unit === 'minute' || unit === 'hourly' ? 0 : hm.minute(),
      weekdays,
      month_days: monthDays,
      months,
    };
    const probe = { ...rule, anchor_at: Math.floor(Date.now() / 1000) };
    const err = validateScheduleRule(probe);
    return err ? { kind: 'error', message: err } : { kind: 'builder', rule };
  };

  // 句式条实时预览（builder 态）：人话摘要 + 下次触发（锚点=now，与提交语义一致）。
  const builderPreview = useMemo(() => {
    if (schedMode !== 'builder') return null;
    const rule: ScheduleRuleTS = {
      unit,
      interval,
      hour: unit === 'minute' || unit === 'hourly' ? 0 : hm.hour(),
      minute: unit === 'minute' || unit === 'hourly' ? 0 : hm.minute(),
      weekdays, month_days: monthDays, months,
      anchor_at: Math.floor(Date.now() / 1000),
    };
    const err = validateScheduleRule(rule);
    const summary = humanSummaryScheduleRule(rule);
    const next = err ? null : nextRunAfter(rule, new Date());
    return { err, summary, next };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [schedMode, unit, interval, hm, weekdays, monthDays, months]);

  const submit = (v: FormValues, runAfter = false) => {
    const built = buildRule();
    if (built.kind === 'error') {
      // 字段级显形（批616）：调度错误不再 toast-only——落调度行下方内联红字。
      setSchedError(built.message);
      return;
    }
    setSchedError('');
    const triggerType = built.kind === 'once' ? 'run_at' : 'cron';
    const nowAnchor = Math.floor(Date.now() / 1000);
    setSubmitting(true);
    const done = () => {
      // 保存成功=草稿使命结束（批620）
      clearAutomationDraft(automationDraftKey(editingId));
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
        if (!runAfter) {
          message.success('已更新');
          done();
          return;
        }
        // 保存并立即运行：更新成功 → 触发一拍 → 跳会话看编排（保存已落定，触发失败不回滚）。
        void autoApi
          .triggerAutomation(editing.id)
          .then((res) => {
            message.success('已保存并触发一拍');
            void refreshAll();
            openSession(res.session_id);
          })
          .catch((e) => message.error(errMsg(e, '已保存，但触发一拍失败')))
          .finally(() => done());
      })
      .catch((e) => {
        setSubmitting(false);
        message.error(errMsg(e, '保存失败'));
      });
  };

  // ── 编辑页管理动作（批622，对标 ZCode 编辑页 ⋯ 菜单）：暂停/恢复/删除不必回列表 ──
  const toggleEnabled = (enabled: boolean): void => {
    if (!editing) return;
    const apply = () =>
      void autoApi
        .setAutomationEnabled(editing.id, enabled)
        .then(() => {
          message.success(enabled ? '已恢复' : '已暂停（到点触发自动丢弃）');
          void refreshAll();
        })
        .catch((e) => message.error(errMsg(e, '操作失败')));
    confirmOnDisable(modal, enabled, {
      title: '暂停该定时任务？',
      content: '暂停后不再到点触发；历史保留，可随时恢复。',
      okText: '暂停',
    }, apply);
  };
  const removeRule = (): void => {
    if (!editing) return;
    modal.confirm({
      title: `删除「${editing.title}」？`,
      content: '规则将被删除（运行历史保留可追溯）。此操作不可恢复。',
      okText: '删除',
      okButtonProps: { danger: true },
      cancelText: '取消',
      onOk: () =>
        void autoApi
          .deleteAutomation(editing.id)
          .then(() => {
            message.success('已删除');
            clearAutomationDraft(automationDraftKey(editingId));
            switchWorkflowEdit(null);
            onExit();
          })
          .catch((e) => message.error(errMsg(e, '删除失败'))),
    });
  };

  // ── dirty 守卫：返回 / 切 tab（Tab 守卫经 automationEditDirtyStore，本页只管「返回」出口）──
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
      onOk: () => {
        // 主动放弃=草稿也不再需要（批620）
        clearAutomationDraft(automationDraftKey(editingId));
        after();
      },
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
          {editing && (
            <Dropdown
              trigger={['click']}
              menu={{
                items: [
                  editing.status === 'active'
                    ? { key: 'pause', label: '暂停', onClick: () => toggleEnabled(false) }
                    : {
                        key: 'resume',
                        label: editing.status === 'failed' ? '重启（清失败留痕）' : '恢复',
                        disabled: editing.status === 'completed',
                        onClick: () => toggleEnabled(true),
                      },
                  { type: 'divider' as const },
                  { key: 'delete', label: '删除', danger: true, onClick: removeRule },
                ],
              }}
            >
              <Button size="small" type="text" icon={<MoreOutlined />} aria-label="更多操作" />
            </Dropdown>
          )}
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
                  onFinish={(v) => submit(v, false)}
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

                  {/* ── 调度行（批616 句式条）：频率 Segmented + 句式容器内按语序排布控件，
                      行尾实时摘要与下次触发预览；错误内联显形（不再 toast-only）。── */}
                  <Form.Item label="调度" required>
                    <Space direction="vertical" size={10} style={{ width: '100%' }}>
                      <Segmented
                        value={schedMode === 'builder' ? unit : schedMode}
                        onChange={(v) => {
                          const val = String(v);
                          touchSched();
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
                          ...UNIT_OPTIONS.map((u) => ({ label: u.label, value: u.value })),
                          { label: 'cron 表达式', value: 'cron' },
                          { label: '一次性', value: 'once' },
                        ]}
                      />
                      {schedMode === 'builder' && (
                        <>
                          {/* 句式条：按句子语序排布，控件 borderless/small 融进句子里 */}
                          <div
                            style={{
                              border: '1px solid var(--fn-border-secondary, #d9d9d9)',
                              borderRadius: 8,
                              padding: '10px 12px',
                              display: 'flex',
                              flexWrap: 'wrap',
                              gap: 8,
                              alignItems: 'center',
                              background: 'var(--fn-bg-primary, #fff)',
                            }}
                          >
                            <span style={{ fontSize: 13 }}>每</span>
                            <InputNumber
                              size="small"
                              min={1}
                              max={unit === 'monthly' ? 1200 : 200}
                              value={interval}
                              onChange={(v) => { setInterval(v ?? 1); touchSched(); }}
                              style={{ width: 72 }}
                            />
                            <span style={{ fontSize: 13 }}>{UNIT_NOUN[unit] ?? unit}</span>
                            {unit !== 'minute' && unit !== 'hourly' && (
                              <>
                                <span style={{ fontSize: 13 }}>的</span>
                                <TimePicker
                                  size="small"
                                  value={hm}
                                  format="HH:mm"
                                  onChange={(v) => { setHm(v ?? dayjs().hour(9).minute(0)); touchSched(); }}
                                  allowClear={false}
                                />
                              </>
                            )}
                            {unit === 'weekly' && (
                              <Select
                                mode="multiple"
                                size="small"
                                placeholder="周几"
                                value={weekdays}
                                onChange={(v) => { setWeekdays(v); touchSched(); }}
                                options={WEEKDAY_OPTIONS}
                                style={{ minWidth: 200 }}
                              />
                            )}
                            {unit === 'monthly' && (
                              <>
                                <span style={{ fontSize: 13 }}>的</span>
                                <Select
                                  mode="multiple"
                                  size="small"
                                  placeholder="几号"
                                  value={monthDays}
                                  onChange={(v) => { setMonthDays(v); touchSched(); }}
                                  options={MONTH_DAY_OPTIONS}
                                  style={{ minWidth: 200 }}
                                />
                                <span style={{ fontSize: 13 }}>日</span>
                              </>
                            )}
                            {unit === 'yearly' && (
                              <>
                                <span style={{ fontSize: 13 }}>的</span>
                                <Select
                                  mode="multiple"
                                  size="small"
                                  placeholder="几月"
                                  value={months}
                                  onChange={(v) => { setMonths(v); touchSched(); }}
                                  options={MONTH_OPTIONS}
                                  style={{ minWidth: 160 }}
                                />
                                <span style={{ fontSize: 13 }}>月</span>
                                <Select
                                  mode="multiple"
                                  size="small"
                                  placeholder="几号"
                                  value={monthDays}
                                  onChange={(v) => { setMonthDays(v); touchSched(); }}
                                  options={MONTH_DAY_OPTIONS}
                                  style={{ minWidth: 160 }}
                                />
                                <span style={{ fontSize: 13 }}>日</span>
                              </>
                            )}
                            {(unit === 'minute' || unit === 'hourly') && (
                              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                                （从保存时刻起算）
                              </Typography.Text>
                            )}
                          </div>
                          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                            <span>{builderPreview?.summary || '选择频率生成调度规则'}</span>
                            {builderPreview?.next && (
                              <>
                                {' · 下次触发：'}
                                <b style={{ fontWeight: 500 }}>
                                  {fmtRelativeFuture(builderPreview.next.toISOString()) || fmtDateTime(builderPreview.next.toISOString())}
                                </b>
                              </>
                            )}
                          </Typography.Text>
                          {builderPreview?.err && (
                            <Typography.Text type="danger" style={{ fontSize: 12 }}>
                              {builderPreview.err}
                            </Typography.Text>
                          )}
                        </>
                      )}
                      {schedMode === 'cron' && (
                        <>
                          <Input
                            status={cronErr || !!schedError ? 'error' : undefined}
                            placeholder="0 9 * * *（分 时 日 月 周 · 本地时区；支持 @daily/@every 30m 简语）"
                            value={cronExpr}
                            onChange={(e) => { setCronExpr(e.target.value); touchSched(); }}
                            onBlur={(e) => fetchPreview(e.target.value)}
                          />
                          {cronErr && (
                            <Typography.Text type="danger" style={{ fontSize: 12 }}>
                              表达式无法解析：请检查五个字段（分 时 日 月 周）与 @简语 的拼写
                            </Typography.Text>
                          )}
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
                          onChange={(v) => { setRunAt(v); touchSched(); }}
                          placeholder="选择触发时刻"
                        />
                      )}
                      {/* 调度错误内联显形（批616）：不再 toast-only——错误贴着它所属的控件 */}
                      {!!schedError && (
                        <Typography.Text type="danger" style={{ fontSize: 12 }}>
                          {schedError}
                        </Typography.Text>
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
                    {editing && (
                      <Button
                        htmlType="button"
                        disabled={submitting}
                        onClick={() => {
                          form.validateFields()
                            .then((v) => submit(v, true))
                            .catch(() => undefined); // 字段错误由 Form.Item 就地显形
                        }}
                      >
                        保存并立即运行
                      </Button>
                    )}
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

  // 批622：停留本 tab 时每 5s 静默刷新（新拍/outcome 回写自己出现，不闪 loading）。
  useEffect(() => {
    let alive = true;
    const load = (silent: boolean) => {
      if (!silent) setLoading(true);
      void loadRuns(automation.id)
        .then((r) => { if (alive) setRuns(r); })
        .catch((e) => { if (alive) message.error(errMsg(e, '运行历史加载失败')); })
        .finally(() => { if (alive && !silent) setLoading(false); });
    };
    load(false);
    const t = setInterval(() => load(true), 5000);
    return () => {
      alive = false;
      clearInterval(t);
    };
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
