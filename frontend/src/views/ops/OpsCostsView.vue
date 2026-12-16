<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { apiRequest } from '../../api/client'

const rows = ref<any[]>([])
const msg = ref('')

async function loadCosts() {
  const res = await apiRequest('/api/v1/admin/costs', { isAdmin: true })
  rows.value = res.items || []
}

async function saveRow(row: any) {
  msg.value = ''
  const res = await apiRequest(`/api/v1/admin/costs/${row.id}`, {
    method: 'PUT',
    isAdmin: true,
    body: row,
  })
  msg.value = `${row.sku_code}: ${res.message}`
  await loadCosts()
}

onMounted(loadCosts)
</script>

<template>
  <div>
    <h2 style="margin-top: 0">实时汇率成本与利润核算（原生内置 · 无 iframe 拼盘漏洞）</h2>
    <p style="color: var(--text-muted); font-size: 13.5px; margin-top: -8px; margin-bottom: 18px">
      与核心后台共享同一套 JWT + CSRF 鉴权内核，修改本币结算价、汇率或虚拟卡费率后自动重算单笔硬成本与净毛利。
    </p>

    <div v-if="msg" class="alert alert-success">{{ msg }}</div>

    <div v-for="r in rows" :key="r.id" class="card">
      <div style="display: flex; justify-content: space-between; align-items: center; margin-bottom: 12px; flex-wrap: wrap; gap: 8px">
        <div>
          <strong>{{ r.title }}</strong>
          <span class="badge badge-info mono" style="margin-left: 8px">{{ r.sku_code }}</span>
        </div>
        <div style="display: flex; gap: 10px; align-items: center; flex-wrap: wrap">
          <span class="badge badge-info">
            限 {{ r.card_max_uses || 5 }} 次摊薄开卡: ${{ r.amortized_open_fee_usd ?? r.card_open_fee_usd }} + 直充费 ${{ r.direct_service_fee_usd ?? 0.15 }}
          </span>
          <span class="badge badge-info">卡台综合实扣: ${{ r.card_total_cost_usd }} (¥{{ r.hard_cost_cny }})</span>
          <span class="badge" :class="r.retail_profit_cny > 0 ? 'badge-success' : 'badge-danger'">
            零售净利: ¥{{ r.retail_profit_cny }} ({{ r.margin_percent }}%)
          </span>
          <span class="badge badge-warn">代理批卡净利: ¥{{ r.agent_profit_cny }}</span>
        </div>
      </div>

      <div class="grid-4" style="align-items: end">
        <div>
          <label style="font-size: 12px; color: var(--text-muted)">实际结算本币 ({{ r.local_currency }})</label>
          <input v-model.number="r.net_billing_local" type="number" step="any" class="input mono" style="margin-top: 4px" />
        </div>
        <div>
          <label style="font-size: 12px; color: var(--text-muted)">本币 → USD 汇率</label>
          <input v-model.number="r.local_to_usd_rate" type="number" step="any" class="input mono" style="margin-top: 4px" />
        </div>
        <div>
          <label style="font-size: 12px; color: var(--text-muted)">USD → CNY 汇率</label>
          <input v-model.number="r.usd_to_cny_rate" type="number" step="any" class="input mono" style="margin-top: 4px" />
        </div>
        <div>
          <label style="font-size: 12px; color: var(--text-muted)">卡台充值+换汇费率 (如 0.015)</label>
          <input v-model.number="r.card_fx_fee_rate" type="number" step="any" class="input mono" style="margin-top: 4px" />
        </div>
        <div>
          <label style="font-size: 12px; color: var(--text-muted)">单卡开卡费($) / 限刷次数 / 直充费($)</label>
          <div style="display: flex; gap: 6px; margin-top: 4px">
            <input v-model.number="r.raw_card_open_fee_usd" type="number" step="0.1" class="input mono" title="单张开卡费 ($1.50)" />
            <input v-model.number="r.card_max_uses" type="number" min="1" max="20" class="input mono" title="单卡限刷次数 (5 或 3)" />
            <input v-model.number="r.direct_service_fee_usd" type="number" step="0.05" class="input mono" title="单笔直充服务费 ($0.15)" />
          </div>
        </div>
        <div>
          <label style="font-size: 12px; color: var(--text-muted)">商城零售价 (¥ CNY)</label>
          <input v-model.number="r.retail_price_cny" type="number" step="0.5" class="input mono" style="margin-top: 4px" />
        </div>
        <div>
          <label style="font-size: 12px; color: var(--text-muted)">代理批卡价 (¥ CNY)</label>
          <input v-model.number="r.agent_price_cny" type="number" step="0.5" class="input mono" style="margin-top: 4px" />
        </div>
        <div>
          <button class="btn btn-primary" style="width: 100%" @click="saveRow(r)">保存并重算利润</button>
        </div>
      </div>
    </div>
  </div>
</template>
