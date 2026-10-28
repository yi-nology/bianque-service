// 工具名匹配判据（批次四百五十五）。
//
// mcpkit v0.9.0 起，工具的**暴露名**（给模型看的、也是事件面 `payload.tool` 里的
// 那个）带 server 命名空间：
//
//   'ask-ops.get_performance_snapshot'  ← 暴露名（模型侧、事件面）
//   'get_performance_snapshot'          ← 原始名（server 登记的、发过去用的）
//
// 两种形态都在流通 ⇒ 只认裸名的判据会**静默漏判**（事件照收、统计照跑，
// 但那一条永远匹配不上 ⇒ 表现为「该工具的数据全空」而不报错）。
//
// ⭐ 判据单源放这里，消费点引它，不各写一份字符串拼接。
// ⚠️ 跨 server **同名**的工具不可用本判据区分（'a.x' 与 'b.x' 都以 '.x' 结尾）
// —— 那时必须用全名比较（暴露名本身唯一）。
/**
 * 工具名匹配：兼容裸名与带 server 命名空间的暴露名。
 *
 * @param exposed 事件面/模型侧看到的工具名（可能带 'server.' 前缀）
 * @param raw     原始工具名（如 'get_performance_snapshot'）
 */
export function isToolNamed(exposed: string | undefined | null, raw: string): boolean {
  if (!exposed || !raw) return false;
  if (exposed === raw) return true;
  return exposed.endsWith(`.${raw}`);
}
