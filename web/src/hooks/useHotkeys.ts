// 键盘快捷键统一注册中心（批次二百九十九，差距审计 P2-9）：此前 keydown 散点五处
//（App/SessionList/EventTimeline/ChainDagEditor/BrainView 各挂 window listener），
// 冲突与发现性都差——同一组合被两处消费时行为未定义（后注册者可能先执行），新快捷键
// 无处宣告也无处发现。
//
// 形态：useHotkeys(…keys) 声明式注册（mount 注册/unmount 注销），模块级单 listener
// 分发（不再每组件各挂 window）；组合冲突 console.warn 定位到注册者 id + 后注册者胜
//（显式规则，替代「未定义」）；desc 汇入 listHotkeys() 作发现性数据源（帮助面/命令
// 面板后续消费）。skipInputs=输入元素聚焦时让位（缺省 true，存量各处同款守卫收编
// 单源）；when=作用域闸（如画布模式）。注册是 mount 一次性闭包——随渲染变化的值走
// ref 镜像（ChainDagEditor hotkeyStateRef 范式），不重挂。
// 收编收官（批二百九十九追一，WIP 清场后）：五处散点全部迁毕，window keydown 单源
// 在此。
import { useEffect } from 'react';

export interface Hotkey {
  /** 注册者标识（组件名——冲突告警定位用）。 */
  id: string;
  /** 触发键：'/'、'Delete'、'Escape'；修饰组合 'Mod+k'/'Mod+f'（Mod=⌘/Ctrl 自适应）。 */
  keys: string[];
  /** 发现性文案（listHotkeys 数据源）。 */
  desc: string;
  handler: (e: KeyboardEvent) => void;
  /** 作用域闸：返回 false 不触发（缺省恒真）。 */
  when?: () => boolean;
  /** 输入元素（INPUT/TEXTAREA/contentEditable）聚焦时让位（缺省 true）。 */
  skipInputs?: boolean;
}

// 注册表：键=规范化组合 → Hotkey（冲突后注册者胜）。
const registry = new Map<string, Hotkey>();
let listenerInstalled = false;

// normalizeCombo 组合规范化（小写归一作注册表键；Mod 匹配语义在 matches）。
function normalizeCombo(keys: string[]): string {
  return keys.map((k) => k.toLowerCase()).join('|');
}

function matches(hk: Hotkey, e: KeyboardEvent): boolean {
  return hk.keys.some((k) => {
    const lower = k.toLowerCase();
    if (lower.startsWith('mod+')) {
      return (e.metaKey || e.ctrlKey) && !e.altKey && e.key.toLowerCase() === lower.slice(4);
    }
    return !e.metaKey && !e.ctrlKey && !e.altKey && e.key.toLowerCase() === lower;
  });
}

function onKeydown(e: KeyboardEvent): void {
  const t = e.target as HTMLElement | null;
  const inInput = !!t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.isContentEditable);
  for (const hk of registry.values()) {
    if (hk.skipInputs !== false && inInput) continue;
    if (hk.when && !hk.when()) continue;
    if (matches(hk, e)) {
      hk.handler(e);
      return; // 单发：一事件只触发一个快捷键（后注册者胜在注册时已定）
    }
  }
}

function ensureListener(): void {
  if (listenerInstalled) return;
  window.addEventListener('keydown', onKeydown);
  listenerInstalled = true;
}

/** 注册一批快捷键（组件 mount 时调用，unmount 自动注销）。 */
export function useHotkeys(...keys: Hotkey[]): void {
  useEffect(() => {
    const added: string[] = [];
    for (const hk of keys) {
      const combo = normalizeCombo(hk.keys);
      const prev = registry.get(combo);
      if (prev && prev.id !== hk.id) {
        // 冲突告警（定位到两个注册者）：显式「后注册者胜」规则替代未定义行为。
        console.warn(`[hotkeys] 组合冲突 ${hk.keys.join('+')}: ${prev.id} → ${hk.id}（后注册者胜）`);
      }
      registry.set(combo, hk);
      added.push(combo);
    }
    ensureListener();
    return () => {
      for (const combo of added) {
        // 只清自己的注册（冲突后注册者卸载不复活前者——简单规则，前者要复活须重挂）。
        registry.delete(combo);
      }
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
}

/** 发现性数据源：全部在册快捷键（帮助面/命令面板消费）。 */
export function listHotkeys(): Hotkey[] {
  return [...registry.values()];
}
