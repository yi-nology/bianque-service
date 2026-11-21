// 工具卡共享原语（批次六百四十，从 ObservationFeed 迁出——注册表与通用行都要消费
// 这两件，留在 ObservationFeed 会成 ObservationFeed→registry→cards→ObservationFeed
// 循环）：OutputPre 输出视口 / ArgsPre 参数折叠 / prettyJson 美化。函数体逐字未动。
import { useEffect, useMemo, useRef, useState } from 'react';
import { Typography } from 'antd';
import { PRE_TEXT_STYLE } from '../../../theme';

export const PRE_STYLE: React.CSSProperties = {
  margin: '4px 0 0',
  fontSize: 11,
  color: 'var(--text-secondary)',
  ...PRE_TEXT_STYLE,
};

// 输出视口（对标 ZCode ToolLayout 输出 5 行视口+吸底）：收起态限高、默认吸底显示
// 尾部（排障主证据=最后几行/错误），上滚脱离底部出现渐隐提示「下方还有」；展开看全文。
// 输出本体不截断——视口只是阅读面收敛，展开后全文原样在 DOM（可选中复制）。
export function OutputPre({ text }: { text: string }) {
  const boxRef = useRef<HTMLDivElement | null>(null);
  const [open, setOpen] = useState(false);
  const [tail, setTail] = useState(true);
  useEffect(() => {
    const el = boxRef.current;
    if (el && !open) el.scrollTop = el.scrollHeight; // 收起态永远先看尾部
  }, [text, open]);
  const onScroll = () => {
    const box = boxRef.current;
    if (!box) return;
    // 跟随权语义（同 useAutoScroll）：贴底=尾部视图无渐隐；上滚脱离=渐隐提示下方还有
    setTail(box.scrollHeight - box.scrollTop - box.clientHeight < 24);
  };
  return (
    <div>
      <div
        ref={boxRef}
        className={`obs-output${open ? ' open' : ''}${!open && !tail ? ' fade' : ''}`}
        onScroll={onScroll}
      >
        <pre className="mono" style={PRE_STYLE}>{text}</pre>
      </div>
      <Typography.Text
        type="secondary"
        style={{ fontSize: 11, cursor: 'pointer', userSelect: 'none' }}
        onClick={() => setOpen((o) => !o)}
      >
        {open ? '收起输出' : '展开全文'}
      </Typography.Text>
    </div>
  );
}

// args 默认收起为一行摘要（spec 2026-09-20-workbench-round2 M3）：参数体是排障细节
// 而非阅读主路径，常驻 pre 会把观测流撑成长卷；点击展开完整 JSON，再点收起。
// tool-result 输出与执行终端块不收（那是排障主证据），只收调用侧参数。
export function ArgsPre({ args }: { args: string }) {
  const [open, setOpen] = useState(false);
  const summary = useMemo(() => {
    const flat = prettyJson(args).replace(/\s+/g, ' ').trim();
    return flat.length > 110 ? `${flat.slice(0, 110)}…` : flat;
  }, [args]);
  if (!open) {
    return (
      <Typography.Text
        className="mono"
        style={{ fontSize: 11, color: 'var(--text-arg)', cursor: 'pointer', userSelect: 'none' }}
        onClick={() => setOpen(true)}
      >
        <span style={{ color: 'var(--text-secondary)' }}>args </span>
        {summary}
        <span style={{ color: 'var(--text-secondary)' }}> · 展开</span>
      </Typography.Text>
    );
  }
  return (
    <div>
      <pre className="mono" style={{ ...PRE_STYLE, color: 'var(--text-arg)' }}>{prettyJson(args)}</pre>
      <Typography.Text
        type="secondary"
        style={{ fontSize: 11, cursor: 'pointer', userSelect: 'none' }}
        onClick={() => setOpen(false)}
      >
        收起参数
      </Typography.Text>
    </div>
  );
}

// args 是 JSON 串：能 parse 就美化，不能就原文
export function prettyJson(raw: string): string {
  try {
    return JSON.stringify(JSON.parse(raw), null, 2);
  } catch {
    return raw;
  }
}
