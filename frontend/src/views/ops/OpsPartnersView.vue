<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { apiRequest } from '../../api/client'

const partners = ref<any[]>([])
const name = ref('')
const appKey = ref('')
const swapPassword = ref('')
const ipWhitelist = ref('127.0.0.1')
const quota = ref(500)
const secretOnceBox = ref<any>(null)
const errorMsg = ref('')

async function loadPartners() {
  const res = await apiRequest('/api/v1/admin/partners', { isAdmin: true })
  partners.value = res.items || []
}

async function createPartner() {
  errorMsg.value = ''
  secretOnceBox.value = null
  try {
    const res = await apiRequest('/api/v1/admin/partners', {
      method: 'POST',
      isAdmin: true,
      body: {
        name: name.value,
        app_key: appKey.value,
        swap_password: swapPassword.value,
        ip_whitelist: ipWhitelist.value,
        daily_issue_quota: quota.value,
      },
    })
    secretOnceBox.value = res
    name.value = ''
    appKey.value = ''
    swapPassword.value = ''
    await loadPartners()
  } catch (err: any) {
    errorMsg.value = err.message
  }
}

async function rotateSecret(id: number) {
  const res = await apiRequest(`/api/v1/admin/partners/${id}/rotate-secret`, {
    method: 'POST',
    isAdmin: true,
  })
  secretOnceBox.value = res
}

onMounted(loadPartners)
</script>

<template>
  <div>
    <h2 style="margin-top: 0">自营商城 & 分销代理 HMAC 幂等制卡通道</h2>
    <p style="color: var(--text-muted); font-size: 13.5px; margin-top: -8px; margin-bottom: 18px">
      原生统一鉴权内核管理，支持 HMAC-SHA256 签名 + 300 秒时间戳防重放 + IP 白名单 + <code class="mono">Idempotency-Key</code> 幂等制卡。
    </p>

    <div v-if="errorMsg" class="alert alert-danger">{{ errorMsg }}</div>
    <div v-if="secretOnceBox" class="alert alert-warn">
      <div><strong>请立即复制保存以下密钥（仅在创建或轮换时明文展示一次）：</strong></div>
      <div class="mono" style="margin-top: 6px">AppSecret: {{ secretOnceBox.app_secret_once }}</div>
      <div v-if="secretOnceBox.swap_password_once" class="mono">售后换卡密码: {{ secretOnceBox.swap_password_once }}</div>
    </div>

    <div class="card">
      <h3 class="card-title">新增外部商城 / 分销代理通道</h3>
      <div class="grid-4" style="align-items: end">
        <div>
          <label style="font-size: 12px; color: var(--text-muted)">通道名称</label>
          <input v-model="name" class="input" style="margin-top: 4px" placeholder="如：自营分站 A" />
        </div>
        <div>
          <label style="font-size: 12px; color: var(--text-muted)">AppKey (唯一英文标识)</label>
          <input v-model="appKey" class="input mono" style="margin-top: 4px" placeholder="mall_node_a" />
        </div>
        <div>
          <label style="font-size: 12px; color: var(--text-muted)">IP 白名单 (逗号分隔)</label>
          <input v-model="ipWhitelist" class="input mono" style="margin-top: 4px" placeholder="127.0.0.1,10.0.0.0/8" />
        </div>
        <div>
          <button class="btn btn-primary" style="width: 100%" @click="createPartner">创建并生成密钥</button>
        </div>
      </div>
    </div>

    <div class="card">
      <h3 class="card-title">已授权通道列表</h3>
      <div class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>名称</th>
              <th>AppKey</th>
              <th>IP 白名单</th>
              <th>今日已签发 / 每日配额</th>
              <th>状态</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="p in partners" :key="p.id">
              <td>{{ p.name }}</td>
              <td class="mono">{{ p.app_key }}</td>
              <td class="mono">{{ p.ip_whitelist }}</td>
              <td class="mono">{{ p.issued_today }} / {{ p.daily_issue_quota }}</td>
              <td><span class="badge badge-success">{{ p.enabled ? '启用中' : '已停用' }}</span></td>
              <td>
                <button class="btn btn-ghost btn-sm" @click="rotateSecret(p.id)">轮换 HMAC 密钥</button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <div class="card">
      <h3 class="card-title">自动发卡 Webhook 签名调用规范</h3>
      <pre class="step-box mono" style="overflow-x: auto; font-size: 12.5px; color: var(--text)">
POST /api/v1/partner/cdk/issue
Headers:
  X-Partner-Key: &lt;app_key&gt;
  X-Partner-Timestamp: &lt;unix_seconds&gt;
  Idempotency-Key: &lt;order_sn&gt;
  X-Partner-Signature: hex(HMAC_SHA256(app_secret, timestamp + "\n" + idempotency_key + "\n" + raw_json_body))

Body:
  {"sku_code": "plus-ph", "quantity": 1, "order_no": "DJ202612140001"}</pre>
    </div>
  </div>
</template>
