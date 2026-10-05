// 信封（biz/router/handlers/middleware.go SuccessResp/Fail 的统一包裹）。
export interface Envelope<T> {
  code: number;
  message: string;
  data: T;
}
