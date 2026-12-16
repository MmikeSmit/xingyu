<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { apiRequest } from '../../api/client'

const data = ref<any>(null)
const loading = ref(false)
const msg = ref('')

async function loadDashboard() {
  loading.value = true
  try {
    data.value = await apiRequest('/api/v1/admin/dashboard', { isAdmin: true })
  } finally {
    loading.value = false
  }
}

async function resetBreaker() {
  msg.value = ''
  const res = await apiRequest('/api/v1/admin/breaker/reset', { method: 'POST', isAdmin: true })
  msg.value = res.message
  await loadDashboard()
}

onMounted(loadDashboard)
</script>

<template>
  <div>
    <div style="display: flex; justify-content: space-between; align-items: center; margin-bottom: 18px">
      <h2 style="margin: 0">运营总览 & 卡台防爆熔断监控</h2>
      <button class="btn btn-ghost btn-sm" :disabled="loading" @click="loadDashboard">刷新数据</button>
    </div>

    <div v-if="msg" class="alert alert-success">{{ msg }}</div>

    <template v-if="data">
      <!-- LIVE FINANCIAL & TOTAL RECHARGE RECONCILIATION PANEL -->
      <div v-if="data.financials" class="grid-4" style="margin-bottom: 18px">
        <div class="card" style="margin: 0; border-left: 3px solid var(--primary)">
          <div style="display: flex; justify-content: space-between; align-items: center">
            <span style="font-size: 12.5px; color: var(--text-muted)">卡台累计总充值 (已入账)</span>
            <span
              class="badge"
              :class="data.financials.upstream_online ? 'badge-success' : 'badge-warn'"
              style="font-size: 11px"
            >
              {{ data.financials.upstream_online ? '实时同步' : '读取中' }}
            </span>
          </div>
          <div class="mono" style="font-size: 23px; font-weight: 700; color: var(--primary); margin-top: 6px">
            ${{ Number(data.financials.upstream_cumulative_recharge_usd || 0).toFixed(2) }}
            <span style="font-size: 13px; font-weight: 500; color: var(--text-muted)">USDT</span>
          </div>
          <div style="font-size: 12px; color: var(--text-muted); margin-top: 4px">
            折合 ≈ ¥{{ Number(data.financials.upstream_cumulative_recharge_cny || 0).toFixed(2) }}
            <span v-if="data.financials.upstream_tier_name"> · 等级: {{ data.financials.upstream_tier_name }}</span>
          </div>
        </div>

        <div class="card" style="margin: 0; border-left: 3px solid var(--success)">
          <div style="font-size: 12.5px; color: var(--text-muted)">卡台当前总可用资金</div>
          <div class="mono" style="font-size: 23px; font-weight: 700; color: var(--success); margin-top: 6px">
            ${{ Number(data.financials.upstream_total_remaining_usd || 0).toFixed(2) }}
            <span style="font-size: 13px; font-weight: 500; color: var(--text-muted)">USD</span>
          </div>
          <div style="font-size: 12px; color: var(--text-muted); margin-top: 4px">
            钱包 ${{ Number(data.financials.upstream_wallet_balance_usd || 0).toFixed(2) }} +
            {{ data.financials.upstream_active_cards || 0 }}张活跃卡内 ${{
              Number(data.financials.upstream_cards_float_usd || 0).toFixed(2)
            }}
          </div>
        </div>

        <div class="card" style="margin: 0; border-left: 3px solid var(--warn)">
          <div style="font-size: 12.5px; color: var(--text-muted)">卡台累计已消耗总金额</div>
          <div class="mono" style="font-size: 23px; font-weight: 700; margin-top: 6px">
            ${{ Number(data.financials.upstream_net_consumed_usd || 0).toFixed(2) }}
            <span style="font-size: 13px; font-weight: 500; color: var(--text-muted)">USD</span>
          </div>
          <div style="font-size: 12px; color: var(--text-muted); margin-top: 4px">
            折合成本 ≈ ¥{{ Number(data.financials.upstream_net_consumed_cny || 0).toFixed(2) }} · 已充成
            {{ data.financials.redeemed_orders_count || 0 }} 单
          </div>
        </div>

        <div class="card" style="margin: 0; border-left: 3px solid #8b5cf6">
          <div style="font-size: 12.5px; color: var(--text-muted)">全渠道已核销总面值 / 官网直收</div>
          <div class="mono" style="font-size: 23px; font-weight: 700; color: #8b5cf6; margin-top: 6px">
            ¥{{ Number(data.financials.redeemed_retail_value_cny || 0).toFixed(2) }}
          </div>
          <div style="font-size: 12px; color: var(--text-muted); margin-top: 4px">
            今日核销 ¥{{ Number(data.financials.redeemed_today_retail_cny || 0).toFixed(2) }} ({{
              data.financials.redeemed_orders_today_count || 0
            }}单) · 官网收 {{ Number(data.financials.store_paid_usdt || 0).toFixed(2) }}U
          </div>
        </div>
      </div>

      <!-- SECURITY GUARD #1: DECLINE-RATE CIRCUIT BREAKER LIVE PANEL -->
      <div
        class="card"
        :style="{
          borderColor: data.circuit_breaker.tripped ? 'var(--danger)' : 'var(--success)',
        }"
      >
        <div style="display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 12px">
          <div>
            <div style="display: flex; align-items: center; gap: 10px">
              <h3 class="card-title" style="margin: 0">上游虚拟卡台拒付率保护熔断器</h3>
              <span class="badge" :class="data.circuit_breaker.tripped ? 'badge-danger' : 'badge-success'">
                {{ data.circuit_breaker.tripped ? '已触发熔断保护 (拦截自动开卡)' : '运行正常 (自动开卡中)' }}
              </span>
            </div>
            <p class="card-sub" style="margin: 6px 0 0 0">
              滑动窗口近 {{ data.circuit_breaker.window_size }} 笔交易：实测 {{ data.circuit_breaker.total_sample }} 笔，拒付
              {{ data.circuit_breaker.decline_count }} 笔，实时拒付率
              <strong>{{ (data.circuit_breaker.decline_ratio * 100).toFixed(1) }}%</strong>
              （安全熔断红线 {{ (data.circuit_breaker.max_ratio * 100).toFixed(0) }}%，低于卡台 15% 封停线）。
            </p>
            <div v-if="data.circuit_breaker.trip_reason" style="color: var(--danger); font-size: 13px; margin-top: 6px">
              触发原因：{{ data.circuit_breaker.trip_reason }}
            </div>
          </div>
          <button class="btn btn-warn btn-sm" @click="resetBreaker">手动复位熔断器</button>
        </div>
      </div>

      <div class="grid-4" style="margin-bottom: 18px">
        <div class="card" style="margin: 0">
          <div style="font-size: 12.5px; color: var(--text-muted)">总卡密 / 可用库存</div>
          <div style="font-size: 24px; font-weight: 700; margin-top: 6px">
            {{ data.metrics.unused_cdks }} <span style="font-size: 14px; color: var(--text-muted)">/ {{ data.metrics.total_cdks }}</span>
          </div>
        </div>
        <div class="card" style="margin: 0">
          <div style="font-size: 12.5px; color: var(--text-muted)">成功核销订单</div>
          <div style="font-size: 24px; font-weight: 700; color: var(--success); margin-top: 6px">
            {{ data.metrics.completed_orders }}
          </div>
        </div>
        <div class="card" style="margin: 0">
          <div style="font-size: 12.5px; color: var(--text-muted)">待人工审核 / 拒付单</div>
          <div style="font-size: 24px; font-weight: 700; color: var(--warn); margin-top: 6px">
            {{ data.metrics.review_orders }} / {{ data.metrics.declined_orders }}
          </div>
        </div>
        <div class="card" style="margin: 0">
          <div style="font-size: 12.5px; color: var(--text-muted)">已销毁临时凭证单数</div>
          <div style="font-size: 24px; font-weight: 700; color: var(--primary); margin-top: 6px">
            {{ data.metrics.purged_orders }}
          </div>
        </div>
      </div>

      <div class="card">
        <h3 class="card-title">最近核销订单动态</h3>
        <div class="table-wrap">
          <table>
            <thead>
              <tr>
                <th>ID</th>
                <th>卡密</th>
                <th>套餐</th>
                <th>账号(脱敏)</th>
                <th>卡尾号</th>
                <th>状态</th>
                <th>凭证销毁</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="o in data.recent_orders" :key="o.id">
                <td>#{{ o.id }}</td>
                <td class="mono">{{ o.cdk_code }}</td>
                <td>{{ o.plan_label }}</td>
                <td class="mono">{{ o.account_email }}</td>
                <td class="mono">{{ o.card_last_four ? '•••• ' + o.card_last_four : '-' }}</td>
                <td><span class="badge badge-info">{{ o.status }}</span></td>
                <td>
                  <span class="badge" :class="o.credential_purged ? 'badge-success' : 'badge-warn'">
                    {{ o.credential_purged ? '已覆写销毁' : '核销中暂存' }}
                  </span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </template>
  </div>
</template>
