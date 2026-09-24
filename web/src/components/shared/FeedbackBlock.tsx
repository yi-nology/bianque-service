// 诊断质量反馈块（批次四十七）单源：「有帮助」一键直提；「有问题」两形态——
// issuePreset 传固定备注即快捷直提（审批卡），不传则弹备注输入（报告卡）。
// 反馈成功后定格「已反馈」标（一份报告一个反馈锚点；此前审批卡反馈后无定格）。
import { App as AntApp, Button, Input, Popconfirm, Space, Tag, Typography } from 'antd';
import { useState } from 'react';
import { createFeedback } from '../../api/feedback';
import { errMsg } from '../../api/client';

export function FeedbackBlock({ sessionId, issuePreset, disabled }: {
  sessionId: string;
  issuePreset?: string; // 固定备注（快捷档直提）；未传=弹输入框
  disabled?: boolean;
}) {
  const { message } = AntApp.useApp();
  const [given, setGiven] = useState<'helpful' | 'issue' | null>(null);
  const [comment, setComment] = useState('');
  const [busy, setBusy] = useState(false);

  const submit = (kind: 'helpful' | 'issue', withComment: string, okText: string) => {
    setBusy(true);
    void createFeedback(sessionId, kind, withComment)
      .then(() => {
        setGiven(kind);
        message.success(okText);
      })
      .catch((e) => message.error(errMsg(e, '反馈提交失败')))
      .finally(() => setBusy(false));
  };

  if (given !== null) {
    return (
      <div style={{ marginTop: 10 }}>
        <Tag color="green">已反馈 · {given === 'helpful' ? '有帮助' : '有问题'}</Tag>
      </div>
    );
  }
  return (
    <Space size={8} style={{ marginTop: 10 }}>
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        这份报告对你有帮助吗？
      </Typography.Text>
      <Button size="small" disabled={busy || disabled} onClick={() => submit('helpful', '', '感谢反馈')}>
        👍 有帮助
      </Button>
      {issuePreset !== undefined ? (
        <Button size="small" disabled={busy || disabled} onClick={() => submit('issue', issuePreset, '反馈已留档')}>
          ✎ 有问题
        </Button>
      ) : (
        <Popconfirm
          title="提交问题反馈？"
          description={
            <Input
              placeholder="具体问题（可选，≤2000 字）"
              value={comment}
              onChange={(ev) => setComment(ev.target.value)}
              style={{ width: 260, marginTop: 6 }}
            />
          }
          okText="提交"
          cancelText="取消"
          onConfirm={() => submit('issue', comment, '反馈已提交，会随诊断档案留档')}
        >
          <Button size="small" disabled={busy || disabled}>✎ 有问题</Button>
        </Popconfirm>
      )}
    </Space>
  );
}
