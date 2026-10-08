// 新会话表单（首公里高级档，瘦身版）：一句话发起。业务类型（报障/巡检/问答/通用任务）
// 与诊断目标（本机 / 远程主机 / K8s 集群或 Pod）都不再手选——由意图识别从描述里自动
// 确认，识别不出时系统在会话里主动反问（scheduler/target.go，@target: 状态机）。
// 二百一十三起发起类入口（侧栏「新会话」/命令面板/总览「对话」）已直回欢迎台空态直发，
// 本弹窗只承接显式绑定入口：欢迎台「更多选项」高级表单（执行策略）与专家粘性
// （ExpertsView「与 TA 对话」，pinnedExpert 直派）。
import { App as AntApp, Form, Input, Modal, Select, Typography } from 'antd';
import { useState } from 'react';
import { ApiError } from '../../api/client';
import { createSession } from '../../api/sessions';
import { POLICY_MODE_OPTIONS, policyModePlain } from '../../utils/vocab';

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
    </Modal>
  );
}
