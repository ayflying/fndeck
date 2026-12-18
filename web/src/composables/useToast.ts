import { ref } from 'vue';

export interface ToastItem {
  id: number;
  kind: 'success' | 'error' | 'info';
  message: string;
}

const toasts = ref<ToastItem[]>([]);
let seq = 1;

export function useToast() {
  function push(kind: ToastItem['kind'], message: string, durationMs = 3200) {
    const id = seq++;
    toasts.value.push({ id, kind, message });
    window.setTimeout(() => {
      toasts.value = toasts.value.filter((t) => t.id !== id);
    }, durationMs);
  }

  return {
    toasts,
    success: (msg: string) => push('success', msg),
    error: (msg: string) => push('error', msg, 4500),
    info: (msg: string) => push('info', msg),
    remove: (id: number) => {
      toasts.value = toasts.value.filter((t) => t.id !== id);
    },
  };
}
