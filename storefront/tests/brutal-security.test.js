import test from 'node:test'
import assert from 'node:assert/strict'
import { randomBytes, randomUUID, createHmac } from 'node:crypto'
import { storefront } from '../server.js'
import { signEpayParams } from '../direct.js'
import { sealEnvelopeObject, tryOpenEnvelopeObject } from '../envelope.js'

const BSC_USDT = '0x55d398326f99059fF775485246999027B3197955'
const FAKE_TOKEN = '0x9999999999999999999999999999999999999999'

test('BRUTAL SECURITY & ANTI-COUPON-THEFT STRESS: double-spend races, fake tokens, 1-cent tamper, IDOR, SQLi, DoS & prod envelope wall', async (t) => {
  const partnerKey = 'dujiao_mall_primary'
  const partnerSecret = 'sec_brutal_' + randomBytes(16).toString('hex')
  const epayKey = 'epay_brutal_' + randomBytes(12).toString('hex')
  const merchantWallet = '0x1111111111111111111111111111111111111111'

  let issuedTotal = 0
  const issuedByIdem = new Map()
  let mockRpcLogs = []

  const mockFetch = async (url, init = {}) => {
    const u = String(url)
    if (u.endsWith('/api/v1/partner/cdk/issue')) {
      const ts = init.headers['X-Partner-Timestamp']
      const idem = init.headers['Idempotency-Key']
      const sig = init.headers['X-Partner-Signature']
      const expected = createHmac('sha256', partnerSecret).update(`${ts}\n${idem}\n${init.body}`).digest('hex')
      assert.equal(sig, expected)
      if (issuedByIdem.has(idem)) {
        return Response.json(issuedByIdem.get(idem), { status: 200 })
      }
      const body = JSON.parse(init.body)
      const codes = Array.from({ length: body.quantity }, () => {
        issuedTotal++
        return `SE-BRUT-${String(issuedTotal).padStart(4, '0')}-AAAA-BBBB`
      })
      const payload = { order_no: body.order_no, sku_code: body.sku_code, codes }
      issuedByIdem.set(idem, payload)
      return Response.json(payload, { status: 201 })
    }
    if (u.includes('xxx-bsc-rpc') || u.includes('bsc')) {
      const rpc = JSON.parse(init.body)
      if (rpc.method === 'eth_blockNumber') {
        return Response.json({ jsonrpc: '2.0', id: 1, result: '0x8509500' })
      }
      if (rpc.method === 'eth_getLogs') {
        const filter = rpc.params?.[0] || {}
        // Real BSC node filters by contract address! Ensure our query ONLY asks for official BSC_USDT!
        assert.equal(filter.address.toLowerCase(), BSC_USDT.toLowerCase(), 'Must query official BSC USDT contract only')
        const matching = mockRpcLogs.filter((l) => (l.address || BSC_USDT).toLowerCase() === filter.address.toLowerCase())
        return Response.json({ jsonrpc: '2.0', id: 1, result: matching })
      }
    }
    throw new Error('Unexpected upstream fetch: ' + u)
  }

  const srv = storefront({
    direct: true,
    verifyOptions: { key: randomBytes(32) },
    directOptions: { allowDevSimulate: false, fetchFn: mockFetch }
  })
  await new Promise((r) => srv.listen(0, '127.0.0.1', r))
  await new Promise((r) => srv.publicWeb.listen(0, '127.0.0.1', r))
  t.after(() => { srv.publicWeb.close(); srv.close() })

  const adminOrigin = 'http://127.0.0.1:' + srv.address().port
  const pubOrigin = 'http://127.0.0.1:' + srv.publicWeb.address().port

  // Setup owner admin on private loopback listener & configure gateway
  const setupRes = await fetch(adminOrigin + '/api/admin/setup', {
    method: 'POST',
    headers: { origin: adminOrigin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ password: 'OwnerStrongPassword#2026' })
  })
  assert.equal(setupRes.status, 200)
  const adminCookie = setupRes.headers.get('set-cookie').split(';')[0]

  const gwRes = await fetch(adminOrigin + '/api/admin/gateway', {
    method: 'POST',
    headers: { origin: adminOrigin, cookie: adminCookie, 'Content-Type': 'application/json' },
    body: JSON.stringify({
      cdkApiUrl: 'http://127.0.0.1:18080',
      cdkPublicUrl: 'https://cdk.xxx.example.com',
      partnerKey,
      partnerSecret,
      usdtEnabled: true,
      usdtNetwork: 'BEP20',
      usdtAddress: merchantWallet,
      usdtRateCny: 6.68,
      bscRpcUrl: 'https://xxx-bsc-rpc-1.example',
      epayEnabled: true,
      epayApiUrl: 'https://pay.example.com',
      epayPid: '8888',
      epayKey,
      alipayEnabled: true
    })
  })
  assert.equal(gwRes.status, 200)

  // Helper for public customer requests
  const pubPost = async (path, body, { cookie = '', ip = '203.0.113.10', seal = true } = {}) => {
    const rawBody = JSON.stringify(seal ? sealEnvelopeObject(body) : body)
    const res = await fetch(pubOrigin + path, {
      method: 'POST',
      headers: {
        ...(cookie ? { cookie } : {}),
        origin: 'https://xxx.example.com',
        'x-store-host': 'xxx.example.com',
        'x-store-client': ip,
        'X-Xl-Envelope': '1',
        'Content-Type': 'application/json'
      },
      body: rawBody
    })
    const json = await res.json().catch(() => ({}))
    return { status: res.status, headers: res.headers, data: tryOpenEnvelopeObject(json).opened }
  }
  const pubGet = async (path, { cookie = '', ip = '203.0.113.10' } = {}) => {
    const res = await fetch(pubOrigin + path, {
      headers: {
        ...(cookie ? { cookie } : {}),
        'x-store-host': 'xxx.example.com',
        'x-store-client': ip,
        'X-Xl-Envelope': '1'
      }
    })
    const json = await res.json().catch(() => ({}))
    return { status: res.status, data: tryOpenEnvelopeObject(json).opened }
  }

  // Register Victim A & Attacker B
  const regA = await pubPost('/api/register', { email: 'victim_a@example.com', password: 'VictimPassword123!' }, { ip: '198.51.100.1' })
  assert.equal(regA.status, 200)
  const cookieA = regA.headers.get('set-cookie').split(';')[0]

  const regB = await pubPost('/api/register', { email: 'attacker_b@example.com', password: 'AttackerPassword123!' }, { ip: '198.51.100.2' })
  assert.equal(regB.status, 200)
  const cookieB = regB.headers.get('set-cookie').split(';')[0]

  // =========================================================================
  // ATTACK 1: Price Tampering, Negative Qty, NaN, Duplicate Items, Zero-Cost
  // =========================================================================
  const tamperPayloads = [
    { intent: randomUUID(), items: [{ id: 2018, qty: 1 }], total: 1, method: 'usdt' },         // ¥0.01 for ¥980 Pro 200!
    { intent: randomUUID(), items: [{ id: 2015, qty: 0 }], total: 0, method: 'usdt' },         // 0 qty / 0 total
    { intent: randomUUID(), items: [{ id: 2015, qty: -2 }], total: -21400, method: 'usdt' },   // Negative qty
    { intent: randomUUID(), items: [{ id: 2015, qty: 1.5 }], total: 16050, method: 'usdt' },   // Fractional qty
    { intent: randomUUID(), items: [{ id: 2015, qty: 25 }], total: 267500, method: 'usdt' },   // Over 20 cap
    { intent: randomUUID(), items: [{ id: 2015, qty: 1 }, { id: 2015, qty: 1 }], total: 21400, method: 'usdt' }, // Duplicate SKU
    { intent: "'; DROP TABLE direct_orders;--", items: [{ id: 2015, qty: 1 }], total: 10700, method: 'usdt' }    // SQLi intent
  ]
  for (const bad of tamperPayloads) {
    const r = await pubPost('/api/orders', bad, { cookie: cookieB, ip: '198.51.100.2' })
    assert.ok([400, 409].includes(r.status), `Tampered order payload must be rejected, got ${r.status}: ${JSON.stringify(bad)}`)
  }
  assert.equal(issuedTotal, 0, 'Zero CDKs may be issued from tampered order requests')

  // =========================================================================
  // ATTACK 2: Fake Token Contract, Underpaid Amount, & Old Historical Tx Replay
  // =========================================================================
  const ordA = await pubPost('/api/orders', {
    intent: randomUUID(),
    items: [{ id: 2015, qty: 1 }],
    total: 10700,
    method: 'usdt'
  }, { cookie: cookieA, ip: '198.51.100.1' })
  assert.equal(ordA.status, 201)
  const targetMicroA = Math.round(Number(ordA.data.usdtDisplay) * 1e6)
  const exactWeiHex = '0x' + (BigInt(targetMicroA) * 1000000000000n).toString(16).padStart(64, '0')
  const underpaidWeiHex = '0x' + (BigInt(targetMicroA - 20000) * 1000000000000n).toString(16).padStart(64, '0') // -0.02 USDT (exceeds 0.01 Binance fee!)
  const oldTimestampHex = '0x' + Math.floor((ordA.data.created - 120_000) / 1000).toString(16) // 2 mins BEFORE order!
  const validTimestampHex = '0x' + Math.floor((ordA.data.created + 5_000) / 1000).toString(16)

  mockRpcLogs = [
    // 2a. Fake ERC20 token contract sending exact amount
    { address: FAKE_TOKEN, data: exactWeiHex, blockNumber: '0x85094f0', blockTimestamp: validTimestampHex, transactionHash: '0x' + '11'.repeat(32) },
    // 2b. Real USDT contract but underpaid by 0.02 USDT
    { address: BSC_USDT, data: underpaidWeiHex, blockNumber: '0x85094f1', blockTimestamp: validTimestampHex, transactionHash: '0x' + '22'.repeat(32) },
    // 2c. Real USDT contract with exact amount, but OLD block timestamp before order was created!
    { address: BSC_USDT, data: exactWeiHex, blockNumber: '0x8509400', blockTimestamp: oldTimestampHex, transactionHash: '0x' + '33'.repeat(32) }
  ]
  const pollSpoof = await pubGet(`/api/orders/${ordA.data.id}`, { cookie: cookieA, ip: '198.51.100.1' })
  assert.equal(pollSpoof.data.state, 'pending', 'Fake token, underpaid amount, and pre-order historical tx MUST all be rejected!')
  assert.equal(issuedTotal, 0)

  // =========================================================================
  // ATTACK 3: Cross-Account IDOR & Public Admin Route Escalation
  // =========================================================================
  // Attacker B tries to view or cancel Victim A's order
  assert.equal((await pubGet(`/api/orders/${ordA.data.id}`, { cookie: cookieB, ip: '198.51.100.2' })).status, 404)
  assert.equal((await pubPost(`/api/orders/${ordA.data.id}/cancel`, {}, { cookie: cookieB, ip: '198.51.100.2' })).status, 404)
  // Attacker B tries dev-pay in production mode -> 403 disabled!
  assert.equal((await pubPost(`/api/orders/${ordA.data.id}/dev-pay`, {}, { cookie: cookieA, ip: '198.51.100.1' })).status, 403)
  // Attacker B tries calling /admin and /api/admin/* on publicWeb (port 14188) AND with customer cookie on private port
  assert.equal((await pubGet('/admin', { cookie: cookieB })).status, 404)
  assert.equal((await pubGet('/api/admin/orders', { cookie: cookieB })).status, 404)
  assert.equal((await pubPost('/api/admin/fulfill', { id: ordA.data.id }, { cookie: cookieB })).status, 405)
  const privEscalation = await fetch(adminOrigin + '/api/admin/fulfill', {
    method: 'POST',
    headers: { origin: adminOrigin, cookie: cookieB, 'Content-Type': 'application/json' },
    body: JSON.stringify({ id: ordA.data.id })
  })
  assert.equal(privEscalation.status, 401, 'Customer cookie must NEVER authenticate on /api/admin/*')

  // =========================================================================
  // ATTACK 4: EPay 1-Cent Underpayment & Forged Callback Signature
  // =========================================================================
  const ordAlipay = await pubPost('/api/orders', {
    intent: randomUUID(),
    items: [{ id: 2018, qty: 1 }],
    total: 98000, // ¥980.00 Pro 200
    method: 'alipay'
  }, { cookie: cookieB, ip: '198.51.100.2' })
  assert.equal(ordAlipay.status, 201)

  // Valid MD5 signature, but attacker only paid ¥0.01 instead of ¥980.00!
  const oneCentCallback = {
    pid: '8888',
    out_trade_no: ordAlipay.data.id,
    trade_no: 'ALI_HACK_001',
    type: 'alipay',
    trade_status: 'TRADE_SUCCESS',
    money: '0.01'
  }
  oneCentCallback.sign = signEpayParams(oneCentCallback, epayKey)
  const underpayRes = await fetch(pubOrigin + '/api/pay/notify?' + new URLSearchParams(oneCentCallback))
  assert.equal(underpayRes.status, 403, '1-cent EPay callback against ¥980 order MUST be blocked with 403!')
  assert.equal(issuedTotal, 0)

  // =========================================================================
  // ATTACK 5: 25-Way Concurrent Poll Race on Valid USDT Payment (Anti-Double-Issue)
  // =========================================================================
  // Wait 2.6s so the 2.5s BSC logs cache refreshes cleanly, then post 1 genuine on-chain transfer for ordA
  await new Promise((r) => setTimeout(r, 2600))
  mockRpcLogs = [{
    address: BSC_USDT,
    data: exactWeiHex,
    blockNumber: '0x85094ff',
    blockTimestamp: validTimestampHex,
    transactionHash: '0x' + 'aa'.repeat(32)
  }]

  // Fire 25 concurrent polls at the exact same instant!
  const raceResults = await Promise.all(
    Array.from({ length: 25 }, () => pubGet(`/api/orders/${ordA.data.id}`, { cookie: cookieA, ip: '198.51.100.1' }))
  )
  for (const rr of raceResults) {
    assert.equal(rr.status, 200)
    assert.equal(rr.data.state, 'fulfilled')
    assert.equal(rr.data.codes.length, 1)
  }
  assert.equal(issuedTotal, 1, '25 concurrent polls on 1 paid order MUST mint strictly 1 CDK total!')

  // =========================================================================
  // ATTACK 6: Pending Order Pool Exhaustion DoS Guard (Max 3 Pending Per User/IP)
  // =========================================================================
  // Attacker B already has 1 pending order (ordAlipay). Opening 2 more succeeds (total 3), 4th MUST be blocked 429!
  assert.equal((await pubPost('/api/orders', { intent: randomUUID(), items: [{ id: 2015, qty: 1 }], total: 10700, method: 'usdt' }, { cookie: cookieB, ip: '198.51.100.2' })).status, 201)
  assert.equal((await pubPost('/api/orders', { intent: randomUUID(), items: [{ id: 2015, qty: 1 }], total: 10700, method: 'usdt' }, { cookie: cookieB, ip: '198.51.100.2' })).status, 201)
  const fourthPending = await pubPost('/api/orders', { intent: randomUUID(), items: [{ id: 2015, qty: 1 }], total: 10700, method: 'usdt' }, { cookie: cookieB, ip: '198.51.100.2' })
  assert.equal(fourthPending.status, 429, '4th concurrent unpaid order from same user/IP must be rate-limited 429')

  // =========================================================================
  // ATTACK 7: Production Plaintext Bot Wall (NODE_ENV=production rejects unsealed JSON)
  // =========================================================================
  const prevEnv = process.env.NODE_ENV
  process.env.NODE_ENV = 'production'
  try {
    const rawPlainBot = await pubPost('/api/login', { email: 'victim_a@example.com', password: 'VictimPassword123!' }, { ip: '198.51.100.99', seal: false })
    assert.equal(rawPlainBot.status, 400, 'Unsealed plaintext JSON bot POST in production must be rejected 400 at envelope layer')

    const sealedLegit = await pubPost('/api/login', { email: 'victim_a@example.com', password: 'VictimPassword123!' }, { ip: '198.51.100.99', seal: true })
    assert.equal(sealedLegit.status, 200, 'Sealed browser POST in production succeeds normally')
  } finally {
    process.env.NODE_ENV = prevEnv
  }

  // =========================================================================
  // ATTACK 8 & 9: Finite Stock Pending Reservation & Closed-Tab Background Auto-Sweep
  // =========================================================================
  // Set product 2016 (ChatGPT GO, ¥32.00) finite stock = 1
  const setStockRes = await fetch(adminOrigin + '/api/admin/update', {
    method: 'POST',
    headers: { origin: adminOrigin, cookie: adminCookie, 'Content-Type': 'application/json' },
    body: JSON.stringify({ id: 2016, price: 3200, visible: true, version: 0, stock: 1 })
  })
  assert.equal(setStockRes.status, 200)

  // Buyer A reserves the single finite unit (201)
  const ordFiniteA = await pubPost('/api/orders', {
    intent: randomUUID(),
    items: [{ id: 2016, qty: 1 }],
    total: 3200,
    method: 'usdt'
  }, { cookie: cookieA, ip: '198.51.100.1' })
  assert.equal(ordFiniteA.status, 201)

  // Register Buyer C and attempt to buy the same last unit while Buyer A's order is pending -> MUST be blocked 409!
  const regC = await pubPost('/api/register', { email: 'buyer_c@example.com', password: 'BuyerCPassword123!' }, { ip: '198.51.100.3' })
  assert.equal(regC.status, 200)
  const cookieC = regC.headers.get('set-cookie').split(';')[0]
  const ordFiniteC = await pubPost('/api/orders', {
    intent: randomUUID(),
    items: [{ id: 2016, qty: 1 }],
    total: 3200,
    method: 'usdt'
  }, { cookie: cookieC, ip: '198.51.100.3' })
  assert.equal(ordFiniteC.status, 409, 'Concurrent checkout on last reserved finite stock unit must be blocked 409!')

  // Simulate Buyer A transferring on-chain and CLOSING their browser tab (zero client polls on ordFiniteA!)
  // Start a dedicated background-sweep storefront on a fresh DB to verify closed-tab auto-fulfillment
  let sweepIssued = 0
  let sweepLogs = []
  const sweepSrv = storefront({
    direct: true,
    verifyOptions: { key: randomBytes(32) },
    directOptions: {
      allowDevSimulate: false,
      enableBackgroundSweep: true,
      sweepIntervalMs: 150,
      fetchFn: async (url, init = {}) => {
        const u = String(url)
        if (u.endsWith('/api/v1/partner/cdk/issue')) {
          sweepIssued++
          const b = JSON.parse(init.body)
          return Response.json({ order_no: b.order_no, sku_code: b.sku_code, codes: [`SE-SWP1-000${sweepIssued}-AAAA-BBBB`] }, { status: 201 })
        }
        if (u.includes('xxx-bsc-rpc') || u.includes('bsc')) {
          const rpc = JSON.parse(init.body)
          if (rpc.method === 'eth_blockNumber') return Response.json({ jsonrpc: '2.0', id: 1, result: '0x8509500' })
          if (rpc.method === 'eth_getLogs') return Response.json({ jsonrpc: '2.0', id: 1, result: sweepLogs })
        }
        throw new Error('Unexpected fetch: ' + u)
      }
    }
  })
  await new Promise((r) => sweepSrv.listen(0, '127.0.0.1', r))
  await new Promise((r) => sweepSrv.publicWeb.listen(0, '127.0.0.1', r))
  t.after(() => { sweepSrv.publicWeb.close(); sweepSrv.close() })

  const swAdm = 'http://127.0.0.1:' + sweepSrv.address().port
  const swPub = 'http://127.0.0.1:' + sweepSrv.publicWeb.address().port
  const swSetup = await fetch(swAdm + '/api/admin/setup', {
    method: 'POST',
    headers: { origin: swAdm, 'Content-Type': 'application/json' },
    body: JSON.stringify({ password: 'OwnerStrongPassword#2026' })
  })
  const swAdmCookie = swSetup.headers.get('set-cookie').split(';')[0]
  await fetch(swAdm + '/api/admin/gateway', {
    method: 'POST',
    headers: { origin: swAdm, cookie: swAdmCookie, 'Content-Type': 'application/json' },
    body: JSON.stringify({
      cdkApiUrl: 'http://127.0.0.1:18080',
      cdkPublicUrl: 'https://cdk.xxx.example.com',
      partnerKey,
      partnerSecret,
      usdtEnabled: true,
      usdtNetwork: 'BEP20',
      usdtAddress: merchantWallet,
      usdtRateCny: 6.68
    })
  })
  await fetch(swAdm + '/api/admin/update', {
    method: 'POST',
    headers: { origin: swAdm, cookie: swAdmCookie, 'Content-Type': 'application/json' },
    body: JSON.stringify({ id: 2016, price: 3200, visible: true, version: 0, stock: 1 })
  })
  const swReg = await fetch(swPub + '/api/register', {
    method: 'POST',
    headers: { host: '127.0.0.1:' + sweepSrv.publicWeb.address().port, origin: 'https://xxx.example.com', 'x-store-host': 'xxx.example.com', 'Content-Type': 'application/json' },
    body: JSON.stringify({ email: 'closedtab@example.com', password: 'ClosedTabPassword123!' })
  })
  const swCustCookie = swReg.headers.get('set-cookie').split(';')[0]
  const swOrdRes = await fetch(swPub + '/api/orders', {
    method: 'POST',
    headers: { host: '127.0.0.1:' + sweepSrv.publicWeb.address().port, origin: 'https://xxx.example.com', 'x-store-host': 'xxx.example.com', cookie: swCustCookie, 'Content-Type': 'application/json' },
    body: JSON.stringify({ intent: randomUUID(), items: [{ id: 2016, qty: 1 }], total: 3200, method: 'usdt' })
  })
  const swOrd = await swOrdRes.json()
  assert.equal(swOrdRes.status, 201)

  const finiteMicro = BigInt(Math.round(Number(swOrd.usdtDisplay) * 1e6))
  const finiteWeiHex = '0x' + (finiteMicro * 1000000000000n).toString(16)
  const finiteTsHex = '0x' + Math.floor(Date.now() / 1000).toString(16)
  sweepLogs = [{
    address: BSC_USDT,
    topics: [
      '0xddf252ad1be2c89b69c2b068fc378daa952ba7f163c4a11628f55a4df523b3ef',
      '0x0000000000000000000000001111111111111111111111111111111111111111',
      '0x000000000000000000000000' + merchantWallet.slice(2).toLowerCase()
    ],
    data: finiteWeiHex,
    blockNumber: '0x8509501',
    blockTimestamp: finiteTsHex,
    transactionHash: '0x' + 'cc'.repeat(32)
  }]

  // Wait up to 3.1s (covers 2.5s logs cache + 150ms sweep interval) WITHOUT any client poll on swOrd!
  await new Promise((r) => setTimeout(r, 3100))
  assert.equal(sweepIssued, 1, 'Background sweep must automatically mint CDK for closed-tab paid USDT order!')
  const swCatRes = await fetch(swPub + '/api/catalog', {
    headers: { host: '127.0.0.1:' + sweepSrv.publicWeb.address().port, 'x-store-host': 'xxx.example.com' }
  })
  const swCat = await swCatRes.json()
  const goProd = swCat.products.find((p) => p.id === 2016)
  assert.equal(goProd.stock, 0, 'Finite stock must auto-decrement to 0 after background fulfillment')
  assert.equal(goProd.available, false, 'Zero-stock product must immediately show unavailable')
})
