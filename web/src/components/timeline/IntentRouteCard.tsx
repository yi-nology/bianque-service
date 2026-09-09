// 意图路由卡：target/priority/source + 路由理由；clarify 路径突出反问。
import { Card, Space, Tag, Typography } from 'antd';
import { AimOutlined } from '@ant-design/icons';

export function IntentRouteCard(props: {
  target: string;
  priority: string;
  source: string;
  reason: string;
  question: string;
}) {
  const { target, priority, source, reason, question } = props;
  return (
    <Card size="small">
      <Space direction="vertical" size={2} style={{ width: '100%' }}>
        <Space wrap size={6}>
          <AimOutlined style={{ color: '#5b8ff6' }} />
          <b style={{ fontSize: 13 }}>意图路由</b>
          {target && <Tag color="blue" style={{ marginRight: 0 }}>{target}</Tag>}
          {priority && <Tag color="purple" style={{ marginRight: 0 }}>{priority}</Tag>}
          {source && (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              source={source}
            </Typography.Text>
          )}
        </Space>
        {reason && (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {reason}
          </Typography.Text>
        )}
        {question && (
          <Typography.Paragraph style={{ marginBottom: 0, fontSize: 13 }}>
            需要澄清：{question}
          </Typography.Paragraph>
        )}
      </Space>
    </Card>
  );
}
