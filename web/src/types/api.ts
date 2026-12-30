import type { ActivePlanBrief } from './billing';

// 全站前后端 API 契约 TypeScript 类型单一来源定义

export interface HealthInfo {
  status: string;
  version: string;
  commit?: string;
  role?: string;
  hub_mode: string;
  online_gateways?: number;
  kv_backend: string;
  artifact_backend: string;
  otlp_enabled: boolean;
}

export interface EdgeGatewayItem {
  id: number;
  gateway_uid: string;
  name: string;
  region: string;
  public_url: string;
  agent_ws_url: string;
  peer_url: string;
  weight: number;
  max_agents: number;
  status: 'online' | 'offline' | 'draining' | 'disabled' | string;
  draining: boolean;
  connected_agents: number;
  active_conns: number;
  blocked_ips_count: number;
  version: string;
  build_commit?: string;
  running_image?: string;
  self_update_capable?: boolean;
  self_update_method?: string;
  self_update_hint?: string;
  update_available?: boolean;
  update_status?: string;
  update_message?: string;
  arch: string;
  metrics?: Record<string, unknown>;
  last_heartbeat_at: string;
}

export interface GatewayConnectedAgentItem {
  node_id: number;
  node_uid: string;
  name: string;
  pool_slug: string;
  region: string;
  status: string;
  arch: string;
}

export interface EdgeGatewayDetailRes {
  hub_version?: string;
  hub_build_commit?: string;
  gateway: EdgeGatewayItem;
  tunnel_alive: boolean;
  effective_agent_ws_url: string;
  agent_ws_source: string;
  effective_peer_url: string;
  reported_public_url: string;
  host_ips: string[];
  pending_logs: number;
  dropped_logs: number;
  active_long_conns: number;
  connected_agents: GatewayConnectedAgentItem[];
}

export interface UserInfo {
  id: number;
  username: string;
  email: string;
  display_name: string;
  avatar_url?: string;
  system_role: 'super_admin' | 'user' | string;
}

export interface WorkspaceItem {
  id: number;
  slug: string;
  name: string;
  role: string;
  owner_user_id: number;
}

export interface WorkspaceMemberItem {
  user_id: number;
  username: string;
  email: string;
  display_name: string;
  role: string;
}

export interface UserCandidateItem {
  user_id: number;
  username: string;
  display_name: string;
  email_masked: string;
  avatar_url?: string;
}

export interface AppMemberItem {
  user_id: number;
  username: string;
  display_name: string;
  email: string;
  avatar_url?: string;
  role: string;
  source: 'app' | 'workspace' | string;
}

export interface AppMembersRes {
  items: AppMemberItem[];
  workspace_members: AppMemberItem[];
  can_manage: boolean;
}

export interface NodePoolItem {
  id: number;
  slug: string;
  name: string;
  driver_type: 'k3s-knative' | 'docker' | string;
  visibility: 'public' | 'whitelist' | 'admin_only' | string;
  allowed_workspaces: number[];
  default_pg_pool_id?: number;
  default_redis_pool_id?: number;
  online_nodes: number;
  total_nodes: number;
}

export interface DataPoolItem {
  id: number;
  slug: string;
  name: string;
  engine_type: 'pg' | 'redis';
  visibility: 'public' | 'whitelist' | 'admin_only' | string;
  allowed_workspaces: number[];
  is_default: boolean;
  note: string;
  online_nodes: number;
  total_nodes: number;
  bound_apps: number;
}

export interface DataNodeMemberSummary {
  addr: string;
  role: string;
  role_label: string;
  version?: string;
  removable: boolean;
  managed?: boolean;
  agent_node_name?: string;
}

export interface ManagedMemberMeta {
  addr: string;
  sentinel_addr?: string;
  agent_node_uid: string;
  agent_node_name?: string;
  container_name: string;
  sentinel_container?: string;
  volume_name: string;
  host: string;
  port: number;
  sentinel_port?: number;
  role: string;
  image?: string;
  max_memory_mb?: number;
  max_memory_policy?: string;
  append_only?: boolean;
  max_connections?: number;
  shared_buffers?: string;
  db_name?: string;
}

export interface DataNodeProvisionTask {
  action: 'provision_node' | 'provision_member' | string;
  target?: string;
  status: 'running' | 'succeeded' | 'failed' | string;
  progress: number;
  stage: string;
  logs: string[];
  started_at?: string;
  finished_at?: string;
  error?: string;
}

export interface DataNodeItem {
  id: number;
  pool_id: number;
  pool_slug: string;
  name: string;
  engine_type: 'pg' | 'redis';
  mode: 'standalone' | 'primary_replica' | 'sentinel' | 'cluster' | string;
  endpoint_preview: string;
  read_endpoint_preview?: string;
  has_read_replica: boolean;
  master_name: string;
  status: 'online' | 'offline' | 'draining' | 'provisioning' | string;
  version?: string;
  bound_apps: number;
  last_check_at: string;
  last_error: string;
  managed?: boolean;
  managed_members?: ManagedMemberMeta[];
  members?: DataNodeMemberSummary[];
  provision_task?: DataNodeProvisionTask | null;
}

export interface PGActivityItem {
  pid: number;
  username: string;
  state: string;
  duration_ms: number;
  query: string;
}

export interface DataNodeMemberDetail {
  addr: string;
  role: string;
  role_label: string;
  status: 'online' | 'offline' | string;
  latency_ms: number;
  version: string;
  removable: boolean;
  managed?: boolean;
  agent_node_uid?: string;
  agent_node_name?: string;
  container_name?: string;
  slots: string;
  cpu_percent: number;
  cpu_source: 'redis_process' | 'host_agent' | string;
  host_node_name: string;
  host_cpu_percent: number;
  host_mem_percent: number;
  memory_used_bytes: number;
  memory_limit_bytes: number;
  memory_percent: number;
  connections: number;
  max_connections: number;
  active_queries: number;
  ops_per_sec: number;
  key_count: number;
  hit_rate: number;
  db_size_bytes: number;
  repl_state: string;
  uptime_sec: number;
  error: string;
  extra_stats?: Record<string, string>;
  top_queries?: PGActivityItem[];
}

export interface DataNodeBoundAppItem {
  app_id: number;
  workspace_slug: string;
  app_slug: string;
  pg_schema_name: string;
  schema_size_bytes: number;
}

export interface DataNodeDetailRes {
  node: DataNodeItem;
  members: DataNodeMemberDetail[];
  bound_apps: DataNodeBoundAppItem[];
}

export interface DataNodeRemoveMemberRes {
  ok: boolean;
  message: string;
  node: DataNodeItem;
}

export interface DataNodeMemberComposeRes {
  compose_yaml: string;
  label: string;
  summary: string;
  preview_addr: string;
  effective_port: number;
  effective_sentinel_port: number;
}

export interface DataNodeJoinMemberRes {
  ok: boolean;
  message: string;
  node: DataNodeItem;
}

export interface DataNodeSwitchRoleRes {
  ok: boolean;
  message: string;
  node: DataNodeItem;
}

export interface DataNodeProvisionRes {
  node: DataNodeItem;
  message: string;
}

export interface DataNodeUpdateManagedRes {
  ok: boolean;
  message: string;
  node: DataNodeItem;
}

export interface DataNodeAppMigrationItem {
  id: number;
  app_id: number;
  workspace_slug: string;
  app_slug: string;
  source_pg_node_id: number;
  target_pg_node_id: number;
  source_redis_node_id: number;
  target_redis_node_id: number;
  migrate_pg: boolean;
  migrate_redis: boolean;
  status: 'running' | 'succeeded' | 'rolled_back' | 'failed' | string;
  stage: string;
  progress: number;
  retry_count: number;
  max_retries: number;
  error_message: string;
  logs_text: string;
  started_at: string;
  finished_at: string;
}

export interface DataNodeAppMigrationSkipped {
  app_id: number;
  workspace_slug: string;
  app_slug: string;
  reason: string;
}

export interface DataNodeMigrateAppsRes {
  source_node_id: number;
  target_node_id: number;
  source_node_name: string;
  target_node_name: string;
  drained: boolean;
  started: DataNodeAppMigrationItem[];
  skipped: DataNodeAppMigrationSkipped[];
  message: string;
}

export interface DataNodeMigrationsRes {
  items: DataNodeAppMigrationItem[];
  running_count: number;
}

export interface NodeItem {
  id: number;
  node_uid: string;
  pool_id: number;
  pool_slug: string;
  name: string;
  region?: string;
  driver_type: string;
  direct_ingress_url?: string;
  status: string;
  draining?: boolean;
  tunnel_alive?: boolean;
  arch: string;
  client_ip?: string;
  host_ips?: string[];
  cpu_percent?: number;
  mem_percent?: number;
  disk_percent?: number;
  last_heartbeat_at: string;
  agent_version?: string;
  build_commit?: string;
  running_image?: string;
  self_update_capable?: boolean;
  self_update_method?: string;
  self_update_hint?: string;
  update_available?: boolean;
  update_status?: string;
  update_message?: string;
}

export interface NodeEvictAppResult {
  app_id: number;
  workspace_slug: string;
  app_slug: string;
  action: 'moved' | 'removed_replica' | 'reassigned' | 'skipped' | 'failed' | string;
  target_node_name?: string;
  message: string;
}

export interface DrainNodeRes {
  node: NodeItem;
  evicted_count: number;
  skipped_count: number;
  failed_count: number;
  items: NodeEvictAppResult[];
  message: string;
}

export interface AutoUpdateConfigView {
  auto_update_agent: boolean;
  auto_update_gateway: boolean;
  check_interval_min: number;
  canary_wait_sec: number;
  long_conn_drain_timeout_sec: number;
  gateway_pre_drain_sec: number;
  maintenance_window: string;
  defer_single_replica_when_busy: boolean;
  agent_image_override: string;
  gateway_image_override: string;
}

export interface HubInstanceItem {
  id: string;
  hostname?: string;
  system_hostname?: string;
  region?: string;
  note?: string;
  peer_url?: string;
  peer_urls?: string[];
  role?: string;
  version: string;
  commit: string;
  update_available?: boolean;
  status: 'online' | 'draining' | 'offline' | string;
  online: boolean;
  draining: boolean;
  is_current?: boolean;
  connected_agents: number;
  connected_gateways: number;
  started_at?: string;
  updated_at: string;
}

export interface HubConnectedAgentItem {
  node_id: number;
  node_uid: string;
  name: string;
  pool_slug: string;
  region: string;
  status: string;
  arch: string;
}

export interface HubConnectedGatewayItem {
  gateway_id: number;
  gateway_uid: string;
  name: string;
  region: string;
  status: string;
  version: string;
}

export interface HubDetailRes {
  hub_version?: string;
  hub_build_commit?: string;
  hub_latest_version?: string;
  hub_latest_commit?: string;
  hub_cluster_mode: boolean;
  hub_cluster_ready: boolean;
  hub_cluster_message: string;
  hub: HubInstanceItem;
  connected_agents: HubConnectedAgentItem[];
  connected_gateways: HubConnectedGatewayItem[];
}

export interface DrainHubRes {
  hub: HubInstanceItem;
  message: string;
}

export interface IssueHubJoinTokenRes {
  join_token: string;
  expires_at: string;
  ttl_sec: number;
  bootstrap_hubs: string[];
  expected_replicas: number;
}

export interface AutoUpdateConfigRes {
  hub_version: string;
  hub_build_commit: string;
  hub_latest_version?: string;
  hub_latest_commit?: string;
  hub_cluster_mode?: boolean;
  hub_cluster_ready?: boolean;
  hub_online_count?: number;
  hub_expected_count?: number;
  hub_cluster_message?: string;
  hub_instances?: HubInstanceItem[];
  config: AutoUpdateConfigView;
  agent_rollout_running: boolean;
  gateway_rollout_running: boolean;
}

export interface UpgradeSingleRes {
  status: string;
  method: string;
  message: string;
  target_image: string;
}

export interface UpgradeAllRes {
  started: boolean;
  total: number;
  node_uids?: string[];
  gateway_uids?: string[];
  skipped: number;
  message: string;
}

export interface NodeMetricPoint {
  time: number;
  metrics: Record<string, number>;
}

export interface NodeHostedAppItem {
  app_id: number;
  workspace_slug: string;
  app_slug: string;
  mode: string;
  status: string;
  hosted_on_node: boolean;
  replicas: number;
}

export interface ComputeNodeDetailRes {
  hub_version?: string;
  hub_build_commit?: string;
  node: NodeItem;
  pool: NodePoolItem;
  metrics: Record<string, number>;
  history: NodeMetricPoint[];
  hosted_apps: NodeHostedAppItem[];
  tunnel_alive: boolean;
}

export interface ScaleConfig {
  min_scale: number;
  max_scale: number;
  concurrency: number;
  idle_timeout: number;
  drain_grace_sec?: number;
  cpu_cores: number;
  memory_mb: number;
  timeout_sec: number;
}

export interface AppReplicaEndpoint {
  instance_id: string;
  container?: string;
  running: boolean;
  draining?: boolean;
  active_conns: number;
  local_port?: number;
}

export interface AppDeploymentItem {
  id: number;
  node_id: number;
  node_uid: string;
  node_name: string;
  desired_replicas: number;
  max_replicas: number;
  ready_replicas: number;
  active_conns: number;
  weight: number;
  status: string;
  draining: boolean;
  instances?: AppReplicaEndpoint[];
}

export interface AppEndpointsRes {
  routing_strategy: string;
  sticky_key: string;
  deployments: AppDeploymentItem[];
  gateway_hosts: string[];
}

export interface AppItem {
  id: number;
  workspace_slug: string;
  pool_slug: string;
  driver_type: string;
  slug: string;
  url: string;
  mode: 'code' | 'image' | string;
  runtime: 'node' | 'bun' | 'python' | string;
  auth_mode: 'public' | 'token' | string;
  enable_postgres: boolean;
  pg_schema_name: string;
  pg_node_id?: number;
  redis_node_id?: number;
  active_release_id: number;
  status: string;
  replicas: number;
  rate_limit_qps: number;
  routing_strategy?: 'least_conn' | 'round_robin' | 'consistent_hash' | string;
  sticky_key?: string;
  scale_config: ScaleConfig;
  deployments?: AppDeploymentItem[];
  active_plan?: ActivePlanBrief | null;
  created_at: string;
}

export interface PortRouteItem {
  path: string;
  port: number;
}

export interface ReleaseItem {
  id: number;
  version_no: number;
  mode: string;
  artifact_sha: string;
  deps_hash: string;
  entry_point: string;
  image_ref: string;
  container_port: number;
  port_routes?: PortRouteItem[];
  status: string;
  note: string;
  created_at: string;
}

export interface EnvVarItem {
  key: string;
  value: string;
}

export interface SystemEnvItem {
  key: string;
  active: boolean;
  status_label: string;
  value: string;
  description: string;
}

export interface AppDetailRes {
  app: AppItem;
  releases: ReleaseItem[];
  env_keys: string[];
  env_vars?: EnvVarItem[];
  system_envs?: SystemEnvItem[];
}

export interface AppMigrationItem {
  id: number;
  app_id: number;
  source_pool_slug: string;
  target_pool_slug: string;
  migrate_pg: boolean;
  migrate_redis: boolean;
  data_frozen: boolean;
  status: 'running' | 'succeeded' | 'rolled_back' | 'failed' | string;
  stage:
    | 'preflight'
    | 'migrate_pg'
    | 'migrate_redis'
    | 'deploy_target'
    | 'cutover'
    | 'cleanup'
    | 'rolling_back'
    | 'done'
    | string;
  progress: number;
  retry_count: number;
  max_retries: number;
  error_message: string;
  logs_text: string;
  started_at: string;
  finished_at: string;
}

export interface KVItem {
  key: string;
  value: unknown;
  expires_at: string;
  updated_at: string;
}

export interface SQLQueryRes {
  columns: string[];
  rows: Record<string, unknown>[];
  rows_affected: number;
  truncated: boolean;
}

export interface TokenItem {
  id: number;
  name: string;
  token_prefix: string;
  workspace_id: number;
  workspace_slug?: string;
  workspace_name?: string;
  scopes: string[];
  expires_at: string;
  last_used_at: string;
  revoked: boolean;
  created_at: string;
}

export interface SeriesPoint {
  time: string;
  requests: number;
  errors: number;
  p95_ms: number;
}

export interface CategorySummary {
  category: string;
  count: number;
  errors: number;
  egress_bytes: number;
  db_ru: number;
  db_wu: number;
  avg_ms: number;
}

export interface AnalysisBucket {
  time: string;
  start?: string;
  end?: string;
  count: number;
  errors: number;
  egress_bytes: number;
  data_units: number;
}

export interface CostRankItem {
  category: string;
  operation?: string;
  target: string;
  count: number;
  errors?: number;
  egress_bytes?: number;
  total_ms?: number;
  avg_ms?: number;
  db_ru?: number;
  db_wu?: number;
}

export interface AppCostAnalysis {
  enabled: boolean;
  range: string;
  total_events: number;
  total_errors: number;
  error_rate: number;
  total_egress_bytes: number;
  total_db_ru: number;
  total_db_wu: number;
  avg_latency_ms: number;
  categories: CategorySummary[];
  series: AnalysisBucket[];
  top_egress: CostRankItem[];
  top_latency: CostRankItem[];
  top_data_ops: CostRankItem[];
  warning?: string;
}

export type AppAccessStats = AppCostAnalysis;

export interface AppTrafficStat {
  workspace: string;
  app: string;
  requests: number;
  errors: number;
  avg_ms: number;
}

export interface DashboardPoolSummary {
  id: number;
  slug: string;
  name: string;
  driver_type: string;
  online_nodes: number;
  total_nodes: number;
  avg_cpu_pct: number;
  avg_mem_pct: number;
}

export interface DashboardRecentEvent {
  time: string;
  kind: string;
  title: string;
  detail: string;
  status: string;
  workspace?: string;
  app?: string;
  app_id?: number;
}

export interface ResourcePoint {
  time: number;
  metrics: Partial<Record<string, number>>;
}

export interface ResourceNode extends ResourcePoint {
  uid: string;
  name: string;
  pool: string;
  online: boolean;
}

export interface DashboardData {
  resources: ResourceNode[];
  resource_series: ResourcePoint[];
  app_statuses: Record<string, number>;
  version: string;
  hub_mode: string;
  kv_backend: string;
  artifact_backend: string;
  otlp_enabled: boolean;
  otlp_external_url_tpl: string;
  online_nodes: number;
  total_nodes: number;
  k3s_online_nodes: number;
  docker_online_nodes: number;
  running_apps: number;
  total_apps: number;
  total_replicas: number;
  traffic: {
    total_requests: number;
    total_errors: number;
    error_rate: number;
    p95_ms: number;
    series: SeriesPoint[];
    top_apps: AppTrafficStat[];
  };
  pools: DashboardPoolSummary[];
  recent_events: DashboardRecentEvent[];
}

export interface GroupBrief {
  id: number;
  slug: string;
  name: string;
}

export interface AdminUserItem {
  id: number;
  username: string;
  email: string;
  display_name: string;
  avatar_url?: string;
  system_role: string;
  status: number;
  groups: GroupBrief[];
  last_login_at: string;
  created_at: string;
}

export interface GroupQuota {
  max_apps: number;
  max_replicas: number;
  max_cpu_cores: number;
  max_memory_mb: number;
  allow_custom_image: boolean;
  allow_postgres: boolean;
}

export interface GroupMemberBrief {
  id: number;
  username: string;
  display_name: string;
  email: string;
}

export interface AdminGroupItem {
  id: number;
  slug: string;
  name: string;
  description: string;
  quota: GroupQuota;
  allowed_pool_ids: number[];
  members: GroupMemberBrief[];
  created_at: string;
}

export interface OTLPConfig {
  enabled: boolean;
  enable_logs: boolean;
  enable_metrics: boolean;
  protocol: string;
  endpoint: string;
  logs_endpoint: string;
  metrics_endpoint: string;
  service_name: string;
  stream_name: string;
  metrics_interval_sec: number;
  headers: Record<string, string>;
  external_url_tpl: string;
}

export interface S3Config {
  enabled: boolean;
  endpoint: string;
  bucket: string;
  region: string;
  prefix: string;
  access_key: string;
  secret_key: string;
  path_style: boolean;
}

export interface GeneralConfig {
  allow_register: boolean;
  site_title: string;
  default_domain: string;
  enable_https: boolean;
  default_user_group_id: number;
  icp_number?: string;
  psb_number?: string;
  psb_url?: string;
  footer_text?: string;
  analytics_code?: string;
}

export interface PublicSiteInfo {
  site_title: string;
  icp_number: string;
  psb_number: string;
  psb_url: string;
  footer_text: string;
  analytics_code: string;
}

export interface CasdoorConfig {
  enabled: boolean;
  endpoint: string;
  client_id: string;
  client_secret: string;
  organization_name: string;
  application_name: string;
  certificate: string;
  redirect_uri: string;
  auto_create_user: boolean;
  disable_local_user_login: boolean;
}

export interface AuthPublicConfig {
  site_title: string;
  allow_register: boolean;
  casdoor_enabled: boolean;
  disable_local_user_login: boolean;
}

export interface AntiAbuseLimits {
  max_qps: number;
  max_daily_requests: number;
  max_daily_egress_mb: number;
  max_daily_fn_gbs: number;
  max_daily_data_ops: number;
}

export interface AntiAbuseConfig {
  enabled: boolean;
  global: AntiAbuseLimits;
  per_user: AntiAbuseLimits;
}

export interface AntiAbuseTodayStats {
  date: string;
  total_requests: number;
  total_egress_bytes: number;
  total_fn_gbs: number;
  total_data_ops: number;
}

export interface SecurityConfig {
  enabled: boolean;
  trusted_proxies: string[];
  trust_cdn_headers?: boolean;
  ip_per_sec_qps: number;
  auto_ban_enabled: boolean;
  auto_ban_window_sec: number;
  auto_ban_threshold: number;
  auto_ban_duration_sec: number;
  block_suspicious_scan: boolean;
  subdomain_not_found_ttl_sec: number;
  cold_start_max_concurrent: number;
  cold_start_ip_per_min: number;
  whitelist_ips: string[];
  blacklist_ips: string[];
}

export interface SecurityBanRecord {
  ip: string;
  reason: string;
  banned_at: string;
  expires_at: string;
  remaining_sec: number;
}

export interface SystemSettingsView {
  otlp: OTLPConfig;
  otlp_header_keys_set: string[];
  s3: S3Config;
  s3_has_secret: boolean;
  general: GeneralConfig;
  casdoor: CasdoorConfig;
  casdoor_has_secret: boolean;
  anti_abuse: AntiAbuseConfig;
  anti_abuse_today?: AntiAbuseTodayStats;
  security?: SecurityConfig;
}

export interface AppDomainItem {
  id: number;
  domain: string;
  url: string;
  enabled: boolean;
  enable_https: boolean;
  has_tls_cert: boolean;
  tls_cert_subject: string;
  tls_cert_not_after: string;
  tls_cert_dns_names: string[];
  verify_token: string;
  verified_at: string;
  note: string;
  created_at: string;
}

export interface AppCronItem {
  id: number;
  name: string;
  schedule: string;
  timezone: string;
  http_method: string;
  target_path: string;
  payload_json: string;
  enabled: boolean;
  last_run_at: string;
  last_status_code: number;
  last_duration_ms: number;
  last_error: string;
  created_at: string;
}

export interface RunCronRes {
  status_code: number;
  duration_ms: number;
  error: string;
  body_sample: string;
  cron: AppCronItem;
}

export interface AuditLogItem {
  id: number;
  actor_user_id: number;
  actor_username: string;
  action: string;
  resource_type: string;
  resource_id: string;
  detail_json: string;
  client_ip: string;
  created_at: string;
}
