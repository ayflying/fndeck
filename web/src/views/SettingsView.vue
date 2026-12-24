<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue';
import { Activity, Database, KeyRound, Plus, RefreshCw, ShieldAlert, ShieldBan, ShieldCheck, Trash2 } from 'lucide-vue-next';
import {
  getSystemSettingsApi,
  listAdminGroupsApi,
  saveAntiAbuseSettingsApi,
  saveCasdoorSettingsApi,
  saveGeneralSettingsApi,
  saveOTLPSettingsApi,
  saveS3SettingsApi,
  saveSecuritySettingsApi,
  testCasdoorSettingsApi,
  testOTLPSettingsApi,
  testS3SettingsApi,
} from '@/api/admin';
import type { AdminGroupItem, AntiAbuseConfig, AntiAbuseTodayStats, CasdoorConfig, SecurityConfig } from '@/types/api';
import { useSession } from '@/composables/useSession';
import { loadPublicSiteConfig } from '@/composables/useSiteConfig';
import { useToast } from '@/composables/useToast';
import PageHeader from '@/components/ui/PageHeader.vue';
import FormField from '@/components/ui/FormField.vue';
import StatusBadge from '@/components/ui/StatusBadge.vue';
import CasdoorSettingsPanel from '@/components/settings/CasdoorSettingsPanel.vue';
import AntiAbuseSettingsPanel from '@/components/settings/AntiAbuseSettingsPanel.vue';
import SecuritySettingsPanel from '@/components/settings/SecuritySettingsPanel.vue';

const { health, refreshHealth } = useSession();
const toast = useToast();

const activeSection = ref<'general' | 'anti_abuse' | 'security' | 'otlp' | 's3' | 'casdoor'>('general');
const loading = ref(false);
const saving = ref(false);
const testing = ref(false);
const s3HasSecret = ref(false);
const casdoorHasSecret = ref(false);

interface HeaderRow {
  key: string;
  value: string;
}

const otlpForm = reactive({
  enabled: false,
  enable_logs: true,
  enable_metrics: true,
  protocol: 'http',
  endpoint: '',
  logs_endpoint: '',
  metrics_endpoint: '',
  service_name: 'fndeck',
  stream_name: '',
  metrics_interval_sec: 15,
  external_url_tpl: '',
});
const otlpHeaders = ref<HeaderRow[]>([]);

const s3Form = reactive({
  enabled: false,
  endpoint: '',
  bucket: '',
  region: 'us-east-1',
  prefix: 'artifacts',
  access_key: '',
  secret_key: '',
  path_style: true,
});

const generalForm = reactive({
  allow_register: true,
  site_title: 'fndeck',
  default_domain: 'fn.local.test',
  enable_https: true,
  default_user_group_id: 0,
  icp_number: '',
  psb_number: '',
  psb_url: '',
  footer_text: '',
  analytics_code: '',
});
const userGroups = ref<AdminGroupItem[]>([]);

const casdoorForm = reactive<CasdoorConfig>({
  enabled: false,
  endpoint: '',
  client_id: '',
  client_secret: '',
  organization_name: '',
  application_name: '',
  certificate: '',
  redirect_uri: '',
  auto_create_user: true,
  disable_local_user_login: false,
});

const antiAbuseForm = reactive<AntiAbuseConfig>({
  enabled: true,
  global: {
    max_qps: 500,
    max_daily_requests: 20000000,
    max_daily_egress_mb: 204800,
    max_daily_fn_gbs: 2000000,
    max_daily_data_ops: 20000000,
  },
  per_user: {
    max_qps: 50,
    max_daily_requests: 2000000,
    max_daily_egress_mb: 20480,
    max_daily_fn_gbs: 200000,
    max_daily_data_ops: 2000000,
  },
});
const antiAbuseToday = ref<AntiAbuseTodayStats | null>(null);

const securityForm = reactive<SecurityConfig>({
  enabled: true,
  trusted_proxies: ['127.0.0.1/32', '::1/128', '10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16'],
  ip_per_sec_qps: 60,
  auto_ban_enabled: true,
  auto_ban_window_sec: 60,
  auto_ban_threshold: 30,
  auto_ban_duration_sec: 900,
  block_suspicious_scan: true,
  subdomain_not_found_ttl_sec: 30,
  cold_start_max_concurrent: 8,
  cold_start_ip_per_min: 12,
  whitelist_ips: ['127.0.0.1/32', '::1/128'],
  blacklist_ips: [],
});

function applyView(settings: Awaited<ReturnType<typeof getSystemSettingsApi>>['settings']) {
  Object.assign(otlpForm, settings.otlp);
  otlpHeaders.value = Object.entries(settings.otlp.headers || {}).map(([key, value]) => ({
    key,
    value,
  }));
  Object.assign(s3Form, settings.s3);
  s3HasSecret.value = settings.s3_has_secret;
  Object.assign(generalForm, settings.general);
  generalForm.default_user_group_id = Number(settings.general?.default_user_group_id || 0);
  generalForm.icp_number = settings.general?.icp_number || '';
  generalForm.psb_number = settings.general?.psb_number || '';
  generalForm.psb_url = settings.general?.psb_url || '';
  generalForm.footer_text = settings.general?.footer_text || '';
  generalForm.analytics_code = settings.general?.analytics_code || '';
  if (settings.casdoor) {
    Object.assign(casdoorForm, settings.casdoor);
  }
  casdoorHasSecret.value = Boolean(settings.casdoor_has_secret);
  if (settings.anti_abuse) {
    antiAbuseForm.enabled = Boolean(settings.anti_abuse.enabled);
    Object.assign(antiAbuseForm.global, settings.anti_abuse.global);
    Object.assign(antiAbuseForm.per_user, settings.anti_abuse.per_user);
  }
  antiAbuseToday.value = settings.anti_abuse_today || null;
  if (settings.security) {
    Object.assign(securityForm, settings.security);
  }
}

async function loadSettings() {
  loading.value = true;
  try {
    const [res, grpRes] = await Promise.all([
      getSystemSettingsApi(),
      listAdminGroupsApi().catch(() => ({ items: [] as AdminGroupItem[] })),
    ]);
    applyView(res.settings);
    userGroups.value = grpRes.items || [];
    void refreshHealth();
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '读取系统配置失败');
  } finally {
    loading.value = false;
  }
}

function buildHeadersMap(): Record<string, string> {
  const out: Record<string, string> = {};
  for (const row of otlpHeaders.value) {
    const k = row.key.trim();
    if (k) out[k] = row.value.trim();
  }
  return out;
}

async function saveOTLP() {
  saving.value = true;
  try {
    const res = await saveOTLPSettingsApi({
      ...otlpForm,
      headers: buildHeadersMap(),
    });
    applyView(res.settings);
    await refreshHealth();
    toast.success('OTLP 日志与指标配置已加密保存并热生效');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存 OTLP 配置失败');
  } finally {
    saving.value = false;
  }
}

async function testOTLP() {
  testing.value = true;
  try {
    const res = await testOTLPSettingsApi({
      ...otlpForm,
      headers: buildHeadersMap(),
    });
    toast.success(`OTLP 探针发送成功：${JSON.stringify(res.detail)}`);
  } catch (err) {
    toast.error(err instanceof Error ? err.message : 'OTLP 探针测试失败');
  } finally {
    testing.value = false;
  }
}

async function saveS3() {
  saving.value = true;
  try {
    const res = await saveS3SettingsApi({ ...s3Form });
    applyView(res.settings);
    await refreshHealth();
    toast.success(
      s3Form.enabled ? 'S3 对象存储配置已加密保存并热生效' : '已切换回本地代码包目录存储',
    );
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存 S3 配置失败');
  } finally {
    saving.value = false;
  }
}

async function testS3() {
  testing.value = true;
  try {
    const res = await testS3SettingsApi({ ...s3Form });
    toast.success(res.message || 'S3 连通性验证通过');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : 'S3 连通性测试失败');
  } finally {
    testing.value = false;
  }
}

async function saveGeneral() {
  saving.value = true;
  try {
    const res = await saveGeneralSettingsApi({ ...generalForm });
    applyView(res.settings);
    void loadPublicSiteConfig(true);
    toast.success('平台基础策略已保存并生效');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存基础策略失败');
  } finally {
    saving.value = false;
  }
}

async function saveAntiAbuse(payload: AntiAbuseConfig) {
  saving.value = true;
  try {
    const res = await saveAntiAbuseSettingsApi(payload);
    applyView(res.settings);
    toast.success(
      payload.enabled ? '平台防刷保护配置已保存并全集群热生效' : '已关闭平台防刷保护开关',
    );
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存防刷保护配置失败');
  } finally {
    saving.value = false;
  }
}

async function saveCasdoor(payload: CasdoorConfig) {
  saving.value = true;
  try {
    const res = await saveCasdoorSettingsApi(payload);
    applyView(res.settings);
    toast.success(
      payload.enabled ? 'Casdoor 单点登录配置已加密保存并热生效' : '已关闭 Casdoor 单点登录',
    );
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存 Casdoor 配置失败');
  } finally {
    saving.value = false;
  }
}

async function saveSecurity(payload: SecurityConfig) {
  saving.value = true;
  try {
    const res = await saveSecuritySettingsApi(payload);
    applyView(res.settings);
    toast.success(payload.enabled ? '安全防护配置已加密保存并全集群热生效' : '已关闭平台安全防护');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存安全防护配置失败');
  } finally {
    saving.value = false;
  }
}

async function testCasdoor(payload: Partial<CasdoorConfig>) {
  testing.value = true;
  try {
    const res = await testCasdoorSettingsApi(payload);
    toast.success(res.message || 'Casdoor 连通性验证通过');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : 'Casdoor 连通性测试失败');
  } finally {
    testing.value = false;
  }
}

onMounted(() => void loadSettings());
</script>

<template>
  <div class="w-full flex flex-col gap-4">
    <PageHeader
      title="系统管理"
      subtitle="动态配置平台基础策略、防刷保护、OTLP 可观测性、S3 对象存储与 Casdoor 单点登录，全部 AES-256-GCM 加密存库并热生效"
    >
      <template #actions>
        <button type="button" class="deck-btn" :disabled="loading" @click="loadSettings">
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />
          重新加载
        </button>
      </template>
    </PageHeader>

    <div class="w-full flex flex-col gap-4">
      <nav aria-label="系统配置分类" class="deck-panel p-2 flex flex-wrap gap-1">
        <button
          type="button"
          class="flex items-center gap-2 px-3 py-2.5 rounded-md text-xs font-medium cursor-pointer"
          :aria-pressed="activeSection === 'general'"
          :style="
            activeSection === 'general'
              ? { background: 'var(--accent-soft)', color: 'var(--accent)' }
              : { color: 'var(--text-secondary)' }
          "
          @click="activeSection = 'general'"
        >
          <span class="inline-flex items-center gap-2"><ShieldCheck class="w-4 h-4" /> 平台基础策略</span>
        </button>

        <button
          type="button"
          class="flex items-center gap-2 px-3 py-2.5 rounded-md text-xs font-medium cursor-pointer"
          :aria-pressed="activeSection === 'anti_abuse'"
          :style="
            activeSection === 'anti_abuse'
              ? { background: 'var(--accent-soft)', color: 'var(--accent)' }
              : { color: 'var(--text-secondary)' }
          "
          @click="activeSection = 'anti_abuse'"
        >
          <span class="inline-flex items-center gap-2"><ShieldAlert class="w-4 h-4" /> 防刷保护</span>
          <StatusBadge
            :value="antiAbuseForm.enabled ? 'enabled' : 'disabled'"
            :label="antiAbuseForm.enabled ? '已开' : '关闭'"
          />
        </button>

        <button
          type="button"
          class="flex items-center gap-2 px-3 py-2.5 rounded-md text-xs font-medium cursor-pointer"
          :aria-pressed="activeSection === 'security'"
          :style="
            activeSection === 'security'
              ? { background: 'var(--accent-soft)', color: 'var(--accent)' }
              : { color: 'var(--text-secondary)' }
          "
          @click="activeSection = 'security'"
        >
          <span class="inline-flex items-center gap-2"><ShieldBan class="w-4 h-4" /> 安全防护</span>
          <StatusBadge
            :value="securityForm.enabled ? 'enabled' : 'disabled'"
            :label="securityForm.enabled ? '已开' : '关闭'"
          />
        </button>

        <button
          type="button"
          class="flex items-center gap-2 px-3 py-2.5 rounded-md text-xs font-medium cursor-pointer"
          :aria-pressed="activeSection === 'otlp'"
          :style="
            activeSection === 'otlp'
              ? { background: 'var(--accent-soft)', color: 'var(--accent)' }
              : { color: 'var(--text-secondary)' }
          "
          @click="activeSection = 'otlp'"
        >
          <span class="inline-flex items-center gap-2"><Activity class="w-4 h-4" /> 可观测性（OTLP）</span>
          <StatusBadge :value="otlpForm.enabled ? 'enabled' : 'disabled'" :label="otlpForm.enabled ? '已开' : '关闭'" />
        </button>

        <button
          type="button"
          class="flex items-center gap-2 px-3 py-2.5 rounded-md text-xs font-medium cursor-pointer"
          :aria-pressed="activeSection === 's3'"
          :style="
            activeSection === 's3'
              ? { background: 'var(--accent-soft)', color: 'var(--accent)' }
              : { color: 'var(--text-secondary)' }
          "
          @click="activeSection = 's3'"
        >
          <span class="inline-flex items-center gap-2"><Database class="w-4 h-4" /> 对象存储（S3）</span>
          <StatusBadge :value="s3Form.enabled ? 's3' : 'local'" :label="s3Form.enabled ? 'S3' : '本地'" />
        </button>

        <button
          type="button"
          class="flex items-center gap-2 px-3 py-2.5 rounded-md text-xs font-medium cursor-pointer"
          :aria-pressed="activeSection === 'casdoor'"
          :style="
            activeSection === 'casdoor'
              ? { background: 'var(--accent-soft)', color: 'var(--accent)' }
              : { color: 'var(--text-secondary)' }
          "
          @click="activeSection = 'casdoor'"
        >
          <span class="inline-flex items-center gap-2"><KeyRound class="w-4 h-4" /> 单点登录（Casdoor）</span>
          <StatusBadge
            :value="casdoorForm.enabled ? 'enabled' : 'disabled'"
            :label="casdoorForm.enabled ? '已开' : '关闭'"
          />
        </button>
      </nav>

      <div>
        <!-- 平台防刷保护（全局总上限 + 统一单用户上限） -->
        <AntiAbuseSettingsPanel
          v-if="activeSection === 'anti_abuse'"
          :model-value="antiAbuseForm"
          :today-stats="antiAbuseToday"
          :saving="saving"
          @save="saveAntiAbuse"
        />

        <!-- 安全防护（IP 限流、黑白名单、自动临时封禁、泛域名 404 负缓存与冷启动闸门） -->
        <SecuritySettingsPanel
          v-else-if="activeSection === 'security'"
          :model-value="securityForm"
          :saving="saving"
          @save="saveSecurity"
        />

        <!-- OTLP 日志与指标配置 -->
        <div v-else-if="activeSection === 'otlp'" class="deck-panel p-5 flex flex-col gap-4">
          <div class="flex items-center justify-between gap-3 border-b pb-3" style="border-color: var(--border-line)">
            <div>
              <h2 class="text-sm font-semibold">OTLP 日志与指标上报配置</h2>
              <p class="text-xs mt-0.5" style="color: var(--text-muted)">
                原生兼容 OpenObserve、OTel Collector、Grafana Alloy；将网关访问日志、请求量与错误指标按标准 OTLP/HTTP JSON 推送
              </p>
            </div>
            <label class="inline-flex items-center gap-2 text-xs font-medium cursor-pointer">
              <input v-model="otlpForm.enabled" type="checkbox" />
              <span>启用 OTLP 上报</span>
            </label>
          </div>

          <div class="flex flex-wrap gap-6 text-xs">
            <label class="flex items-center gap-2 cursor-pointer">
              <input v-model="otlpForm.enable_logs" type="checkbox" />
              <span>推送 Logs（访问与运行日志）</span>
            </label>
            <label class="flex items-center gap-2 cursor-pointer">
              <input v-model="otlpForm.enable_metrics" type="checkbox" />
              <span>推送 Metrics（请求量与错误指标）</span>
            </label>
          </div>

          <div class="grid grid-cols-1 md:grid-cols-3 gap-4">
            <div class="md:col-span-2">
              <FormField
                label="OTLP 基础 Endpoint"
                required
                hint="如 OpenObserve 填入 http://openobserve:5080/api/default，将自动拼接 /v1/logs 与 /v1/metrics"
              >
                <input
                  v-model="otlpForm.endpoint"
                  class="deck-input font-mono-num"
                  placeholder="http://192.168.50.243:5080/api/default"
                />
              </FormField>
            </div>
            <FormField label="Service Name">
              <input v-model="otlpForm.service_name" class="deck-input font-mono-num" placeholder="fndeck" />
            </FormField>
            <FormField
              label="日志 Stream Name"
              hint="对应 OpenObserve 的 stream-name 请求头，仅作用于日志上报；留空则使用接收端默认流"
            >
              <input v-model="otlpForm.stream_name" class="deck-input font-mono-num" placeholder="如 fndeck_access_logs" />
            </FormField>
          </div>

          <div class="grid grid-cols-1 md:grid-cols-2 gap-4">
            <FormField label="自定义 Logs 完整 URL（可选覆盖）">
              <input v-model="otlpForm.logs_endpoint" class="deck-input font-mono-num" placeholder="留空自动使用 Endpoint + /v1/logs" />
            </FormField>
            <FormField label="自定义 Metrics 完整 URL（可选覆盖）">
              <input v-model="otlpForm.metrics_endpoint" class="deck-input font-mono-num" placeholder="留空自动使用 Endpoint + /v1/metrics" />
            </FormField>
          </div>

          <div class="grid grid-cols-1 md:grid-cols-3 gap-4">
            <FormField label="指标上报周期（秒）">
              <input v-model.number="otlpForm.metrics_interval_sec" type="number" min="5" max="300" class="deck-input font-mono-num" />
            </FormField>
            <div class="md:col-span-2">
              <FormField
                label="外部观测平台跳转链接模板（可选）"
                hint="支持占位符 {app} 与 {workspace}，配置后在仪表盘与应用日志页可直接一键跳转"
              >
                <input
                  v-model="otlpForm.external_url_tpl"
                  class="deck-input font-mono-num"
                  placeholder="http://192.168.50.243:5080/web/logs?app={app}"
                />
              </FormField>
            </div>
          </div>

          <!-- 自定义 Headers（如 Authorization / organization） -->
          <div>
            <div class="flex items-center justify-between mb-2">
              <span class="text-xs font-medium" style="color: var(--text-secondary)">
                自定义认证头 / Headers（含认证关键词的头将加密存储、不回显明文）
              </span>
              <button
                type="button"
                class="deck-btn deck-btn-sm"
                @click="otlpHeaders.push({ key: '', value: '' })"
              >
                <Plus class="w-3 h-3" />
                添加 Header
              </button>
            </div>
            <div class="flex flex-col gap-2">
              <div v-for="(row, idx) in otlpHeaders" :key="idx" class="grid grid-cols-12 gap-2 items-center">
                <input v-model="row.key" class="deck-input font-mono-num col-span-4" placeholder="Authorization / organization" />
                <input v-model="row.value" class="deck-input font-mono-num col-span-7" placeholder="Basic ... 或自定义值（********表示保留原密文）" />
                <button
                  type="button"
                  class="deck-btn deck-btn-sm deck-btn-danger col-span-1"
                  @click="otlpHeaders.splice(idx, 1)"
                >
                  <Trash2 class="w-3.5 h-3.5" />
                </button>
              </div>
            </div>
          </div>

          <div class="flex items-center justify-between pt-3 border-t" style="border-color: var(--border-line)">
            <button type="button" class="deck-btn" :disabled="testing" @click="testOTLP">
              {{ testing ? '探测中...' : '发送测试探针' }}
            </button>
            <button type="button" class="deck-btn deck-btn-primary" :disabled="saving" @click="saveOTLP">
              {{ saving ? '保存中...' : '保存并热生效' }}
            </button>
          </div>
        </div>

        <!-- S3 对象存储配置 -->
        <div v-else-if="activeSection === 's3'" class="deck-panel p-5 flex flex-col gap-4">
          <div class="flex items-center justify-between gap-3 border-b pb-3" style="border-color: var(--border-line)">
            <div>
              <h2 class="text-sm font-semibold">S3 兼容对象存储（代码包存储）</h2>
              <p class="text-xs mt-0.5" style="color: var(--text-muted)">
                兼容 MinIO、RustFS、Cloudflare R2、七牛 Kodo S3 与阿里云 OSS；启用后多副本 Hub 自动共享热加载代码包
              </p>
            </div>
            <label class="inline-flex items-center gap-2 text-xs font-medium cursor-pointer">
              <input v-model="s3Form.enabled" type="checkbox" />
              <span>启用 S3 对象存储</span>
            </label>
          </div>

          <div class="grid grid-cols-1 md:grid-cols-2 gap-4">
            <FormField label="S3 Endpoint" required>
              <input v-model="s3Form.endpoint" class="deck-input font-mono-num" placeholder="http://minio:9000" />
            </FormField>
            <FormField label="Bucket 桶名" required hint="首次上传时如桶不存在会自动创建">
              <input v-model="s3Form.bucket" class="deck-input font-mono-num" placeholder="fndeck-artifacts" />
            </FormField>
          </div>

          <div class="grid grid-cols-1 md:grid-cols-2 gap-4">
            <FormField label="Region">
              <input v-model="s3Form.region" class="deck-input font-mono-num" placeholder="us-east-1" />
            </FormField>
            <FormField label="对象前缀 (Prefix)">
              <input v-model="s3Form.prefix" class="deck-input font-mono-num" placeholder="artifacts" />
            </FormField>
          </div>

          <div class="grid grid-cols-1 md:grid-cols-2 gap-4">
            <FormField label="Access Key" required>
              <input v-model="s3Form.access_key" class="deck-input font-mono-num" placeholder="AK..." />
            </FormField>
            <FormField
              label="Secret Key"
              :hint="s3HasSecret ? '数据库已加密保存密钥，留空表示保持不变' : '请输入 Secret Key'"
            >
              <input
                v-model="s3Form.secret_key"
                type="password"
                class="deck-input font-mono-num"
                :placeholder="s3HasSecret ? '已配置（留空不修改）' : 'SK...'"
              />
            </FormField>
          </div>

          <label class="flex items-center gap-2 text-xs cursor-pointer">
            <input v-model="s3Form.path_style" type="checkbox" />
            <span>使用 Path-Style 路径风格（MinIO / RustFS 等自建对象存储建议勾选）</span>
          </label>

          <div class="flex items-center justify-between pt-3 border-t" style="border-color: var(--border-line)">
            <button type="button" class="deck-btn" :disabled="testing" @click="testS3">
              {{ testing ? '探测中...' : '测试桶读写连通性' }}
            </button>
            <button type="button" class="deck-btn deck-btn-primary" :disabled="saving" @click="saveS3">
              {{ saving ? '保存中...' : '保存并热生效' }}
            </button>
          </div>
        </div>

        <!-- Casdoor 单点登录配置 -->
        <CasdoorSettingsPanel
          v-else-if="activeSection === 'casdoor'"
          :config="casdoorForm"
          :has-secret="casdoorHasSecret"
          :saving="saving"
          :testing="testing"
          @save="saveCasdoor"
          @test="testCasdoor"
        />

        <!-- 平台基础策略 -->
        <div v-else class="deck-panel p-5 flex flex-col gap-4">
          <div class="border-b pb-3" style="border-color: var(--border-line)">
            <h2 class="text-sm font-semibold">平台基础策略与运行状态</h2>
          </div>

          <div class="grid grid-cols-1 md:grid-cols-2 gap-4">
            <FormField label="平台名称">
              <input v-model="generalForm.site_title" class="deck-input" />
            </FormField>
            <FormField
              label="默认泛域名后缀"
              hint="保存后即时生效，应用默认访问格式为 <应用>-<空间>.<基础域名>（单级泛域名，适配单张通配符证书）"
            >
              <input v-model="generalForm.default_domain" class="deck-input font-mono-num" placeholder="如 fn.example.com" />
            </FormField>
            <FormField
              label="新注册用户默认用户组"
              hint="本地注册或 Casdoor 首次建号将自动加入此用户组；选择「不自动分配」时，新用户无用户组且禁止创建应用，需管理员手动分配。"
              class="md:col-span-2"
            >
              <select v-model.number="generalForm.default_user_group_id" class="deck-input">
                <option :value="0">不自动分配（新用户无用户组，禁止创建应用）</option>
                <option v-for="g in userGroups" :key="g.id" :value="g.id">
                  {{ g.name }}（{{ g.slug }} · 免费应用≤{{ g.quota.max_apps }}）
                </option>
              </select>
            </FormField>
          </div>

          <div class="flex flex-col gap-2.5">
            <label class="flex items-center gap-2 text-xs cursor-pointer">
              <input v-model="generalForm.enable_https" type="checkbox" />
              <span>默认启用 HTTPS 访问（勾选后应用默认地址使用 <code class="font-mono-num">https://</code>，取消则使用 <code class="font-mono-num">http://</code>）</span>
            </label>
            <label class="flex items-center gap-2 text-xs cursor-pointer">
              <input v-model="generalForm.allow_register" type="checkbox" />
              <span>允许新用户在前台自助注册账号（关闭后仅超级管理员可在「用户管理」创建账号）</span>
            </label>
          </div>

          <!-- 底部备案信息与站点统计代码 -->
          <div class="pt-3 border-t flex flex-col gap-4" style="border-color: var(--border-line)">
            <div>
              <h3 class="text-xs font-semibold" style="color: var(--text-primary)">底部备案信息与站点统计</h3>
              <p class="text-xs mt-0.5" style="color: var(--text-muted)">
                保存后自动展示在官网首页底部，并向站点页面安全挂载统计脚本
              </p>
            </div>

            <div class="grid grid-cols-1 md:grid-cols-2 gap-4">
              <FormField
                label="ICP 备案号"
                hint="填写后展示在首页底部并自动链接至工信部备案查询页（beian.miit.gov.cn）"
              >
                <input
                  v-model="generalForm.icp_number"
                  class="deck-input"
                  placeholder="如：鄂ICP备2026000001号-1"
                />
              </FormField>

              <FormField
                label="公安联网备案号（可选）"
                hint="填写后展示在首页底部，留空则不显示"
              >
                <input
                  v-model="generalForm.psb_number"
                  class="deck-input"
                  placeholder="如：鄂公网安备42010002000001号"
                />
              </FormField>

              <FormField
                label="公安备案链接（可选）"
                hint="留空时自动提取公安备案号中的数字拼接官方查询地址"
              >
                <input
                  v-model="generalForm.psb_url"
                  class="deck-input font-mono-num"
                  placeholder="https://beian.mps.gov.cn/#/query/webSearch?code=..."
                />
              </FormField>

              <FormField
                label="底部版权说明（可选）"
                hint="留空默认显示 © 2026 平台名称"
              >
                <input
                  v-model="generalForm.footer_text"
                  class="deck-input"
                  placeholder="如：© 2026 XX 科技有限公司 版权所有"
                />
              </FormField>

              <FormField
                label="站点统计代码 / 统计信息（可选）"
                hint="支持粘贴第三方统计 <script> 代码（如百度统计、Umami、51.LA 等）、纯统计脚本 URL 或底部统计展示片段；<script> 将自动执行，可见文字/徽标将展示在首页底部"
                class="md:col-span-2"
              >
                <textarea
                  v-model="generalForm.analytics_code"
                  rows="4"
                  class="deck-textarea font-mono-num text-xs"
                  placeholder='<script defer src="https://analytics.example.com/script.js" data-website-id="..."></script>'
                />
              </FormField>
            </div>
          </div>

          <div
            v-if="health"
            class="p-3.5 rounded-md border text-xs font-mono-num grid grid-cols-2 sm:grid-cols-4 gap-3"
            style="border-color: var(--border-line); background: var(--bg-subtle)"
          >
            <div>版本：v{{ health.version }}</div>
            <div>模式：{{ health.hub_mode }}</div>
            <div>KV：{{ health.kv_backend }}</div>
            <div>代码包：{{ health.artifact_backend }}</div>
          </div>

          <div class="flex justify-end pt-3 border-t" style="border-color: var(--border-line)">
            <button type="button" class="deck-btn deck-btn-primary" :disabled="saving" @click="saveGeneral">
              {{ saving ? '保存中...' : '保存基础策略' }}
            </button>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>
