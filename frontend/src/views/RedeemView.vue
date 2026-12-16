<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { useRoute } from 'vue-router'
import { apiRequest, getDeviceId } from '../api/client'

const route = useRoute()

const step = ref<1 | 2 | 3 | 4>(1)
const codeField = ref<HTMLInputElement>()
const cdkInput = ref('')
const loading = ref(false)
const errorMsg = ref('')
const showLocation = ref(false)
const allowSandbox = ref(false)
const sessionUrlCopied = ref(false)
const step2Confirmed = ref(false)
const step3Confirmed = ref(false)
const SESSION_URL = 'https://chatgpt.com/api/auth/session'

// Step 1 -> 2 state
const previewData = ref<any>(null)
const sessionInput = ref('')

// Step 2 -> 3 state
const preflightData = ref<any>(null)

// Step 4 polling & 3DS state
const orderResult = ref<any>(null)
const orderEvents = ref<any[]>([])
const captchaModalOpen = ref(false)
const captchaParams = ref<any>(null)
const captchaBusy = ref(false)
const captchaError = ref('')
const captchaTerminal = ref(false)
const captchaExpiresAt = ref(0)
const captchaNow = ref(Date.now())
let pollTimer: number | null = null
let captchaTimer: number | null = null
let captchaGen = 0
let stripeJsPromise: Promise<any> | null = null

const captchaRemainSec = computed(() => {
  if (!captchaExpiresAt.value) return 0
  return Math.max(0, Math.ceil((captchaExpiresAt.value - captchaNow.value) / 1000))
})
const captchaTimedOut = computed(
  () => captchaExpiresAt.value > 0 && captchaExpiresAt.value - captchaNow.value <= 0
)
const captchaDisabled = computed(
  () => captchaBusy.value || captchaTerminal.value || captchaTimedOut.value
)

function forceCloseStripeChallenge() {
  if (typeof document === 'undefined') return
  const stripeFrameRe = /^https:\/\/[a-z0-9.-]*\.stripe\.(com|network)\//i
  const appRoot = document.getElementById('app')
  document.querySelectorAll('iframe').forEach((frame) => {
    const name = frame.getAttribute('name') || ''
    const src = frame.getAttribute('src') || ''
    if (!name.startsWith('__privateStripe') && !stripeFrameRe.test(src)) return
    let top: Element = frame
    while (top.parentElement && top.parentElement !== document.body) top = top.parentElement
    const insideApp = !!appRoot && (top === appRoot || top.contains(appRoot) || appRoot.contains(frame))
    const target = insideApp || top.parentElement !== document.body ? frame : top
    if (target.isConnected) target.remove()
  })
  document.querySelectorAll('script[src^="https://js.stripe.com/"]').forEach((s) => s.remove())
  try {
    delete (window as any).Stripe
  } catch {
    ;(window as any).Stripe = undefined
  }
  stripeJsPromise = null
}

function loadStripeJs(): Promise<any> {
  const w = window as any
  if (w.Stripe) return Promise.resolve(w.Stripe)
  if (stripeJsPromise) return stripeJsPromise
  stripeJsPromise = new Promise((resolve, reject) => {
    const existing = document.querySelector('script[src="https://js.stripe.com/v3/"]') as HTMLScriptElement | null
    if (existing) {
      if (w.Stripe) return resolve(w.Stripe)
      existing.addEventListener('load', () => resolve(w.Stripe))
      existing.addEventListener('error', () => reject(new Error('Stripe 安全验证组件加载失败，请检查网络或刷新重试')))
      return
    }
    const s = document.createElement('script')
    s.src = 'https://js.stripe.com/v3/'
    s.async = true
    s.onload = () => resolve(w.Stripe)
    s.onerror = () => reject(new Error('Stripe 安全验证组件加载失败，请检查网络或刷新重试'))
    document.head.appendChild(s)
  })
  return stripeJsPromise
}

function stopCaptchaTicker() {
  if (captchaTimer !== null) {
    clearInterval(captchaTimer)
    captchaTimer = null
  }
}

function expireCaptchaNow(resumeToken = '') {
  captchaGen++
  forceCloseStripeChallenge()
  captchaTerminal.value = true
  captchaError.value = '本次安全验证已超时（未扣款），系统将自动为您无损退回卡密额度，稍后可重新提交'
  if (captchaBusy.value) {
    captchaBusy.value = false
    if (resumeToken) startPolling(resumeToken)
  }
}

function applyCaptchaExpiry(p: any) {
  const raw = p?.expires_at ?? p?.expiresAt
  let exp = typeof raw === 'string' ? Date.parse(raw) : Number(raw || 0)
  if (!Number.isFinite(exp) || exp <= 0) return
  if (exp < 1e12) exp *= 1000
  captchaExpiresAt.value = exp
  if (captchaTimer === null) {
    captchaNow.value = Date.now()
    captchaTimer = window.setInterval(() => {
      captchaNow.value = Date.now()
      if (captchaTimedOut.value) {
        stopCaptchaTicker()
        if (!captchaTerminal.value) {
          expireCaptchaNow(orderResult.value?.redemption_token || '')
        }
      }
    }, 1000)
  }
}

function resetCaptchaState() {
  stopCaptchaTicker()
  captchaModalOpen.value = false
  captchaParams.value = null
  captchaBusy.value = false
  captchaError.value = ''
  captchaTerminal.value = false
  captchaExpiresAt.value = 0
}

const stepLabels: Record<string, string> = {
  queued: '排队受理',
  credential_check: '凭证校验',
  pricing: '汇率计价',
  checkout: '开卡/绑卡',
  payment: '支付扣款',
  subscription: '订阅生效',
  invoice: '官方账单',
  renewal: '续费锁定',
  reconcile: '对账与销毁凭证',
  completed: '充值完成',
}

function decodeJwtIdentity(token: string): { email: string; phone: string; name: string } {
  try {
    const parts = token.trim().split('.')
    if (parts.length !== 3 || !parts[1]) return { email: '', phone: '', name: '' }
    const b64 = parts[1].replace(/-/g, '+').replace(/_/g, '/')
    const pad = b64 + '='.repeat((4 - (b64.length % 4)) % 4)
    const bin = atob(pad)
    const bytes = new Uint8Array(bin.length)
    for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i)
    const claims = JSON.parse(new TextDecoder().decode(bytes))
    const prof = claims?.['https://api.openai.com/profile'] || {}
    const email = String(prof.email || claims.email || '').trim()
    const phone = String(prof.phone_number || claims.phone_number || '').trim()
    const name = String(prof.name || claims.name || '').trim()
    return {
      email: email.includes('@') ? email : '',
      phone,
      name: name.includes('@') ? '' : name,
    }
  } catch {
    return { email: '', phone: '', name: '' }
  }
}

const detectedLocalAccount = computed(() => {
  const raw = sessionInput.value.trim()
  if (!raw || !raw.startsWith('{')) return ''
  try {
    const obj = JSON.parse(raw)
    const userObj = obj?.user || {}
    const acctObj = obj?.account || {}
    const accessTok = String(obj?.accessToken || obj?.access_token || acctObj?.accessToken || '')
    const jwtId = decodeJwtIdentity(accessTok)
    const userName = String(userObj?.name || '').trim()
    const email = [userObj?.email, obj?.email, acctObj?.email, jwtId.email, userName.includes('@') ? userName : '']
      .map((x) => String(x || '').trim())
      .find((x) => x.includes('@'))
    if (email) return email
    const phone = [userObj?.phone_number, userObj?.phoneNumber, jwtId.phone]
      .map((x) => String(x || '').trim())
      .find(Boolean)
    const displayName = (!userName.includes('@') && userName) || jwtId.name
    if (phone) return displayName ? `${phone} (${displayName})` : phone
    return ''
  } catch {
    return ''
  }
})

async function copySessionUrl() {
  showLocation.value = true
  try {
    await navigator.clipboard.writeText(SESSION_URL)
    sessionUrlCopied.value = true
    setTimeout(() => {
      sessionUrlCopied.value = false
    }, 3500)
  } catch {
    // fallback: show box for manual copy
  }
}

const sessionFieldCheck = computed(() => {
  if (previewData.value?.product === 'grok') return null
  const raw = sessionInput.value.trim()
  if (!raw || !raw.startsWith('{')) return null
  try {
    const obj = JSON.parse(raw)
    const fields = ['accessToken', 'sessionToken', 'account', 'user', 'authProvider', 'expires', 'statsigContext']
    const missing = fields.filter((f) => !(f in obj))
    return { validJson: true, missing }
  } catch {
    return { validJson: false, missing: [] }
  }
})

const grokFieldCheck = computed(() => {
  if (previewData.value?.product !== 'grok') return null
  const raw = sessionInput.value.trim()
  if (!raw) return null
  const low = raw.toLowerCase()
  if ((low.startsWith('sso-rw\t') || low.startsWith('sso-rw=')) && !/(^|[;\s\t])sso([=\t])/.test(low)) {
    return { ok: false, msg: '检测到您复制的是 sso-rw 行，请复制名称完全为 sso（不带 -rw）那一行的「值 / Value」' }
  }
  if (raw.length < 12) {
    return { ok: false, msg: 'sso 凭证长度不足，请确认已完整复制 sso 右侧的值' }
  }
  return { ok: true, msg: '✓ 已识别到 Grok sso 登录凭证，点击下方「确认账号并执行预检」即可核对目标充值账号' }
})

function clearCode() {
  cdkInput.value = ''
  errorMsg.value = ''
  codeField.value?.focus()
}

async function handleVerifyCDK() {
  if (loading.value) return
  errorMsg.value = ''
  const code = cdkInput.value.trim().toUpperCase()
  if (!code) {
    errorMsg.value = '请输入 SE- 开头的 22 位兑换卡密'
    codeField.value?.focus()
    return
  }
  loading.value = true
  try {
    const res = await apiRequest('/api/v1/public/cdk/preview', {
      method: 'POST',
      body: { code },
    })
    previewData.value = res
    cdkInput.value = res.code
    step.value = 2
  } catch (err: any) {
    if (err.data?.already_used) {
      await jumpToExistingOrder(code)
      return
    }
    errorMsg.value = err.message
  } finally {
    loading.value = false
  }
}

const ACTIVE_REDEEM_STORAGE_KEY = 'xl_active_redeem_v1'

function saveActiveRedeemSession(token: string, code: string) {
  try {
    if (!token && !code) return
    sessionStorage.setItem(
      ACTIVE_REDEEM_STORAGE_KEY,
      JSON.stringify({ token: token || '', code: (code || '').toUpperCase(), ts: Date.now() })
    )
  } catch {
    // ignore storage quota/privacy errors
  }
}

function clearActiveRedeemSession() {
  try {
    sessionStorage.removeItem(ACTIVE_REDEEM_STORAGE_KEY)
  } catch {
    // ignore
  }
}

async function jumpToExistingOrder(code: string) {
  try {
    const res = await apiRequest(`/api/v1/public/cdk/result-by-code?code=${encodeURIComponent(code)}`)
    orderResult.value = res.order
    orderEvents.value = res.events || []
    step.value = 4
    saveActiveRedeemSession(res.redemption_token || '', code)
    if (!isTerminalStatus(res.order?.status)) {
      startPolling(res.redemption_token || '', code)
    }
  } catch (e: any) {
    errorMsg.value = e.message
  }
}

function handleFileUpload(ev: Event) {
  const input = ev.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return
  const reader = new FileReader()
  reader.onload = () => {
    sessionInput.value = String(reader.result || '').trim()
  }
  reader.readAsText(file)
}

function fillSandboxDemo(mode: 'normal' | '3ds' | 'delinquent' | 'decline') {
  const base: any = {
    accessToken: 'eyJhbGciOiJSUzI1NiIsInR5cCI6IkpXVCJ9.sandbox_demo_token',
    sessionToken: 'sess_sandbox_demo_2026',
    authProvider: 'openai',
    expires: '2027-01-15T00:00:00.000Z',
    user: { id: 'user-demo01', email: 'customer.demo@gmail.com' },
    account: { id: 'acct-01', planType: 'free' },
    statsigContext: { userAgent: navigator.userAgent },
  }
  if (mode === '3ds') base.simulate_3ds = true
  if (mode === 'delinquent') base.simulate_delinquent = true
  if (mode === 'decline') base.simulate_decline = true
  sessionInput.value = JSON.stringify(base, null, 2)
}

async function handlePreflight() {
  errorMsg.value = ''
  if (!sessionInput.value.trim()) {
    errorMsg.value = '请粘贴目标账号的 Session 凭证内容'
    return
  }
  if (detectedLocalAccount.value && !step2Confirmed.value) {
    errorMsg.value = `请先勾选确认识别到的充值邮箱 / 手机号（${detectedLocalAccount.value}）无误`
    return
  }
  loading.value = true
  try {
    const res = await apiRequest('/api/v1/public/cdk/preflight', {
      method: 'POST',
      body: {
        code: previewData.value.code,
        redemption_token: previewData.value.redemption_token,
        credential: {
          mode: 'session',
          session: sessionInput.value.trim(),
        },
      },
    })
    preflightData.value = res
    // If user already confirmed the exact same email/phone on Step 2, keep checked; otherwise require explicit check on Step 3
    step3Confirmed.value = Boolean(
      step2Confirmed.value && detectedLocalAccount.value && detectedLocalAccount.value === res.account_email
    )
    step.value = 3
  } catch (err: any) {
    if (previewData.value) {
      if (typeof err?.data?.preflight_remaining === 'number') {
        previewData.value = {
          ...previewData.value,
          preflight_remaining: err.data.preflight_remaining,
        }
      } else if (err?.error_code === 'PREFLIGHT_QUOTA_EXCEEDED') {
        previewData.value = {
          ...previewData.value,
          preflight_remaining: 0,
        }
      }
    }
    errorMsg.value = err.message
  } finally {
    loading.value = false
  }
}

async function handleRecoverDelinquent() {
  errorMsg.value = ''
  loading.value = true
  try {
    const res = await apiRequest('/api/v1/public/cdk/recover-subscription', {
      method: 'POST',
      body: {
        redemption_token: previewData.value.redemption_token,
        preflight_token: preflightData.value.preflight_token,
        confirmed: true,
      },
    })
    preflightData.value = {
      ...preflightData.value,
      ...res.preflight,
    }
  } catch (err: any) {
    errorMsg.value = err.message
  } finally {
    loading.value = false
  }
}

async function handleConfirmRedeem() {
  errorMsg.value = ''
  if (!step3Confirmed.value) {
    errorMsg.value = '请先勾选确认充值目标邮箱 / 手机号无误后再提交充值'
    return
  }
  loading.value = true
  try {
    const clientReqId = `web-${getDeviceId().slice(-8)}-${Date.now()}`
    const res = await apiRequest('/api/v1/public/cdk/redeem', {
      method: 'POST',
      body: {
        redemption_token: previewData.value.redemption_token,
        preflight_token: preflightData.value.preflight_token,
        client_request_id: clientReqId,
      },
    })
    sessionInput.value = ''
    orderResult.value = res.order
    orderEvents.value = res.events || []
    step.value = 4
    saveActiveRedeemSession(res.redemption_token, previewData.value?.code || cdkInput.value)
    startPolling(res.redemption_token, previewData.value?.code || cdkInput.value)
  } catch (err: any) {
    errorMsg.value = err.message
  } finally {
    loading.value = false
  }
}

function isTerminalStatus(status?: string) {
  return ['completed', 'declined', 'failed', 'cancelled'].includes(status || '')
}

function startPolling(token: string, fallbackCode = '') {
  stopPolling()
  if (!token && !fallbackCode) return
  pollTimer = window.setInterval(async () => {
    try {
      const pollUrl = token
        ? `/api/v1/public/cdk/result?token=${encodeURIComponent(token)}`
        : `/api/v1/public/cdk/result-by-code?code=${encodeURIComponent(fallbackCode)}`
      const res = await apiRequest(pollUrl)
      orderResult.value = res.order
      orderEvents.value = res.events || []

      if (token && res.order?.stage === 'native_captcha') {
        if (!captchaExpiresAt.value && !captchaTerminal.value && !captchaBusy.value) {
          void prefetchCaptchaExpiry(token)
        }
      } else {
        stopCaptchaTicker()
      }
      if (isTerminalStatus(res.order?.status)) {
        captchaModalOpen.value = false
        stopCaptchaTicker()
        stopPolling()
      }
    } catch {
      // ignore transient network glitch
    }
  }, 1500)
}

function stopPolling() {
  if (pollTimer !== null) {
    clearInterval(pollTimer)
    pollTimer = null
  }
}

async function prefetchCaptchaExpiry(token: string) {
  try {
    const params = await apiRequest('/api/v1/public/cdk/native-captcha/params', {
      headers: { 'X-Redemption-Token': token },
    })
    applyCaptchaExpiry(params)
  } catch {
    // best-effort countdown prefetch
  }
}

async function startLiveOrSandboxCaptcha(token: string) {
  if (!token || captchaDisabled.value) return
  const gen = captchaGen
  const stale = () => gen !== captchaGen
  captchaError.value = ''
  captchaBusy.value = true
  stopPolling()

  try {
    const params = await apiRequest('/api/v1/public/cdk/native-captcha/params', {
      headers: { 'X-Redemption-Token': token },
    })
    if (stale()) return
    captchaParams.value = params
    applyCaptchaExpiry(params)
    if (captchaTimedOut.value) {
      captchaError.value = '本次安全验证窗口已超时（未扣款），请等待卡密自动恢复后重新兑换'
      return
    }
    const pk = String(params?.publishable_key || params?.publishableKey || '')
    const clientSecret = String(params?.client_secret || params?.clientSecret || '')
    const piId = String(params?.payment_intent_id || params?.paymentIntentId || '')

    // Local sandbox simulation mode
    if (pk.startsWith('pk_test_sandbox_')) {
      captchaBusy.value = false
      captchaModalOpen.value = true
      startPolling(token)
      return
    }

    if (!pk || !clientSecret) {
      captchaError.value = '暂时无法获取安全验证参数，请稍候两秒再点一次'
      return
    }

    const StripeCtor = await loadStripeJs()
    if (stale()) return
    if (typeof StripeCtor !== 'function') {
      captchaError.value = 'Stripe 安全组件初始化失败，请刷新页面后重试'
      return
    }
    const stripe = StripeCtor(pk)
    const retrieved = await stripe.retrievePaymentIntent(clientSecret)
    if (stale()) return
    if (retrieved?.error) {
      captchaError.value = '连接官方验证服务超时（未消耗验证次数）：请先开启科学上网（梯子）后再点击验证按钮'
      return
    }
    const pi = retrieved?.paymentIntent
    if (pi && piId && pi.id !== piId) {
      captchaError.value = '支付会话校验不匹配，请刷新页面后重试'
      return
    }
    if (pi && (pi.status === 'requires_action' || pi.status === 'requires_source_action')) {
      if (captchaTimedOut.value) {
        expireCaptchaNow(token)
        return
      }
      const nextRes = await stripe.handleNextAction({ clientSecret })
      if (stale()) return
      if (nextRes?.error) {
        captchaError.value = '验证尚未完成或弹窗被提前关闭（未消耗验证次数）：请开启科学上网后再次点击按钮，在弹窗中完成验证勾选'
        return
      }
      const after = await stripe.retrievePaymentIntent(clientSecret)
      if (stale()) return
      const afterStatus = String(after?.paymentIntent?.status || '')
      if (afterStatus === 'requires_action' || afterStatus === 'requires_source_action') {
        captchaError.value = '检测到弹窗内的验证尚未勾选通过（未消耗验证次数），请再次点击按钮完成验证'
        return
      }
    }
    if (stale()) return

    const cdata = await apiRequest('/api/v1/public/cdk/native-captcha/complete', {
      method: 'POST',
      body: { redemption_token: token },
    })
    if (stale()) return
    if (cdata?.granted) {
      captchaError.value = ''
    } else if (cdata?.exhausted) {
      captchaTerminal.value = true
      stopCaptchaTicker()
      captchaError.value = '安全验证重试次数已用完（未扣款），卡密将自动恢复可用'
    } else if (cdata?.expired) {
      captchaTerminal.value = true
      stopCaptchaTicker()
      captchaError.value = '安全验证已过期（未扣款），卡密将自动恢复可用'
    } else if (cdata?.retry_allowed ?? cdata?.retryAllowed) {
      const left = Number(cdata?.attempts_left ?? cdata?.attemptsLeft ?? 1)
      captchaError.value = `验证尚未完成，请再点一次完成验证（剩余 ${left} 次机会）`
    }
  } catch (err: any) {
    if (!stale()) {
      captchaError.value = err?.message || '安全验证未能完成，请重试'
    }
  } finally {
    if (!stale()) {
      captchaBusy.value = false
      startPolling(token)
    }
  }
}

async function submitCaptchaDecision(approved: boolean) {
  if (!orderResult.value?.redemption_token) return
  loading.value = true
  errorMsg.value = ''
  try {
    await apiRequest('/api/v1/public/cdk/native-captcha/complete', {
      method: 'POST',
      body: {
        redemption_token: orderResult.value.redemption_token,
        approved,
      },
    })
    captchaModalOpen.value = false
  } catch (err: any) {
    errorMsg.value = err.message
  } finally {
    loading.value = false
  }
}

function resetFlow() {
  stopPolling()
  clearActiveRedeemSession()
  resetCaptchaState()
  forceCloseStripeChallenge()
  step.value = 1
  cdkInput.value = ''
  sessionInput.value = ''
  step2Confirmed.value = false
  step3Confirmed.value = false
  previewData.value = null
  preflightData.value = null
  orderResult.value = null
  orderEvents.value = []
  errorMsg.value = ''
}

onMounted(async () => {
  const urlCode = String(route.query.cdk || route.query.code || '').trim().toUpperCase()
  if (urlCode) {
    cdkInput.value = urlCode
  }
  try {
    const rawSaved = sessionStorage.getItem(ACTIVE_REDEEM_STORAGE_KEY)
    if (rawSaved) {
      const saved = JSON.parse(rawSaved)
      const freshEnough = saved && Number(saved.ts) > 0 && Date.now() - Number(saved.ts) < 30 * 60 * 1000
      const sameOrNoUrlCode = !urlCode || urlCode === String(saved.code || '').toUpperCase()
      if (freshEnough && sameOrNoUrlCode && (saved.token || saved.code)) {
        const restoreUrl = saved.token
          ? `/api/v1/public/cdk/result?token=${encodeURIComponent(saved.token)}`
          : `/api/v1/public/cdk/result-by-code?code=${encodeURIComponent(saved.code)}`
        const res = await apiRequest(restoreUrl)
        if (res?.order) {
          orderResult.value = res.order
          orderEvents.value = res.events || []
          step.value = 4
          const tok = String(saved.token || res.redemption_token || res.order.redemption_token || '')
          if (tok && res.order.stage === 'native_captcha') {
            void prefetchCaptchaExpiry(tok)
          }
          if (!isTerminalStatus(res.order.status)) {
            startPolling(tok, String(saved.code || res.order.cdk_code || ''))
          }
        }
      } else if (!freshEnough) {
        clearActiveRedeemSession()
      }
    }
  } catch {
    // ignore invalid or expired saved session
  }
  try {
    const site = await apiRequest('/api/v1/public/site')
    allowSandbox.value = Boolean(site.allow_sandbox_flags)
  } catch {
    // ignore
  }
})

onUnmounted(() => {
  stopPolling()
  stopCaptchaTicker()
  forceCloseStripeChallenge()
})
</script>

<template>
  <div class="redeem-page">
    <section class="redeem-banner" aria-labelledby="redeem-title">
      <div>
        <h1 id="redeem-title"><span>AI</span> 会员自助兑换</h1>
        <p>验证 SE- 兑换卡密，<span>全自动开通会员，自动关停下期续费，临时凭证阅后即焚。</span></p>
      </div>
    </section>

    <!-- STEP 1: CDK VERIFICATION -->
    <div v-if="step === 1" class="redeem-body">
      <form class="redeem-form" @submit.prevent="handleVerifyCDK">
        <div class="field-heading" style="flex-wrap: wrap; gap: 8px">
          <label for="redeem-code">兑换卡密</label>
          <div style="display: flex; align-items: center; gap: 8px; flex-wrap: wrap">
            <button
              type="button"
              class="btn btn-ghost btn-sm session-copy-pill"
              @click="copySessionUrl"
            >
              {{ sessionUrlCopied ? '✓ 已复制 Session 链接！去浏览器打开并全选复制' : '📋 Session 链接：chatgpt.com/api/auth/session（点此复制）' }}
            </button>
            <a
              :href="SESSION_URL"
              target="_blank"
              rel="noopener noreferrer"
              class="help-link"
              style="font-size: 12.5px; font-weight: 600"
            >
              直接打开 ↗
            </a>
          </div>
        </div>
        <p v-show="showLocation" id="find-code" class="field-help session-help-box">
          <strong>Session 凭证获取 3 步：</strong>① 先在浏览器登录要充值的 ChatGPT 账号 → ② 点击上方按钮<strong>复制 Session 链接</strong>（或点「直接打开 ↗」）访问 <code class="mono">{{ SESSION_URL }}</code> → ③ 将页面里的全部代码<strong>全选复制</strong>（电脑按 Ctrl+A 再按 Ctrl+C），验证卡密后粘贴提交并核对邮箱/手机号即可。
        </p>
        <div class="code-row">
          <div class="code-control" :class="{ invalid: errorMsg }">
            <svg class="ticket-icon" viewBox="0 0 24 24" aria-hidden="true">
              <path d="M3 5h18v4.5a2.5 2.5 0 0 0 0 5V19H3v-4.5a2.5 2.5 0 0 0 0-5V5Z"/>
              <path d="M15 5v2m0 4v2m0 4v2"/>
            </svg>
            <input id="redeem-code" ref="codeField" v-model="cdkInput" autocomplete="off"
              autocapitalize="characters" :spellcheck="false" placeholder="SE-XXXX-XXXX-XXXX-XXXX"
              :aria-invalid="Boolean(errorMsg)" :aria-describedby="errorMsg ? 'code-error' : 'code-hint'"
              :readonly="loading" @input="errorMsg = ''" />
            <button v-if="cdkInput && !loading" type="button" class="clear-code" aria-label="清空卡密" @click="clearCode">
              <svg viewBox="0 0 24 24" aria-hidden="true"><path d="m6 6 12 12M18 6 6 18"/></svg>
            </button>
          </div>
          <button type="submit" class="btn btn-primary verify-button" :disabled="loading" :aria-busy="loading">
            {{ loading ? '正在验证…' : '验证卡密并继续' }}
            <svg v-if="!loading" viewBox="0 0 24 24" aria-hidden="true"><path d="M4 12h15m-6-6 6 6-6 6"/></svg>
          </button>
        </div>
        <p v-if="errorMsg" id="code-error" role="alert" class="code-error">{{ errorMsg }}</p>
        <p id="code-hint" class="code-hint">
          <svg viewBox="0 0 24 24" aria-hidden="true">
            <path d="M12 2.5c2.8 1.9 5.6 2.8 8 3.2V12c0 4.5-3.8 7.8-8 9.7C7.8 19.8 4 16.5 4 12V5.7c2.4-.4 5.2-1.3 8-3.2Z"/>
            <path d="m8.7 12 2.2 2.2 4.6-4.8"/>
          </svg>
          全程无需账号密码，Session 临时凭证采用 AES-256-GCM 内存瞬态加密，充值完成瞬间自动覆写销毁。已使用的卡密输入后可直接查看兑换进度。
        </p>
      </form>
    </div>

    <!-- STEP 2: CREDENTIAL INPUT & PREFLIGHT -->
    <div v-if="step === 2 && previewData" class="card" style="border-radius: 0 0 16px 16px">
      <div style="display: flex; justify-content: space-between; align-items: center; margin-bottom: 14px; flex-wrap: wrap; gap: 8px">
        <div>
          <h2 class="card-title" style="margin-bottom: 4px">
            {{ previewData.product === 'grok' ? '第 2 步 · 提交 Grok 目标账号 sso 凭证' : '第 2 步 · 提交目标账号 Session 凭证' }}
          </h2>
          <div style="font-size: 13.5px; color: var(--text-muted)">
            套餐：<strong>{{ previewData.plan_label }}</strong> · 剩余预检次数：{{ previewData.preflight_remaining }} 次
          </div>
        </div>
        <button type="button" class="btn btn-ghost btn-sm" @click="resetFlow">更换卡密</button>
      </div>

      <div v-if="errorMsg" class="alert alert-danger" style="margin-bottom: 14px">{{ errorMsg }}</div>

      <div v-if="previewData.product === 'grok'" class="session-step-box">
        <div class="session-step-title">
          零基础 3 步获取 Grok 充值凭证（请使用电脑 Chrome / Edge 浏览器操作）：
        </div>
        <div style="font-size: 13px; color: var(--text); line-height: 1.75; margin-bottom: 10px">
          <strong>第 ① 步（登录官网）：</strong>在电脑浏览器打开 <a href="https://grok.com" target="_blank" rel="noopener noreferrer" class="help-link">https://grok.com ↗</a> 登录要充值的账号（<strong>强烈推荐直接选「Continue with X / 用推特账号登录」</strong>，充完 Grok 与推特小蓝钩直接同时到账；若用邮箱/Google 登录，充完去 grok.com 左下角头像 <code class="mono">Settings → Account</code> 点绑定 X 账号同样同步推特蓝标）。<br />
          <strong>第 ② 步（打开检查 → 应用 → 点 Cookie 下面的网址）：</strong>在已登录的 grok.com 页面按键盘 <code class="mono">F12</code>（或在网页空白处<strong>鼠标右键 → 点「检查」</strong>）→ 顶部菜单点 <strong>「应用」（英文 <code class="mono">Application</code>，没看到点顶部 <code class="mono">&gt;&gt;</code> 展开）</strong> → 左侧「存储空间」里点开 <strong>「Cookie」前面的小箭头</strong> → <strong>⚠️ 一定要再点击它正下方展开出来的第一行 <code class="mono">https://grok.com</code></strong>（注意：停在「Cookie」文件夹这一行右边是空白的，点它下面的 <code class="mono">https://grok.com</code> 右边才会出来表格！）。<br />
          <strong>第 ③ 步（复制 sso 的值）：</strong>在右侧表格「名称 / Name」列找到名字<strong>完全等于 <code class="mono">sso</code></strong> 的那一行（注意不要选错成 <code class="mono">sso-rw</code>），<strong>双击它右边的「值 / Value」那一格</strong>按 <code class="mono">Ctrl+C</code> 复制（整行复制系统也能自动识别提取），粘贴到下方大框即可！
        </div>
        <div style="display: flex; flex-wrap: wrap; align-items: center; gap: 8px">
          <a href="https://grok.com" target="_blank" rel="noopener noreferrer" class="btn btn-primary btn-sm">
            去电脑新窗口打开 grok.com ↗
          </a>
          <label class="btn btn-ghost btn-sm" style="cursor: pointer; border: 1px solid var(--border); background: var(--bg-card)">
            导入 .txt / .json
            <input type="file" accept=".json,.txt" style="display: none" @change="handleFileUpload" />
          </label>
        </div>
      </div>

      <div v-else class="session-step-box">
        <div class="session-step-title">
          第一步：点击下方按钮复制 Session 链接，去已登录 ChatGPT 的浏览器打开并【全选复制】页面内容
        </div>
        <div style="display: flex; flex-wrap: wrap; align-items: center; gap: 8px">
          <code class="mono session-url-code">{{ SESSION_URL }}</code>
          <button type="button" class="btn btn-primary btn-sm" @click="copySessionUrl">
            {{ sessionUrlCopied ? '✓ 已复制链接！去浏览器粘贴打开' : '📋 点击复制 Session 链接' }}
          </button>
          <a :href="SESSION_URL" target="_blank" rel="noopener noreferrer" class="btn btn-ghost btn-sm session-open-btn">
            直接新窗口打开 ↗
          </a>
          <label class="btn btn-ghost btn-sm" style="cursor: pointer; border: 1px solid var(--border); background: var(--bg-card)">
            导入 .json / .txt
            <input type="file" accept=".json,.txt" style="display: none" @change="handleFileUpload" />
          </label>
          <template v-if="allowSandbox">
            <button type="button" class="btn btn-ghost btn-sm" @click="fillSandboxDemo('normal')">沙盒正常</button>
            <button type="button" class="btn btn-ghost btn-sm" @click="fillSandboxDemo('3ds')">沙盒3DS</button>
          </template>
        </div>
      </div>

      <textarea
        v-model="sessionInput"
        class="textarea mono"
        rows="7"
        style="width: 100%"
        :placeholder="previewData.product === 'grok' ? '第二步：将 grok.com 中复制的 sso Cookie 值（或 sso=... 整串 Cookie）粘贴到这里...' : '第二步：将打开 https://chatgpt.com/api/auth/session 页面看到的所有文字全选复制，粘贴到这里...'"
        @input="step2Confirmed = false; errorMsg = ''"
      ></textarea>

      <div v-if="grokFieldCheck" style="margin-top: 10px; font-size: 13px">
        <span :style="{ color: grokFieldCheck.ok ? 'var(--success)' : 'var(--danger)' }">
          {{ grokFieldCheck.msg }}
        </span>
      </div>

      <div v-if="sessionFieldCheck" style="margin-top: 10px; font-size: 13px">
        <span v-if="!sessionFieldCheck.validJson" style="color: var(--danger)">JSON 内容未复制完整，请返回 Session 页面按 Ctrl+A 全选后重新复制</span>
        <span v-else-if="sessionFieldCheck.missing.length === 0" style="color: var(--success)">
          ✓ Session 凭证格式校验完整
        </span>
        <span v-else style="color: var(--warn)">
          提示：缺少部分可选字段 ({{ sessionFieldCheck.missing.join(', ') }})，仍可提交预检
        </span>
      </div>

      <div
        v-if="detectedLocalAccount"
        class="acct-confirm-card"
        style="margin-top: 14px"
      >
        <div class="acct-confirm-sub">已从您粘贴的 Session 中识别到充值账号（邮箱 / 手机号）：</div>
        <div class="mono acct-confirm-email">
          {{ detectedLocalAccount }}
        </div>
        <label class="acct-confirm-label">
          <input v-model="step2Confirmed" type="checkbox" style="width: 18px; height: 18px; accent-color: #2563eb; cursor: pointer" />
          <span>我已确认上方邮箱 / 手机号无误，确定充入该账号（充错账号无法退换）</span>
        </label>
      </div>

      <div style="margin-top: 18px; display: flex; justify-content: flex-end; gap: 12px">
        <button
          type="button"
          class="btn btn-primary"
          :disabled="loading || (Boolean(detectedLocalAccount) && !step2Confirmed)"
          @click="handlePreflight"
        >
          {{ loading ? '正在预检查号…' : '确认账号并执行预检' }}
        </button>
      </div>
    </div>

    <!-- STEP 3: PREFLIGHT SUMMARY & CONFIRM -->
    <div v-if="step === 3 && preflightData" class="card" style="border-radius: 0 0 16px 16px">
      <h2 class="card-title">第 3 步 · 核对预检结果并确认充值</h2>
      <p class="card-sub">{{ preflightData.vault_notice }}</p>

      <div v-if="errorMsg" class="alert alert-danger" style="margin-bottom: 14px">{{ errorMsg }}</div>

      <div class="grid-2" style="margin-bottom: 16px">
        <div class="step-box" style="background: var(--bg-input); border-radius: 12px; padding: 14px 16px">
          <div style="font-size: 12.5px; color: var(--text-muted)">兑换卡密 / 套餐</div>
          <div class="mono" style="color: var(--text); margin-top: 4px; font-weight: 600">{{ previewData.code }}</div>
          <div style="color: var(--primary); margin-top: 2px">{{ previewData.plan_label }}</div>
        </div>
        <div class="step-box" style="background: var(--bg-input); border-radius: 12px; padding: 14px 16px; border: 1.5px solid var(--primary)">
          <div style="font-size: 12.5px; color: var(--text-muted)">充值目标账号（邮箱 / 手机号）</div>
          <div class="mono" style="color: var(--primary); margin-top: 4px; font-weight: 800; font-size: 16.5px; word-break: break-all">{{ preflightData.account_email }}</div>
          <div style="margin-top: 2px">当前订阅状态：{{ preflightData.current_plan }}</div>
        </div>
      </div>

      <div class="acct-confirm-card" style="margin-bottom: 14px">
        <label class="acct-confirm-label">
          <input v-model="step3Confirmed" type="checkbox" style="width: 18px; height: 18px; accent-color: #2563eb; cursor: pointer" />
          <span>我已确认充值目标账号（{{ preflightData.account_email }}）准确无误，立即充入该账号</span>
        </label>
      </div>

      <div v-for="(w, idx) in preflightData.warnings || []" :key="idx" class="alert alert-warn" style="margin-bottom: 12px">
        {{ w.message }}
      </div>

      <div v-if="preflightData.subscription_recovery_required" class="alert alert-warn" style="margin-bottom: 12px">
        <strong>检测到旧订阅处于欠费宽限期 (Delinquent)：</strong>
        必须先清理旧卡的异常续费状态后才能开通新订阅。
        <div style="margin-top: 10px">
          <button type="button" class="btn btn-warn btn-sm" :disabled="loading" @click="handleRecoverDelinquent">
            {{ loading ? '正在清理旧订阅…' : '一键清理异常续费状态' }}
          </button>
        </div>
      </div>

      <div style="display: flex; justify-content: space-between; margin-top: 20px; gap: 12px">
        <button type="button" class="btn btn-ghost" style="border: 1px solid var(--border)" @click="step = 2">返回修改凭证</button>
        <button
          type="button"
          class="btn btn-primary"
          :disabled="loading || preflightData.subscription_recovery_required || !step3Confirmed"
          @click="handleConfirmRedeem"
        >
          {{ loading ? '正在入队…' : '确认无误，立即自动充值' }}
        </button>
      </div>
    </div>

    <!-- STEP 4: REAL-TIME PROGRESS & RESULT -->
    <div v-if="step === 4 && orderResult" class="card" style="border-radius: 0 0 16px 16px">
      <div style="display: flex; justify-content: space-between; align-items: flex-start; flex-wrap: wrap; gap: 10px">
        <div>
          <h2 class="card-title" style="margin-bottom: 4px">兑换执行进度</h2>
          <div class="mono" style="font-size: 13.5px; color: var(--text-muted)">
            卡密：{{ orderResult.cdk_code }} · 目标账号：{{ orderResult.account_email }}
          </div>
        </div>
        <div style="display: flex; gap: 8px; align-items: center">
          <span v-if="orderResult.credential_purged" class="badge badge-success">✓ 原始凭证已覆写销毁</span>
          <span
            class="badge"
            :class="{
              'badge-success': orderResult.status === 'completed',
              'badge-danger': ['declined', 'failed', 'cancelled'].includes(orderResult.status),
              'badge-warn': orderResult.status?.includes('review') || orderResult.stage === 'native_captcha',
              'badge-info': ['queued', 'processing', 'finalizing'].includes(orderResult.status),
            }"
          >
            {{
              orderResult.account_risk_blocked || orderResult.message?.includes('该账户已被风控')
                ? '该账户已被风控'
                : orderResult.status
            }}
          </span>
        </div>
      </div>

      <div
        class="alert"
        style="margin-top: 16px"
        :class="{
          'alert-success': orderResult.status === 'completed',
          'alert-danger': ['declined', 'failed', 'cancelled'].includes(orderResult.status),
          'alert-warn': orderResult.status?.includes('review') || orderResult.stage === 'native_captcha',
          'alert-info': ['queued', 'processing', 'finalizing'].includes(orderResult.status) && orderResult.stage !== 'native_captcha',
        }"
      >
        <div><strong>{{ orderResult.message }}</strong></div>
        <div
          v-if="orderResult.status === 'completed'"
          style="margin-top: 10px; padding-top: 10px; border-top: 1px dashed rgba(22, 163, 74, 0.35); font-size: 13px; line-height: 1.65"
        >
          <strong>💡 到账刷新必读：</strong>ChatGPT 网页端会缓存您充值前的旧登录状态（直接按 F5 刷新页面可能仍显示 Free）。请在 ChatGPT 左下角点击头像选择 <strong>「退出登录 (Log out)」后再重新登录一次</strong>，或打开 <code class="mono">Settings → Account</code> 即可看到已生效的会员权益与到期时间。
        </div>
        <div v-if="orderResult.stage === 'native_captcha'" style="margin-top: 12px">
          <div style="display: flex; align-items: center; gap: 12px; flex-wrap: wrap">
            <button
              type="button"
              class="btn btn-primary"
              :disabled="captchaDisabled || !orderResult.redemption_token"
              @click="startLiveOrSandboxCaptcha(orderResult.redemption_token)"
            >
              {{ captchaBusy ? '正在打开安全验证，请在弹窗中完成勾选…' : '立即完成安全验证 ↗' }}
            </button>
            <span v-if="captchaExpiresAt && !captchaTerminal" class="mono" style="font-size: 13px; font-weight: 600">
              {{
                captchaTimedOut
                  ? '验证已超时'
                  : `剩余有效时间 ${String(Math.floor(captchaRemainSec / 60)).padStart(2, '0')}:${String(captchaRemainSec % 60).padStart(2, '0')}`
              }}
            </span>
          </div>
          <div style="margin-top: 6px; font-size: 12.5px; color: var(--text-muted)">
            提示：若点击后未弹出验证码或一直在转圈，请先打开科学上网（梯子）后再点一次（未完成前不会消耗验证次数或卡密）。
          </div>
          <div v-if="captchaError" style="margin-top: 8px; color: var(--danger); font-size: 13px">
            {{ captchaError }}
          </div>
        </div>
      </div>

      <div style="display: grid; grid-template-columns: repeat(auto-fit, minmax(140px, 1fr)); gap: 10px; margin-top: 16px">
        <div
          v-for="(item, idx) in [
            { label: '1. 凭证安全核验', done: true },
            { label: '2. 提交官方开通', done: ['card', 'pay', 'native_captcha', 'done'].includes(orderResult.stage) || orderResult.status === 'completed' },
            { label: '3. 确认会员生效', done: orderResult.status === 'completed' },
            { label: '4. 关停续费·销毁凭证', done: Boolean(orderResult.credential_purged) || orderResult.status === 'completed' },
          ]"
          :key="idx"
          style="padding: 11px 13px; border-radius: 10px; background: var(--bg-input); border: 1px solid var(--border); font-size: 13px; display: flex; align-items: center; justify-content: space-between; gap: 8px"
        >
          <span :style="{ fontWeight: item.done ? 600 : 400, color: item.done ? 'var(--text)' : 'var(--text-muted)' }">{{ item.label }}</span>
          <span v-if="item.done" style="color: var(--success); font-weight: 700">✓</span>
          <span v-else style="color: var(--text-muted); font-size: 12px">…</span>
        </div>
      </div>

      <div style="margin-top: 18px; display: flex; gap: 10px; justify-content: flex-end">
        <router-link
          v-if="orderResult.status === 'completed'"
          :to="`/billing?cdk=${orderResult.cdk_code}`"
          class="btn btn-ghost"
          style="border: 1px solid var(--border)"
        >
          查看官方账单详情
        </router-link>
        <button
          v-if="isTerminalStatus(orderResult.status) || orderResult.status?.includes('review')"
          type="button"
          class="btn btn-primary"
          @click="resetFlow"
        >
          {{ orderResult.status?.includes('review') ? '返回兑换其他卡密' : '继续兑换下一张' }}
        </button>
      </div>
    </div>

    <section class="redeem-faq" aria-labelledby="faq-title">
      <h2 id="faq-title">常见问题</h2>
      <div>
        <details>
          <summary>如何获取兑换所需的 Session JSON 凭证？</summary>
          <p>全程无需提供账号密码，在已登录 ChatGPT 的浏览器打开 <code class="mono">https://chatgpt.com/api/auth/session</code>，将页面全部文字全选（Ctrl+A）复制（Ctrl+C）即可，详见 <router-link to="/session-guide">凭证获取指南</router-link>。</p>
        </details>
        <details>
          <summary>充值成功后下个月会自动扣费吗？</summary>
          <p>不会。订单扣款开通成功的瞬间，系统会自动关闭该订阅的下期自动续费，您当月完整的 30 天会员权益不受任何影响。</p>
        </details>
        <details>
          <summary>显示充值成功了，为什么刷新 ChatGPT 网页还是显示 Free？</summary>
          <p>这是因为 ChatGPT 浏览器端会缓存长达数天的旧登录凭证（Session JWT），仅按 F5 刷新网页不会重新签发会员状态。只需在 ChatGPT 左下角点击头像选择「退出登录 (Log out)」后重新登录一次，或打开 <code class="mono">Settings → Account</code> 即可立即看到新开通的 Plus / Pro 标识。</p>
        </details>
        <details>
          <summary>如何核对已兑换卡密的账单与到期时间？</summary>
          <p>随时可重新输入已使用的卡密查看兑换回执，或点击顶部 <router-link to="/billing">账单查询</router-link> 输入卡密查看官方账单与到期日期。</p>
        </details>
      </div>
    </section>

    <!-- STRIPE 3DS / NATIVE CAPTCHA PASSTHROUGH MODAL -->
    <div v-if="captchaModalOpen && captchaParams" class="modal-backdrop">
      <div class="modal-panel">
        <h3 style="margin: 0 0 8px 0">支付安全验证</h3>
        <p style="font-size: 13.5px; color: var(--text-muted); margin: 0 0 14px 0">
          官方支付通道要求完成本次订阅开通的安全确认。
        </p>
        <div class="step-box mono" style="margin-bottom: 16px; font-size: 12.5px">
          <div>剩余尝试次数: {{ captchaParams.attempts_left }} 次</div>
        </div>
        <div style="display: flex; justify-content: flex-end; gap: 10px">
          <button type="button" class="btn btn-danger btn-sm" :disabled="loading" @click="submitCaptchaDecision(false)">
            {{ allowSandbox ? '模拟验证失败' : '取消本次验证' }}
          </button>
          <button type="button" class="btn btn-success" :disabled="loading" @click="submitCaptchaDecision(true)">
            {{ loading ? '确认中…' : '完成 3DS 验证并放行扣款' }}
          </button>
        </div>
      </div>
    </div>
  </div>
</template>
