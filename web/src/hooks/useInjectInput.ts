// 注入输入统一反馈通道（批三百，自 App submitInput 提出）：Composer 发送、用户消息
// 「重新生成」一键重问共用同一条注入+反馈路径——回包状态语义（created=开新轮+等待
// 指示/takeover degraded=接管降级排队/运行中排队）与文案单源，避免两处各写一份漂移。
import { App as AntApp } from 'antd';
import { injectInput } from '../api/sessions';
import { errMsg } from '../api/client';
import { useSessionStore } from '../store/sessionStore';

export interface InjectOpts {
  takeover?: boolean;
  fileIds?: string[];
}

export function useInjectInput(): (sessionID: string, text: string, opts?: InjectOpts) => Promise<boolean> {
  const { message } = AntApp.useApp();
  const beginAwaitReply = useSessionStore((s) => s.beginAwaitReply);
  return async (sessionID: string, text: string, opts: InjectOpts = {}): Promise<boolean> => {
    const { takeover = false, fileIds = [] } = opts;
    if (!sessionID || !text.trim()) return false;
    try {
      const r = await injectInput(sessionID, text.trim(), { takeover, fileIds });
      // 回包 status 是注入后的会话状态：created=终态已重开一轮；running/waiting_approval=运行中排队
      if (r.status === 'created') {
        message.success('已注入，新一轮编排已排入');
        beginAwaitReply(); // 空窗期等待指示（状态翻转后由诊断等待屏接管）
      } else if (takeover && r.degraded) {
        // degraded = 取消句柄未命中（编排恰在收尾/他副本）——接管降级为排队。这是
        // 与用户「已打断」预期相反的语义，warning 长驻提示而非易淹没的 info。
        message.warning('当前轮次无法立即打断：本轮跑完后将以你的新指令自动续跑', 8);
      } else if (takeover) {
        message.success('已接管，正在停止当前编排并以新指令重启');
      } else {
        message.success('已收到，本轮结束后自动续跑');
      }
      return true;
    } catch (e) {
      message.error(errMsg(e, '注入失败'));
      return false;
    }
  };
}
