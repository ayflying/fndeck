<script setup lang="ts">
import { onMounted, reactive, ref, watch } from 'vue';
import { Flame, Network, RefreshCw, ShieldBan, ShieldCheck, Unlock } from 'lucide-vue-next';
import { listSecurityBansApi, unbanSecurityIPApi } from '@/api/admin';
import type { SecurityBanRecord, SecurityConfig } from '@/types/api';
import { useToast } from '@/composables/useToast';
import FormField from '@/components/ui/FormField.vue';

const props = defineProps<{
  modelValue: SecurityConfig;
  saving?: boolean;
}>();

const emit = defineEmits<{
  (e: 'save', payload: SecurityConfig): void;
}>();

const toast = useToast();
const loadingBans = ref(false);
const detectedClientIP = ref('');
const bans = ref<SecurityBanRecord[]>([]);

const form = reactive({
  enabled: true,
  ip_per_sec_qps: 60,
  auto_ban_enabled: true,
  auto_ban_window_sec: 60,
  auto_ban_threshold: 30,
  auto_ban_duration_sec: 900,
  block_suspicious_scan: true,
  subdomain_not_found_ttl_sec: 30,
  cold_start_max_concurrent: 8,
  cold_start_ip_per_min: 12,
  trust_cdn_headers: false,
  trusted_proxies_text: '',
  whitelist_text: '',
  blacklist_text: '',
});

function listToText(arr?: string[]): string {
  return (arr || []).join('\n');
}

function textToList(raw: string): string[] {
  return raw
    .split(/[\r\n,;]+/)
    .map((s) => s.trim())
    .filter(Boolean);
}

function syncFromProps(val: SecurityConfig) {
  form.enabled = Boolean(val.enabled);
  form.ip_per_sec_qps = Number(val.ip_per_sec_qps ?? 60);
  form.auto_ban_enabled = Boolean(val.auto_ban_enabled);
  form.auto_ban_window_sec = Number(val.auto_ban_window_sec ?? 60);
  form.auto_ban_threshold = Number(val.auto_ban_threshold ?? 30);
  form.auto_ban_duration_sec = Number(val.auto_ban_duration_sec ?? 900);
  form.block_suspicious_scan = Boolean(val.block_suspicious_scan);
  form.subdomain_not_found_ttl_sec = Number(val.subdomain_not_found_ttl_sec ?? 30);
  form.cold_start_max_concurrent = Number(val.cold_start_max_concurrent ?? 8);
  form.cold_start_ip_per_min = Number(val.cold_start_ip_per_min ?? 12);
  form.trust_cdn_headers = Boolean(val.trust_cdn_headers);
  form.trusted_proxies_text = listToText(val.trusted_proxies);
  form.whitelist_text = listToText(val.whitelist_ips);
  form.blacklist_text = listToText(val.blacklist_ips);
}

watch(
  () => props.modelValue,
  (val) => syncFromProps(val),
  { deep: true, immediate: true },
);

async function loadBans() {
  loadingBans.value = true;
  try {
    const res = await listSecurityBansApi();
    detectedClientIP.value = res.client_ip || '';
    bans.value = res.bans || [];
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '加载实时封禁列表失败');
  } finally {
    loadingBans.value = false;
  }
}

async function handleUnban(ip: string) {
  const label = ip === '*' ? '全部临时封禁 IP' : ip;
  if (ip === '*' && !window.confirm('确定一键清空当前全部自动临时封禁 IP 吗？')) return;
  try {
    await unbanSecurityIPApi(ip);
    toast.success(`已解除 ${label} 的临时封禁`);
    await loadBans();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '解封失败');
  }
}

function appendCurrentIPToWhitelist() {
  const ip = detectedClientIP.value.trim();
  if (!ip) return;
  const list = textToList(form.whitelist_text);
  if (!list.includes(ip) && !list.includes(`${ip}/32`)) {
    list.push(ip);
    form.whitelist_text = list.join('\n');
    toast.success(`已将当前 IP（${ip}）填入白名单，记得点击保存`);
  } else {
    toast.success(`当前 IP（${ip}）已在白名单中`);
  }
}

function handleSave() {
  emit('save', {
    enabled: form.enabled,
    trusted_proxies: textToList(form.trusted_proxies_text),
    trust_cdn_headers: form.trust_cdn_headers,
    ip_per_sec_qps: Number(form.ip_per_sec_qps || 0),
    auto_ban_enabled: form.auto_ban_enabled,
    auto_ban_window_sec: Number(form.auto_ban_window_sec || 60),
    auto_ban_threshold: Number(form.auto_ban_threshold || 0),
    auto_ban_duration_sec: Number(form.auto_ban_duration_sec || 900),
    block_suspicious_scan: form.block_suspicious_scan,
    subdomain_not_found_ttl_sec: Number(form.subdomain_not_found_ttl_sec || 0),
    cold_start_max_concurrent: Number(form.cold_start_max_concurrent || 0),
    cold_start_ip_per_min: Number(form.cold_start_ip_per_min || 0),
    whitelist_ips: textToList(form.whitelist_text),
    blacklist_ips: textToList(form.blacklist_text),
  });
}

function formatDuration(sec: number): string {
  if (sec >= 3600) return `${Math.floor(sec / 3600)} 小时 ${Math.floor((sec % 3600) / 60)} 分`;
  if (sec >= 60) return `${Math.floor(sec / 60)} 分 ${sec % 60} 秒`;
  return `${sec} 秒`;
}

onMounted(() => void loadBans());
</script>

<template>
  <div class="deck-panel p-5 flex flex-col gap-5">
    <!-- 顶部标题与总开关 -->
    <div class="flex flex-wrap items-center justify-between gap-3 border-b pb-3.5" style="border-color: var(--border-line)">
      <div>
        <h2 class="text-sm font-semibold flex items-center gap-2">
          <ShieldBan class="w-4 h-4 text-rose-500" />
          安全防护（IP 限流、自动封禁、泛域名防穿透与冷启动闸门）
        </h2>
        <p class="text-xs mt-0.5" style="color: var(--text-muted)">
          从来源 IP 与网关层抵御高频爬虫、目录扫描、随机子域名穿透与批量冷启动攻击；支持多副本 Redis 共享与秒级热生效。
        </p>
      </div>
      <label class="inline-flex items-center gap-2 text-xs font-medium cursor-pointer shrink-0">
        <input v-model="form.enabled" type="checkbox" />
        <span>启用平台安全防护</span>
      </label>
    </div>

    <!-- 当前识别到的真实 IP 提示条 -->
    <div
      v-if="detectedClientIP"
      class="rounded-lg border px-3.5 py-2.5 flex flex-wrap items-center justify-between gap-2 text-xs"
      style="border-color: var(--border-line); background: var(--bg-subtle)"
    >
      <div class="flex items-center gap-2">
        <ShieldCheck class="w-4 h-4 text-emerald-500 shrink-0" />
        <span>
          当前系统识别到你的真实访问 IP 为
          <strong class="font-mono-num">{{ detectedClientIP }}</strong>
          （仅当连接来自可信反代网段时才会解析 X-Forwarded-For，防伪造绕过）
        </span>
      </div>
      <button type="button" class="deck-btn deck-btn-sm" @click="appendCurrentIPToWhitelist">
        加入白名单防误封
      </button>
    </div>

    <!-- 参数配置双栏卡片 -->
    <div class="grid grid-cols-1 lg:grid-cols-2 gap-4">
      <!-- 1. 真实 IP 限流与自动临时封禁 -->
      <div class="rounded-lg border p-4 space-y-3.5" style="border-color: var(--border-line)">
        <div class="flex items-center justify-between gap-2 border-b pb-2.5" style="border-color: var(--border-line)">
          <div class="flex items-center gap-2">
            <Network class="w-4 h-4 text-blue-500 shrink-0" />
            <div>
              <div class="text-xs font-semibold">来源 IP 限流与自动临时封禁</div>
              <div class="text-[11px]" style="color: var(--text-muted)">超限、高频 404 与敏感扫描路径累计异常分，达阈值自动封禁</div>
            </div>
          </div>
          <label class="inline-flex items-center gap-1.5 text-xs cursor-pointer">
            <input v-model="form.auto_ban_enabled" type="checkbox" />
            <span>自动封禁</span>
          </label>
        </div>

        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <FormField label="单 IP 每秒最大请求数（QPS）" hint="允许短时 2 倍突刺，0 不限">
            <input v-model.number="form.ip_per_sec_qps" type="number" min="0" step="5" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="异常累计阈值（积分）" hint="429/404 记 1 分，扫描路径记 5 分，0 不封">
            <input v-model.number="form.auto_ban_threshold" type="number" min="0" step="5" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="异常观察窗口（秒）" hint="默认 60 秒内累计异常积分">
            <input v-model.number="form.auto_ban_window_sec" type="number" min="10" max="3600" step="10" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="自动封禁时长（秒）" hint="默认 900 秒（15 分钟），到期自动解封">
            <input v-model.number="form.auto_ban_duration_sec" type="number" min="30" max="604800" step="60" class="deck-input font-mono-num" />
          </FormField>
        </div>

        <label class="inline-flex items-center gap-2 text-xs cursor-pointer pt-1">
          <input v-model="form.block_suspicious_scan" type="checkbox" />
          <span>快速拦截敏感扫描路径（如 /.env、/.git、/wp-login.php、/phpmyadmin）并加重记 5 分</span>
        </label>
      </div>

      <!-- 2. 泛域名防穿透与冷启动闸门 -->
      <div class="rounded-lg border p-4 space-y-3.5" style="border-color: var(--border-line)">
        <div class="flex items-center gap-2 border-b pb-2.5" style="border-color: var(--border-line)">
          <Flame class="w-4 h-4 text-amber-500 shrink-0" />
          <div>
            <div class="text-xs font-semibold">泛域名 404 负缓存与冷启动闸门</div>
            <div class="text-[11px]" style="color: var(--text-muted)">防止随机子域名打穿数据库，防止恶意轮询瞬间唤醒全部休眠容器</div>
          </div>
        </div>

        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <FormField label="泛域名 404 负缓存（秒）" hint="不存在子域名短时缓存直接返 404，0 关闭">
            <input v-model.number="form.subdomain_not_found_ttl_sec" type="number" min="0" max="300" step="5" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="单节点池并发冷启动上限" hint="同池同时唤醒的不同应用数上限，0 不限">
            <input v-model.number="form.cold_start_max_concurrent" type="number" min="0" step="1" class="deck-input font-mono-num" />
          </FormField>
          <FormField label="单 IP 每分钟冷启动上限" hint="单 IP 每分钟最多触发冷启动次数，0 不限" class="sm:col-span-2">
            <input v-model.number="form.cold_start_ip_per_min" type="number" min="0" step="2" class="deck-input font-mono-num" />
          </FormField>
        </div>
      </div>
    </div>

    <!-- IP 名单配置（可信反代 / 白名单 / 黑名单） -->
    <div class="grid grid-cols-1 lg:grid-cols-3 gap-4">
      <FormField
        label="可信反代网段（TrustedProxies）"
        hint="每行一个 IP 或 CIDR（如 172.16.0.0/12）；仅信任这些代理传入的转发头"
      >
        <textarea
          v-model="form.trusted_proxies_text"
          rows="5"
          class="deck-input font-mono text-xs"
          placeholder="127.0.0.1/32&#10;10.0.0.0/8&#10;172.16.0.0/12&#10;192.168.0.0/16"
        />
        <label class="mt-2 inline-flex items-center gap-2 text-xs cursor-pointer select-none">
          <input v-model="form.trust_cdn_headers" type="checkbox" class="rounded" />
          <span>命中可信代理时优先识别 CDN 源 IP 头（CF-Connecting-IP / True-Client-IP）</span>
        </label>
      </FormField>

      <FormField
        label="IP 白名单（永久放行）"
        hint="每行一个 IP 或 CIDR；豁免单 IP 限流、自动封禁与冷启动单 IP 频控"
      >
        <textarea
          v-model="form.whitelist_text"
          rows="5"
          class="deck-input font-mono text-xs"
          placeholder="127.0.0.1/32&#10;::1/128"
        />
      </FormField>

      <FormField
        label="IP 黑名单（永久拒绝 403）"
        hint="每行一个 IP 或 CIDR；命中直接返回 403 拒绝访问"
      >
        <textarea
          v-model="form.blacklist_text"
          rows="5"
          class="deck-input font-mono text-xs"
          placeholder="例如：203.0.113.0/24"
        />
      </FormField>
    </div>

    <div class="flex justify-end pt-3 border-t" style="border-color: var(--border-line)">
      <button type="button" class="deck-btn deck-btn-primary" :disabled="saving" @click="handleSave">
        {{ saving ? '保存中...' : '保存安全防护配置' }}
      </button>
    </div>

    <!-- 实时临时封禁名单 -->
    <div class="rounded-lg border p-4 space-y-3" style="border-color: var(--border-line)">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h3 class="text-xs font-semibold">当前生效的临时封禁 IP（{{ bans.length }}）</h3>
          <p class="text-[11px]" style="color: var(--text-muted)">
            由异常自动封禁策略写入，到期自动失效，也可随时手动一键解封
          </p>
        </div>
        <div class="flex items-center gap-2">
          <button type="button" class="deck-btn deck-btn-sm" :disabled="loadingBans" @click="loadBans">
            <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loadingBans }" />
            刷新
          </button>
          <button
            v-if="bans.length > 0"
            type="button"
            class="deck-btn deck-btn-sm deck-btn-danger"
            @click="handleUnban('*')"
          >
            全部解封
          </button>
        </div>
      </div>

      <div v-if="bans.length > 0" class="overflow-x-auto">
        <table class="deck-table w-full text-xs">
          <thead>
            <tr>
              <th>来源 IP</th>
              <th>触发原因</th>
              <th>封禁时间</th>
              <th>剩余时长</th>
              <th class="text-right">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="b in bans" :key="b.ip">
              <td class="font-mono font-semibold">{{ b.ip }}</td>
              <td class="font-mono" style="color: var(--text-muted)">{{ b.reason }}</td>
              <td class="font-mono">{{ b.banned_at }}</td>
              <td class="font-mono-num">{{ formatDuration(b.remaining_sec) }}</td>
              <td class="text-right">
                <button type="button" class="deck-btn deck-btn-sm" @click="handleUnban(b.ip)">
                  <Unlock class="w-3.5 h-3.5" />
                  解封
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-else class="text-xs py-4 text-center" style="color: var(--text-muted)">
        当前没有被临时封禁的来源 IP
      </div>
    </div>
  </div>
</template>
