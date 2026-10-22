// 扁鹊小徽标（页头 logo）与运行心电条（会话状态旁）。
// live 时电路线快跳（1.15s，styles.css .bq-live 调速）+ 葫芦双搏动；空闲时线静止，
// 徽标保持安静的印章感——"心跳"只在有任务在诊时出现。
// plain：消息头像槽等「一屏多枚」的位置关掉 Tooltip——每行一个提示气泡既吵又挡视线。
import { Tooltip } from 'antd';

const MARK_ECG = 'M6.5 17 H9.5 L11 13.8 L13 19.6 L14.5 17 H17.5';

export function BianqueMark({ size = 22, live = false, plain = false }: { size?: number; live?: boolean; plain?: boolean }) {
  const mark = (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      aria-hidden
      className={live ? 'bq-live' : undefined}
      style={{ flexShrink: 0, display: 'block' }}
    >
      <g className={live ? 'bq-beat' : undefined}>
        <path
          d="M12 3.4 C15 3.4 16.6 5.6 16.4 8 C16.3 9.6 15.6 10.8 14.8 11.6 C16.9 12.5 19.4 14.2 19.4 17 C19.4 20.4 16 22.4 12 22.4 C8 22.4 4.6 20.4 4.6 17 C4.6 14.2 7.1 12.5 9.2 11.6 C8.4 10.8 7.7 9.6 7.6 8 C7.4 5.6 9 3.4 12 3.4 Z"
          style={{ fill: 'var(--bq-gourd-a)' }}
        />
      </g>
      <path
        className="bq-ecg-run"
        pathLength={100}
        d={MARK_ECG}
        stroke="#4096FF"
        strokeWidth="1.6"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
  if (plain) return mark;
  return <Tooltip title={live ? '诊断进行中 · 心跳正常' : '扁鹊待诊'}>{mark}</Tooltip>;
}

// 运行心电条：仅电路线的迷你条，挂在会话状态 Tag 旁，运行中实时跳动。
// size 可调（扁鹊特色件的可复用位）：octop 在这类「正在生成」位用**通用三点脉冲**，
// 扁鹊一律换成**心电跳**（我们的标识）——对标是抹平形态，不是抹平标识。
export function BianquePulse({ size = 32, height = 16 }: { size?: number; height?: number }) {
  const ecg = 'M1 8 H8 L11.5 2.5 L16 13.5 L19.5 8 H31';
  return (
    <svg
      width={size}
      height={height}
      viewBox="0 0 32 16"
      fill="none"
      aria-hidden
      className="bq-live"
      style={{ flexShrink: 0, display: 'block' }}
    >
      <path
        className="bq-ecg-run"
        pathLength={100}
        d={ecg}
        stroke="#4096FF"
        strokeWidth="2"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}
