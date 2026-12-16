<script setup lang="ts">
import { ref } from 'vue'
import { apiRequest } from '../api/client'

const codesText = ref('')
const loading = ref(false)
const errorMsg = ref('')
const results = ref<any[]>([])

async function handleLookup() {
  errorMsg.value = ''
  const codes = codesText.value
    .split(/[\r\n,;,\s]+/)
    .map((s) => s.trim().toUpperCase())
    .filter(Boolean)

  if (codes.length === 0) {
    errorMsg.value = '请输入至少一个 SE- 卡密'
    return
  }

  loading.value = true
  try {
    if (codes.length === 1) {
      const single = await apiRequest(`/api/v1/lookup/cdk?code=${encodeURIComponent(codes[0])}`)
      results.value = [single]
    } else {
      const batch = await apiRequest('/api/v1/lookup/cdk/batch', {
        method: 'POST',
        body: { codes },
      })
      results.value = batch.results || []
    }
  } catch (err: any) {
    errorMsg.value = err.message
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div class="card">
    <h2 class="card-title">卡密状态查询（隐私脱敏保护）</h2>
    <p class="card-sub">
      支持单个或批量查询（单次最多 50 个，每行一个）。为防止撞库爬取客户隐私，已核销卡密仅展示脱敏邮箱。
    </p>

    <div v-if="errorMsg" class="alert alert-danger">{{ errorMsg }}</div>

    <textarea
      v-model="codesText"
      class="textarea mono"
      rows="4"
      placeholder="输入 SE-XXXX-XXXX-XXXX-XXXX（多个卡密请换行分隔）"
    ></textarea>

    <div style="margin-top: 12px">
      <button class="btn btn-primary" :disabled="loading" @click="handleLookup">
        {{ loading ? '查询中...' : '立即查询状态' }}
      </button>
    </div>

    <div v-if="results.length > 0" class="table-wrap" style="margin-top: 18px">
      <table>
        <thead>
          <tr>
            <th>卡密</th>
            <th>套餐</th>
            <th>状态</th>
            <th>充值账号（已脱敏）</th>
            <th>核销时间</th>
            <th>说明</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="item in results" :key="item.cdk_code">
            <td class="mono">{{ item.cdk_code }}</td>
            <td>{{ item.plan || '-' }}</td>
            <td>
              <span
                class="badge"
                :class="{
                  'badge-success': item.status === 'unused',
                  'badge-info': item.status === 'used' || item.status === 'processing',
                  'badge-danger': ['disabled', 'invalid_format', 'failed', 'unknown'].includes(item.status),
                  'badge-warn': item.status === 'swapped',
                }"
              >
                {{ item.status }}
              </span>
            </td>
            <td class="mono">{{ item.account_email || '-' }}</td>
            <td>{{ item.used_at ? new Date(item.used_at).toLocaleString() : '-' }}</td>
            <td>{{ item.message }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>
</template>
