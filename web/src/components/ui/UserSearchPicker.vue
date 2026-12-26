<script setup lang="ts">
import { onUnmounted, ref, watch } from 'vue';
import { Check, Loader2, Search, X } from 'lucide-vue-next';
import type { UserCandidateItem } from '@/types/api';
import { searchUsersApi } from '@/api/access';

const props = withDefaults(
  defineProps<{
    modelValue: UserCandidateItem | null;
    existingRoles?: Record<number, string>;
    placeholder?: string;
  }>(),
  {
    existingRoles: () => ({}),
    placeholder: '输入昵称、用户名或邮箱关键字搜索...',
  },
);

const emit = defineEmits<{
  (e: 'update:modelValue', value: UserCandidateItem | null): void;
}>();

const keyword = ref('');
const results = ref<UserCandidateItem[]>([]);
const searching = ref(false);
const searched = ref(false);
const errorMsg = ref('');

let debounceTimer: ReturnType<typeof setTimeout> | null = null;
let searchSeq = 0;

function clearTimer() {
  if (debounceTimer) {
    clearTimeout(debounceTimer);
    debounceTimer = null;
  }
}

async function runSearch() {
  clearTimer();
  const q = keyword.value.trim();
  if (!q) {
    results.value = [];
    searched.value = false;
    errorMsg.value = '';
    return;
  }
  const seq = ++searchSeq;
  searching.value = true;
  errorMsg.value = '';
  try {
    const res = await searchUsersApi(q, 10);
    if (seq !== searchSeq) return;
    results.value = res.items || [];
    searched.value = true;
  } catch (err) {
    if (seq !== searchSeq) return;
    results.value = [];
    searched.value = true;
    errorMsg.value = err instanceof Error ? err.message : '搜索用户失败';
  } finally {
    if (seq === searchSeq) {
      searching.value = false;
    }
  }
}

function handleInput() {
  clearTimer();
  if (!keyword.value.trim()) {
    results.value = [];
    searched.value = false;
    errorMsg.value = '';
    return;
  }
  debounceTimer = setTimeout(() => {
    void runSearch();
  }, 260);
}

function selectUser(u: UserCandidateItem) {
  emit('update:modelValue', u);
}

function clearSelection() {
  emit('update:modelValue', null);
}

watch(
  () => props.modelValue,
  (val) => {
    if (!val && !keyword.value.trim()) {
      results.value = [];
      searched.value = false;
    }
  },
);

onUnmounted(() => {
  clearTimer();
});
</script>

<template>
  <div class="flex flex-col gap-2.5">
    <!-- 已选中目标用户展示条 -->
    <div
      v-if="modelValue"
      class="flex items-center justify-between gap-2.5 px-3 py-2 rounded-lg border"
      style="background: var(--accent-soft); border-color: var(--accent)"
    >
      <div class="flex items-center gap-2.5 min-w-0">
        <img
          v-if="modelValue.avatar_url"
          :src="modelValue.avatar_url"
          :alt="modelValue.display_name || modelValue.username"
          referrerpolicy="no-referrer"
          class="size-8 rounded-full object-cover shrink-0"
        />
        <span
          v-else
          class="size-8 rounded-full grid place-items-center text-xs font-semibold shrink-0"
          style="background: var(--accent); color: #fff"
        >
          {{ (modelValue.display_name || modelValue.username || '?').slice(0, 1) }}
        </span>
        <div class="min-w-0">
          <div class="text-xs font-semibold truncate" style="color: var(--text-primary)">
            {{ modelValue.display_name || modelValue.username }}
            <span class="font-mono-num font-normal ml-1" style="color: var(--text-muted)">
              @{{ modelValue.username }}
            </span>
          </div>
          <div class="text-[11px] font-mono-num truncate" style="color: var(--text-muted)">
            {{ modelValue.email_masked }}
          </div>
        </div>
      </div>
      <button
        type="button"
        class="deck-btn deck-btn-sm shrink-0"
        title="重新搜索选择其他用户"
        @click="clearSelection"
      >
        <X class="w-3 h-3" />
        更换
      </button>
    </div>

    <!-- 搜索输入栏 -->
    <template v-else>
      <div class="flex items-center gap-2">
        <div class="relative flex-1 min-w-0">
          <Search
            class="w-3.5 h-3.5 absolute left-3 top-1/2 -translate-y-1/2"
            style="color: var(--text-muted)"
          />
          <input
            v-model="keyword"
            class="deck-input !pl-8"
            :placeholder="placeholder"
            @input="handleInput"
            @keydown.enter.prevent="runSearch"
          />
        </div>
        <button
          type="button"
          class="deck-btn shrink-0"
          :disabled="searching || !keyword.trim()"
          @click="runSearch"
        >
          <Loader2 v-if="searching" class="w-3.5 h-3.5 animate-spin" />
          <Search v-else class="w-3.5 h-3.5" />
          搜索
        </button>
      </div>

      <p v-if="errorMsg" class="text-xs" style="color: var(--danger)">
        {{ errorMsg }}
      </p>

      <!-- 搜索结果候选列表 -->
      <div
        v-if="results.length > 0"
        class="rounded-lg border divide-y max-h-56 overflow-y-auto"
        style="border-color: var(--border-line); background: var(--bg-surface)"
      >
        <button
          v-for="u in results"
          :key="u.user_id"
          type="button"
          class="w-full px-3 py-2 text-left flex items-center justify-between gap-2.5 cursor-pointer transition-colors hover:opacity-90"
          style="border-color: var(--border-line)"
          @click="selectUser(u)"
        >
          <div class="flex items-center gap-2.5 min-w-0">
            <img
              v-if="u.avatar_url"
              :src="u.avatar_url"
              :alt="u.display_name || u.username"
              referrerpolicy="no-referrer"
              class="size-7 rounded-full object-cover shrink-0"
            />
            <span
              v-else
              class="size-7 rounded-full grid place-items-center text-[11px] font-semibold shrink-0"
              style="background: var(--bg-subtle); color: var(--text-secondary)"
            >
              {{ (u.display_name || u.username || '?').slice(0, 1) }}
            </span>
            <div class="min-w-0">
              <div class="text-xs font-medium truncate" style="color: var(--text-primary)">
                {{ u.display_name || u.username }}
                <span class="font-mono-num font-normal ml-1" style="color: var(--text-muted)">
                  @{{ u.username }}
                </span>
              </div>
              <div class="text-[11px] font-mono-num truncate" style="color: var(--text-muted)">
                {{ u.email_masked }}
              </div>
            </div>
          </div>
          <div class="flex items-center gap-1.5 shrink-0">
            <span
              v-if="existingRoles[u.user_id]"
              class="px-1.5 py-0.5 rounded text-[10px] font-medium"
              style="background: var(--bg-subtle); color: var(--text-muted)"
            >
              已有：{{ existingRoles[u.user_id] }}
            </span>
            <span class="text-[11px] font-medium inline-flex items-center gap-0.5" style="color: var(--accent)">
              <Check class="w-3 h-3" />
              选择
            </span>
          </div>
        </button>
      </div>

      <p
        v-else-if="searched && !searching && !errorMsg"
        class="text-xs px-1"
        style="color: var(--text-muted)"
      >
        未找到匹配的用户，请更换昵称、用户名或邮箱重试。
      </p>
    </template>
  </div>
</template>
