<script setup lang="ts">
import { computed, ref, onMounted } from 'vue'
import { useRoute } from 'vue-router'
import mark from '../assets/logo.svg'
import '../styles/portal.css'
import { apiRequest } from '../api/client'

const brandName = ref('XXX AI 自助兑换站')
const route = useRoute()
const wordmark = computed(() => brandName.value.replace(/\s*(?:AI\s*)?自助兑换站$/i, '').trim() || 'XXX')
const navigation = [
  ['/', '卡密兑换'],
  ['/billing', '账单查询'],
]
const theme = ref(localStorage.getItem('ui_theme') === 'dark' ? 'dark' : 'light')
const storeHref = ref('https://xxx.example.com')

function toggleTheme() {
  theme.value = theme.value === 'dark' ? 'light' : 'dark'
  document.documentElement.setAttribute('data-theme', theme.value)
  localStorage.setItem('ui_theme', theme.value)
}

onMounted(async () => {
  document.documentElement.setAttribute('data-theme', theme.value)
  try {
    const site = await apiRequest('/api/v1/public/site')
    if (site.brand_name) brandName.value = site.brand_name
    if (site.store_url && new URL(site.store_url).protocol === 'https:') storeHref.value = site.store_url
  } catch {
    // ignore offline init
  }
})
</script>

<template>
  <div class="portal" :data-mode="theme">
    <header class="portal-bar">
      <div class="portal-width portal-row">
        <router-link to="/" class="portal-logo" :aria-label="brandName">
          <img :src="mark" alt="" width="38" height="38" />
          <span>{{ wordmark }} <b>AI</b></span>
        </router-link>
        <nav class="portal-nav" aria-label="自助服务导航">
          <router-link v-for="[path, label] in navigation" :key="path" :to="path">{{ label }}</router-link>
        </nav>
        <div class="portal-tools">
          <button type="button" class="theme-switch"
            :aria-label="theme === 'dark' ? '切换到浅色模式' : '切换到深色模式'"
            :title="theme === 'dark' ? '浅色模式' : '深色模式'" @click="toggleTheme">
            <svg viewBox="0 0 24 24" aria-hidden="true">
              <template v-if="theme === 'dark'">
                <circle cx="12" cy="12" r="4"/>
                <path d="M12 2v2m0 16v2M2 12h2m16 0h2M5 5l1.4 1.4m11.2 11.2L19 19M5 19l1.4-1.4M17.6 6.4 19 5"/>
              </template>
              <path v-else d="M21 13a9 9 0 0 1-10-10 9.14 9.14 0 1 0 10 10Z"/>
            </svg>
          </button>
          <a :href="storeHref" class="store-link" target="_blank" rel="noopener noreferrer">
            <svg viewBox="0 0 24 24" aria-hidden="true">
              <path d="M5 7h14l1 12a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2L5 7Z"/><path d="M9 9V6a3 3 0 1 1 6 0v3"/>
            </svg>
            返回商城
          </a>
        </div>
      </div>
    </header>
    <main class="portal-width portal-content" :class="{ 'portal-inner': route.name !== 'redeem' }">
      <router-view />
    </main>
    <footer class="portal-width portal-end">
      <span>© {{ new Date().getFullYear() }} {{ wordmark }} AI</span>
      <div>
        <router-link to="/session-guide">凭证获取指南</router-link>
        <a :href="storeHref" target="_blank" rel="noopener noreferrer">返回商城
          <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M6 18 18 6M7 6h11v11"/></svg>
        </a>
      </div>
    </footer>
  </div>
</template>
