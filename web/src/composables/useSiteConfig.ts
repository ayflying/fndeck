import { reactive, ref } from 'vue';
import { fetchPublicSiteApi } from '@/api/auth';
import type { PublicSiteInfo } from '@/types/api';

const siteInfo = reactive<PublicSiteInfo>({
  site_title: 'fndeck',
  icp_number: '',
  psb_number: '',
  psb_url: '',
  footer_text: '',
  analytics_code: '',
});

// 统计代码中的非 <script> 可见 HTML 片段（如统计徽标或纯文字计数）
const analyticsVisibleHtml = ref('');

let loaded = false;
let loadingPromise: Promise<void> | null = null;
let lastInjectedScriptRaw = '';

/**
 * 解析并安全挂载管理员配置的站点统计代码：
 * 1. DOM 中通过 v-html 插入的 <script> 不会执行，因此拆出 <script> 节点并用 createElement 重新挂载；
 * 2. 仅在配置内容变化时重建，避免 SPA 路由切换重复触发统计脚本；
 * 3. 返回除 <script> 外的可见统计片段，供页脚渲染。
 */
function applyAnalyticsSnippet(raw: string) {
  const trimmed = (raw || '').trim();
  if (trimmed === lastInjectedScriptRaw) {
    return;
  }
  lastInjectedScriptRaw = trimmed;

  // 清理旧的动态统计脚本节点
  if (typeof document !== 'undefined') {
    document.querySelectorAll('script[data-fndeck-analytics="1"]').forEach((node) => node.remove());
  }

  if (!trimmed || typeof document === 'undefined' || typeof DOMParser === 'undefined') {
    analyticsVisibleHtml.value = '';
    return;
  }

  // 支持管理员直接填写单个统计 JS 的完整 URL（自动封装为异步 script 标签）
  if (/^https?:\/\/\S+$/i.test(trimmed)) {
    const el = document.createElement('script');
    el.src = trimmed;
    el.async = true;
    el.setAttribute('data-fndeck-analytics', '1');
    document.body.appendChild(el);
    analyticsVisibleHtml.value = '';
    return;
  }

  const doc = new DOMParser().parseFromString(`<div>${trimmed}</div>`, 'text/html');
  const root = doc.body.firstElementChild;
  if (!root) {
    analyticsVisibleHtml.value = '';
    return;
  }

  const scripts = Array.from(root.querySelectorAll('script'));
  for (const oldScript of scripts) {
    const nextScript = document.createElement('script');
    for (const attr of Array.from(oldScript.attributes)) {
      nextScript.setAttribute(attr.name, attr.value);
    }
    if (oldScript.textContent) {
      nextScript.textContent = oldScript.textContent;
    }
    nextScript.setAttribute('data-fndeck-analytics', '1');
    document.body.appendChild(nextScript);
    oldScript.remove();
  }

  analyticsVisibleHtml.value = root.innerHTML.trim();
}

function applySiteInfo(incoming?: Partial<PublicSiteInfo> | null) {
  if (!incoming) return;
  siteInfo.site_title = (incoming.site_title || '').trim() || 'fndeck';
  siteInfo.icp_number = (incoming.icp_number || '').trim();
  siteInfo.psb_number = (incoming.psb_number || '').trim();
  siteInfo.psb_url = (incoming.psb_url || '').trim();
  siteInfo.footer_text = (incoming.footer_text || '').trim();
  siteInfo.analytics_code = (incoming.analytics_code || '').trim();

  if (typeof document !== 'undefined' && siteInfo.site_title) {
    document.title = `${siteInfo.site_title} — 异构云函数控制甲板`;
  }
  applyAnalyticsSnippet(siteInfo.analytics_code);
}

/** 构造公安联网备案查询链接：优先使用管理员填写链接，留空则按备案号中的数字自动拼接官方查询地址 */
export function resolvePsbHref(psbNumber: string, psbUrl: string): string {
  const custom = (psbUrl || '').trim();
  if (/^https?:\/\//i.test(custom)) {
    return custom;
  }
  const digits = (psbNumber || '').replace(/\D+/g, '');
  if (digits) {
    return `https://beian.mps.gov.cn/#/query/webSearch?code=${digits}`;
  }
  return 'https://beian.mps.gov.cn/';
}

export function loadPublicSiteConfig(force = false): Promise<void> {
  if (loaded && !force) {
    return Promise.resolve();
  }
  if (loadingPromise && !force) {
    return loadingPromise;
  }
  loadingPromise = fetchPublicSiteApi()
    .then((res) => {
      applySiteInfo(res.site);
      loaded = true;
    })
    .catch(() => {
      // 公开站点配置拉取失败不阻塞页面渲染
    })
    .finally(() => {
      loadingPromise = null;
    });
  return loadingPromise;
}

export function useSiteConfig() {
  return {
    siteInfo,
    analyticsVisibleHtml,
    loadPublicSiteConfig,
    resolvePsbHref,
  };
}
