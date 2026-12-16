import { createRouter, createWebHistory, type RouteRecordRaw } from 'vue-router'
import { hasAdminAuth, getAdminBasePath } from '../api/client'
import PublicLayout from '../components/PublicLayout.vue'
import RedeemView from '../views/RedeemView.vue'
import BillingCheckView from '../views/BillingCheckView.vue'
import SessionGuideView from '../views/SessionGuideView.vue'

const adminBase = getAdminBasePath()

const routes: RouteRecordRaw[] = [
  {
    path: '/',
    component: PublicLayout,
    children: [
      { path: '', name: 'redeem', component: RedeemView },
      { path: 'billing', name: 'billing', component: BillingCheckView },
      { path: 'session-guide', name: 'session-guide', component: SessionGuideView },
      { path: 'recharge', redirect: '/' },
      { path: 'batch', redirect: '/' },
      { path: 'history', redirect: '/' },
      { path: 'partner/swap', redirect: '/' },
    ],
  },
]

if (adminBase) {
  routes.push(
    {
      path: `${adminBase}/login`,
      name: 'ops-login',
      component: () => import('../views/ops/OpsLoginView.vue'),
    },
    {
      path: adminBase,
      component: () => import('../views/ops/OpsLayout.vue'),
      meta: { requiresAdmin: true },
      children: [
        { path: '', name: 'ops-dashboard', component: () => import('../views/ops/OpsDashboardView.vue') },
        { path: 'store', name: 'ops-store', component: () => import('../views/ops/OpsStoreView.vue') },
        { path: 'cdkeys', name: 'ops-cdkeys', component: () => import('../views/ops/OpsCdkeysView.vue') },
        { path: 'orders', name: 'ops-orders', component: () => import('../views/ops/OpsOrdersView.vue') },
        { path: 'cards', name: 'ops-cards', component: () => import('../views/ops/OpsCardsView.vue') },
        { path: 'costs', name: 'ops-costs', component: () => import('../views/ops/OpsCostsView.vue') },
        { path: 'partners', name: 'ops-partners', component: () => import('../views/ops/OpsPartnersView.vue') },
        { path: 'audit', name: 'ops-audit', component: () => import('../views/ops/OpsAuditView.vue') },
      ],
    }
  )
}

routes.push({
  path: '/:pathMatch(.*)*',
  redirect: '/',
})

const router = createRouter({
  history: createWebHistory(),
  routes,
})

router.beforeEach((to) => {
  if (to.matched.some((r) => r.meta.requiresAdmin) && !hasAdminAuth()) {
    const loginPath = adminBase ? `${adminBase}/login` : '/'
    return { path: loginPath, query: adminBase ? { redirect: to.fullPath } : undefined }
  }
})

export default router
