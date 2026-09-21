// 新建会话：报障/巡检/查询入口；成功后回调 onCreated(session_id)。
// host 为目标机标识：支持服务端可 SSH 直连的主机名/IP/~/.ssh/config 别名。
// 输入防抖/失焦触发连通性预检（ask-ops 转发）：探测是帮助不是门禁——不可达仅警告，
// 提交仍放行（机器暂时不可达不该挡住建会话，如维护窗口预约排查）。
import { App as AntApp, AutoComplete, Form, Input, Modal, Segmented, Select, Typography } from 'antd';
import {
  ApiOutlined,
  DeploymentUnitOutlined,
  CheckCircleOutlined,
  CloseCircleOutlined,
  DesktopOutlined,
  LoadingOutlined,
  QuestionCircleOutlined,
  SearchOutlined,
  AlertOutlined,
  SafetyOutlined,
} from '@ant-design/icons';
import { useEffect, useMemo, useRef, useState } from 'react';
import { ApiError, errMsg } from '../../api/client';
import { createSession } from '../../api/sessions';
import { listCredentials } from '../../api/credentials';
import { probeHost, type HostProbeView } from '../../api/hosts';
import { useSessionStore } from '../../store/sessionStore';
import { POLICY_MODE_OPTIONS, policyModePlain } from '../../utils/vocab';

// 入口三卡（首公里）：图标+人话说明动态跟随选中项；值域与后端 entry 词表同源。
const ENTRY_HINTS: Record<string, string> = {
  incident: '描述故障现象，自动分诊到对应专家诊断处置',
  patrol: '对目标机做一轮例行体检，输出健康结论',
  query: '问一个运维问题，直接给答案',
};

// 探测结果会话内缓存：同 host 60s 内不重复打后端（每次探测都是一次真实 TCP/ssh 连接）。
const PROBE_CACHE_TTL_MS = 60_000;
const probeCache = new Map<string, { at: number; value: HostProbeView | null; error?: string }>();

type ProbeState =
  | { kind: 'idle' }
  | { kind: 'probing' }
  | { kind: 'done'; host: string; value: HostProbeView | null; error?: string };

function renderProbeStatus(state: ProbeState) {
  if (state.kind === 'probing') {
    return (
      <Typography.Text type="secondary" style={{ fontSize: 11 }}>
        <LoadingOutlined style={{ marginRight: 4 }} />
        探测中…
      </Typography.Text>
    );
  }
  if (state.kind !== 'done') return null;
  const { host, value, error } = state;
  if (error || !value) {
    return (
      <Typography.Text type="warning" style={{ fontSize: 11 }}>
        <QuestionCircleOutlined style={{ marginRight: 4 }} />
        无法探测（{error || '服务不可用'}），不影响创建
      </Typography.Text>
    );
  }
  if (value.local) {
    return (
      <Typography.Text type="secondary" style={{ fontSize: 11 }}>
        <DesktopOutlined style={{ marginRight: 4 }} />
        本机执行：采集与命令将跑在 bianque 服务所在机器
      </Typography.Text>
    );
  }
  if (value.reachable) {
    return (
      <Typography.Text type="success" style={{ fontSize: 11 }}>
        <CheckCircleOutlined style={{ marginRight: 4 }} />
        可连接（{host}，{value.latency_ms}ms）
      </Typography.Text>
    );
  }
  return (
    <Typography.Text type="danger" style={{ fontSize: 11 }}>
      <CloseCircleOutlined style={{ marginRight: 4 }} />
      不可达：{value.reason || '未知原因'}（仍可创建）
    </Typography.Text>
  );
}

export function CreateSessionModal(props: {
  open: boolean;
  onClose: () => void;
  onCreated: (sessionId: string) => void;
  /** 显式绑定执行专家（专家粘性会话）：非空时创建的会话直派该专家，出域自动改派。 */
  pinnedExpert?: string;
  /** 预置入口（总览「报障/巡检」快捷按钮）：每次打开都按它重设，undefined 不干预。 */
  initialEntry?: 'incident' | 'patrol' | 'query';
}) {
  const { open, onClose, onCreated, pinnedExpert, initialEntry } = props;
  const { message } = AntApp.useApp();
  const [form] = Form.useForm();
  const [busy, setBusy] = useState(false);
  const [probe, setProbe] = useState<ProbeState>({ kind: 'idle' });
  // 高级选项（执行方式）默认收起：默认档「执行前需我确认」开箱即用；字段常驻挂载
  // （CSS 隐藏而非条件渲染），保证 submit 时 policy_mode 值必在。
  const [advOpen, setAdvOpen] = useState(false);
  const entryValue = Form.useWatch('entry', form);
  const policyValue = Form.useWatch('policy_mode', form);
  // 诊断目标二态：host=SSH 主机（现状语义）；k8s=K8s 集群（kubeconfig 凭证，经 k8sgpt 面诊断）。
  const [target, setTarget] = useState<'host' | 'k8s'>('host');
  const [clusterOptions, setClusterOptions] = useState<{ value: string }[]>([]);
  const debounceRef = useRef<ReturnType<typeof setTimeout>>();
  // 探测序号：竞态防护——慢的旧探测返回不得覆盖新输入的探测结果。
  const probeSeq = useRef(0);

  // 历史主机候选：从会话列表聚合去重（填过的机器大概率还要再填）。
  const sessions = useSessionStore((s) => s.sessions);
  const hostOptions = useMemo(() => {
    const seen = new Set<string>();
    for (const s of sessions) {
      const h = (s.host || '').trim();
      if (h) seen.add(h);
    }
    return Array.from(seen).map((h) => ({ value: h }));
  }, [sessions]);

  const currentHost = () => (form.getFieldValue('host') || '').trim();

  const runProbe = (raw: string) => {
    const host = raw.trim();
    const seq = ++probeSeq.current;
    if (!host) {
      setProbe({ kind: 'idle' });
      return;
    }
    const cached = probeCache.get(host);
    if (cached && Date.now() - cached.at < PROBE_CACHE_TTL_MS) {
      setProbe({ kind: 'done', host, value: cached.value, error: cached.error });
      return;
    }
    setProbe({ kind: 'probing' });
    probeHost(host)
      .then((value) => {
        probeCache.set(host, { at: Date.now(), value });
        if (seq === probeSeq.current) setProbe({ kind: 'done', host, value });
      })
      .catch((e) => {
        const err = errMsg(e, '服务不可用');
        probeCache.set(host, { at: Date.now(), value: null, error: err });
        if (seq === probeSeq.current) setProbe({ kind: 'done', host, value: null, error: err });
      });
  };

  // 防抖探测：停止输入 600ms 后自动触发；失焦立即触发。
  const scheduleProbe = () => {
    clearTimeout(debounceRef.current);
    debounceRef.current = setTimeout(() => runProbe(currentHost()), 600);
  };

  useEffect(() => {
    if (open) {
      // 快捷入口每次打开都重设（initialValues 只在首挂载生效，antd Modal 复用实例）
      if (initialEntry) form.setFieldValue('entry', initialEntry);
      // K8s 集群目标候选 = 启用的 kubeconfig 凭证（配置页维护）
      listCredentials()
        .then((r) =>
          setClusterOptions(
            (r.credentials ?? [])
              .filter((c) => c.type === 'kubeconfig' && c.enabled)
              .map((c) => ({ value: c.name })),
          ),
        )
        .catch(() => setClusterOptions([]));
      return;
    }
    // 弹窗关闭：清输入态与未决探测。
    clearTimeout(debounceRef.current);
    probeSeq.current++;
    setProbe({ kind: 'idle' });
  }, [open, initialEntry, form]);

  const submit = () => {
    form
      .validateFields()
      .then((v) => {
        setBusy(true);
        const k8s = target === 'k8s';
        return createSession(v.input, k8s ? '' : (v.host ?? ''), v.entry, pinnedExpert, v.policy_mode, k8s ? v.cluster : '').then((r) => {
          form.resetFields();
          onClose();
          onCreated(r.session_id);
        });
      })
      .then(() => undefined)
      .catch((e) => {
        if (e instanceof ApiError) message.error(e.message);
        // 表单校验错误留在表单上
      })
      .finally(() => setBusy(false));
  };

  const unreachable =
    probe.kind === 'done' && probe.value !== null && !probe.value.local && !probe.value.reachable;

  return (
    <Modal
      title={pinnedExpert ? `与 ${pinnedExpert} 对话` : '发起诊断'}
      open={open}
      onCancel={onClose}
      onOk={submit}
      confirmLoading={busy}
      okText={unreachable ? '仍要创建' : '发起'}
      cancelText="取消"
    >
      {pinnedExpert && (
        <Typography.Paragraph type="secondary" style={{ fontSize: 12, marginTop: -4 }}>
          本会话由该专家直接处理：多轮追问不再重新分诊；若话题超出其领域，会自动改派更合适的专家。
        </Typography.Paragraph>
      )}
      <Form form={form} layout="vertical" initialValues={{ entry: 'incident', policy_mode: 'confirm' }}>
        <Form.Item name="entry" style={{ marginBottom: 8 }} rules={[{ required: true }]}>
          <Segmented
            block
            options={[
              { value: 'incident', label: <span><AlertOutlined /> 报障</span> },
              { value: 'patrol', label: <span><SafetyOutlined /> 巡检</span> },
              { value: 'query', label: <span><SearchOutlined /> 查询</span> },
            ]}
          />
        </Form.Item>
        <Typography.Text type="secondary" style={{ display: 'block', fontSize: 11, marginBottom: 12, minHeight: 16 }}>
          {ENTRY_HINTS[entryValue] ?? ENTRY_HINTS.incident}
        </Typography.Text>
        {/* 高级选项：CSS 隐藏保字段挂载（Collapse 懒挂载会让 policy_mode 缺值）。 */}
        <div style={{ marginBottom: 12 }}>
          <Typography.Link style={{ fontSize: 12 }} onClick={() => setAdvOpen(!advOpen)}>
            高级选项
            <Typography.Text type="secondary" style={{ fontSize: 11, marginLeft: 6 }}>
              执行方式：{policyModePlain(policyValue)?.label ?? '执行前需我确认'}
            </Typography.Text>
          </Typography.Link>
          <div style={{ display: advOpen ? undefined : 'none', marginTop: 8 }}>
            <Form.Item
              name="policy_mode"
              label="执行方式"
              style={{ marginBottom: 8 }}
              extra={
                <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                  灾难命令黑名单与高危变更（L4）双确认在任何方式下都不豁免。
                </Typography.Text>
              }
            >
              <Select options={POLICY_MODE_OPTIONS} />
            </Form.Item>
          </div>
        </div>
        {/* 诊断目标二态：host=SSH 单机（现状语义）；k8s=K8s 集群（kubeconfig 凭证，k8sgpt 面诊断）。
            probe/目标主机输入仅在 host 态渲染——k8s 态经集群 sidecar 取数，SSH 探测无意义。 */}
        <Form.Item label="诊断目标" style={{ marginBottom: 8 }}>
          <Segmented
            block
            value={target}
            onChange={(v) => setTarget(v as 'host' | 'k8s')}
            options={[
              { value: 'host', label: <span><DesktopOutlined /> 主机（SSH）</span> },
              { value: 'k8s', label: <span><DeploymentUnitOutlined /> K8s 集群</span> },
            ]}
          />
        </Form.Item>
        {target === 'host' && (
          <Form.Item
            name="host"
            label={
              <>
                目标主机{' '}
                <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                  <ApiOutlined /> 停止输入后自动检测连通性
                </Typography.Text>
              </>
            }
            extra={
              <Typography.Text type="warning" style={{ fontSize: 11 }}>
                留空 = 仅在 bianque 服务所在本机执行采集/命令，不会作用于任何远程机器。
              </Typography.Text>
            }
            validateStatus={unreachable ? 'warning' : undefined}
          >
            <AutoComplete
              options={hostOptions}
              placeholder="主机名 / IP / SSH 别名（可下拉选历史主机）"
              onChange={scheduleProbe}
              onBlur={() => runProbe(currentHost())}
            />
          </Form.Item>
        )}
        {target === 'k8s' && (
          <Form.Item
            name="cluster"
            label="K8s 集群"
            rules={[{ required: true, message: '请选择目标集群（凭证「配置」页维护）' }]}
            extra="经 k8sgpt 对该集群做只读诊断；集群凭证 = kubeconfig 类型凭证（配置「配置」页维护）"
          >
            <Select
              placeholder="选择目标集群"
              options={clusterOptions}
              notFoundContent="暂无 kubeconfig 凭证：先到「配置」页添加"
            />
          </Form.Item>
        )}
        <div style={{ marginTop: -12, marginBottom: 12, minHeight: 18 }}>{renderProbeStatus(probe)}</div>
        <Form.Item
          name="input"
          label="问题描述"
          rules={[{ required: true, message: '请描述故障现象或巡检诉求' }]}
        >
          <Input.TextArea rows={4} placeholder="例：web-3 机器 load 飙高，SSH 变慢，请排查" />
        </Form.Item>
      </Form>
    </Modal>
  );
}
