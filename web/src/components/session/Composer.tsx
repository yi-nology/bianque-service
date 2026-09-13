// 底部输入条：@ant-design/x Sender（Enter 提交 / Shift+Enter 换行）。
// 终态会话的注入重开一轮编排；运行中注入自动排队、本轮成功收尾后续跑（后端消费）；
// 运行中另有「接管并重启」（takeover：中断当前轮立即开新一轮）与「停止」（取消编排）。
// onSubmit/onTakeover 返回 false（注入失败）时保留输入——长故障描述打两遍是真痛苦。
// composerDraftStore 外部预填（澄清快捷应答）：draft 变化即并入输入框，确认权在用户。
import { PauseCircleOutlined } from '@ant-design/icons';
import { Sender } from '@ant-design/x';
import { Button, Popconfirm, Space, Tooltip } from 'antd';
import { useEffect, useState } from 'react';
import { useComposerDraftStore } from '../../store/composerDraftStore';

export function Composer(props: {
  terminal?: boolean;
  running?: boolean;
  onSubmit: (text: string) => Promise<boolean> | boolean | void;
  onTakeover?: (text: string) => Promise<boolean> | boolean | void;
  onStop?: () => void;
}) {
  const { terminal, running, onSubmit, onTakeover, onStop } = props;
  const [value, setValue] = useState('');
  const draft = useComposerDraftStore((s) => s.draft);
  const seq = useComposerDraftStore((s) => s.seq);
  const consume = useComposerDraftStore((s) => s.consume);

  useEffect(() => {
    if (seq > 0 && draft) {
      setValue(draft);
      consume();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [seq]);

  const takeoverSend = () => {
    const text = value.trim();
    if (!text || !onTakeover) return;
    setValue('');
    void Promise.resolve(onTakeover(text)).then((ok) => {
      if (ok === false) setValue(text);
    });
  };

  return (
    <div style={{ padding: 12, borderTop: '1px solid var(--border)' }}>
      <Sender
        placeholder={
          terminal
            ? '会话已结束：输入内容将重新触发一轮编排'
            : '补充信息（本轮结束后自动续跑）/ 多轮续跑（Enter 发送，Shift+Enter 换行）'
        }
        value={value}
        onChange={setValue}
        onSubmit={(text) => {
          void Promise.resolve(onSubmit(text)).then((ok) => {
            if (ok !== false) setValue('');
          });
        }}
      />
      {running && (
        <Space size={8} style={{ marginTop: 8 }}>
          <Popconfirm
            title="停止当前编排？"
            description="进行中的编排将被中断并落 cancelled 终态"
            okText="停止"
            cancelText="继续跑"
            onConfirm={() => onStop?.()}
          >
            <Button size="small" danger icon={<PauseCircleOutlined />}>
              停止
            </Button>
          </Popconfirm>
          <Tooltip title="中断当前编排，立即以这条消息开新一轮（已完成环节的摘要会带入下一轮）">
            <Button size="small" type="primary" ghost disabled={!value.trim()} onClick={takeoverSend}>
              接管并重启
            </Button>
          </Tooltip>
        </Space>
      )}
    </div>
  );
}
