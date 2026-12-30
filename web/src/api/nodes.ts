import type {
  AutoUpdateConfigRes,
  AutoUpdateConfigView,
  ComputeNodeDetailRes,
  DrainHubRes,
  DrainNodeRes,
  HubDetailRes,
  HubInstanceItem,
  IssueHubJoinTokenRes,
  NodeItem,
  NodePoolItem,
  UpgradeAllRes,
  UpgradeSingleRes,
} from '@/types/api';
import { requestApi } from './http';

export interface BootstrapTokenResult {
  node_uid: string;
  agent_token: string;
  driver_type: string;
  connect_path: string;
  regenerated?: boolean;
}

export function listNodesApi(workspaceSlug?: string) {
  const qs = workspaceSlug ? `?workspace=${encodeURIComponent(workspaceSlug)}` : '';
  return requestApi<{
    hub_version?: string;
    hub_build_commit?: string;
    pools: NodePoolItem[];
    nodes: NodeItem[];
  }>(`/api/v1/nodes${qs}`);
}

export function getComputeNodeDetailApi(id: number, minutes = 60) {
  return requestApi<ComputeNodeDetailRes>(`/api/v1/nodes/${id}/detail?minutes=${minutes}`);
}

export function upsertPoolApi(payload: {
  id?: number;
  slug: string;
  name: string;
  driver_type: string;
  visibility: string;
  allowed_workspaces?: number[];
  default_limits_json?: string;
  default_pg_pool_id?: number;
  default_redis_pool_id?: number;
}) {
  return requestApi<{ pool: NodePoolItem }>('/api/v1/admin/node-pools', {
    method: 'POST',
    body: payload,
  });
}

export function deletePoolApi(id: number) {
  return requestApi<{ deleted: boolean }>(`/api/v1/admin/node-pools/${id}`, {
    method: 'DELETE',
  });
}

export function issueBootstrapTokenApi(payload: {
  pool_slug: string;
  node_name: string;
  region?: string;
  arch?: string;
  direct_ingress_url?: string;
}) {
  return requestApi<BootstrapTokenResult>('/api/v1/admin/nodes/bootstrap-token', {
    method: 'POST',
    body: payload,
  });
}

export function getNodeBootstrapTokenApi(id: number, regenerate = false) {
  return requestApi<BootstrapTokenResult>(`/api/v1/admin/nodes/${id}/bootstrap-token`, {
    method: 'POST',
    body: { regenerate },
  });
}

export function updateNodeApi(
  id: number,
  payload: {
    pool_slug?: string;
    node_name: string;
    region?: string;
    arch?: string;
    direct_ingress_url?: string;
  },
) {
  return requestApi<{ node: NodeItem }>(`/api/v1/admin/nodes/${id}`, {
    method: 'PUT',
    body: payload,
  });
}

export function deleteNodeApi(id: number) {
  return requestApi<{ deleted: boolean }>(`/api/v1/admin/nodes/${id}`, {
    method: 'DELETE',
  });
}

export function drainNodeApi(
  id: number,
  payload: {
    draining: boolean;
    evict_apps?: boolean;
    target_node_id?: number;
  },
) {
  return requestApi<DrainNodeRes>(`/api/v1/admin/nodes/${id}/drain`, {
    method: 'POST',
    body: payload,
  });
}

export function upgradeNodeApi(id: number, payload?: { target_image?: string; force_restart?: boolean }) {
  return requestApi<UpgradeSingleRes>(`/api/v1/admin/nodes/${id}/upgrade`, {
    method: 'POST',
    body: payload || {},
  });
}

export function upgradeAllNodesApi(payload?: { force_restart?: boolean }) {
  return requestApi<UpgradeAllRes>('/api/v1/admin/nodes/upgrade-all', {
    method: 'POST',
    body: payload || {},
  });
}

export function getAutoUpdateConfigApi() {
  return requestApi<AutoUpdateConfigRes>('/api/v1/admin/auto-update/config');
}

export function saveAutoUpdateConfigApi(payload: AutoUpdateConfigView) {
  return requestApi<{ config: AutoUpdateConfigView }>('/api/v1/admin/auto-update/config', {
    method: 'PUT',
    body: payload,
  });
}

export function issueHubJoinTokenApi(payload?: {
  ttl_sec?: number;
  pg_host_override?: string;
  redis_host_override?: string;
}) {
  return requestApi<IssueHubJoinTokenRes>('/api/v1/admin/hubs/join-token', {
    method: 'POST',
    body: payload || {},
  });
}

export function getHubDetailApi(id: string) {
  return requestApi<HubDetailRes>(`/api/v1/admin/hubs/detail?id=${encodeURIComponent(id)}`);
}

export function updateHubApi(payload: {
  id: string;
  hostname: string;
  region?: string;
  note?: string;
}) {
  return requestApi<{ hub: HubInstanceItem }>('/api/v1/admin/hubs/update', {
    method: 'PUT',
    body: payload,
  });
}

export function drainHubApi(payload: { id: string; draining: boolean }) {
  return requestApi<DrainHubRes>('/api/v1/admin/hubs/drain', {
    method: 'POST',
    body: payload,
  });
}

export function deleteHubApi(id: string) {
  return requestApi<{ deleted: boolean; message?: string }>(
    `/api/v1/admin/hubs?id=${encodeURIComponent(id)}`,
    { method: 'DELETE' },
  );
}
