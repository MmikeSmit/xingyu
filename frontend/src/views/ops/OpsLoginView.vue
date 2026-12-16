<script setup lang="ts">
import { ref } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { apiRequest, setAdminAuth, getAdminBasePath } from '../../api/client'

const router = useRouter()
const route = useRoute()
const adminBase = getAdminBasePath() || '/ops'

const username = ref('')
const password = ref('')
const loading = ref(false)
const errorMsg = ref('')

function sanitizeOpsRedirect(raw: unknown): string {
  const s = String(raw || '').trim()
  if (s.startsWith(adminBase) && !s.startsWith('//') && !s.startsWith(`${adminBase}/login`)) {
    return s
  }
  return adminBase
}

async function handleLogin() {
  errorMsg.value = ''
  loading.value = true
  try {
    const res = await apiRequest('/api/v1/admin/login', {
      method: 'POST',
      body: { username: username.value.trim(), password: password.value },
    })
    setAdminAuth(res.token, res.csrf_token)
    router.push(sanitizeOpsRedirect(route.query.redirect))
  } catch (err: any) {
    errorMsg.value = err.message
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div style="min-height: 100vh; display: flex; align-items: center; justify-content: center; padding: 20px">
    <div class="card" style="max-width: 420px; width: 100%">
      <div style="display: flex; align-items: center; gap: 8px; margin-bottom: 12px">
        <span class="brand-badge">OPS</span>
        <h2 class="card-title" style="margin: 0">一体化核销管理中心</h2>
      </div>
      <p class="card-sub">
        统一 JWT + CSRF 双重鉴权内核（登录接口受每分钟 6 次防爆破速率限制保护）。
      </p>

      <div v-if="errorMsg" class="alert alert-danger">{{ errorMsg }}</div>

      <div style="margin-bottom: 12px">
        <label style="font-size: 13px; color: var(--text-muted)">管理员用户名</label>
        <input v-model="username" class="input" style="margin-top: 4px" placeholder="请输入管理员用户名" autocomplete="username" />
      </div>
      <div style="margin-bottom: 18px">
        <label style="font-size: 13px; color: var(--text-muted)">管理员密码</label>
        <input
          v-model="password"
          type="password"
          class="input"
          style="margin-top: 4px"
          placeholder="请输入管理员密码"
          @keyup.enter="handleLogin"
        />
      </div>

      <div style="display: flex; justify-content: space-between; align-items: center">
        <router-link to="/" style="font-size: 13px">← 返回用户兑换端</router-link>
        <button class="btn btn-primary" :disabled="loading" @click="handleLogin">
          {{ loading ? '验证中...' : '登录管理后台' }}
        </button>
      </div>
    </div>
  </div>
</template>
