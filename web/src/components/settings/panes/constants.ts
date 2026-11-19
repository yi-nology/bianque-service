// 设置页平台段三 Tab（模型/治理/通知）共享的展示常量。
export const FIELD_TIP = { color: 'var(--text-secondary)' };

export const PLATFORM_FOOTNOTE =
  '保存值写入数据库覆盖层（重启保持）；字段清空/置 0=回落 etc/config 文件基座。进行中的编排与已创建的审批单按创建时的配置执行。';

// 治理/通知三态载荷字段（批次四百七十一，批次六百一十五下沉到常量模块）：
// 字段缺席=回落文件基座，显式值=覆盖。表单值 null/undefined=跟随基座 ⇒ 不出键；
// 显式 0/false/'' 是**该值本身**照发（旧「0/空串=回落」契约是死条文且会抹掉
// session_timeout=0 的关闭墙钟语义）。
// 三个消费点同源：壳的保存载荷（toGovPayload）、回填（toGovFormValues）、
// 治理页「全部回落文件基座」批量置空。
export const TRI_FIELDS = [
  'session_timeout_minutes', 'step_timeout_seconds', 'approval_timeout_minutes',
  'fast_track_timeout_minutes', 'fast_track_max_risk', 'semantic_min_score', 'websearch_top_k',
  'require_separate_approver', 'fast_track_enabled', 'chain_allow_execute',
  'judge_enabled', 'session_reports', 'semantic_enabled',
  'notify_url', 'notify_channel', 'notify_base_url', 'websearch_base_url',
] as const;