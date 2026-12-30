/**
 * 全局通用状态语义与视觉标准（Single Source of Truth）
 *
 * 设计规范详见 docs/STATUS-STANDARD.md。
 * 所有页面状态徽章（StatusBadge）、表格筛选、进度条与统计图表均必须从此模块读取状态色阶、
 * 默认中文文案与呼吸动效标记，严禁在各业务组件内散写十六进制色值或混用语义色。
 */

export type StatusTone =
  | 'success'
  | 'info'
  | 'sleep'
  | 'processing'
  | 'warning'
  | 'danger'
  | 'neutral';

export interface StatusToneStyle {
  /** 前景文字与状态圆点颜色（CSS 变量） */
  color: string;
  /** 柔和胶囊背景颜色（CSS 变量） */
  bg: string;
  /** 图表（ECharts 饼图/柱图等）统一取值（CSS 变量） */
  chartColor: string;
}

export interface StatusDefinition {
  /** 归属 7 大语义色阶之一 */
  tone: StatusTone;
  /** 默认中文展示文案 */
  label: string;
  /** 是否属于活跃异步过渡态（启用圆点呼吸脉冲动效） */
  animated?: boolean;
}

export interface ResolvedStatusMeta {
  value: string;
  tone: StatusTone;
  label: string;
  color: string;
  bg: string;
  chartColor: string;
  animated: boolean;
}

/**
 * 7 大标准语义色阶令牌映射（浅色 / 深色主题由 web/src/style.css 统一维护）
 */
export const STATUS_TONE_STYLES: Record<StatusTone, StatusToneStyle> = {
  success: {
    color: 'var(--ok)',
    bg: 'var(--ok-soft)',
    chartColor: 'var(--ok)',
  },
  info: {
    color: 'var(--info)',
    bg: 'var(--info-soft)',
    chartColor: 'var(--info)',
  },
  sleep: {
    color: 'var(--sleep)',
    bg: 'var(--sleep-soft)',
    chartColor: 'var(--sleep)',
  },
  processing: {
    color: 'var(--accent)',
    bg: 'var(--accent-soft)',
    chartColor: 'var(--accent)',
  },
  warning: {
    color: 'var(--warn)',
    bg: 'var(--warn-soft)',
    chartColor: 'var(--warn)',
  },
  danger: {
    color: 'var(--danger)',
    bg: 'var(--danger-soft)',
    chartColor: 'var(--danger)',
  },
  neutral: {
    color: 'var(--text-secondary)',
    bg: 'var(--bg-subtle)',
    chartColor: 'var(--text-muted)',
  },
};

/**
 * 全局标准状态字典（覆盖应用、算力节点、数据节点、任务流水线、账单安全与通用业务枚举）
 */
export const STATUS_REGISTRY: Record<string, StatusDefinition> = {
  // 1. success（绿色）：健康 / 在线 / 生效 / 成功
  running: { tone: 'success', label: '运行中' },
  online: { tone: 'success', label: '在线' },
  active: { tone: 'success', label: '生效中' },
  enabled: { tone: 'success', label: '已启用' },
  succeeded: { tone: 'success', label: '已成功' },
  completed: { tone: 'success', label: '已完成' },
  passed: { tone: 'success', label: '已通过' },
  healthy: { tone: 'success', label: '健康' },
  ok: { tone: 'success', label: '正常' },
  sent: { tone: 'success', label: '已送达' },
  published: { tone: 'success', label: '已发布' },
  '1': { tone: 'success', label: '正常' },

  // 2. info（青蓝）：零容器静态直出 / 轻量常驻 / 公开只读
  static: { tone: 'info', label: '静态托管' },
  readonly: { tone: 'info', label: '只读' },
  cached: { tone: 'info', label: '已缓存' },
  scheduled: { tone: 'info', label: '调度中' },
  public: { tone: 'info', label: '公开' },

  // 3. sleep（紫罗兰）：低功耗休眠 / 按需唤醒待机
  sleeping: { tone: 'sleep', label: '休眠中' },
  idle: { tone: 'sleep', label: '空闲待机' },
  standby: { tone: 'sleep', label: '热备待命' },
  hibernating: { tone: 'sleep', label: '已挂起' },

  // 4. processing（主题蓝 + 呼吸动效）：正常执行中的异步变更
  provisioning: { tone: 'processing', label: '创建中', animated: true },
  deploying: { tone: 'processing', label: '发布中', animated: true },
  building: { tone: 'processing', label: '构建中', animated: true },
  building_deps: { tone: 'processing', label: '装包中', animated: true },
  starting: { tone: 'processing', label: '启动中', animated: true },
  updating: { tone: 'processing', label: '更新中', animated: true },
  syncing: { tone: 'processing', label: '同步中', animated: true },
  scaling: { tone: 'processing', label: '扩缩容中', animated: true },
  initializing: { tone: 'processing', label: '初始化中', animated: true },
  restarting: { tone: 'processing', label: '重启中', animated: true },

  // 5. warning（琥珀橙黄）：需关注的过渡态 / 受限 / 降级 / 排队
  pending: { tone: 'warning', label: '等待中' },
  queued: { tone: 'warning', label: '排队中' },
  migrating: { tone: 'warning', label: '迁移中', animated: true },
  draining: { tone: 'warning', label: '排水中', animated: true },
  stopping: { tone: 'warning', label: '停止中', animated: true },
  retrying: { tone: 'warning', label: '重试中', animated: true },
  degraded: { tone: 'warning', label: '已降级' },
  partial: { tone: 'warning', label: '部分成功' },
  expiring: { tone: 'warning', label: '即将过期' },
  whitelist: { tone: 'warning', label: '白名单' },

  // 6. danger（红色）：故障 / 离线 / 失败 / 欠费阻断 / 吊销
  error: { tone: 'danger', label: '异常' },
  failed: { tone: 'danger', label: '失败' },
  offline: { tone: 'danger', label: '离线' },
  unhealthy: { tone: 'danger', label: '不健康' },
  crashed: { tone: 'danger', label: '已崩溃' },
  timeout: { tone: 'danger', label: '已超时' },
  frozen: { tone: 'danger', label: '已冻结' },
  overdue: { tone: 'danger', label: '已欠费' },
  revoked: { tone: 'danger', label: '已吊销' },
  rolled_back: { tone: 'danger', label: '已自动回退' },
  banned: { tone: 'danger', label: '已封禁' },
  rejected: { tone: 'danger', label: '已拒绝' },

  // 7. neutral（中性石板灰）：已创建未发版 / 草稿 / 停用 / 历史替换
  created: { tone: 'neutral', label: '已创建' },
  draft: { tone: 'neutral', label: '草稿' },
  stopped: { tone: 'neutral', label: '已停止' },
  paused: { tone: 'neutral', label: '已暂停' },
  disabled: { tone: 'neutral', label: '未启用' },
  inactive: { tone: 'neutral', label: '未激活' },
  archived: { tone: 'neutral', label: '已归档' },
  superseded: { tone: 'neutral', label: '已替换' },
  cancelled: { tone: 'neutral', label: '已取消' },
  skipped: { tone: 'neutral', label: '已跳过' },
  unknown: { tone: 'neutral', label: '未知' },

  // 8. 复用同套色板的常见元数据标签（角色 / 驱动 / 存储 / 可见性）
  super_admin: { tone: 'processing', label: '超级管理员' },
  workspace_owner: { tone: 'processing', label: '空间所有者' },
  developer: { tone: 'info', label: '开发者' },
  viewer: { tone: 'neutral', label: '只读成员' },
  user: { tone: 'neutral', label: '普通用户' },
  admin_only: { tone: 'neutral', label: '仅超管' },
  'k3s-knative': { tone: 'processing', label: 'K3s 弹性' },
  docker: { tone: 'neutral', label: 'Docker 单机' },
  redis: { tone: 'success', label: 'Redis' },
  s3: { tone: 'success', label: 'S3' },
  cluster: { tone: 'success', label: '集群' },
  standalone: { tone: 'neutral', label: '单机' },
  control: { tone: 'info', label: '纯总控' },
  agent_managed: { tone: 'info', label: 'Agent 自动部署' },
  manual_deploy: { tone: 'neutral', label: '手动部署' },
  mixed_deploy: { tone: 'warning', label: '混合部署' },
};

/**
 * 解析任意状态值对应的完整视觉与文案元数据。
 */
export function resolveStatusMeta(value: string, customLabel?: string): ResolvedStatusMeta {
  const key = (value || '').trim().toLowerCase();
  const def = STATUS_REGISTRY[key];
  const tone: StatusTone = def?.tone ?? 'neutral';
  const style = STATUS_TONE_STYLES[tone];
  return {
    value: key,
    tone,
    label: customLabel || def?.label || value,
    color: style.color,
    bg: style.bg,
    chartColor: style.chartColor,
    animated: !!def?.animated,
  };
}

/** 获取状态默认中文展示文案 */
export function getStatusLabel(value: string): string {
  return resolveStatusMeta(value).label;
}

/** 获取状态在图表中的标准颜色（CSS 变量） */
export function getStatusChartColor(value: string): string {
  return resolveStatusMeta(value).chartColor;
}
