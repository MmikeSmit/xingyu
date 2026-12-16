import assert from 'node:assert/strict'
import http from 'node:http'
import { randomBytes, randomUUID } from 'node:crypto'
import { storefront } from './storefront/server.js'
import { signEpayParams } from './storefront/direct.js'

const GO_URL = process.env.AUDIT_GO_URL || 'http://127.0.0.1:18090'
const PARTNER_KEY = 'dujiao_mall_primary'
const PARTNER_SECRET = process.env.AUDIT_PARTNER_SECRET

// 1. Strict Financial Ledger Mock of XXXCard OpenAPI v1
let zovoWalletTotal = 500.00 // $500 initial deposit ($480 spendable after $20 reserve)
const ZOVO_RESERVE = 20.00
const OPEN_FEE = 1.50
let nextCardId = Math.floor(Date.now() / 100)
const activeCards = new Map() // id -> { id, vm_card_id, bin, balance, status }
let totalOpenFeesCharged = 0
let totalRechargeCalls = 0
let syncedRulesCount = 0

const zovoMockServer = http.createServer(async (req, res) => {
  const send = (code, obj) => {
    res.writeHead(code, { 'Content-Type': 'application/json' })
    res.end(JSON.stringify(obj))
  }
  if (req.headers['x-api-key'] !== 'sk_live_audit_key') {
    return send(401, { code: 401, error_code: 'INVALID_KEY', msg: 'bad key' })
  }

  let raw = ''
  for await (const chunk of req) raw += chunk
  const body = raw ? JSON.parse(raw) : {}

  if (req.method === 'GET' && req.url === '/openapi/v1/balance') {
    return send(200, {
      code: 0,
      msg: 'ok',
      data: {
        balance: Number(zovoWalletTotal.toFixed(2)),
        spendable_balance: Number(Math.max(0, zovoWalletTotal - ZOVO_RESERVE).toFixed(2)),
        account_reserve_amount: ZOVO_RESERVE,
        currency: 'USD'
      }
    })
  }

  if (req.method === 'POST' && req.url === '/openapi/v1/xxx-cards/open') {
    const spendable = zovoWalletTotal - ZOVO_RESERVE
    const needed = Number(body.init_amount) + OPEN_FEE
    if (spendable < needed) {
      return send(400, { code: 400, error_code: 'INSUFFICIENT_BALANCE', msg: '可用余额不足' })
    }
    zovoWalletTotal -= needed
    totalOpenFeesCharged += OPEN_FEE
    const id = ++nextCardId
    const pan = '537872' + String(id).slice(-10).padStart(10, '0')
    activeCards.set(String(id), {
      id,
      vm_card_id: 'vm_' + id,
      card_number: pan,
      balance: Number(body.init_amount),
      status: 'ACTIVE'
    })
    return send(200, {
      code: 0,
      msg: 'ok',
      data: {
        id,
        vm_card_id: 'vm_' + id,
        card_number: pan,
        cvv: '819',
        expire: '11/29',
        product_code: body.product_code,
        available_amount: Number(body.init_amount),
        status: 'ACTIVE'
      }
    })
  }

  if (req.method === 'POST' && req.url === '/openapi/v1/xxx-cards/recharge') {
    const card = activeCards.get(String(body.card_id))
    if (!card || card.status !== 'ACTIVE') {
      return send(400, { code: 400, error_code: 'CARD_NOT_PAYABLE', msg: '卡片不可充值' })
    }
    const amt = Number(body.amount)
    const spendable = zovoWalletTotal - ZOVO_RESERVE
    if (spendable < amt) {
      return send(400, { code: 400, error_code: 'INSUFFICIENT_BALANCE', msg: '可用余额不足' })
    }
    // 0% recharge fee on XXXCard!
    zovoWalletTotal -= amt
    card.balance = Number((card.balance + amt).toFixed(2))
    totalRechargeCalls++
    return send(200, { code: 0, msg: '充值成功' })
  }

  if (req.method === 'PUT' && req.url === '/openapi/v1/xxx-direct/card-rules') {
    syncedRulesCount++
    return send(200, { code: 0, msg: 'ok' })
  }

  const delMatch = req.url.match(/^\/openapi\/v1\/cards\/(\d+)$/)
  if (req.method === 'DELETE' && delMatch) {
    const card = activeCards.get(delMatch[1])
    if (card && card.status === 'ACTIVE') {
      // Refund remaining card balance back to wallet (0% fee, open_fee is non-refundable just like real XXXCard!)
      zovoWalletTotal += card.balance
      card.balance = 0
      card.status = 'DELETED'
      activeCards.delete(delMatch[1])
    }
    return send(202, { code: 0, data: { pending: true } })
  }

  return send(404, { code: 404, msg: 'not found' })
})

await new Promise((r) => zovoMockServer.listen(0, '127.0.0.1', r))
const zovoBaseUrl = `http://127.0.0.1:${zovoMockServer.address().port}/openapi/v1`

// Simulated BSC RPC state for Storefront USDT verification
let bscLogs = []
let bscBlockTimestampSec = Math.floor(Date.now() / 1000)

const epayKey = 'epay_audit_secret_key_2026'
const usdtWallet = '0x2222222222222222222222222222222222222222'

const storeFetch = async (url, init = {}) => {
  const u = String(url)
  if (u.includes('bsc-dataseed')) {
    const rpc = JSON.parse(init.body)
    if (rpc.method === 'eth_blockNumber') return Response.json({ jsonrpc: '2.0', id: 1, result: '0x2000' })
    if (rpc.method === 'eth_getLogs') return Response.json({ jsonrpc: '2.0', id: 1, result: bscLogs })
    if (rpc.method === 'eth_getBlockByNumber') {
      return Response.json({ jsonrpc: '2.0', id: 1, result: { timestamp: '0x' + bscBlockTimestampSec.toString(16) } })
    }
  }
  return fetch(url, init)
}

const storeSrv = storefront({
  direct: true,
  verifyOptions: { key: randomBytes(32) },
  directOptions: { allowDevSimulate: false, fetchFn: storeFetch }
})
await new Promise((r) => storeSrv.listen(0, '127.0.0.1', r))
const storeOrigin = `http://127.0.0.1:${storeSrv.address().port}`

try {
  console.log('▶ [准备] 登录 Go 核销站后台 (PostgreSQL 16 + Redis 7) 并切换到 XXXCard 账本驱动...')
  const adminLogin = await fetch(`${GO_URL}/api/v1/admin/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: 'admin', password: process.env.ADMIN_PASSWORD || 'Admin@2026!Secure' })
  }).then((r) => r.json())
  assert.ok(adminLogin.token, 'Go admin login must succeed')
  const goAdminHeaders = {
    'Content-Type': 'application/json',
    Authorization: `Bearer ${adminLogin.token}`,
    'X-CSRF-Token': adminLogin.csrf_token
  }

  // Enable xxxcard_openapi provider pointing to our strict XXXCard Ledger Server & route rules to it!
  const provList = await fetch(`${GO_URL}/api/v1/admin/cardplatform/providers`, { headers: goAdminHeaders }).then((r) => r.json())
  const zovoProv = provList.providers.find((p) => p.provider_code === 'xxxcard_openapi')
  await fetch(`${GO_URL}/api/v1/admin/cardplatform/providers/${zovoProv.id}`, {
    method: 'PUT',
    headers: goAdminHeaders,
    body: JSON.stringify({
      ...zovoProv,
      api_base_url: zovoBaseUrl,
      app_id: 'ak_audit',
      api_key_plain: 'sk_live_audit_key',
      enabled: true,
      priority: 1
    })
  })
  const rulesList = await fetch(`${GO_URL}/api/v1/admin/cardplatform/rules`, { headers: goAdminHeaders }).then((r) => r.json())
  for (const r of rulesList.items) {
    await fetch(`${GO_URL}/api/v1/admin/cardplatform/rules`, {
      method: 'POST',
      headers: goAdminHeaders,
      body: JSON.stringify({ ...r, provider_code: 'xxxcard_openapi' })
    })
  }

  // Configure controlled card-pool policy (Light=5, Pro20x=3, AutoCancelRenewal=true, CooldownSeconds=0 for rapid multi-order test)
  // and verify automatic sync to XXXCard PUT /openapi/v1/xxx-direct/card-rules!
  const poolInit = await fetch(`${GO_URL}/api/v1/admin/cardplatform/pool`, { headers: goAdminHeaders }).then((r) => r.json())
  await fetch(`${GO_URL}/api/v1/admin/cardplatform/pool/policy`, {
    method: 'PUT',
    headers: goAdminHeaders,
    body: JSON.stringify({
      ...poolInit.policy,
      enabled: true,
      light_max_uses: 5,
      pro20_max_uses: 3,
      cooldown_seconds: 0,
      auto_cancel_renewal: true
    })
  })
  assert.ok(syncedRulesCount >= 3, 'Card-pool rules (gpt/claude/grok) must sync to XXXCard PUT /xxx-direct/card-rules!')
  await fetch(`${GO_URL}/api/v1/admin/breaker/reset`, { method: 'POST', headers: goAdminHeaders, body: '{}' })
  await fetch(`${GO_URL}/api/v1/admin/cardplatform/pool/retire`, { method: 'POST', headers: goAdminHeaders, body: JSON.stringify({ all: true }) })

  // Rotate/fetch fresh Partner HMAC Secret from Go Admin API so the audit works cleanly on any existing PostgreSQL DB!
  const partnersList = await fetch(`${GO_URL}/api/v1/admin/partners`, { headers: goAdminHeaders }).then((r) => r.json())
  const primaryPartner = partnersList.items.find((p) => p.app_key === PARTNER_KEY)
  const rotated = await fetch(`${GO_URL}/api/v1/admin/partners/${primaryPartner.id}/rotate-secret`, {
    method: 'POST',
    headers: goAdminHeaders
  }).then((r) => r.json())
  const livePartnerSecret = rotated.app_secret_once
  assert.ok(livePartnerSecret, 'Partner HMAC secret rotation must succeed')

  // Setup Storefront Admin & link HMAC to live Go CDK Server
  const stSetup = await fetch(`${storeOrigin}/api/admin/setup`, {
    method: 'POST',
    headers: { origin: storeOrigin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ password: 'StoreOwnerStrongPass2026!' })
  })
  const stAdminCookie = stSetup.headers.get('set-cookie').split(';')[0]
  await fetch(`${storeOrigin}/api/admin/gateway`, {
    method: 'POST',
    headers: { origin: storeOrigin, cookie: stAdminCookie, 'Content-Type': 'application/json' },
    body: JSON.stringify({
      cdkApiUrl: GO_URL,
      cdkPublicUrl: GO_URL,
      partnerKey: PARTNER_KEY,
      partnerSecret: livePartnerSecret,
      usdtEnabled: true,
      usdtNetwork: 'BEP20',
      usdtAddress: usdtWallet,
      usdtRateCny: 6.68,
      epayEnabled: true,
      epayApiUrl: 'https://epay.test',
      epayPid: '8888',
      epayKey
    })
  })

  // =========================================================================
  // SCENARIO 8: Storefront Below-Cost Fat-Finger Guard
  // =========================================================================
  console.log('▶ [测试 1/8] 商城后台手误低价上架拦截（Pro 200 误填 ¥98.00 < 成本底线 ¥945.00）...')
  const badPriceRes = await fetch(`${storeOrigin}/api/admin/update`, {
    method: 'POST',
    headers: { origin: storeOrigin, cookie: stAdminCookie, 'Content-Type': 'application/json' },
    body: JSON.stringify({ id: 2018, price: 9800, visible: true, version: 0 })
  })
  assert.equal(badPriceRes.status, 400, 'Below-cost retail price must be blocked!')
  console.log('  ✔ 成功拦截亏本标价！')

  // =========================================================================
  // SCENARIO 1 & 4: Storefront USDT Order + Pre-Order Old Tx Block + Live Go CDK Issuance + 45m Tail Quarantine
  // =========================================================================
  console.log('▶ [测试 2/8] 商城 USDT 买卡 -> 拦截历史旧区块假入账 -> 真实入账秒发码 -> 尾数 45 分钟隔离防串单...')
  const buyerInit = await fetch(`${storeOrigin}/api/orders`)
  const buyerCookie = buyerInit.headers.get('set-cookie').split(';')[0]

  const ord1 = await fetch(`${storeOrigin}/api/orders`, {
    method: 'POST',
    headers: { origin: storeOrigin, cookie: buyerCookie, 'Content-Type': 'application/json' },
    body: JSON.stringify({ intent: randomUUID(), ids: [2016], total: 3200, method: 'usdt' }) // Egypt GO ¥32
  }).then((r) => r.json())

  const ord1Wei = '0x' + (BigInt(Math.round(Number(ord1.usdtDisplay) * 1e6)) * 1000000000000n).toString(16)

  // Attack 4a: Inject transfer whose block timestamp is 5 minutes BEFORE ord1 was created!
  bscBlockTimestampSec = Math.floor(ord1.created / 1000) - 300
  bscLogs = [{ transactionHash: '0x' + '1'.repeat(64), blockNumber: '0x1999', data: ord1Wei }]
  const prematurePoll = await fetch(`${storeOrigin}/api/orders/${ord1.id}`, { headers: { cookie: buyerCookie } }).then((r) => r.json())
  assert.equal(prematurePoll.state, 'pending', 'Historical transfer mined BEFORE order creation must NOT match!')

  // Legitimate on-chain transfer mined NOW
  bscBlockTimestampSec = Math.floor(Date.now() / 1000)
  const fulfilled1 = await fetch(`${storeOrigin}/api/orders/${ord1.id}`, { headers: { cookie: buyerCookie } }).then((r) => r.json())
  assert.equal(fulfilled1.state, 'fulfilled', 'Valid on-chain USDT transfer must fulfill order')
  const issuedGoCDK = fulfilled1.codes[0].code
  assert.match(issuedGoCDK, /^SE-[A-Z0-9]{4}-[A-Z0-9]{4}-[A-Z0-9]{4}-[A-Z0-9]{4}$/)

  // Verify 45-minute tail quarantine: new buyer ordering exact same ¥32 GO item MUST NOT get ord1's tail even after ord1 is fulfilled!
  const ordQuarantine = await fetch(`${storeOrigin}/api/orders`, {
    method: 'POST',
    headers: { origin: storeOrigin, cookie: buyerCookie, 'Content-Type': 'application/json' },
    body: JSON.stringify({ intent: randomUUID(), ids: [2016], total: 3200, method: 'usdt' })
  }).then((r) => r.json())
  assert.notEqual(ordQuarantine.usdtDisplay, ord1.usdtDisplay, '45-min tail quarantine must block immediate tail reuse!')
  await fetch(`${storeOrigin}/api/orders/${ordQuarantine.id}/cancel`, {
    method: 'POST',
    headers: { origin: storeOrigin, cookie: buyerCookie, 'Content-Type': 'application/json' },
    body: '{}'
  })
  console.log(`  ✔ 商城自动向 Go+Postgres 签发真卡密 ${issuedGoCDK}，旧区块伪造与尾数复用全部挡住！`)

  // =========================================================================
  // SCENARIO 3 & 4b: 15 Concurrent EPay Callbacks + ¥0.01 Underpayment Attack
  // =========================================================================
  console.log('▶ [测试 3/8] 支付宝/微信 ¥0.01 改价回调攻击 + 15 并发重复回调重放压测...')
  const epayOrd = await fetch(`${storeOrigin}/api/orders`, {
    method: 'POST',
    headers: { origin: storeOrigin, cookie: buyerCookie, 'Content-Type': 'application/json' },
    body: JSON.stringify({ intent: randomUUID(), ids: [2015], total: 10700, method: 'alipay' })
  }).then((r) => r.json())

  const underpay = { pid: '8888', out_trade_no: epayOrd.id, trade_no: 'ALI_FAKE', type: 'alipay', trade_status: 'TRADE_SUCCESS', money: '0.01' }
  underpay.sign = signEpayParams(underpay, epayKey)
  const underpayRes = await fetch(`${storeOrigin}/api/pay/notify?` + new URLSearchParams(underpay))
  assert.equal(underpayRes.status, 403, '¥0.01 underpayment must fail!')

  const realPay = { pid: '8888', out_trade_no: epayOrd.id, trade_no: 'ALI_REAL_01', type: 'alipay', trade_status: 'TRADE_SUCCESS', money: '107.00' }
  realPay.sign = signEpayParams(realPay, epayKey)
  const notifyUrl = `${storeOrigin}/api/pay/notify?` + new URLSearchParams(realPay)

  // Fire 15 concurrent webhook callbacks simultaneously!
  const notifyResponses = await Promise.all(Array.from({ length: 15 }, () => fetch(notifyUrl)))
  assert.ok(notifyResponses.every((r) => r.status === 200))
  const epayFinal = await fetch(`${storeOrigin}/api/orders/${epayOrd.id}`, { headers: { cookie: buyerCookie } }).then((r) => r.json())
  assert.equal(epayFinal.state, 'fulfilled')
  assert.equal(epayFinal.codes.length, 1, '15 concurrent callbacks must issue EXACTLY 1 CDK!')
  const plusCDK = epayFinal.codes[0].code
  console.log(`  ✔ ¥0.01 改价拦截成功，15 并发回调严格幂等只出 1 张卡 (${plusCDK})！`)

  // =========================================================================
  // SCENARIO 2: 20 Concurrent /redeem Double-Spend Attack on PostgreSQL 16 + Card Close Balance Sweep
  // =========================================================================
  console.log('▶ [测试 4/8] 20 线程同时并发抢兑同一张卡密 + XXXCard 完单自动 DELETE 销卡退余核账...')
  const devHdr = { 'Content-Type': 'application/json', 'X-Redemption-Device': 'audit-dev-main' }
  const prevGo = await fetch(`${GO_URL}/api/v1/public/cdk/preview`, {
    method: 'POST',
    headers: devHdr,
    body: JSON.stringify({ code: issuedGoCDK })
  }).then((r) => r.json())

  const pfGo = await fetch(`${GO_URL}/api/v1/public/cdk/preflight`, {
    method: 'POST',
    headers: devHdr,
    body: JSON.stringify({
      code: issuedGoCDK,
      redemption_token: prevGo.redemption_token,
      credential: { mode: 'session', session: JSON.stringify({ accessToken: 'tok_live_1', user: { email: 'buyer1@gmail.com' } }) }
    })
  }).then((r) => r.json())

  const walletBeforeRedeem = zovoWalletTotal
  // Fire 20 parallel /redeem requests with distinct client_request_ids on the SAME redemption_token!
  const raceRedeems = await Promise.all(
    Array.from({ length: 20 }, (_, idx) =>
      fetch(`${GO_URL}/api/v1/public/cdk/redeem`, {
        method: 'POST',
        headers: devHdr,
        body: JSON.stringify({
          redemption_token: prevGo.redemption_token,
          preflight_token: pfGo.preflight_token,
          client_request_id: `race-req-${idx}-${Date.now()}`
        })
      })
    )
  )
  const accepted202 = raceRedeems.filter((r) => r.status === 202).length
  const rejected409 = raceRedeems.filter((r) => r.status >= 400).length
  assert.equal(accepted202, 1, `Expected EXACTLY 1 accepted redeem out of 20 concurrent threads, got ${accepted202}`)
  assert.equal(rejected409, 19)

  // Wait for async pipeline completion
  let completedOrd = null
  let lastPoll4 = null
  for (let i = 0; i < 35; i++) {
    await new Promise((r) => setTimeout(r, 200))
    lastPoll4 = await fetch(`${GO_URL}/api/v1/public/cdk/result?token=${prevGo.redemption_token}`, { headers: devHdr }).then((r) => r.json())
    if (lastPoll4.order?.status === 'completed') {
      completedOrd = lastPoll4.order
      break
    }
  }
  assert.ok(completedOrd, `Order must complete on PostgreSQL + Redis + XXXCard, got: ${JSON.stringify(lastPoll4)}`)
  assert.equal(completedOrd.credential_purged, true, 'Raw session must be purged from Redis!')
  assert.equal(completedOrd.renewal_status, 'success', 'Completed order MUST immediately cancel auto-renewal (renewal_status=success)!')
  assert.equal(completedOrd.will_renew, false, 'will_renew MUST be false so OpenAI never triggers 30-day DTF decline!')
  assert.equal(completedOrd.card_reuse_seq, 1, 'First order on fresh pooled card must record reuse_seq=1')
  assert.equal(completedOrd.card_max_uses, 5, 'Light plan GO card must have max_uses=5')
  assert.equal(activeCards.size, 1, 'Pooled card after 1/5 uses stays active in controlled pool for remaining 4 uses!')
  console.log('  ✔ 20 并发抢兑仅放行 1 笔，扣款成功秒关自动续费 (renewal_status=success)，受控卡池处于 1/5 待复用状态！')

  // =========================================================================
  // SCENARIO 5: $1.50 Open-Card Fee Infinite Drain Attack + Reseller Swap Block
  // =========================================================================
  console.log('▶ [测试 5/8] 恶意买低价卡触发拒付企图无限烧 $1.50 开卡费 + 代理换卡套利拦截...')
  const prevDecline = await fetch(`${GO_URL}/api/v1/public/cdk/preview`, {
    method: 'POST',
    headers: devHdr,
    body: JSON.stringify({ code: plusCDK })
  }).then((r) => r.json())
  const pfDecline = await fetch(`${GO_URL}/api/v1/public/cdk/preflight`, {
    method: 'POST',
    headers: devHdr,
    body: JSON.stringify({
      code: plusCDK,
      redemption_token: prevDecline.redemption_token,
      credential: { mode: 'session', session: JSON.stringify({ accessToken: 'tok_bad', user: { email: 'bad@gmail.com' }, simulate_decline: true }) }
    })
  }).then((r) => r.json())

  await fetch(`${GO_URL}/api/v1/public/cdk/redeem`, {
    method: 'POST',
    headers: devHdr,
    body: JSON.stringify({
      redemption_token: prevDecline.redemption_token,
      preflight_token: pfDecline.preflight_token,
      client_request_id: `decline-req-${Date.now()}`
    })
  })

  let declinedOrd = null
  let lastPoll5 = null
  for (let i = 0; i < 35; i++) {
    await new Promise((r) => setTimeout(r, 200))
    lastPoll5 = await fetch(`${GO_URL}/api/v1/public/cdk/result?token=${prevDecline.redemption_token}`, { headers: devHdr }).then((r) => r.json())
    if (lastPoll5.order?.status === 'declined') {
      declinedOrd = lastPoll5.order
      break
    }
  }
  assert.ok(declinedOrd, `Simulated decline order must reach declined status, got: ${JSON.stringify(lastPoll5)}`)
  assert.equal(activeCards.size, 0, 'Declined card MUST also be immediately deleted to sweep loaded funds back!')

  // Attacker tries to re-preview/re-use the declined CDK to burn ANOTHER $1.50 open fee -> MUST FAIL!
  const retryDeclinedRes = await fetch(`${GO_URL}/api/v1/public/cdk/preview`, {
    method: 'POST',
    headers: devHdr,
    body: JSON.stringify({ code: plusCDK })
  })
  // Wait: preview on status == 'failed'!! Let's check what HandleCDKPreview currently does when cdk.Status == 'failed'!
  assert.equal(retryDeclinedRes.status, 409, 'Declined CDK must jump to existing order (409) instead of issuing new preview token!')

  // Reseller tries to auto-swap this CDK (which already spent 1 * $1.50 card open fee) -> MUST BE BLOCKED (409)!
  const swapSpentRes = await fetch(`${GO_URL}/api/v1/public/cdk/exchange`, {
    method: 'POST',
    headers: devHdr,
    body: JSON.stringify({
      app_key: PARTNER_KEY,
      password: 'PartnerSwap@2026',
      code: plusCDK
    })
  })
  assert.equal(swapSpentRes.status, 409, 'Reseller swap on a CDK that already burned a card-open fee MUST be blocked!')
  console.log('  ✔ 代理无限换废卡烧开卡费攻击已被 409 拦截！')

  // =========================================================================
  // SCENARIO 6: Fat-Finger Cost Config Over-Funding Guard
  // =========================================================================
  console.log('▶ [测试 6/8] 后台汇率手误放大 100 倍防超额充卡熔断测试 ($13,904 > $30 安全上限)...')
  const costsRes = await fetch(`${GO_URL}/api/v1/admin/costs`, { headers: goAdminHeaders }).then((r) => r.json())
  const plusCost = costsRes.items.find((c) => c.sku_code === 'plus-ph')
  await fetch(`${GO_URL}/api/v1/admin/costs/${plusCost.id}`, {
    method: 'PUT',
    headers: goAdminHeaders,
    body: JSON.stringify({ ...plusCost, net_billing_local: 891964 }) // 100x typo!
  })

  const genTypo = await fetch(`${GO_URL}/api/v1/admin/cdkeys/generate`, {
    method: 'POST',
    headers: goAdminHeaders,
    body: JSON.stringify({ sku_code: 'plus-ph', quantity: 1 })
  }).then((r) => r.json())
  const typoCDK = genTypo.codes[0]

  const feesBeforeTypo = totalOpenFeesCharged
  const prevTypo = await fetch(`${GO_URL}/api/v1/public/cdk/preview`, { method: 'POST', headers: devHdr, body: JSON.stringify({ code: typoCDK }) }).then((r) => r.json())
  const pfTypo = await fetch(`${GO_URL}/api/v1/public/cdk/preflight`, {
    method: 'POST',
    headers: devHdr,
    body: JSON.stringify({
      code: typoCDK,
      redemption_token: prevTypo.redemption_token,
      credential: { mode: 'session', session: JSON.stringify({ accessToken: 'tok_ok', user: { email: 'ok@gmail.com' } }) }
    })
  }).then((r) => r.json())
  await fetch(`${GO_URL}/api/v1/public/cdk/redeem`, {
    method: 'POST',
    headers: devHdr,
    body: JSON.stringify({ redemption_token: prevTypo.redemption_token, preflight_token: pfTypo.preflight_token, client_request_id: `typo-req-${Date.now()}` })
  })

  let typoParked = null
  for (let i = 0; i < 20; i++) {
    await new Promise((r) => setTimeout(r, 200))
    const poll = await fetch(`${GO_URL}/api/v1/public/cdk/result?token=${prevTypo.redemption_token}`, { headers: devHdr }).then((r) => r.json())
    if (poll.order?.status === 'card_open_review') {
      typoParked = poll.order
      break
    }
  }
  assert.ok(typoParked, '100x cost typo MUST park order in card_open_review before calling XXXCard!')
  assert.equal(totalOpenFeesCharged, feesBeforeTypo, 'ZERO dollars spent on XXXCard when sanity ceiling trips!')
  // Restore normal cost config
  await fetch(`${GO_URL}/api/v1/admin/costs/${plusCost.id}`, {
    method: 'PUT',
    headers: goAdminHeaders,
    body: JSON.stringify({ ...plusCost, net_billing_local: 891.96 })
  })
  console.log('  ✔ 100 倍手误金额在调卡台前被安全上限拦截，XXXCard 0 扣款！')

  // =========================================================================
  // SCENARIO 7: XXXCard §6.18.5a Controlled 5-Use (Plus) & 3-Use (Pro 200) Reuse + Instant Cancel-Renewal
  // =========================================================================
  console.log('▶ [测试 7/9] XXXCard §6.18.5a 受控限次复用压测：5 笔 Plus 共用 1 卡满 5 次自动销卡 + 3 笔 Pro 200 共用 1 卡满 3 次自动销卡...')
  const openFeesBeforePoolTest = totalOpenFeesCharged
  const rechargesBeforePoolTest = totalRechargeCalls

  // Helper to redeem a CDK and wait for completion
  const redeemAndWait = async (cdkCode, emailIdx) => {
    const dev = { 'Content-Type': 'application/json', 'X-Redemption-Device': `pool-dev-${emailIdx}` }
    const pv = await fetch(`${GO_URL}/api/v1/public/cdk/preview`, { method: 'POST', headers: dev, body: JSON.stringify({ code: cdkCode }) }).then((r) => r.json())
    const pf = await fetch(`${GO_URL}/api/v1/public/cdk/preflight`, {
      method: 'POST',
      headers: dev,
      body: JSON.stringify({
        code: cdkCode,
        redemption_token: pv.redemption_token,
        credential: { mode: 'session', session: JSON.stringify({ accessToken: `tok_pool_${emailIdx}`, user: { email: `user${emailIdx}@gmail.com` } }) }
      })
    }).then((r) => r.json())
    const rd = await fetch(`${GO_URL}/api/v1/public/cdk/redeem`, {
      method: 'POST',
      headers: dev,
      body: JSON.stringify({ redemption_token: pv.redemption_token, preflight_token: pf.preflight_token, client_request_id: `pool-ord-${emailIdx}-${Date.now()}` })
    })
    assert.equal(rd.status, 202)
    for (let k = 0; k < 40; k++) {
      await new Promise((r) => setTimeout(r, 150))
      const poll = await fetch(`${GO_URL}/api/v1/public/cdk/result?token=${pv.redemption_token}`, { headers: dev }).then((r) => r.json())
      if (poll.order?.status === 'completed') return poll.order
    }
    throw new Error(`Order for ${cdkCode} did not complete in time`)
  }

  // Generate 5 Plus CDKs and redeem sequentially: must open ONLY 1 card ($1.50 total = $0.30/order), recharge 4 times at 0% fee, and auto-DELETE on #5!
  const genPlus5 = await fetch(`${GO_URL}/api/v1/admin/cdkeys/generate`, {
    method: 'POST',
    headers: goAdminHeaders,
    body: JSON.stringify({ product: 'chatgpt', plan_type: 'plus', plan_label: 'ChatGPT Plus (菲区)', plan_flow: 'standard', region: 'PH', quantity: 5 })
  }).then((r) => r.json())

  const plusOrders = []
  for (let i = 0; i < 5; i++) {
    plusOrders.push(await redeemAndWait(genPlus5.codes[i], 100 + i))
  }
  assert.equal(totalOpenFeesCharged - openFeesBeforePoolTest, OPEN_FEE, '5 Plus orders MUST open ONLY 1 card ($1.50 total = $0.30/order)!')
  assert.ok(totalRechargeCalls - rechargesBeforePoolTest >= 4, 'Subsequent Plus orders MUST use 0% POST /xxx-cards/recharge!')
  assert.deepEqual(plusOrders.map((o) => o.card_reuse_seq), [1, 2, 3, 4, 5], 'Card reuse sequence must track 1/5 -> 5/5!')
  assert.ok(plusOrders.every((o) => o.card_last_four === plusOrders[0].card_last_four), 'All 5 Plus orders must share the same pooled card!')
  assert.ok(plusOrders.every((o) => o.renewal_status === 'success' && o.will_renew === false), 'Every Plus order must auto-cancel renewal!')
  assert.equal(activeCards.size, 0, 'Immediately upon 5/5 completion, pooled card MUST auto-DELETE and sweep residual USD to wallet!')

  // Generate 3 Pro 200 (pro_20x) CDKs (adjust wallet balance up to $1000 so 3 * $140 fits easily!)
  zovoWalletTotal += 500.00
  const openFeesBeforePro = totalOpenFeesCharged
  const genPro3 = await fetch(`${GO_URL}/api/v1/admin/cdkeys/generate`, {
    method: 'POST',
    headers: goAdminHeaders,
    body: JSON.stringify({ product: 'chatgpt', plan_type: 'pro_20x', plan_label: 'ChatGPT Pro 200 (菲区)', plan_flow: 'standard', region: 'PH', quantity: 3 })
  }).then((r) => r.json())

  const proOrders = []
  for (let i = 0; i < 3; i++) {
    proOrders.push(await redeemAndWait(genPro3.codes[i], 200 + i))
  }
  assert.equal(totalOpenFeesCharged - openFeesBeforePro, OPEN_FEE, '3 Pro 200 orders MUST open ONLY 1 card ($1.50 total = $0.50/order)!')
  assert.deepEqual(proOrders.map((o) => o.card_reuse_seq), [1, 2, 3], 'Pro 200 card reuse sequence must strictly cap at 1/3 -> 3/3!')
  assert.ok(proOrders.every((o) => o.card_max_uses === 3 && o.renewal_status === 'success' && o.will_renew === false))
  assert.equal(activeCards.size, 0, 'Immediately upon 3/3 Pro 200 completion, pooled card MUST auto-DELETE and sweep residual USD to wallet!')
  console.log('  ✔ 5 单 Plus 共用 1 卡 ($0.30/单) 满 5 次秒销卡、3 单 Pro 200 共用 1 卡 ($0.50/单) 满 3 次秒销卡、全单自动秒关续费验证通过！')

  // =========================================================================
  // FINAL XXXCARD WALLET RECONCILIATION AUDIT
  // =========================================================================
  console.log('▶ [测试 8 & 9/9] 最终 XXXCard 资金总账核对 (零孤儿卡、零悬空余额)...')
  // Sweep any idle cards if present
  await fetch(`${GO_URL}/api/v1/admin/cardplatform/pool/retire`, {
    method: 'POST',
    headers: goAdminHeaders,
    body: JSON.stringify({ all: true })
  })
  assert.equal(activeCards.size, 0, 'ZERO active/orphaned virtual cards may remain open!')
  const expectedWallet = Number((1000.00 - totalOpenFeesCharged).toFixed(2))
  assert.equal(Number(zovoWalletTotal.toFixed(2)), expectedWallet, 'Every single loaded cent must reconcile back to XXXCard wallet!')
  console.log(`  ✔ 资金总账 100% 严丝合缝！累计完成 9 笔核销订单仅消耗 $${totalOpenFeesCharged.toFixed(2)} 开卡费，所有卡内预充余款全部零损耗退回钱包 ($${zovoWalletTotal.toFixed(2)})，孤儿卡数 = 0！`)
  console.log('\n🎉 ALL FULL-PIPELINE FINANCIAL & SECURITY AUDITS PASSED!')
} finally {
  storeSrv.close()
  zovoMockServer.close()
}
