import type { ResourceNode } from '@/types/api';

export const gauges = [
  { key: 'cpu_percent', label: 'CPU', color: '#3678e9' },
  { key: 'mem_percent', label: '内存', color: '#0eaa93' },
  { key: 'disk_percent', label: '磁盘', color: '#9471e8' },
] as const;

export function present(value: unknown): value is number {
  return typeof value === 'number' && Number.isFinite(value) && value >= 0;
}

export function percent(value?: number) {
  return present(value) ? `${+value.toFixed(1)}%` : '—';
}

export function usageColor(value: number | undefined, base: string) {
  if (!present(value)) return 'var(--border-line)';
  return value >= 90 ? 'var(--danger)' : value >= 80 ? 'var(--warn)' : base;
}

const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB'];
export function bytes(value?: number, rate = false) {
  if (!present(value)) return '—';
  const power = Math.min(units.length - 1, Math.floor(Math.log2(Math.max(1, value)) / 10));
  const amount = value / 1024 ** power;
  return `${+amount.toFixed(amount >= 100 ? 0 : 1)} ${units[power]}${rate ? '/s' : ''}`;
}

// 不同服务器可能只上报部分指标；均值仅使用该指标有值的样本，不能把未上报当作 0。
export function mean(nodes: ResourceNode[], key: string) {
  const values = nodes.map(node => node.metrics?.[key]).filter(present);
  return values.length ? values.reduce((sum, val) => sum + val, 0) / values.length : undefined;
}

export function capacity(nodes: ResourceNode[], key: typeof gauges[number]['key']) {
  if (key === 'cpu_percent') {
    const cores = nodes.map(n => n.metrics?.cpu_cores).filter(present);
    return cores.length ? `${cores.reduce((a, b) => a + b, 0)} 核` : '未上报核数';
  }
  const prefix = key === 'mem_percent' ? 'mem' : 'disk';
  let used = 0, total = 0;
  for (const n of nodes) {
    const u = n.metrics?.[`${prefix}_used`], t = n.metrics?.[`${prefix}_total`];
    if (present(u) && present(t) && t > 0) {
      used += u;
      total += t;
    }
  }
  return total ? `${bytes(used)} / ${bytes(total)}` : '未上报容量';
}
