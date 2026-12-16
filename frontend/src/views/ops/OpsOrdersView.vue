<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { apiRequest } from '../../api/client'

const orders = ref<any[]>([])
const selectedEvents = ref<any[]>([])
const selectedOrderId = ref<number | null>(null)
const msg = ref('')

async function loadOrders() {
  const res = await apiRequest('/api/v1/admin/orders', { isAdmin: true })
  orders.value = res.items || []
}

async function showEvents(orderId: number) {
  selectedOrderId.value = orderId
  const res = await apiRequest(`/api/v1/admin/orders/${orderId}/events`, { isAdmin: true })
  selectedEvents.value = res.events || []
}

async function handleReview(orderId: number, action: 'retry' | 'cancel_refund') {
  msg.value = ''
  const res = await apiRequest(`/api/v1/admin/orders/${orderId}/review`, {
    method: 'POST',
    isAdmin: true,
    body: { action },
  })
  msg.value = res.message
  await loadOrders()
}

onMounted(loadOrders)
</script>

<template>
  <div>
    <div style="display: flex; justify-content: space-between; align-items: center; margin-bottom: 18px">
      <h2 style="margin: 0">核销订单对账与人工审核队列</h2>
      <button class="btn btn-ghost btn-sm" @click="loadOrders">刷新列表</button>
    </div>

    <div v-if="msg" class="alert alert-info">{{ msg }}</div>

    <div class="card">
      <div class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>ID</th>
              <th>卡密</th>
              <th>套餐 / 地区</th>
              <th>账号(脱敏)</th>
              <th>BIN / 尾号 / 限次</th>
              <th>自动续费</th>
              <th>扣款金额</th>
              <th>状态</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="o in orders" :key="o.id">
              <td>#{{ o.id }}</td>
              <td class="mono">{{ o.cdk_code }}</td>
              <td>{{ o.plan_type }} ({{ o.region }})</td>
              <td class="mono">{{ o.account_email }}</td>
              <td class="mono">
                <span v-if="o.card_bin">{{ o.card_bin }} ••{{ o.card_last_four }} ({{ o.card_reuse_seq || 1 }}/{{ o.card_max_uses || 5 }})</span>
                <span v-else>-</span>
              </td>
              <td>
                <span v-if="o.renewal_status === 'success'" class="badge badge-success">已秒关续费</span>
                <span v-else-if="o.renewal_status === 'kept_for_attach'" class="badge badge-info">续费专卡</span>
                <span v-else style="color: var(--text-muted); font-size: 12px">{{ o.renewal_status || '-' }}</span>
              </td>
              <td class="mono">{{ o.amount_usd ? `$${o.amount_usd}` : '-' }}</td>
              <td>
                <span
                  class="badge"
                  :class="{
                    'badge-success': o.status === 'completed',
                    'badge-warn': o.status.includes('review'),
                    'badge-danger': ['declined', 'failed', 'cancelled'].includes(o.status),
                    'badge-info': ['queued', 'processing'].includes(o.status),
                  }"
                >
                  {{ o.status }}
                </span>
              </td>
              <td style="display: flex; gap: 6px">
                <button class="btn btn-ghost btn-sm" @click="showEvents(o.id)">流水线日志</button>
                <template v-if="o.status.includes('review')">
                  <button class="btn btn-success btn-sm" @click="handleReview(o.id, 'retry')">放行重试</button>
                  <button class="btn btn-danger btn-sm" @click="handleReview(o.id, 'cancel_refund')">取消退卡</button>
                </template>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <div v-if="selectedOrderId" class="card">
      <h3 class="card-title">订单 #{{ selectedOrderId }} 的 10 步执行事件轨迹</h3>
      <div style="display: flex; flex-direction: column; gap: 6px">
        <div v-for="e in selectedEvents" :key="e.id" class="step-box" style="display: flex; justify-content: space-between">
          <span>
            <strong>[{{ e.step }}]</strong> {{ e.public_message }}
          </span>
          <span class="mono">{{ new Date(e.created_at).toLocaleTimeString() }}</span>
        </div>
      </div>
    </div>
  </div>
</template>
