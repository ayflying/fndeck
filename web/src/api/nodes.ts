import type { ComputeNodeDetailRes, NodeItem, NodePoolItem } from '@/types/api';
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
  return requestApi<{ pools: NodePoolItem[]; nodes: NodeItem[] }>(`/api/v1/nodes${qs}`);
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
