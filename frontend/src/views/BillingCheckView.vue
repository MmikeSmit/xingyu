<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { useRoute } from 'vue-router'
import { isCardCode } from '../api/cardLookup'
import { apiRequest } from '../api/client'

const route = useRoute()
const cdkCode = ref('')
const loading = ref(false)
const errorMsg = ref('')
const billingData = ref<any>(null)

onMounted(() => {
  const q = String(route.query.cdk || route.query.code || '').trim().toUpperCase()
  if (q) {
    cdkCode.value = q
    if (isCardCode(q)) handleCheck()
  }
})

async function handleCheck() {
  if (loading.value) return
  errorMsg.value = ''
  billingData.value = null
  const code = cdkCode.value.trim().toUpperCase()
  if (!isCardCode(code)) {
    errorMsg.value = '请输入完整的 SE- 卡密'
    return
  }
  loading.value = true
  try {
    billingData.value = await apiRequest('/api/v1/public/billing/check', {
      method: 'POST',
      body: { cdk_code: code },
    })
  } catch (err: any) {
    errorMsg.value = err.message
  } finally {
    loading.value = false
  }
}

</script>

<template>
  <div class="card">
    <h2 class="card-title">账单查询</h2>
    <p class="card-sub">
      输入卡密，查看套餐、金额和到期时间。
    </p>

    <form class="lookup-form" @submit.prevent="handleCheck">
      <div class="code-row bill-row">
        <input v-model="cdkCode" class="input mono" aria-label="账单卡密"
          placeholder="SE-XXXX-XXXX-XXXX-XXXX" autocomplete="off" :spellcheck="false"
          :readonly="loading" @input="errorMsg = ''; billingData = null" />
        <button class="btn btn-primary" :disabled="loading">{{ loading ? '查询中…' : '查询账单' }}</button>
      </div>
      <div v-if="errorMsg" role="alert" class="code-error">{{ errorMsg }}</div>
    </form>

    <div v-if="billingData" class="portal-result" aria-live="polite">
      <div style="display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 10px; margin-bottom: 10px">
        <h3 style="margin: 0">账单与卡密状态</h3>
        <span
          class="badge"
          :class="{
            'badge-success': billingData.summary.redemption_status === 'completed' || billingData.summary.cdk_status === 'used',
            'badge-info': billingData.summary.cdk_status === 'unused',
            'badge-warn': ['queued', 'processing', 'finalizing'].includes(billingData.summary.redemption_status) || billingData.summary.redemption_status?.includes('review'),
            'badge-danger': billingData.summary.cdk_status === 'failed' || billingData.summary.cdk_status === 'disabled',
          }"
        >
          {{
            billingData.summary.redemption_status === 'completed' || billingData.summary.cdk_status === 'used'
              ? '✓ 已充值开通'
              : billingData.summary.cdk_status === 'unused'
                ? '未使用 · 可立即兑换'
                : billingData.summary.cdk_status === 'processing'
                  ? '正在充值处理中'
                  : billingData.summary.cdk_status === 'disabled'
                    ? '卡密已停用'
                    : '未开通 · 请联系客服复核'
          }}
        </span>
      </div>

      <div
        v-if="billingData.summary.status_message"
        class="alert"
        style="margin-bottom: 14px"
        :class="{
          'alert-success': billingData.summary.redemption_status === 'completed',
          'alert-info': billingData.summary.cdk_status === 'unused',
          'alert-warn': billingData.summary.cdk_status !== 'unused' && billingData.summary.redemption_status !== 'completed',
        }"
      >
        <div>{{ billingData.summary.status_message }}</div>
        <div v-if="billingData.summary.cdk_status === 'unused'" style="margin-top: 10px">
          <router-link :to="`/?cdk=${encodeURIComponent(cdkCode.trim().toUpperCase())}`" class="btn btn-primary btn-sm">
            去卡密兑换页立即使用 →
          </router-link>
        </div>
      </div>

      <dl class="bill-summary">
        <div><dt>套餐</dt><dd>{{ billingData.summary.plan_label || '暂无信息' }}</dd></div>
        <div><dt>关联账号</dt><dd>{{ billingData.summary.email || '尚未绑定' }}</dd></div>
        <div>
          <dt>到期时间</dt>
          <dd>
            {{
              billingData.summary.redemption_status === 'completed' && billingData.summary.active_until
                ? new Date(billingData.summary.active_until).toLocaleDateString()
                : billingData.summary.cdk_status === 'unused'
                  ? '尚未兑换（未扣款）'
                  : '未开通'
            }}
          </dd>
        </div>
        <div>
          <dt>自动续费</dt>
          <dd>
            {{
              billingData.summary.redemption_status === 'completed'
                ? billingData.summary.will_renew
                  ? '已开启'
                  : '已自动关闭'
                : '未开通'
            }}
          </dd>
        </div>
      </dl>

      <div v-if="billingData.invoices?.length" class="table-wrap" style="margin-top: 16px">
        <table class="result-table">
          <thead>
            <tr>
              <th>回执编号</th>
              <th>项目</th>
              <th>状态</th>
              <th>凭证状态</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="inv in billingData.invoices" :key="inv.id">
              <td data-label="回执编号" class="mono">{{ inv.number }}</td>
              <td data-label="项目">{{ inv.description }}</td>
              <td data-label="状态"><span class="badge" :class="inv.paid ? 'badge-success' : 'badge-warn'">{{ inv.paid ? '已开通' : inv.status }}</span></td>
              <td data-label="凭证状态">
                <span class="badge" :class="billingData.summary.credential_purged ? 'badge-success' : 'badge-warn'">
                  {{ billingData.summary.credential_purged ? '已彻底销毁' : '处理中' }}
                </span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <p v-else-if="billingData.summary.redemption_status === 'completed'" class="card-sub">已确认官方开通。</p>
    </div>
  </div>
</template>
