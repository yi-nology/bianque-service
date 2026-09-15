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
}) {
  const { open, onClose, onCreated, pinnedExpert } = props;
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
    if (open) return;
    // 弹窗关闭：清输入态与未决探测。
    clearTimeout(debounceRef.current);
    probeSeq.current++;
    setProbe({ kind: 'idle' });
  }, [open]);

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
          本会话绑定该专家：输入直派处理、多轮追问不再重新路由；若话题超出其领域，会自动出域改派（决策树可见）。
        </Typography.Paragraph>
      )}
      <Form form={form} layout="vertical" initialValues={{ entry: 'incident', policy_mode: 'confirm' }}>
        <Form.Item name="entry" label="入口" rules={[{ required: true }]}>
          <Select
            options={[
              { value: 'incident', label: '报障（incident）' },
              { value: 'patrol', label: '巡检（patrol）' },
              { value: 'query', label: '查询（query）' },
            ]}
          />
        </Form.Item>
        <Form.Item
          name="policy_mode"
          label="执行策略"
          extra={
            <Typography.Text type="secondary" style={{ fontSize: 11 }}>
              灾难命令黑名单与高危变更（L4）双确认在任何模式下都不豁免。
            </Typography.Text>
          }
        >
          <Select
            options={[
              { value: 'confirm', label: '变更前确认（默认）：执行类方案需人工审批' },
              { value: 'auto', label: '自动执行：低风险（L1/L2）系统代批，中高风险仍人工审批' },
              { value: 'plan', label: '计划模式：只出方案与审批，不实际执行' },
              { value: 'full', label: '完全访问：中风险及以下（≤L3）系统代批，仅高危人工双确认' },
            ]}
          />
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
