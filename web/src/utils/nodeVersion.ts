/**
 * 节点（Hub 控制面 / 算力节点 / 边缘网关）版本号与构建提交号统一格式化工具。
 */

export function formatNodeVersion(ver?: string): string {
  const raw = (ver || '').trim();
  if (!raw) return '-';
  return raw.startsWith('v') ? raw : `v${raw}`;
}

export function shortBuildCommit(commit?: string): string {
  const c = (commit || '').trim();
  if (!c) return '';
  return c.length > 7 ? c.slice(0, 7) : c;
}

export function formatLatestVersionBadge(version?: string, commit?: string): string {
  const v = formatNodeVersion(version);
  if (v === '-') return '';
  const c = shortBuildCommit(commit);
  return c ? `${v} · ${c}` : v;
}
