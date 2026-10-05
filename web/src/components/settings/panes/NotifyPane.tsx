// 设置页·平台段「通知」Tab：IM 群机器人推送表单。form 实例与保存（saveGov）在壳——
// 治理/通知两 Tab 共用同一 form store（未挂载 Tab 的字段值仍在 store，任一侧保存都是
// 整份治理载荷）；本组件只做取值渲染，推送渠道选项随行。
import { Button, Card, Col, Form, Input, Row, Select, Switch, Typography } from 'antd';
import { SaveOutlined } from '@ant-design/icons';
import { PLATFORM_FOOTNOTE } from './constants';

const CHANNEL_OPTIONS = [
  { value: 'wecom', label: '企业微信' },
  { value: 'dingtalk', label: '钉钉' },
  { value: 'feishu', label: '飞书' },
  { value: 'raw', label: '原始文本' },
];

export function NotifyPane({ saving, onSave }: {
  saving: boolean;
  onSave: () => void;
}) {
  return (
    <>
      <Card
        title="通知推送（IM 群机器人）"
        extra={
          <Button type="primary" icon={<SaveOutlined />} loading={saving} onClick={onSave}>
            保存并生效
          </Button>
        }
      >
        <Form.Item name="notify_url" label="Webhook 地址" extra="企微/钉钉/飞书群机器人 webhook；留空=不推送（其余配置仍保留）">
          <Input.Password placeholder="https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=..." autoComplete="new-password" />
        </Form.Item>
        <Row gutter={16}>
          <Col span={12}>
            <Form.Item name="notify_channel" label="推送渠道">
              <Select options={CHANNEL_OPTIONS} />
            </Form.Item>
          </Col>
          <Col span={12}>
            <Form.Item name="session_reports" label="会话终态报告卡" valuePropName="checked" extra="手工会话终态推报告到群">
              <Switch />
            </Form.Item>
          </Col>
        </Row>
        <Form.Item name="notify_base_url" label="控制台外网前缀" extra="决策回链 <前缀>/console#approval=<id>；本机部署留空">
          <Input placeholder="https://bianque.example.com" allowClear />
        </Form.Item>
      </Card>
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        {PLATFORM_FOOTNOTE}
      </Typography.Text>
    </>
  );
}
