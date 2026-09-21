// 细顶栏（ChatGPT 式布局壳）：导航已上收左侧栏，顶栏只留当前页名 + 全局异常提示。
// 会话选中态不渲染本栏——SessionHeader 即该视图的顶栏（标题+元信息一体，不重复占行），
// SSE 断连指示随选中会话挂在 SessionHeader；此处只在无选中场景兜底展示资产页断连。
import { Badge, Tooltip } from 'antd';
import { routeLabel } from '../../routes';
import type { AssetView } from '../../store/assetNavStore';

export function TopBar({ view, showDisconnect }: { view: AssetView; showDisconnect: boolean }) {
  return (
    <div className="topbar">
      <div className="topbar-title">{view === 'sessions' ? '会话' : routeLabel(view)}</div>
      {showDisconnect && (
        <Tooltip title="实时推送未连接，正在自动重试；期间新事件由轮询补齐，不影响使用">
          <Badge status="error" text="连接断开" style={{ fontSize: 12 }} />
        </Tooltip>
      )}
    </div>
  );
}
