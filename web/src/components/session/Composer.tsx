// 底部输入条：@ant-design/x Sender（Enter 提交 / Shift+Enter 换行）。
// 终态会话的注入重开一轮编排；运行中注入自动排队、本轮成功收尾后续跑（后端消费）。
// onSubmit 返回 false（注入失败）时保留输入——长故障描述打两遍是真痛苦。
// composerDraftStore 外部预填（澄清快捷应答）：draft 变化即并入输入框，确认权在用户。
import { Sender } from '@ant-design/x';
import { useEffect, useState } from 'react';
import { useComposerDraftStore } from '../../store/composerDraftStore';

export function Composer(props: {
  terminal?: boolean;
  onSubmit: (text: string) => Promise<boolean> | boolean | void;
}) {
  const { terminal, onSubmit } = props;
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
    </div>
  );
}
