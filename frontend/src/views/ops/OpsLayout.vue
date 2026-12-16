<script setup lang="ts">
import { useRouter } from 'vue-router'
import { apiRequest, clearAdminAuth, getAdminBasePath } from '../../api/client'

const router = useRouter()
const adminBase = getAdminBasePath() || '/ops'

async function handleLogout() {
  try {
    await apiRequest('/api/v1/admin/logout', { method: 'POST', isAdmin: true })
  } catch {
    // ignore
  }
  clearAdminAuth()
  router.push(`${adminBase}/login`)
}
</script>

<template>
  <div class="ops-shell">
    <aside class="ops-sidebar">
      <div class="brand" style="padding: 6px 8px 14px 8px; border-bottom: 1px solid var(--border); margin-bottom: 6px">
        <span class="brand-badge">OPS</span>
        <span style="font-size: 15px">核销运营中心</span>
      </div>

      <router-link :to="adminBase" exact-active-class="router-link-exact-active" class="ops-nav-item">仪表盘 & 熔断监控</router-link>
      <router-link :to="`${adminBase}/store`" class="ops-nav-item">商城商品与库存</router-link>
      <router-link :to="`${adminBase}/cdkeys`" class="ops-nav-item">卡密生成与管理</router-link>
      <router-link :to="`${adminBase}/orders`" class="ops-nav-item">核销订单与审核</router-link>
      <router-link :to="`${adminBase}/cards`" class="ops-nav-item">卡台与 BIN 路由</router-link>
      <router-link :to="`${adminBase}/costs`" class="ops-nav-item">汇率成本与利润</router-link>
      <router-link :to="`${adminBase}/partners`" class="ops-nav-item">商城与代理 API</router-link>
      <router-link :to="`${adminBase}/audit`" class="ops-nav-item">安全审计日志</router-link>

      <div style="margin-top: auto; padding-top: 16px; display: flex; flex-direction: column; gap: 8px">
        <router-link to="/" class="btn btn-ghost btn-sm">前往前台兑换站</router-link>
        <button class="btn btn-ghost btn-sm" @click="handleLogout">安全退出</button>
      </div>
    </aside>

    <section class="ops-main">
      <router-view />
    </section>
  </div>
</template>
