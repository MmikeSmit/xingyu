<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { apiRequest } from '../../api/client'

const items = ref<any[]>([])
const skuCode = ref('plus-ph')
const quantity = ref(10)
const note = ref('后台批次制卡')
const generatedCodes = ref<string[]>([])
const loading = ref(false)
const msg = ref('')

async function loadList() {
  const res = await apiRequest('/api/v1/admin/cdkeys', { isAdmin: true })
  items.value = res.items || []
}

async function handleGenerate() {
  loading.value = true
  msg.value = ''
  try {
    const res = await apiRequest('/api/v1/admin/cdkeys/generate', {
      method: 'POST',
      isAdmin: true,
      body: {
        sku_code: skuCode.value,
        quantity: Number(quantity.value),
        note: note.value,
      },
    })
    generatedCodes.value = res.codes || []
    msg.value = `成功签发 ${res.count} 张带 HMAC 校验位的高熵卡密`
    await loadList()
  } finally {
    loading.value = false
  }
}

async function toggleStatus(item: any) {
  const next = item.status === 'disabled' || item.status === 'failed' ? 'unused' : 'disabled'
  await apiRequest(`/api/v1/admin/cdkeys/${item.id}/status`, {
    method: 'PATCH',
    isAdmin: true,
    body: { status: next },
  })
  await loadList()
}

function copyBatch() {
  navigator.clipboard.writeText(generatedCodes.value.join('\n'))
  msg.value = '已复制本批全部卡密到剪贴板（每行一张）'
}

onMounted(loadList)
</script>

<template>
  <div>
    <h2 style="margin-top: 0">卡密批量制卡与库存管理</h2>

    <div v-if="msg" class="alert alert-success">{{ msg }}</div>

    <div class="card">
      <h3 class="card-title">批量生成 CSPRNG + HMAC 防枚举卡密</h3>
      <div class="grid-4" style="align-items: end">
        <div>
          <label style="font-size: 12.5px; color: var(--text-muted)">套餐预设 (SKU)</label>
          <select v-model="skuCode" class="select" style="margin-top: 4px">
            <option value="plus-ph">ChatGPT Plus｜菲区 30天 (plus-ph)</option>
            <option value="pro_20x-ph">ChatGPT Pro 200 (20x)｜菲区 30天 (pro_20x-ph)</option>
            <option value="pro_50x-cl">ChatGPT Pro 500 (50x)｜智利 30天 (pro_50x-cl)</option>
            <option value="pro_5x-cl">ChatGPT Pro 100 (5x)｜智利 30天 (pro_5x-cl)</option>
            <option value="go-eg">ChatGPT GO｜埃及 30天 (go-eg)</option>
            <option value="claude_pro-us">Claude Pro｜美区 30天 (claude_pro-us)</option>
            <option value="claude_max_5x-us">Claude Max 5x｜美区 30天 (claude_max_5x-us)</option>
            <option value="claude_max_20x-us">Claude Max 20x｜美区 30天 (claude_max_20x-us)</option>
            <option value="gemini-pro">Google Gemini AI Pro｜30天 (gemini-pro)</option>
          </select>
        </div>
        <div>
          <label style="font-size: 12.5px; color: var(--text-muted)">生成张数 (1~500)</label>
          <input v-model.number="quantity" type="number" min="1" max="500" class="input" style="margin-top: 4px" />
        </div>
        <div>
          <label style="font-size: 12.5px; color: var(--text-muted)">批次备注</label>
          <input v-model="note" class="input" style="margin-top: 4px" />
        </div>
        <div>
          <button class="btn btn-primary" style="width: 100%" :disabled="loading" @click="handleGenerate">
            {{ loading ? '生成中...' : '立即签发卡密' }}
          </button>
        </div>
      </div>

      <div v-if="generatedCodes.length > 0" style="margin-top: 14px">
        <div style="display: flex; justify-content: space-between; align-items: center; margin-bottom: 6px">
          <span style="font-size: 13px; color: var(--text-muted)">最新生成结果（每行一张）：</span>
          <button class="btn btn-ghost btn-sm" @click="copyBatch">一键复制全部</button>
        </div>
        <textarea :value="generatedCodes.join('\n')" readonly class="textarea mono" rows="4"></textarea>
      </div>
    </div>

    <div class="card">
      <h3 class="card-title">卡密列表（最近 200 张）</h3>
      <div class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>卡密</th>
              <th>套餐 / 区域</th>
              <th>状态</th>
              <th>预检消耗</th>
              <th>充值账号(脱敏)</th>
              <th>备注</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="c in items" :key="c.id">
              <td class="mono">{{ c.code }}</td>
              <td>{{ c.plan_label }} ({{ c.region }})</td>
              <td>
                <span
                  class="badge"
                  :class="{
                    'badge-success': c.status === 'unused',
                    'badge-info': c.status === 'used',
                    'badge-danger': c.status === 'disabled' || c.status === 'failed',
                    'badge-warn': c.status === 'processing' || c.status === 'swapped',
                  }"
                >
                  {{ c.status }}
                </span>
              </td>
              <td class="mono">{{ c.preflight_used }} / {{ c.max_preflight }}</td>
              <td class="mono">{{ c.account_email || '-' }}</td>
              <td>{{ c.note }}</td>
              <td>
                <button
                  v-if="c.status === 'unused' || c.status === 'disabled' || c.status === 'failed'"
                  class="btn btn-ghost btn-sm"
                  @click="toggleStatus(c)"
                >
                  {{ c.status === 'failed' ? '重置为可用' : c.status === 'disabled' ? '恢复启用' : '停用' }}
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
  </div>
</template>
