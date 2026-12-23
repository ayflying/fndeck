<script setup lang="ts">
import { computed } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { KeyRound, User } from 'lucide-vue-next';
import { useSession } from '@/composables/useSession';
import PageHeader from '@/components/ui/PageHeader.vue';
import UserProfilePanel from '@/components/profile/UserProfilePanel.vue';
import AccessView from '@/views/AccessView.vue';

const route = useRoute();
const router = useRouter();
const { user } = useSession();

const activeTab = computed<'profile' | 'access'>(() =>
  route.query.tab === 'access' ? 'access' : 'profile',
);

function selectTab(tab: 'profile' | 'access') {
  if (tab === activeTab.value) return;
  void router.replace({
    name: 'profile',
    query: tab === 'profile' ? {} : { tab },
  });
}
</script>

<template>
  <div class="w-full flex flex-col gap-4">
    <PageHeader
      title="用户设置"
      :subtitle="`当前账号 ${user?.display_name || user?.username || ''} · 管理个人资料、头像密码与工作空间、访问令牌`"
    />

    <!-- 用户设置顶部导航栏（个人资料 / 空间与令牌） -->
    <nav aria-label="用户设置导航" class="deck-panel p-2 flex flex-wrap gap-1">
      <button
        type="button"
        class="flex items-center gap-2 px-3 py-2.5 rounded-md text-xs font-medium cursor-pointer"
        :aria-pressed="activeTab === 'profile'"
        :style="
          activeTab === 'profile'
            ? { background: 'var(--accent-soft)', color: 'var(--accent)' }
            : { color: 'var(--text-secondary)' }
        "
        @click="selectTab('profile')"
      >
        <User class="w-4 h-4" />
        <span>个人资料</span>
      </button>

      <button
        type="button"
        class="flex items-center gap-2 px-3 py-2.5 rounded-md text-xs font-medium cursor-pointer"
        :aria-pressed="activeTab === 'access'"
        :style="
          activeTab === 'access'
            ? { background: 'var(--accent-soft)', color: 'var(--accent)' }
            : { color: 'var(--text-secondary)' }
        "
        @click="selectTab('access')"
      >
        <KeyRound class="w-4 h-4" />
        <span>空间与令牌</span>
      </button>
    </nav>

    <UserProfilePanel v-if="activeTab === 'profile'" />
    <AccessView v-else embedded />
  </div>
</template>
