import type {
  DataNodeDetailRes,
  DataNodeItem,
  DataNodeJoinMemberRes,
  DataNodeMemberComposeRes,
  DataNodeMigrateAppsRes,
  DataNodeMigrationsRes,
  DataNodeProvisionRes,
  DataNodeRemoveMemberRes,
  DataNodeSwitchRoleRes,
  DataNodeUpdateManagedRes,
  DataPoolItem,
} from '@/types/api';
import { requestApi } from './http';

export function listDataPoolsApi(params?: { engine_type?: 'pg' | 'redis'; workspace?: string }) {
  const qs = new URLSearchParams();
  if (params?.engine_type) qs.set('engine_type', params.engine_type);
  if (params?.workspace) qs.set('workspace', params.workspace);
  const suffix = qs.toString() ? `?${qs.toString()}` : '';
  return requestApi<{ pools: DataPoolItem[]; nodes: DataNodeItem[] }>(`/api/v1/data-pools${suffix}`);
}

export function upsertDataPoolApi(payload: {
  slug: string;
  name: string;
  engine_type: 'pg' | 'redis';
  visibility: string;
  allowed_workspaces?: number[];
  is_default?: boolean;
  note?: string;
}) {
  return requestApi<{ pool: DataPoolItem }>('/api/v1/admin/data-pools', {
    method: 'POST',
    body: payload,
  });
}

export function deleteDataPoolApi(id: number) {
  return requestApi<{ deleted: boolean }>(`/api/v1/admin/data-pools/${id}`, {
    method: 'DELETE',
  });
}

export function createDataNodeApi(payload: {
  pool_slug: string;
  name: string;
  mode?: string;
  dsn: string;
  read_dsn?: string;
  master_name?: string;
  status?: string;
}) {
  return requestApi<{ node: DataNodeItem }>('/api/v1/admin/data-nodes', {
    method: 'POST',
    body: payload,
  });
}

export function updateDataNodeApi(
  id: number,
  payload: {
    pool_slug?: string;
    name: string;
    mode?: string;
    dsn?: string;
    read_dsn?: string;
    clear_read_dsn?: boolean;
    master_name?: string;
    status?: string;
  },
) {
  return requestApi<{ node: DataNodeItem }>(`/api/v1/admin/data-nodes/${id}`, {
    method: 'PUT',
    body: payload,
  });
}

export function deleteDataNodeApi(id: number, opts?: { keep_container?: boolean; keep_volume?: boolean }) {
  const qs = new URLSearchParams();
  if (opts?.keep_container) qs.set('keep_container', 'true');
  if (opts?.keep_volume) qs.set('keep_volume', 'true');
  const suffix = qs.toString() ? `?${qs.toString()}` : '';
  return requestApi<{ deleted: boolean }>(`/api/v1/admin/data-nodes/${id}${suffix}`, {
    method: 'DELETE',
  });
}

export function testDataNodeApi(payload: {
  node_id?: number;
  engine_type?: 'pg' | 'redis';
  mode?: string;
  dsn?: string;
  read_dsn?: string;
  master_name?: string;
}) {
  return requestApi<{ ok: boolean; latency_ms: number; message: string }>('/api/v1/admin/data-nodes/test', {
    method: 'POST',
    body: payload,
  });
}

export function generateDataNodeMemberComposeApi(
  nodeId: number,
  payload: {
    host: string;
    port?: number;
    sentinel_port?: number;
    role?: 'master' | 'replica';
    max_memory_mb?: number;
    member_name?: string;
    primary_repl_host?: string;
  },
) {
  return requestApi<DataNodeMemberComposeRes>(`/api/v1/admin/data-nodes/${nodeId}/member-compose`, {
    method: 'POST',
    body: payload,
  });
}

export function joinDataNodeMemberApi(
  nodeId: number,
  payload: {
    host: string;
    port: number;
    sentinel_port?: number;
    role?: 'master' | 'replica';
  },
) {
  return requestApi<DataNodeJoinMemberRes>(`/api/v1/admin/data-nodes/${nodeId}/join-member`, {
    method: 'POST',
    body: payload,
  });
}

export function getDataNodeDetailApi(nodeId: number) {
  return requestApi<DataNodeDetailRes>(`/api/v1/data-nodes/${nodeId}/detail`);
}

export function removeDataNodeMemberApi(
  nodeId: number,
  payload: {
    addr: string;
    role?: string;
    keep_container?: boolean;
    keep_volume?: boolean;
  },
) {
  return requestApi<DataNodeRemoveMemberRes>(`/api/v1/admin/data-nodes/${nodeId}/remove-member`, {
    method: 'POST',
    body: payload,
  });
}

export function switchDataNodeRoleApi(
  nodeId: number,
  payload: {
    addr: string;
    target_role: 'master' | 'replica';
    target_master_addr?: string;
  },
) {
  return requestApi<DataNodeSwitchRoleRes>(`/api/v1/admin/data-nodes/${nodeId}/switch-role`, {
    method: 'POST',
    body: payload,
  });
}

export function provisionDataNodeApi(payload: {
  pool_slug: string;
  name: string;
  mode?: string;
  agent_node_uid: string;
  host: string;
  port: number;
  sentinel_port?: number;
  master_name?: string;
  image?: string;
  db_name?: string;
  max_connections?: number;
  shared_buffers?: string;
  max_memory_mb?: number;
  max_memory_policy?: string;
  append_only?: boolean;
}) {
  return requestApi<DataNodeProvisionRes>('/api/v1/admin/data-nodes/provision', {
    method: 'POST',
    body: payload,
  });
}

export function provisionDataNodeMemberApi(
  nodeId: number,
  payload: {
    agent_node_uid: string;
    host: string;
    port: number;
    sentinel_port?: number;
    role?: 'master' | 'replica';
    image?: string;
    max_memory_mb?: number;
    max_memory_policy?: string;
    append_only?: boolean;
    member_name?: string;
    primary_repl_host?: string;
  },
) {
  return requestApi<DataNodeJoinMemberRes>(`/api/v1/admin/data-nodes/${nodeId}/provision-member`, {
    method: 'POST',
    body: payload,
  });
}

export function updateManagedDataNodeApi(
  nodeId: number,
  payload: {
    target_addr?: string;
    mode?: string;
    host?: string;
    port?: number;
    sentinel_port?: number;
    master_name?: string;
    image?: string;
    max_connections?: number;
    shared_buffers?: string;
    max_memory_mb?: number;
    max_memory_policy?: string;
    append_only?: boolean;
  },
) {
  return requestApi<DataNodeUpdateManagedRes>(`/api/v1/admin/data-nodes/${nodeId}/update-managed`, {
    method: 'POST',
    body: payload,
  });
}

export function migrateDataNodeAppsApi(
  nodeId: number,
  payload: {
    target_node_id: number;
    app_ids?: number[];
    drain_source?: boolean;
  },
) {
  return requestApi<DataNodeMigrateAppsRes>(`/api/v1/admin/data-nodes/${nodeId}/migrate-apps`, {
    method: 'POST',
    body: payload,
  });
}

export function listDataNodeMigrationsApi(nodeId: number, limit = 30) {
  return requestApi<DataNodeMigrationsRes>(`/api/v1/admin/data-nodes/${nodeId}/migrations?limit=${limit}`);
}
