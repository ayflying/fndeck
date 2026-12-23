<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue';
import { Camera, KeyRound, Save, Trash2, User } from 'lucide-vue-next';
import { updateProfileApi, uploadAvatarApi } from '@/api/auth';
import { useSession } from '@/composables/useSession';
import { useToast } from '@/composables/useToast';
import FormField from '@/components/ui/FormField.vue';

const { user, isSuperAdmin, currentWorkspace, updateUser, refreshWorkspaces, setCurrentWorkspace } = useSession();
const toast = useToast();

const savingProfile = ref(false);
const uploadingAvatar = ref(false);
const savingPassword = ref(false);
const avatarLoadFailed = ref(false);
const fileInputRef = ref<HTMLInputElement | null>(null);

const profileForm = reactive({
  username: '',
  display_name: '',
  email: '',
  avatar_url: '',
});

const pwdForm = reactive({
  current_password: '',
  new_password: '',
  confirm_password: '',
});

function syncFromUser() {
  if (!user.value) return;
  profileForm.username = user.value.username || '';
  profileForm.display_name = user.value.display_name || '';
  profileForm.email = user.value.email || '';
  profileForm.avatar_url = user.value.avatar_url || '';
  avatarLoadFailed.value = false;
}

watch(user, syncFromUser, { immediate: true });
watch(
  () => profileForm.avatar_url,
  () => {
    avatarLoadFailed.value = false;
  },
);

const avatarInitial = computed(() =>
  (profileForm.display_name || profileForm.username || 'U').slice(0, 1).toUpperCase(),
);

// 将用户选择的本地图片在浏览器端居中裁切并压缩为 256x256（优先 WebP，回退 PNG），控制体积在几十 KB 内
async function compressAvatarFile(file: File): Promise<string> {
  const dataURL = await new Promise<string>((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result || ''));
    reader.onerror = () => reject(new Error('读取本地图片失败'));
    reader.readAsDataURL(file);
  });

  // GIF 动图直接保留原图（<=1MB），其余静态图自动居中裁剪为 256x256
  if (file.type === 'image/gif' && file.size <= 1024 * 1024) {
    return dataURL;
  }

  const img = await new Promise<HTMLImageElement>((resolve, reject) => {
    const el = new Image();
    el.onload = () => resolve(el);
    el.onerror = () => reject(new Error('无法解析所选图片文件'));
    el.src = dataURL;
  });

  const size = 256;
  const side = Math.min(img.width, img.height);
  const sx = Math.max(0, Math.floor((img.width - side) / 2));
  const sy = Math.max(0, Math.floor((img.height - side) / 2));

  const canvas = document.createElement('canvas');
  canvas.width = size;
  canvas.height = size;
  const ctx = canvas.getContext('2d');
  if (!ctx) return dataURL;
  ctx.drawImage(img, sx, sy, side, side, 0, 0, size, size);

  const webp = canvas.toDataURL('image/webp', 0.88);
  if (webp.startsWith('data:image/webp')) {
    return webp;
  }
  return canvas.toDataURL('image/png');
}

function triggerFilePick() {
  fileInputRef.value?.click();
}

async function handleAvatarFileChange(ev: Event) {
  const input = ev.target as HTMLInputElement;
  const file = input.files?.[0];
  input.value = '';
  if (!file) return;
  if (!file.type.startsWith('image/')) {
    toast.error('请选择 PNG、JPEG、WebP 或 GIF 格式的图片文件');
    return;
  }
  uploadingAvatar.value = true;
  try {
    const compressed = await compressAvatarFile(file);
    const res = await uploadAvatarApi(compressed);
    updateUser(res.user);
    profileForm.avatar_url = res.avatar_url;
    avatarLoadFailed.value = false;
    toast.success('头像已上传并生效');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '上传头像失败');
  } finally {
    uploadingAvatar.value = false;
  }
}

async function handleClearAvatar() {
  savingProfile.value = true;
  try {
    const res = await updateProfileApi({ avatar_url: '' });
    updateUser(res.user);
    profileForm.avatar_url = '';
    toast.success('已恢复默认文字头像');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '清空头像失败');
  } finally {
    savingProfile.value = false;
  }
}

async function handleSaveProfile() {
  const username = profileForm.username.trim();
  const email = profileForm.email.trim();
  if (!/^[a-zA-Z0-9_-]{3,32}$/.test(username)) {
    toast.error('用户名需为 3~32 位字母、数字、下划线或连字符');
    return;
  }
  if (!email || !email.includes('@')) {
    toast.error('请输入合法的邮箱地址');
    return;
  }
  savingProfile.value = true;
  try {
    const res = await updateProfileApi({
      username,
      display_name: profileForm.display_name.trim(),
      email,
      avatar_url: profileForm.avatar_url.trim(),
    });
    updateUser(res.user, res.access_token);
    if (res.default_workspace) {
      const wasInPrevious = !currentWorkspace.value || currentWorkspace.value === res.previous_workspace;
      await refreshWorkspaces();
      if (wasInPrevious) {
        setCurrentWorkspace(res.default_workspace);
      }
      toast.success(`个人资料已保存，默认空间与应用访问域名已自动切换为 ${res.default_workspace}`);
    } else {
      toast.success('个人资料已保存并实时生效');
    }
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '保存个人资料失败');
  } finally {
    savingProfile.value = false;
  }
}

async function handleChangePassword() {
  if (!pwdForm.current_password) {
    toast.error('请输入当前密码');
    return;
  }
  if (pwdForm.new_password.length < 8 || pwdForm.new_password.length > 72) {
    toast.error('新密码长度需在 8~72 位之间');
    return;
  }
  if (pwdForm.new_password !== pwdForm.confirm_password) {
    toast.error('两次输入的新密码不一致');
    return;
  }
  savingPassword.value = true;
  try {
    const res = await updateProfileApi({
      current_password: pwdForm.current_password,
      new_password: pwdForm.new_password,
    });
    updateUser(res.user, res.access_token);
    pwdForm.current_password = '';
    pwdForm.new_password = '';
    pwdForm.confirm_password = '';
    toast.success('登录密码已修改');
  } catch (err) {
    toast.error(err instanceof Error ? err.message : '修改密码失败');
  } finally {
    savingPassword.value = false;
  }
}
</script>

<template>
  <div class="grid grid-cols-1 xl:grid-cols-3 gap-4">
    <!-- 左侧：头像与基本资料 -->
    <div class="deck-panel p-5 xl:col-span-2 flex flex-col gap-5">
      <div class="flex items-center justify-between border-b pb-3" style="border-color: var(--border-line)">
        <div>
          <h2 class="text-sm font-semibold flex items-center gap-2">
            <User class="w-4 h-4 text-blue-500" />
            个人资料
          </h2>
          <p class="text-xs mt-0.5" style="color: var(--text-muted)">
            修改登录用户名、显示昵称、邮箱与头像；修改用户名后，个人默认空间标识及名下应用默认访问地址将自动同步更换
          </p>
        </div>
        <span
          class="text-xs px-2.5 py-1 rounded border shrink-0"
          style="border-color: var(--border-line); background: var(--bg-subtle); color: var(--text-secondary)"
        >
          {{ isSuperAdmin ? '超级管理员' : '普通用户' }}
        </span>
      </div>

      <!-- 头像预览与上传 -->
      <div class="flex flex-wrap items-center gap-4">
        <div class="relative shrink-0">
          <img
            v-if="profileForm.avatar_url && !avatarLoadFailed"
            :src="profileForm.avatar_url"
            :alt="profileForm.display_name || profileForm.username || '用户头像'"
            referrerpolicy="no-referrer"
            class="size-16 rounded-full object-cover border"
            style="border-color: var(--border-line); background: var(--bg-subtle)"
            @error="avatarLoadFailed = true"
          />
          <span
            v-else
            class="size-16 rounded-full grid place-items-center text-xl font-bold border"
            style="border-color: var(--border-line); background: var(--accent-soft); color: var(--accent)"
          >
            {{ avatarInitial }}
          </span>
        </div>

        <div class="flex-1 min-w-[220px] space-y-2">
          <div class="flex flex-wrap items-center gap-2">
            <input
              ref="fileInputRef"
              type="file"
              accept="image/png,image/jpeg,image/webp,image/gif"
              class="hidden"
              @change="handleAvatarFileChange"
            />
            <button
              type="button"
              class="deck-btn deck-btn-sm"
              :disabled="uploadingAvatar"
              @click="triggerFilePick"
            >
              <Camera class="w-3.5 h-3.5" />
              {{ uploadingAvatar ? '上传中...' : '上传本地图片' }}
            </button>
            <button
              v-if="profileForm.avatar_url"
              type="button"
              class="deck-btn deck-btn-sm"
              :disabled="savingProfile"
              @click="handleClearAvatar"
            >
              <Trash2 class="w-3.5 h-3.5" />
              清除头像
            </button>
          </div>
          <p class="text-[11px]" style="color: var(--text-muted)">
            支持 PNG / JPEG / WebP / GIF（自动裁切压缩为 256×256），也可在下方直接填入外部图片链接
          </p>
        </div>
      </div>

      <!-- 基本信息表单 -->
      <div class="grid grid-cols-1 sm:grid-cols-2 gap-4">
        <FormField label="登录用户名" required hint="3~32 位字母、数字、下划线或连字符，用于登录账号">
          <input v-model="profileForm.username" class="deck-input font-mono-num" placeholder="如 ayflying" />
        </FormField>

        <FormField label="显示昵称" hint="留空时默认与用户名保持一致">
          <input v-model="profileForm.display_name" class="deck-input" placeholder="如 安酱" />
        </FormField>

        <FormField label="邮箱地址" required hint="可用于账号登录与告警/单点登录邮箱匹配">
          <input v-model="profileForm.email" type="email" class="deck-input font-mono-num" placeholder="name@example.com" />
        </FormField>

        <FormField label="头像链接（可选）" hint="支持 https:// 外链或上方上传生成的站内地址">
          <input v-model="profileForm.avatar_url" class="deck-input font-mono-num" placeholder="https://..." />
        </FormField>
      </div>

      <div class="flex justify-end pt-3 border-t" style="border-color: var(--border-line)">
        <button
          type="button"
          class="deck-btn deck-btn-primary"
          :disabled="savingProfile"
          @click="handleSaveProfile"
        >
          <Save class="w-3.5 h-3.5" />
          {{ savingProfile ? '保存中...' : '保存个人资料' }}
        </button>
      </div>
    </div>

    <!-- 右侧：修改登录密码 -->
    <div class="deck-panel p-5 flex flex-col gap-4">
      <div class="border-b pb-3" style="border-color: var(--border-line)">
        <h2 class="text-sm font-semibold flex items-center gap-2">
          <KeyRound class="w-4 h-4 text-amber-500" />
          修改登录密码
        </h2>
        <p class="text-xs mt-0.5" style="color: var(--text-muted)">
          定期更换强密码保障账号与云函数资产安全
        </p>
      </div>

      <div class="flex flex-col gap-3.5">
        <FormField label="当前密码" required>
          <input
            v-model="pwdForm.current_password"
            type="password"
            autocomplete="current-password"
            class="deck-input"
            placeholder="请输入当前密码"
          />
        </FormField>

        <FormField label="新密码" required hint="至少 8 位字符">
          <input
            v-model="pwdForm.new_password"
            type="password"
            autocomplete="new-password"
            class="deck-input"
            placeholder="请输入新密码（8~72 位）"
          />
        </FormField>

        <FormField label="确认新密码" required>
          <input
            v-model="pwdForm.confirm_password"
            type="password"
            autocomplete="new-password"
            class="deck-input"
            placeholder="请再次输入新密码"
          />
        </FormField>
      </div>

      <div class="mt-auto flex justify-end pt-3 border-t" style="border-color: var(--border-line)">
        <button
          type="button"
          class="deck-btn"
          :disabled="savingPassword"
          @click="handleChangePassword"
        >
          {{ savingPassword ? '更新中...' : '更新密码' }}
        </button>
      </div>
    </div>
  </div>
</template>
