<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { apiRequest } from '../../api/client'

const logs = ref<any[]>([])

async function loadLogs() {
  const res = await apiRequest('/api/v1/admin/audit-logs', { isAdmin: true })
  logs.value = res.items || []
}

onMounted(loadLogs)
</script>

<template>
  <div>
    <div style="display: flex; justify-content: space-between; align-items: center; margin-bottom: 18px">
      <h2 style="margin: 0">全量安全与操作审计日志</h2>
      <button class="btn btn-ghost btn-sm" @click="loadLogs">刷新日志</button>
    </div>

    <div class="card">
      <div class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>时间</th>
              <th>主体类型</th>
              <th>操作者</th>
              <th>事件动作</th>
              <th>目标对象</th>
              <th>来源 IP</th>
              <th>详细记录</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="l in logs" :key="l.id">
              <td class="mono">{{ new Date(l.created_at).toLocaleString() }}</td>
              <td>
                <span
                  class="badge"
                  :class="{
                    'badge-danger': l.actor_type === 'security',
                    'badge-info': l.actor_type === 'admin',
                    'badge-warn': l.actor_type === 'partner',
                  }"
                >
                  {{ l.actor_type }}
                </span>
              </td>
              <td class="mono">{{ l.actor_name }}</td>
              <td class="mono">{{ l.action }}</td>
              <td class="mono">{{ l.target }}</td>
              <td class="mono">{{ l.client_ip }}</td>
              <td>{{ l.detail }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
  </div>
</template>
