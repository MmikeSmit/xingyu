<script setup lang="ts">
import { ref } from 'vue'
import { apiRequest } from '../api/client'

const appKey = ref('')
const password = ref('')
const oldCode = ref('')
const loading = ref(false)
const errorMsg = ref('')
const swapResult = ref<any>(null)

async function handleSwap() {
  errorMsg.value = ''
  swapResult.value = null
  if (!password.value || !oldCode.value.trim()) {
    errorMsg.value = '请填写代理换卡密码与需要置换的原卡密'
    return
  }
  loading.value = true
  try {
    swapResult.value = await apiRequest('/api/v1/public/cdk/exchange', {
      method: 'POST',
      body: {
        app_key: appKey.value.trim(),
        password: password.value,
        code: oldCode.value.trim().toUpperCase(),
      },
    })
    oldCode.value = ''
  } catch (err: any) {
    errorMsg.value = err.message
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div class="card">
    <h2 class="card-title">分销代理商自助售后换卡</h2>
    <p class="card-sub">
      仅限授权分销渠道将【未使用】或【充值失败】状态的卡密作废并即时签发同规格新卡密，全程记录 IP 与审计日志。
    </p>

    <div v-if="errorMsg" class="alert alert-danger">{{ errorMsg }}</div>
    <div v-if="swapResult" class="alert alert-success">
      <div><strong>{{ swapResult.message }}</strong></div>
      <div style="margin-top: 6px">套餐：{{ swapResult.plan }}（{{ swapResult.region }}）</div>
      <div style="margin-top: 4px">
        新签发卡密：<code class="mono" style="font-size: 15px; font-weight: 700">{{ swapResult.new_code }}</code>
      </div>
    </div>

    <div class="grid-2" style="margin-bottom: 14px">
      <div>
        <label style="font-size: 13px; color: var(--text-muted)">代理通道 AppKey</label>
        <input v-model="appKey" class="input mono" style="margin-top: 4px" placeholder="请输入授权代理 AppKey" />
      </div>
      <div>
        <label style="font-size: 13px; color: var(--text-muted)">售后换卡密码</label>
        <input v-model="password" type="password" class="input" style="margin-top: 4px" placeholder="输入代理换卡密码" />
      </div>
    </div>

    <div style="margin-bottom: 16px">
      <label style="font-size: 13px; color: var(--text-muted)">待作废置换的原卡密</label>
      <input v-model="oldCode" class="input mono" style="margin-top: 4px" placeholder="SE-XXXX-XXXX-XXXX-XXXX" />
    </div>

    <button class="btn btn-primary" :disabled="loading" @click="handleSwap">
      {{ loading ? '正在原子置换...' : '作废原卡并生成新卡密' }}
    </button>
  </div>
</template>
