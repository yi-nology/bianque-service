// 信封（ekit 中间件 SuccessResp/Fail 的统一包裹）——唯一手写件：Envelope 是中间件层
// 概念，IDL 不覆盖；批次一百六十五补 trace_id 对齐 wire 实际形态。
export interface Envelope<T> {
  code: number;
  message: string;
  data: T;
  trace_id?: string;
}
