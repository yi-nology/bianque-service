// 新会话表单（首公里高级档，瘦身版）：一句话发起。业务类型（报障/巡检/问答/通用任务）
// 与诊断目标（本机 / 远程主机 / K8s 集群或 Pod）都不再手选——由意图识别从描述里自动
// 确认，识别不出时系统在会话里主动反问（scheduler/target.go，@target: 状态机）。
// 二百一十三起发起类入口（侧栏「新会话」/命令面板/总览「对话」）已直回欢迎台空态直发，
// 本弹窗只承接显式绑定入口：欢迎台「更多选项」高级表单（执行策略）与专家粘性
// （ExpertsView「与 TA 对话」，pinnedExpert 直派）。
import { App as AntApp, Button, Form, Input, Modal, Select, Typography } from 'antd';
import { useState } from 'react';
import { ApiError, errMsg } from '../../api/client';
import { probeHost } from '../../api/hosts';
import { createSession } from '../../api/sessions';
import { useAuthStore } from '../../store/authStore';
import type { HostProbeView } from '../../types/api';
import { POLICY_MODE_OPTIONS, policyModePlain } from '../../utils/vocab';

// 主机预检结果三态措辞（**互斥，勿合并**）：
// - available=false：探测**没做成**。成因有四类（后端 host_svc.go Probe 的 reason 原文
//   各不相同）：① 地址非法（白名单拒）② MCP 未启用 ③ 工具取不到/调用失败
//   ④ 返回不可解析。四类里只有部分属于「平台侧没就绪」——① 是**用户输入非法**，
//   一律冠成「探测面未就绪」= 误报归因，把用户导向「平台没配探测面」的错方向。
//   ⇒ 前缀取中性措辞「探测未完成」，**归因交回 reason 原文**（后端给的，前端不替它
//   归因）。该档不写「不可达」：探测都没做成，无从判断主机通不通。
// - available && !reachable：探测做成了，但 SSH 真连不上 ⇒ 「不可达」。
// - available && reachable：通 ⇒ 「可达（xxms）」；local=host 指向服务本机时补「本机」。
// ⚠️ reason 是后端原文，**可能自身含「不可达」等字样**（工具调用失败时透传的底层错误
//   文本）——不许写「不可达」的是**组件自身给出的结论前缀**，reason 原样透传不改写。
function probeVerdict(v: HostProbeView): { text: string; tone: 'success' | 'warning' | 'danger' } {
  if (!v.available) {
    return { text: v.reason ? `探测未完成：${v.reason}` : '探测未完成', tone: 'warning' };
  }
  if (!v.reachable) {
    return { text: v.reason ? `不可达：${v.reason}` : '不可达', tone: 'danger' };
  }
  return { text: `可达（${v.latency_ms}ms${v.local ? '，本机' : ''}）`, tone: 'success' };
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
  // 高级选项（执行方式）默认收起：默认档「执行前需我确认」开箱即用；字段常驻挂载
  // （CSS 隐藏而非条件渲染），保证 submit 时 policy_mode 值必在。
  const [advOpen, setAdvOpen] = useState(false);
  const policyValue = Form.useWatch('policy_mode', form);

  // ── 主机预检（批次五百五十六 D）────────────────────────────────────────────
  // 预检入口 **admin-only**：后端 biz/handler/bianque 的 ProbeHost 用 requirePerm(ctx,
  // c, PermProbeExecute)，能力矩阵里该能力只授予 RoleAdmin；本弹窗在顶栏与专家页对
  // **所有角色**可见 ⇒ 非 admin 点进去必然 403「无权执行该操作」。
  // 这是**体验门控**，不是安全边界：后端 requirePerm 仍是唯一权威，前端不构成旁路。
  // 取舍：后端在「鉴权总闸关闭（受信网络模式）」下会放行匿名，但前端**无从得知总闸
  // 状态**（/api/v1/auth/me 只给 identity/role/anonymous/remaining），故按角色收口，
  // 与 CredentialsView 的 admin-only 取舍同款。
  const isAdmin = useAuthStore((s) => s.role === 'admin');
  // 独立受控 state，**不进 Form**：本弹窗 createSession 故意不传 host（目标由意图
  // 路由识别或系统反问），把主机写成表单字段等于改掉创建语义；预检结果只作参考。
  const [probeHostVal, setProbeHostVal] = useState('');
  const [probeResult, setProbeResult] = useState<HostProbeView | null>(null);
  const [probing, setProbing] = useState(false);

  const runProbe = async () => {
    const h = probeHostVal.trim();
    if (!h) return;
    setProbing(true);
    try {
      setProbeResult(await probeHost(h));
    } catch (e) {
      message.error(errMsg(e, '预检失败'));
    } finally {
      setProbing(false);
    }
  };
  const verdict = probeResult ? probeVerdict(probeResult) : null;

  const submit = () => {
    form
      .validateFields()
      .then((v) => {
        setBusy(true);
        // entry/host/cluster 全部不传：entry 由意图路由决定，目标由系统识别或在会话里反问。
        return createSession(v.input, '', '', pinnedExpert, v.policy_mode, undefined, undefined, v.custom_instruction).then((r) => {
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

  return (
    <Modal
      title={pinnedExpert ? `与 ${pinnedExpert} 对话` : '对话'}
      open={open}
      onCancel={onClose}
      onOk={submit}
      confirmLoading={busy}
      okText="发起"
      cancelText="取消"
    >
      {pinnedExpert && (
        <Typography.Paragraph type="secondary" style={{ fontSize: 12, marginTop: -4 }}>
          本会话由该专家直接处理：多轮追问不再重新分诊；若话题超出其领域，会自动改派更合适的专家。
        </Typography.Paragraph>
      )}
      <Form form={form} layout="vertical" initialValues={{ policy_mode: 'confirm' }}>
        <Typography.Text type="secondary" style={{ display: 'block', fontSize: 11, marginBottom: 12 }}>
          业务类型与目标（报障 / 巡检 / 问答 / 通用任务，本机 / 远程主机 / K8s 集群或 Pod）会从描述里自动识别；
          识别不出时系统会在会话里向你确认，描述里带上主机名、IP 或集群名可跳过提问。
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
            {/* 会话级自定义设定（批次二百三十五「灵魂设定」）：可选，注入本会话每个环节。 */}
            <Form.Item
              name="custom_instruction"
              label="会话设定（可选）"
              style={{ marginBottom: 8 }}
              extra={
                <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                  答复口吻、侧重、禁忌等偏好，注入本会话每个环节；不改审批闸门与平台纪律。
                </Typography.Text>
              }
            >
              <Input.TextArea
                rows={3}
                maxLength={2000}
                showCount
                placeholder="例：结论先给一句话摘要；引用日志保留原文；不要建议重启生产服务。"
              />
            </Form.Item>
          </div>
        </div>
        <Form.Item
          name="input"
          label="问题或任务描述"
          rules={[{ required: true, message: '请描述你的问题或任务' }]}
        >
          <Input.TextArea rows={4} placeholder="例：web-3 机器 load 飙高，SSH 变慢，请排查" />
        </Form.Item>
      </Form>
      {/* 主机预检（可选，admin-only）：放在 Form 外——受控输入不落表单字段，也不参与提交。 */}
      {isAdmin && (
        <div style={{ marginTop: 12, padding: 10, border: '1px solid #f0f0f0', borderRadius: 6 }}>
          <Typography.Text type="secondary" style={{ display: 'block', fontSize: 11, marginBottom: 6 }}>
            主机预检（可选）：发起前先探一次 SSH 可达性，结果仅作参考，不写入会话。
          </Typography.Text>
          <div style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
            <Input
              size="small"
              value={probeHostVal}
              onChange={(e) => setProbeHostVal(e.target.value)}
              onPressEnter={runProbe}
              placeholder="主机名或 IP（例：10.0.0.1、web-3）"
              style={{ flex: 1 }}
            />
            <Button size="small" loading={probing} disabled={probing} onClick={runProbe}>
              主机预检
            </Button>
          </div>
          {verdict && (
            <div style={{ marginTop: 6 }}>
              <Typography.Text type={verdict.tone} style={{ fontSize: 12 }}>
                {verdict.text}
              </Typography.Text>
            </div>
          )}
        </div>
      )}
    </Modal>
  );
}
