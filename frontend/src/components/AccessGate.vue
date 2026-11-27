<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { Lock } from '@element-plus/icons-vue'

const storageKey = 'comfyui-access-date'
const dayMs = 24 * 60 * 60 * 1000
const beijingOffsetMs = 8 * 60 * 60 * 1000

// 统一使用北京时间；密钥与浏览器所在时区无关。
function todayKey() {
  return new Date(Date.now() + beijingOffsetMs).toISOString().slice(0, 10).replaceAll('-', '')
}

function readSession() {
  try {
    return sessionStorage.getItem(storageKey) ?? ''
  } catch {
    return ''
  }
}

const unlockedDate = ref(readSession())
const unlocked = ref(unlockedDate.value === todayKey())
const secret = ref('')
const error = ref('')
let expiryTimer: ReturnType<typeof setTimeout> | undefined

function checkExpiry() {
  if (unlockedDate.value && unlockedDate.value !== todayKey()) {
    unlocked.value = false
    unlockedDate.value = ''
    secret.value = ''
    try {
      sessionStorage.removeItem(storageKey)
    } catch {
      // 禁用浏览器存储时仍可在当前页面内解锁。
    }
  }
  clearTimeout(expiryTimer)
  const beijingNow = Date.now() + beijingOffsetMs
  expiryTimer = setTimeout(checkExpiry, dayMs - (beijingNow % dayMs))
}

function unlock() {
  const date = todayKey()
  if (secret.value !== date) {
    error.value = '密钥不正确，请重新输入'
    return
  }
  unlockedDate.value = date
  unlocked.value = true
  secret.value = ''
  error.value = ''
  try {
    sessionStorage.setItem(storageKey, date)
  } catch {
    // 存储不可用时只保留内存状态，刷新后需要重新输入。
  }
  checkExpiry()
}

onMounted(() => {
  checkExpiry()
  window.addEventListener('focus', checkExpiry)
  document.addEventListener('visibilitychange', checkExpiry)
})

onBeforeUnmount(() => {
  clearTimeout(expiryTimer)
  window.removeEventListener('focus', checkExpiry)
  document.removeEventListener('visibilitychange', checkExpiry)
})
</script>

<template>
  <slot v-if="unlocked" />
  <main v-else class="access-gate">
    <section class="access-card" aria-labelledby="access-title">
      <div class="access-icon"><Lock aria-hidden="true" /></div>
      <p class="access-brand">素材管理平台</p>
      <h1 id="access-title">访问验证</h1>
      <p id="access-description" class="access-description">请输入访问密钥以继续使用</p>
      <form class="access-form" @submit.prevent="unlock">
        <label for="access-secret">访问密钥</label>
        <input
          id="access-secret"
          v-model="secret"
          type="password"
          inputmode="numeric"
          autocomplete="off"
          placeholder="请输入密钥"
          required
          autofocus
          :aria-invalid="!!error"
          :aria-describedby="error ? 'access-description access-error' : 'access-description'"
          @input="error = ''"
        />
        <p v-if="error" id="access-error" class="access-error" role="alert">{{ error }}</p>
        <button type="submit">进入平台</button>
      </form>
      <p class="access-hint">验证仅在当前会话有效</p>
    </section>
  </main>
</template>

<style scoped>
.access-gate {
  min-height: 100vh;
  min-height: 100dvh;
  display: grid;
  place-items: center;
  padding: 24px;
  background: radial-gradient(ellipse at top, var(--c-primary-light), var(--c-bg) 65%);
}

.access-card {
  width: 100%;
  max-width: 400px;
  padding: 36px 28px;
  border: 1px solid var(--c-border);
  border-radius: var(--radius-lg);
  background: var(--c-surface);
  box-shadow: var(--shadow-lg);
}

.access-icon {
  display: grid;
  place-items: center;
  width: 48px;
  height: 48px;
  margin-bottom: 24px;
  border-radius: 12px;
  background: var(--c-primary-light);
  color: var(--c-primary);
}

.access-icon svg { width: 24px; height: 24px; }
.access-brand { color: var(--c-text-secondary); font-size: 13px; }
h1 { margin-top: 4px; font-size: 26px; }
.access-description { margin-top: 8px; color: var(--c-text-secondary); font-size: 14px; }
.access-form { display: grid; gap: 10px; margin-top: 28px; }
.access-form label { font-size: 14px; font-weight: 600; }

.access-form input {
  width: 100%;
  min-height: 46px;
  padding: 10px 12px;
  border: 1px solid var(--c-border);
  border-radius: var(--radius-sm);
  background: var(--c-surface);
  color: var(--c-text);
  font: inherit;
}

.access-form input:focus-visible {
  outline: 2px solid var(--c-primary);
  outline-offset: 2px;
}

.access-form input[aria-invalid="true"] { border-color: var(--c-danger); }
.access-error { color: var(--c-danger); font-size: 13px; }

.access-form button {
  min-height: 46px;
  margin-top: 6px;
  border: 0;
  border-radius: var(--radius-sm);
  background: var(--c-primary);
  color: white;
  font: inherit;
  font-weight: 600;
  cursor: pointer;
}

.access-form button:hover { background: var(--c-primary-hover); }
.access-form button:focus-visible { outline: 2px solid var(--c-primary); outline-offset: 3px; }
.access-hint { margin-top: 24px; color: var(--c-text-muted); text-align: center; font-size: 12px; }
</style>
