<script setup lang="ts">
import { ref, onUnmounted } from 'vue'
import { apiRequest, getDeviceId } from '../api/client'

interface BatchRow {
  id: number
  code: string
  session: string
  status: string
  message: string
  token?: string
  cardLastFour?: string
}

const rawLines = ref('')
const rows = ref<BatchRow[]>([])
const running = ref(false)
const batchTicket = ref('')
const errorMsg = ref('')
let pollTimer: number | null = null

function parseLines() {
  errorMsg.value = ''
  const lines = rawLines.value
    .split(/\r?\n/)
    .map((l) => l.trim())
    .filter(Boolean)
    .slice(0, 1000)

  if (lines.length === 0) {
    errorMsg.value = '请按【卡密----SessionJSON】每行一条粘贴数据（最多 1,000 条）'
    return
  }

  rows.value = lines.map((line, idx) => {
    const sepIdx = line.indexOf('----')
    if (sepIdx === -1) {
      return {
        id: idx + 1,
        code: line.slice(0, 22).toUpperCase(),
        session: '',
        status: 'format_error',
        message: '缺少 ---- 分隔符',
      }
    }
    return {
      id: idx + 1,
      code: line.slice(0, sepIdx).trim().toUpperCase(),
      session: line.slice(sepIdx + 4).trim(),
      status: 'pending',
      message: '待提交',
    }
  })
}

async function startBatch() {
  if (rows.value.length === 0) parseLines()
  if (rows.value.length === 0) return

  running.value = true
  errorMsg.value = ''
  try {
    // SECURITY GUARD #2: Obtain one short-lived Batch Ticket bound to IP + Device before 6-concurrency dispatch
    const tkRes = await apiRequest('/api/v1/public/cdk/batch-ticket', { method: 'POST', body: {} })
    batchTicket.value = tkRes.batch_ticket

    const queue = rows.value.filter((r) => r.status === 'pending')
    const concurrency = 6
    let cursor = 0

    const worker = async () => {
      while (cursor < queue.length) {
        const item = queue[cursor++]
        await submitOne(item)
      }
    }

    await Promise.all(Array.from({ length: Math.min(concurrency, queue.length) }, () => worker()))
    startBatchPolling()
  } catch (err: any) {
    errorMsg.value = err.message
    running.value = false
  }
}

async function submitOne(item: BatchRow) {
  try {
    item.status = 'submitting'
    item.message = '正在验证卡密...'
    const prev = await apiRequest('/api/v1/public/cdk/preview', {
      method: 'POST',
      headers: { 'X-Batch-Ticket': batchTicket.value },
      body: { code: item.code },
    })
    item.message = '正在预检凭证...'
    const pf = await apiRequest('/api/v1/public/cdk/preflight', {
      method: 'POST',
      headers: { 'X-Batch-Ticket': batchTicket.value },
      body: {
        code: prev.code,
        redemption_token: prev.redemption_token,
        credential: { mode: 'session', session: item.session },
      },
    })
    const reqId = `batch-${getDeviceId().slice(-8)}-${Date.now()}-${item.id}`
    const red = await apiRequest('/api/v1/public/cdk/redeem', {
      method: 'POST',
      headers: { 'X-Batch-Ticket': batchTicket.value },
      body: {
        redemption_token: prev.redemption_token,
        preflight_token: pf.preflight_token,
        client_request_id: reqId,
      },
    })
    // Clear raw session from frontend row immediately after enqueue!
    item.session = ''
    item.token = red.redemption_token
    item.status = 'processing'
    item.message = red.order?.message || '已入队充值中'
  } catch (err: any) {
    item.status = 'failed'
    item.message = err.message
  }
}

function startBatchPolling() {
  if (pollTimer !== null) clearInterval(pollTimer)
  pollTimer = window.setInterval(async () => {
    const active = rows.value.filter((r) => r.status === 'processing' && r.token)
    if (active.length === 0) {
      if (pollTimer !== null) clearInterval(pollTimer)
      pollTimer = null
      running.value = false
      return
    }
    await Promise.all(
      active.map(async (item) => {
        try {
          const res = await apiRequest(`/api/v1/public/cdk/result?token=${encodeURIComponent(item.token!)}`)
          const ord = res.order
          item.message = ord.message
          item.cardLastFour = ord.card_last_four
          if (ord.status === 'completed') item.status = 'success'
          else if (['declined', 'failed', 'cancelled'].includes(ord.status)) item.status = 'failed'
        } catch {
          // ignore
        }
      })
    )
  }, 3000)
}

function exportCSV() {
  const header = '序号,卡密,状态,虚拟卡尾号,结果说明\n'
  const body = rows.value
    .map((r) => `${r.id},${r.code},${r.status},${r.cardLastFour || ''},"${(r.message || '').replace(/"/g, '""')}"`)
    .join('\n')
  const blob = new Blob(['\uFEFF' + header + body], { type: 'text/csv;charset=utf-8;' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `batch-redeem-${Date.now()}.csv`
  a.click()
  URL.revokeObjectURL(url)
}

onUnmounted(() => {
  if (pollTimer !== null) clearInterval(pollTimer)
})
</script>

<template>
  <div class="card">
    <h2 class="card-title">批量并发充值（单次领票防刷 · 6 并发队列）</h2>
    <p class="card-sub">
      支持最多 1,000 条配对数据，每行格式：<code class="mono">SE-XXXX-XXXX-XXXX-XXXX----{"accessToken":"..."}</code>。
      提交前自动签发绑定当前 IP 与设备的短效批量会话票据，既兼顾工作室并发效率，又杜绝接口无盾裸奔。
    </p>

    <div v-if="errorMsg" class="alert alert-danger">{{ errorMsg }}</div>

    <textarea
      v-model="rawLines"
      class="textarea mono"
      rows="6"
      placeholder='SE-ABCD-EFGH-JKLM-NPQR----{"accessToken":"tok_1","user":{"email":"a@test.com"}}'
    ></textarea>

    <div style="margin-top: 12px; display: flex; gap: 10px; flex-wrap: wrap">
      <button class="btn btn-ghost" :disabled="running" @click="parseLines">解析预览列表</button>
      <button class="btn btn-primary" :disabled="running" @click="startBatch">
        {{ running ? '批量并发执行中...' : '启动 6 并发批量核销' }}
      </button>
      <button v-if="rows.length > 0" class="btn btn-ghost" @click="exportCSV">导出结果 CSV</button>
    </div>

    <div v-if="rows.length > 0" class="table-wrap" style="margin-top: 18px">
      <table>
        <thead>
          <tr>
            <th>#</th>
            <th>卡密</th>
            <th>状态</th>
            <th>卡尾号</th>
            <th>实时进度说明</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="r in rows" :key="r.id">
            <td>{{ r.id }}</td>
            <td class="mono">{{ r.code }}</td>
            <td>
              <span
                class="badge"
                :class="{
                  'badge-success': r.status === 'success',
                  'badge-danger': r.status === 'failed' || r.status === 'format_error',
                  'badge-info': r.status === 'processing' || r.status === 'submitting',
                  'badge-warn': r.status === 'pending',
                }"
              >
                {{ r.status }}
              </span>
            </td>
            <td class="mono">{{ r.cardLastFour ? '•••• ' + r.cardLastFour : '-' }}</td>
            <td>{{ r.message }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>
</template>
