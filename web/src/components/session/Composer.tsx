// 底部输入条：@ant-design/x Sender（Enter 提交 / Shift+Enter 换行）。
// 终态会话的注入会重新触发编排，placeholder 相应提示。
import { Sender } from '@ant-design/x';
import { useState } from 'react';

export function Composer(props: { terminal?: boolean; onSubmit: (text: string) => void }) {
  const { terminal, onSubmit } = props;
  const [value, setValue] = useState('');
  return (
    <div style={{ padding: 12, borderTop: '1px solid #2c3245' }}>
      <Sender
        placeholder={
          terminal
            ? '会话已结束：输入内容将重新触发一轮编排'
            : '补充信息 / 多轮续跑（Enter 发送，Shift+Enter 换行）'
        }
        value={value}
        onChange={setValue}
        onSubmit={(text) => {
          onSubmit(text);
          setValue('');
        }}
      />
    </div>
  );
}
