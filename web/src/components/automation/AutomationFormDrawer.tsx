// 自动化新建/编辑抽屉（共享组件）：AutomationsView（规则页）与时间线建议卡
// （automationDraftStore 驱动）两个入口共用。editing 优先于 draft——编辑态整行回填，
// 建议态按草稿预填（标题/入口/输入/目标机/cron 提示）。
import { App as AntApp, Alert, Button, Collapse, DatePicker, Drawer, Form, Input, InputNumber, Radio, Segmented, Select, Space, Tag, Typography } from 'antd';
import { fmtDateTime } from '../../utils/datetime';
import { useEffect, useState } from 'react';
import * as autoApi from '../../api/automations';
import { listCredentials } from '../../api/credentials';
import dayjs from 'dayjs';
import { listChains } from '../../api/chains';
import { useAuthStore } from '../../store/authStore';
import type { AutomationSuggestDraft } from '../../types/domain';
import type { AutomationView } from '../../types/api';
import { errMsg } from '../../api/client';
import { useExpertOptions } from '../../hooks/useExpertNames';
import { toTeamOptions, useTeamInfos } from '../../hooks/useTeamInfos';

const { TextArea } = Input;

// 常用排期模板（cron 5 字段，本地时区）。
const CRON_TEMPLATES: { label: string; expr: string }[] = [
  { label: '每天 09:00', expr: '0 9 * * *' },
  { label: '每小时', expr: '0 * * * *' },
  { label: '每 30 分钟', expr: '*/30 * * * *' },
  { label: '工作日 18:00', expr: '0 18 * * 1-5' },
  { label: '每周一 09:00', expr: '0 9 * * 1' },
];

// 本地时间 → RFC3339（带时区偏移，服务端 time.Parse(RFC3339) 可解）。
function localRFC3339(d: Date): string {
  const pad = (n: number) => String(n).padStart(2, '0');
  const off = -d.getTimezoneOffset();
  const sign = off >= 0 ? '+' : '-';
  const abs = Math.abs(off);
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}${sign}${pad(Math.floor(abs / 60))}:${pad(abs % 60)}`;
}

interface FormValues {
  title: string;
  trigger_type: 'cron' | 'run_at';
  cron_expr: string;
  run_at_d: any; // dayjs 对象（DatePicker 受控），提交时转 RFC3339
  entry: string;
  input: string;
  target_kind: 'host' | 'k8s';
  host?: string;
  cluster?: string;
  expert_slug?: string;
  overlap: string;
  max_runs?: number;
  policy_mode?: string;
  team_id?: string;
}

export function AutomationFormDrawer({
  open,
  editing,
  draft,
  onClose,
  onSaved,
}: {
  open: boolean;
  editing: AutomationView | null;
  draft: AutomationSuggestDraft | null;
  onClose: () => void;
  onSaved?: () => void;
}) {
  const { message } = AntApp.useApp();
  const [submitting, setSubmitting] = useState(false);
  const [preview, setPreview] = useState<string[]>([]);
  // 执行专家候选（专家粘性会话）：抽屉打开时拉一次名册，仅列启用中的专家。
  const { experts } = useExpertOptions();
  const [clusters, setClusters] = useState<{ label: string; value: string }[]>([]);
  // 工作流候选（entry=chain 派发面，spec 2026-09-18-chain-v2-workflow 三入口补 UI）：
  // 链 slug 走 expert_slug 字段（服务端 ValidateExpertSlug 对链 slug 有白名单例外）。
  const [chainOptions, setChainOptions] = useState<{ label: string; value: string }[]>([]);
  // 团队作用域（批次一百零六）：admin 可留空=全局；成员须挂本队（产出会话落团）。
  // 团队候选按角色分源走 useTeamInfos 单源 hook（抽屉开着才拉）。
  const isAdmin = useAuthStore((s) => s.role) === 'admin';
  const teamOptions = toTeamOptions(useTeamInfos(open));
  const [form] = Form.useForm<FormValues>();
  const triggerType = Form.useWatch('trigger_type', form);

  // NL 抽取回填（批次一百七十九；一百八十一追加与工作流画布侧统一同构）：
  // ok→全字段回填（run_at 转 dayjs 供 DatePicker）+刷新 cron 预览；!ok→内联 Alert
  // （与工作流侧同款，改话术原地重试），网络错误仍走 toast。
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
        const patch: Partial<FormValues> = {
          title: r.title || trimmed.slice(0, 30),
          trigger_type: (r.trigger_type as 'cron' | 'run_at') || 'cron',
          entry: r.entry || 'patrol',
          input: r.input || trimmed,
          host: r.host || '',
        };
        if (r.trigger_type === 'run_at' && r.run_at) {
          patch.run_at_d = dayjs(r.run_at);
          patch.cron_expr = '';
        } else {
          patch.cron_expr = r.cron_expr || '0 9 * * *';
        }
        form.setFieldsValue(patch);
        if (patch.cron_expr) fetchPreview(patch.cron_expr);
        message.success('草稿已回填表单——确认修改后再提交');
      })
      .catch((e) => message.error(errMsg(e, '生成失败')))
      .finally(() => setNlLoading(false));
  };

  const fetchPreview = (expr: string) => {
    setPreview([]);
    if (!expr.trim()) return;
    void autoApi
      .previewCron(expr.trim())
      .then((r) => setPreview(r.times ?? []))
      .catch(() => {}); // 非法表达式：预览静默，提交时后端给出明确 400
  };

  useEffect(() => {
    if (!open) return;
    setNlText('');
    setNlIssues(null);
    form.setFieldsValue({
      title: editing?.title ?? draft?.title ?? '',
      trigger_type: (editing?.trigger_type as 'cron' | 'run_at') ?? 'cron',
      cron_expr: editing?.cron_expr ?? draft?.cron_hint ?? '0 9 * * *',
      run_at_d: null,
      entry: editing?.entry ?? draft?.entry ?? 'patrol',
      input: editing?.input ?? draft?.input ?? '',
      target_kind: editing?.cluster ? 'k8s' : 'host',
      host: editing?.host ?? draft?.host ?? '',
      cluster: editing?.cluster ?? '',
      expert_slug: editing?.expert_slug ?? draft?.expert_slug ?? '',
      overlap: editing?.overlap ?? 'skip',
      max_runs: editing?.max_runs ?? 0,
      policy_mode: editing?.policy_mode ?? 'confirm',
      team_id: editing?.team_id ?? undefined,
    });
    fetchPreview(editing?.cron_expr ?? draft?.cron_hint ?? '0 9 * * *');
    // K8s 集群候选 = 启用中的 kubeconfig 凭证（配置页维护；服务端创建/更新时二次校验）
    void listCredentials()
      .then((r) =>
        setClusters(
          (r.credentials ?? [])
            .filter((c) => c.type === 'kubeconfig' && c.enabled)
            .map((c) => ({ label: c.name, value: c.name })),
        ),
      )
      .catch(() => setClusters([]));
    // 工作流候选 = 启用中的工作流定义（停用到点触发会被 409 拦截，不进候选）
    void listChains()
      .then((r) =>
        setChainOptions(
          (r.chains ?? [])
            .filter((c) => c.enabled)
            .map((c) => ({ label: `${c.name}（${c.slug}）`, value: c.slug })),
        ),
      )
      .catch(() => setChainOptions([]));
  }, [open, editing, draft]); // eslint-disable-line react-hooks/exhaustive-deps

  const submit = (v: FormValues) => {
    setSubmitting(true);
    // AutomationSpecReq 全键形状：空串走服务端缺省档（cron/run_at 按 trigger_type 二选一）。
    const spec: autoApi.AutomationSpecReq = {
      title: v.title,
      trigger_type: v.trigger_type,
      cron_expr: v.trigger_type === 'cron' ? v.cron_expr : '',
      run_at: v.trigger_type === 'run_at' && v.run_at_d ? localRFC3339(v.run_at_d.toDate()) : '',
      entry: v.entry,
      input: v.input,
      host: v.target_kind === 'host' ? v.host || '' : '',
      cluster: v.target_kind === 'k8s' ? v.cluster || '' : '',
      expert_slug: v.expert_slug || '',
      overlap: v.overlap,
      max_runs: v.max_runs ?? 0,
      policy_mode: v.policy_mode || undefined,
      team_id: v.team_id || '',
    };
    const req = editing
      ? autoApi.updateAutomation(editing.id, spec).then(() => message.success('已更新'))
      : autoApi.createAutomation(spec).then(() => message.success('已创建，到点自动创建会话'));
    void req
      .then(() => {
        setSubmitting(false);
        onSaved?.();
        onClose();
      })
      .catch((e) => {
        setSubmitting(false);
        message.error(errMsg(e, '保存失败'));
      });
  };

  return (
    <Drawer
      title={editing ? `编辑定时任务：${editing.title}` : draft ? '创建定时任务（已按建议预填）' : '新建定时任务'}
      width={520}
      open={open}
      onClose={onClose}
      destroyOnClose
    >
      <Form<FormValues> form={form} layout="vertical" onFinish={submit}>
        {/* 自然语言创建（批次一百七十九；一百八十一追加与工作流画布侧统一同构：
            标签行+受控输入+内联 Alert，生成草稿不落库人工确认后才提交——治理零弱化。
            仅新建态显形（编辑/建议预填态已有值）。 */}
        {!editing && !draft && (
          <div>
            <Space size={8} align="baseline" wrap>
              <Typography.Text strong style={{ fontSize: 12 }}>
                用一句话创建
              </Typography.Text>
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
                type="error"
                showIcon
                closable
                onClose={() => setNlIssues(null)}
                style={{ marginTop: 6 }}
                message="未能生成草稿"
                description={
                  <ul style={{ margin: 0, paddingLeft: 18 }}>
                    {nlIssues.map((iss, k) => (
                      <li key={k}>{iss}</li>
                    ))}
                  </ul>
                }
              />
            )}
          </div>
        )}
        {/* 两段式（spec 2026-09-20-workbench-round2）：基本段 5 项按「做什么/什么时候/在哪」
            心智排序；专家直派/执行策略/重叠/上限收进高级折叠。字段名不动，建议卡预填兼容。 */}
        <Form.Item name="title" label="名称" rules={[{ required: true, message: '给定时任务起个名字（建议保留排期原话）' }]}>
          <Input placeholder="如：每天早上9点巡检核心机" maxLength={128} />
        </Form.Item>
        <Form.Item
          name="input"
          label="任务内容"
          rules={[{ required: true, message: '填写到点要做的事' }]}
          extra="到点原样作为会话输入发起完整编排；按执行策略决定审批方式"
        >
          <TextArea rows={4} maxLength={8000} showCount placeholder="如：执行全量巡检并输出负载、磁盘与安全日志结论" />
        </Form.Item>
        <Form.Item name="trigger_type" label="触发方式">
          <Radio.Group
            options={[
              { label: '按周期（cron）', value: 'cron' },
              { label: '一次性（指定时刻）', value: 'run_at' },
            ]}
          />
        </Form.Item>
        {triggerType === 'cron' ? (
          <Form.Item
            name="cron_expr"
            label="cron 表达式（分 时 日 月 周 · 本地时区）"
            rules={[{ required: true, message: '填写 cron 表达式' }]}
            extra={
              preview.length > 0 ? (
                <span>
                  未来触发：
                  {preview.map((t) => (
                    <Tag key={t} style={{ marginInlineEnd: 4 }}>
                      {fmtDateTime(t)}
                    </Tag>
                  ))}
                </span>
              ) : (
                '支持 @daily / @every 30m 等简语，或用右侧常用模板'
              )
            }
          >
            <Input
              placeholder="0 9 * * *"
              onBlur={(e) => fetchPreview(e.target.value)}
              addonAfter={
                <Select
                  size="small"
                  variant="borderless"
                  style={{ width: 130 }}
                  placeholder="常用模板"
                  options={CRON_TEMPLATES.map((t) => ({ label: t.label, value: t.expr }))}
                  onChange={(v) => {
                    form.setFieldValue('cron_expr', v);
                    fetchPreview(v);
                  }}
                />
              }
            />
          </Form.Item>
        ) : (
          <Form.Item name="run_at_d" label="触发时刻" rules={[{ required: !editing, message: '选择触发时刻' }]}>
            <DatePicker showTime style={{ width: '100%' }} format="YYYY-MM-DD HH:mm" />
          </Form.Item>
        )}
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
          name="team_id"
          label="所属团队"
          rules={isAdmin ? [] : [{ required: true, message: '成员建规则须挂本队' }]}
          extra={
            isAdmin
              ? '留空=全局规则（仅管理员可管）；挂团队后成员可管理本队规则，到点产出的会话归属该团队'
              : '成员建规则须挂本队：到点产出的会话归属该团队（本队成员可见）'
          }
        >
          <Select
            allowClear={isAdmin}
            placeholder={isAdmin ? '留空=全局规则' : '选择本队（必选）'}
            options={teamOptions}
          />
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
                name="cluster"
                label="K8s 集群"
                rules={[{ required: true, message: '选择目标集群（凭证「配置」页维护）' }]}
                extra="经 k8sgpt 对该集群做只读诊断；到点会话自动绑定 K8s 健康分析面"
              >
                <Select
                  placeholder="选择目标集群"
                  options={clusters}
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
        {/* forceRender：折叠态也挂载字段，防懒挂载导致提交缺值（同 CreateSessionModal 注释坑）。 */}
        <Collapse
          size="small"
          ghost
          items={[
            {
              key: 'adv',
              label: '高级选项（执行专家 / 执行策略 / 重叠与上限）',
              forceRender: true,
              children: (
                <>
                  {/* entry=chain 时同字段（expert_slug）承载链 slug——三入口补齐 UI 的最后一块 */}
                  <Form.Item noStyle shouldUpdate={(a, b) => a.entry !== b.entry}>
                    {({ getFieldValue }) =>
                      getFieldValue('entry') === 'chain' ? (
                        <Form.Item
                          name="expert_slug"
                          label="工作流"
                          rules={[{ required: true, message: '选择要派发的工作流' }]}
                          extra="到点以 entry=chain 建会话、按工作流节点编排（与报障同一治理链）；工作流停用时触发被 409 拦截"
                        >
                          <Select
                            showSearch
                            optionFilterProp="label"
                            placeholder="选择启用的工作流（工作流页维护）"
                            options={chainOptions}
                            notFoundContent="暂无启用的工作流：先到「工作流」页新建并启用"
                          />
                        </Form.Item>
                      ) : (
                        <Form.Item
                          name="expert_slug"
                          label="执行专家"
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
                    name="policy_mode"
                    label="执行策略"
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
                      <Radio.Group
                        options={[
                          { label: '跳过（推荐）', value: 'skip' },
                          { label: '并行', value: 'parallel' },
                        ]}
                      />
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
          <Button onClick={onClose}>取消</Button>
        </Space>
      </Form>
    </Drawer>
  );
}
