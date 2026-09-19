// 新建会话：报障/巡检/查询入口；成功后回调 onCreated(session_id)。
// host 为目标机标识：支持服务端可 SSH 直连的主机名/IP/~/.ssh/config 别名。
// 输入防抖/失焦触发连通性预检（ask-ops 转发）：探测是帮助不是门禁——不可达仅警告，
// 提交仍放行（机器暂时不可达不该挡住建会话，如维护窗口预约排查）。
import { App as AntApp, AutoComplete, Form, Input, Modal, Select, Typography } from 'antd';
import {
  ApiOutlined,
  CheckCircleOutlined,
  CloseCircleOutlined,
  DesktopOutlined,
  LoadingOutlined,
  QuestionCircleOutlined,
} from '@ant-design/icons';
import { useEffect, useMemo, useRef, useState } from 'react';
import { ApiError } from '../../api/client';
import { createSession } from '../../api/sessions';
import { probeHost, type HostProbeView } from '../../api/hosts';
import { useSessionStore } from '../../store/sessionStore';
import { POLICY_MODE_OPTIONS } from '../../utils/vocab';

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
        const err = e instanceof Error ? e.message : '服务不可用';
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
        return createSession(v.input, v.host ?? '', v.entry, pinnedExpert, v.policy_mode).then((r) => {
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
      title={pinnedExpert ? `与 ${pinnedExpert} 对话` : '新建会话'}
      open={open}
      onCancel={onClose}
      onOk={submit}
      confirmLoading={busy}
      okText={unreachable ? '仍要创建' : '创建'}
      cancelText="取消"
    >
      {pinnedExpert && (
        <Typography.Paragraph type="secondary" style={{ fontSize: 12, marginTop: -4 }}>
          本会话由该专家直接处理：多轮追问不再重新分诊；若话题超出其领域，会自动改派更合适的专家。
        </Typography.Paragraph>
      )}
      <Form form={form} layout="vertical" initialValues={{ entry: 'incident', policy_mode: 'confirm' }}>
        <Form.Item name="entry" label="入口" rules={[{ required: true }]}>
          <Select
            options={[
              { value: 'incident', label: '报障：出了问题，需要诊断处理' },
              { value: 'patrol', label: '巡检：没出问题，做一轮体检' },
              { value: 'query', label: '查询：问一个问题' },
            ]}
          />
        </Form.Item>
        <Form.Item
          name="policy_mode"
          label="执行方式"
          extra={
            <Typography.Text type="secondary" style={{ fontSize: 11 }}>
              灾难命令黑名单与高危变更（L4）双确认在任何方式下都不豁免。
            </Typography.Text>
          }
        >
          <Select options={POLICY_MODE_OPTIONS} />
        </Form.Item>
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
