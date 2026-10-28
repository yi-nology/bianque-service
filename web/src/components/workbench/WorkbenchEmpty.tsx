// 工作台子面板的占位壳（批次四百五十五）。
//
// 阶段一只有壳，阶段二起逐个替换成真面板。占位必须**写明阶段与下一步**，
// 不能只显示「暂无数据」——那会让人以为功能坏了。
import type { ReactNode } from 'react';

export interface WorkbenchEmptyProps {
  icon: ReactNode;
  title: string;
  detail: string;
  stage: string;
  /** 附加信息（如当前绑定的会话 id）——让多会话场景能确认面板绑的是哪个。 */
  children?: ReactNode;
}

export function WorkbenchEmpty({ icon, title, detail, stage, children }: WorkbenchEmptyProps) {
  return (
    <div className="workbench-empty">
      <div className="workbench-empty-icon" aria-hidden>
        {icon}
      </div>
      <div className="workbench-empty-title">{title}</div>
      <div className="workbench-empty-detail">{detail}</div>
      {children ? <div className="workbench-empty-extra mono">{children}</div> : null}
      <div className="workbench-empty-stage">阶段：{stage}</div>
    </div>
  );
}
