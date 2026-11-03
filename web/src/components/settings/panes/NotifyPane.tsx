// 设置页·平台段「通知」Tab：IM 群机器人推送表单。form 实例与保存（saveGov）在壳——
// 治理/通知两 Tab 共用同一 form store（未挂载 Tab 的字段值仍在 store，任一侧保存都是
// 整份治理载荷）；本组件只做取值渲染，推送渠道选项随行。
//
// 三态控件（批次四百七十一）：清空/清选择=跟随文件基座；文本留空=显式空=不推送，
// ↺ 链接回落基座（tri.tsx TriExtra）。
import { Button, Card, Col, Form, Input, Row, Select, Typography } from 'antd';
import { SaveOutlined } from '@ant-design/icons';
import type { GovernanceSettingsView } from '../../../types/api';
import { PLATFORM_FOOTNOTE } from './constants';
import { TriExtra } from './tri';

const CHANNEL_OPTIONS = [
  { value: 'wecom', label: '企业微信' },
  { value: 'dingtalk', label: '钉钉' },
  { value: 'feishu', label: '飞书' },
  { value: 'raw', label: '原始文本' },
];

const TRI_BOOL_OPTIONS = [
  { value: true, label: '开启' },
  { value: false, label: '关闭' },
];

export function NotifyPane({ gov, saving, onSave }: {
  gov: GovernanceSettingsView | null;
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
        <Form.Item
          name="notify_url"
          label="Webhook 地址"
          extra={<TriExtra name="notify_url" note="留空=不推送（其余配置仍保留）；↺ 回落文件基座" />}
        >
          <Input.Password
            placeholder={gov?.notify_url ? `跟随基座（当前生效 ${gov.notify_url}）` : 'https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=...'}
            autoComplete="new-password"
            allowClear
          />
        </Form.Item>
        <Row gutter={16}>
          <Col span={12}>
            <Form.Item
              name="notify_channel"
              label="推送渠道"
              extra={<TriExtra name="notify_channel" note="留空=跟随基座" />}
            >
              <Select allowClear options={CHANNEL_OPTIONS}
                placeholder={gov?.notify_channel ? `跟随基座（当前生效 ${gov.notify_channel}）` : '跟随基座'} />
            </Form.Item>
          </Col>
          <Col span={12}>
            <Form.Item
              name="session_reports"
              label="会话终态报告卡"
              extra={
                <TriExtra name="session_reports"
                  note={`留空=跟随基座（当前生效 ${gov?.session_reports ? '开' : '关'}）；手工会话终态推报告到群`} />
              }
            >
              <Select allowClear options={TRI_BOOL_OPTIONS}
                placeholder={`跟随基座（当前生效 ${gov?.session_reports ? '开' : '关'}）`} />
            </Form.Item>
          </Col>
        </Row>
        <Form.Item
          name="notify_base_url"
          label="控制台外网前缀"
          extra={<TriExtra name="notify_base_url" note="决策回链 <前缀>/console#approval=<id>；留空=显式清空；↺ 回落文件基座" />}
        >
          <Input placeholder="https://bianque.example.com" allowClear />
        </Form.Item>
      </Card>
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        {PLATFORM_FOOTNOTE}
      </Typography.Text>
    </>
  );
}
