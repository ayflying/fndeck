import type { NodeItem } from '@/types/api';

export interface NodeHostIPOption {
  ip: string;
  tag: string;
}

function isLanIPv4(ip: string): boolean {
  return (
    ip.startsWith('192.168.') ||
    ip.startsWith('10.') ||
    /^172\.(1[6-9]|2\d|3[0-1])\./.test(ip)
  );
}

/**
 * 汇总算力节点的候选对外可达 IP（隧道 IP 置顶，其余为 Agent 上报的宿主机真实网卡 IP），
 * 供管理台人工一键点选切换，不做自动路由猜测。
 */
export function buildNodeHostIPOptions(node: NodeItem | null | undefined): NodeHostIPOption[] {
  if (!node) return [];
  const seen = new Set<string>();
  const out: NodeHostIPOption[] = [];

  const push = (raw: string | undefined, isTunnel: boolean) => {
    const ip = (raw || '').trim();
    if (!ip || seen.has(ip)) return;
    seen.add(ip);
    const tag = isTunnel ? '隧道IP' : isLanIPv4(ip) ? '内网IP' : '公网IP';
    out.push({ ip, tag });
  };

  push(node.client_ip, true);
  for (const ip of node.host_ips || []) {
    push(ip, false);
  }
  return out;
}
