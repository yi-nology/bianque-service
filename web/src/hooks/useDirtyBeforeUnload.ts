// 刷新/关标签页脏守卫（批620）：有未保存修改时注册 beforeunload，浏览器弹原生
// 「离开此站点？」确认。应用内 hash 跳转无法在跳转**前**拦截（hashchange 在路由已切后
// 才触发，编辑树已销毁）——那条路由的兜底是草稿自动保存+恢复（见 automationEditDraft /
// chainDraft），所以本 hook 只负责真正的页面卸载路径。
import { useEffect } from 'react';

export function useDirtyBeforeUnload(dirty: boolean): void {
  useEffect(() => {
    if (!dirty) return;
    const onBeforeUnload = (e: BeforeUnloadEvent): void => {
      e.preventDefault();
      e.returnValue = '';
    };
    window.addEventListener('beforeunload', onBeforeUnload);
    return () => window.removeEventListener('beforeunload', onBeforeUnload);
  }, [dirty]);
}
