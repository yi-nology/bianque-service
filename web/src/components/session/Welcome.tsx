// 欢迎台（ChatGPT 式空态，无选中会话时）：居中品牌 + 大标题 + 直发输入框。
// 直接回车即创建会话——业务类型（报障/巡检/问答）由意图识别从描述里自动确认，
// 诊断目标（本机/远程主机/K8s 集群）同样自动识别、识别不出时系统在会话里主动反问；
// 需要指定执行策略/专家时走「更多选项」弹窗。
import { App as AntApp, Button } from 'antd';
import { Sender } from '@ant-design/x';
import { useState } from 'react';
import { createSession } from '../../api/sessions';
import { errMsg } from '../../api/client';
import { BianqueEmpty } from '../shared/BianqueEmpty';

export function Welcome(props: {
  onCreated: (sessionId: string) => void;
  onAdvanced: () => void;
}) {
  const { onCreated, onAdvanced } = props;
  const { message } = AntApp.useApp();
  const [value, setValue] = useState('');
  const [busy, setBusy] = useState(false);

  const submit = () => {
    const text = value.trim();
    if (!text || busy) return;
    setBusy(true);
    void createSession(text, '', '')
      .then((r) => {
        setValue('');
        onCreated(r.session_id);
      })
      .catch((e) => message.error(errMsg(e, '创建失败')))
      .finally(() => setBusy(false));
  };

  return (
    <div className="welcome">
      <BianqueEmpty />
      <h1 className="welcome-title">我能帮你做什么？</h1>
      <p className="welcome-sub">报障描述、巡检请求或运维问题，直接输入回车即发起诊断</p>
      <div className="welcome-box">
        <div className="welcome-chips">
          <Button type="link" size="small" style={{ marginLeft: 'auto' }} onClick={onAdvanced}>
            更多选项（执行策略 / 指定专家）
          </Button>
        </div>
        <Sender
          value={value}
          onChange={setValue}
          onSubmit={() => submit()}
          loading={busy}
          placeholder="描述问题即可，如：web-01 负载飙到 8，接口超时"
        />
      </div>
    </div>
  );
}
