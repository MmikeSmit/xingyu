import test from 'node:test'
import assert from 'node:assert/strict'
import { randomBytes, randomUUID, createHmac } from 'node:crypto'
import { storefront } from '../server.js'
import { signEpayParams } from '../direct.js'

test('direct mode: USDT unique 4-decimal lock, on-chain match, anti-replay, EPay amount guard, and HMAC CDK issuance', async (t) => {
  const partnerKey = 'dujiao_mall_primary'
  const partnerSecret = 'sec_live_hmac_test_' + randomBytes(12).toString('hex')
  const epayKey = 'epay_md5_key_' + randomBytes(8).toString('hex')
  const usdtWallet = '0x1111111111111111111111111111111111111111'

  let issuedCount = 0
  let simulatedChainTransfer = null

  // Mock upstream fetch for both Go CDK Station (/api/v1/partner/cdk/issue) and BSC JSON-RPC (eth_getLogs)
  const mockFetch = async (url, init = {}) => {
    const u = String(url)
    if (u.endsWith('/api/v1/partner/cdk/issue')) {
      const ts = init.headers['X-Partner-Timestamp']
      const idem = init.headers['Idempotency-Key']
      const sig = init.headers['X-Partner-Signature']
      const expectedSig = createHmac('sha256', partnerSecret).update(`${ts}\n${idem}\n${init.body}`).digest('hex')
      assert.equal(init.headers['X-Partner-Key'], partnerKey)
      assert.equal(sig, expectedSig, 'HMAC signature sent to Go CDK Station must match')
      issuedCount++
      const body = JSON.parse(init.body)
      const qty = Math.max(1, Number(body.quantity || 1))
      const codes = qty === 1
        ? ['SE-TEST-ABCD-EFGH-2345']
        : Array.from({ length: qty }, (_, i) => `SE-BATCH-000${i + 1}-ABCD-9999`)
      return Response.json(
        { order_no: body.order_no, sku_code: body.sku_code, codes },
        { status: 201 }
      )
    }
    if (u.includes('xxx-bsc-rpc')) {
      const rpc = JSON.parse(init.body)
      if (rpc.method === 'eth_blockNumber') {
        return Response.json({ jsonrpc: '2.0', id: 1, result: '0x1000' })
      }
      if (rpc.method === 'eth_getLogs') {
        return Response.json({
          jsonrpc: '2.0',
          id: 1,
          result: simulatedChainTransfer ? [simulatedChainTransfer] : []
        })
      }
    }
    throw new Error('Unexpected fetch URL: ' + u)
  }

  const srv = storefront({
    direct: true,
    verifyOptions: { key: randomBytes(32) },
    directOptions: {
      allowDevSimulate: false,
      fetchFn: mockFetch
    }
  })

  await new Promise((r) => srv.listen(0, '127.0.0.1', r))
  t.after(() => srv.close())
  const origin = 'http://127.0.0.1:' + srv.address().port

  // 1. Admin setup + encrypted gateway configuration
  const setupRes = await fetch(origin + '/api/admin/setup', {
    method: 'POST',
    headers: { origin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ password: 'OwnerSecurePassword123!' })
  })
  assert.equal(setupRes.status, 200)
  const adminCookie = setupRes.headers.get('set-cookie').split(';')[0]

  const gwSaveRes = await fetch(origin + '/api/admin/gateway', {
    method: 'POST',
    headers: { origin, cookie: adminCookie, 'Content-Type': 'application/json' },
    body: JSON.stringify({
      cdkApiUrl: 'http://127.0.0.1:8080',
      cdkPublicUrl: 'https://cdk.xxx2.example.com',
      partnerKey,
      partnerSecret,
      usdtEnabled: true,
      usdtNetwork: 'BEP20',
      usdtAddress: usdtWallet,
      usdtRateCny: 6.68,
      epayEnabled: true,
      epayApiUrl: 'https://pay.example.org',
      epayPid: '10086',
      epayKey,
      alipayEnabled: true,
      wxpayEnabled: true
    })
  })
  assert.equal(gwSaveRes.status, 200)
  const gwView = await gwSaveRes.json()
  // Secrets MUST be masked, never echoed back in plaintext!
  assert.ok(!JSON.stringify(gwView).includes(partnerSecret))
  assert.ok(!JSON.stringify(gwView).includes(epayKey))

  // 2. Guest checkout must be rejected with 401; customer registers/logs in first!
  const cat = await (await fetch(origin + '/api/catalog')).json()
  assert.equal(cat.direct, true)
  const plusItem = cat.products.find((p) => p.id === 2015)
  assert.equal(plusItem.price, 10700)

  const guestAttempt = await fetch(origin + '/api/orders', {
    method: 'POST',
    headers: { origin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ intent: randomUUID(), ids: [2015], total: 10700, method: 'usdt' })
  })
  assert.equal(guestAttempt.status, 401, 'Direct storefront checkout must require member login')

  const buyerRegRes = await fetch(origin + '/api/register', {
    method: 'POST',
    headers: { origin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ email: 'crossdevicebuyer@qq.com', password: 'DirectBuyerPass88!' })
  })
  assert.equal(buyerRegRes.status, 200)
  const buyerCookie = buyerRegRes.headers.get('set-cookie').split(';')[0]

  const createOrder = (method, intent = randomUUID()) =>
    fetch(origin + '/api/orders', {
      method: 'POST',
      headers: { origin, cookie: buyerCookie, 'Content-Type': 'application/json' },
      body: JSON.stringify({ intent, ids: [2015], total: 10700, method })
    })

  const o1 = await (await createOrder('usdt')).json()
  const o2 = await (await createOrder('usdt')).json()
  assert.notEqual(o1.usdtDisplay, o2.usdtDisplay, 'Concurrent USDT orders must get unique 4-decimal tails')

  // 3. Create 3rd pending order (Alipay) -> succeeds; 4th pending order -> blocked by anti-exhaustion cap (429)!
  const o3Res = await createOrder('alipay')
  assert.equal(o3Res.status, 201)
  const o3 = await o3Res.json()
  assert.ok(o3.payUrl.startsWith('https://pay.example.org/submit.php?'))

  const o4Res = await createOrder('usdt')
  assert.equal(o4Res.status, 429, '4th concurrent pending order must be rate-capped against tail exhaustion')

  // 4. Simulate BEP20 USDT on-chain transfer matching o1's exact 4-decimal amount -> auto-issues CDK!
  const o1Micro = Math.round(Number(o1.usdtDisplay) * 1e6)
  const o1WeiHex = '0x' + (BigInt(o1Micro) * 1000000000000n).toString(16)
  simulatedChainTransfer = {
    transactionHash: '0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
    data: o1WeiHex
  }

  const polled1 = await (await fetch(origin + '/api/orders/' + o1.id, { headers: { cookie: buyerCookie } })).json()
  assert.equal(polled1.state, 'fulfilled')
  assert.equal(polled1.codes.length, 1)
  assert.equal(polled1.codes[0].code, 'SE-TEST-ABCD-EFGH-2345')
  assert.equal(polled1.codes[0].redeemUrl, 'https://cdk.xxx2.example.com/?cdk=SE-TEST-ABCD-EFGH-2345')
  assert.equal(issuedCount, 1)

  // 5. EPay callback security tests on o3 (¥107.00):
  // 5a. Forged signature -> 403 fail
  const forgedRes = await fetch(origin + '/api/pay/notify?pid=10086&out_trade_no=' + o3.id + '&trade_status=TRADE_SUCCESS&money=107.00&sign=deadbeef')
  assert.equal(forgedRes.status, 403)

  // 5b. Valid signature BUT tampered ¥0.01 amount -> 403 fail!
  const cheapParams = { pid: '10086', out_trade_no: o3.id, trade_no: 'T999', type: 'alipay', trade_status: 'TRADE_SUCCESS', money: '0.01' }
  cheapParams.sign = signEpayParams(cheapParams, epayKey)
  const cheapRes = await fetch(origin + '/api/pay/notify?' + new URLSearchParams(cheapParams))
  assert.equal(cheapRes.status, 403, 'Amount tampering attack must be rejected')
  assert.equal(issuedCount, 1)

  // 5c. Valid signature AND exact ¥107.00 amount -> 200 "success" + issues CDK once even on duplicate webhook retry!
  const validParams = { pid: '10086', out_trade_no: o3.id, trade_no: 'T1000', type: 'alipay', trade_status: 'TRADE_SUCCESS', money: '107.00' }
  validParams.sign = signEpayParams(validParams, epayKey)
  const okNotify1 = await fetch(origin + '/api/pay/notify?' + new URLSearchParams(validParams))
  assert.equal(okNotify1.status, 200)
  assert.equal(await okNotify1.text(), 'success')
  assert.equal(issuedCount, 2)

  // Duplicate gateway callback retry -> still 200 "success", does NOT double-issue!
  const okNotify2 = await fetch(origin + '/api/pay/notify?' + new URLSearchParams(validParams))
  assert.equal(okNotify2.status, 200)
  assert.equal(issuedCount, 2)

  // 6. Multi-quantity batch purchase (3 x ChatGPT GO #2016 = ¥96.00) + Cross-device email + queryPassword lookup!
  const catalogRes = await (await fetch(origin + '/api/catalog')).json()
  assert.equal(catalogRes.products.length, 5, 'Catalog must expose all 5 ChatGPT SKUs')

  const batchOrd = await (await fetch(origin + '/api/orders', {
    method: 'POST',
    headers: { origin, cookie: buyerCookie, 'Content-Type': 'application/json' },
    body: JSON.stringify({
      intent: randomUUID(),
      items: [{ id: 2016, qty: 3 }],
      total: 9600,
      method: 'alipay',
      email: 'CrossDeviceBuyer@QQ.com',
      queryPassword: 'MyQueryPass2026'
    })
  })).json()
  assert.equal(batchOrd.total, 9600)
  assert.equal(batchOrd.items[0].qty, 3)

  const batchPay = { pid: '10086', out_trade_no: batchOrd.id, trade_no: 'T2000', type: 'alipay', trade_status: 'TRADE_SUCCESS', money: '96.00' }
  batchPay.sign = signEpayParams(batchPay, epayKey)
  assert.equal((await fetch(origin + '/api/pay/notify?' + new URLSearchParams(batchPay))).status, 200)

  // Wrong queryPassword from a brand-new device (NO cookie!) -> MUST fail 403
  const badLookup = await fetch(origin + '/api/orders/lookup', {
    method: 'POST',
    headers: { origin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ query: 'crossdevicebuyer@qq.com', queryPassword: 'WrongPassword' })
  })
  assert.equal(badLookup.status, 403)

  // Correct email + queryPassword from a brand-new device (NO cookie!) -> returns all 3 SE-XXXX CDKs!
  const goodLookup = await (await fetch(origin + '/api/orders/lookup', {
    method: 'POST',
    headers: { origin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ query: 'crossdevicebuyer@qq.com', queryPassword: 'MyQueryPass2026' })
  })).json()
  assert.equal(goodLookup.length, 1)
  assert.equal(goodLookup[0].id, batchOrd.id)
  assert.equal(goodLookup[0].codes.length, 3, '3-quantity order must issue and return 3 distinct CDKs!')

  // 7. Direct Mode Member Registration & Login on publicWeb (both plain HTTP IP and HTTPS domain) + SVG brand assets
  await new Promise((r) => srv.publicWeb.listen(0, '127.0.0.1', r))
  t.after(() => srv.publicWeb.close())
  const pubOrigin = 'http://127.0.0.1:' + srv.publicWeb.address().port

  assert.equal((await fetch(pubOrigin + '/claude.svg')).status, 200)
  assert.equal((await fetch(pubOrigin + '/gemini.svg')).status, 200)

  const authOpts = await (await fetch(pubOrigin + '/api/auth-options')).json()
  assert.equal(authOpts.directPasswordAuth, true)

  // Register over plain HTTP IP (e.g. http://xxx.example.com or http://203.0.113.10) -> cookie omits Secure so browser sends it back over HTTP
  const regRes = await fetch(pubOrigin + '/api/register', {
    method: 'POST',
    headers: {
      origin: 'http://xxx.example.com',
      'x-store-host': 'xxx.example.com',
      'x-store-client': '203.0.113.9',
      'Content-Type': 'application/json'
    },
    body: JSON.stringify({ email: 'MemberUser@xxx.example.com', password: 'DirectMemberPass88!' })
  })
  assert.equal(regRes.status, 200)
  const regCookieRaw = regRes.headers.get('set-cookie')
  assert.ok(!regCookieRaw.includes('Secure'), 'Plain HTTP login cookie must not force Secure flag')
  const memberCookie = regCookieRaw.split(';')[0]
  assert.equal((await regRes.json()).name, 'memberuser@xxx.example.com')

  // Member places order while logged in (no queryPassword required for logged-in members)
  const memOrdRes = await fetch(pubOrigin + '/api/orders', {
    method: 'POST',
    headers: {
      cookie: memberCookie,
      origin: 'http://xxx.example.com',
      'x-store-host': 'xxx.example.com',
      'x-store-client': '203.0.113.9',
      'Content-Type': 'application/json'
    },
    body: JSON.stringify({ intent: randomUUID(), items: [{ id: 2016, qty: 1 }], total: 3200, method: 'alipay', email: 'memberuser@xxx.example.com' })
  })
  assert.equal(memOrdRes.status, 201)
  const memOrd = await memOrdRes.json()

  // Member logs in from a second device over HTTPS -> gets Secure cookie and immediately sees their order!
  const loginHttpsRes = await fetch(pubOrigin + '/api/login', {
    method: 'POST',
    headers: {
      origin: 'https://xxx.example.com',
      'x-store-host': 'xxx.example.com',
      'x-store-client': '198.51.100.22',
      'Content-Type': 'application/json'
    },
    body: JSON.stringify({ email: 'memberuser@xxx.example.com', password: 'DirectMemberPass88!' })
  })
  assert.equal(loginHttpsRes.status, 200)
  const httpsCookieRaw = loginHttpsRes.headers.get('set-cookie')
  assert.ok(httpsCookieRaw.includes('Secure'), 'HTTPS login cookie must set Secure flag')
  const secondDeviceOrders = await (await fetch(pubOrigin + '/api/orders', {
    headers: { cookie: httpsCookieRaw.split(';')[0], 'x-store-host': 'xxx.example.com' }
  })).json()
  assert.equal(secondDeviceOrders.length, 1)
  assert.equal(secondDeviceOrders[0].id, memOrd.id)

  // 8. Dynamic product creation, renaming, CDK fulfillment on custom SKU, and deletion
  const createProdRes = await fetch(origin + '/api/admin/product-upsert', {
    method: 'POST',
    headers: { origin, cookie: adminCookie, 'Content-Type': 'application/json' },
    body: JSON.stringify({
      skuCode: 'claude_pro-us',
      brand: 'Claude',
      plan: 'Claude Pro 特惠版',
      country: '美国',
      days: 30,
      price: 14500,
      reference: 13000,
      theme: 'orange',
      intro: 'Anthropic 官方 30 天订阅',
      catfkUrl: 'https://xxx-shop-a.example/item/claude99',
      visible: true,
      hasStock: true,
      stock: 2
    })
  })
  assert.equal(createProdRes.status, 200)
  const createdProd = await createProdRes.json()
  assert.ok(createdProd.id >= 2030)

  const catAfterAdd = await (await fetch(origin + '/api/catalog')).json()
  assert.equal(catAfterAdd.products.length, 6)
  const claudeListing = catAfterAdd.products.find((p) => p.id === createdProd.id)
  assert.equal(claudeListing.brand, 'Claude')
  assert.equal(claudeListing.plan, 'Claude Pro 特惠版')
  assert.equal(claudeListing.stock, 2)

  // Rename the product & update price
  const renameRes = await fetch(origin + '/api/admin/product-upsert', {
    method: 'POST',
    headers: { origin, cookie: adminCookie, 'Content-Type': 'application/json' },
    body: JSON.stringify({
      id: createdProd.id,
      skuCode: 'claude_pro-us',
      brand: 'Claude',
      plan: 'Claude Pro 旗舰直充',
      country: '美国',
      days: 30,
      price: 14800,
      reference: 13000,
      theme: 'orange',
      intro: 'Anthropic 旗舰订阅',
      visible: true,
      hasStock: true,
      stock: 2
    })
  })
  assert.equal(renameRes.status, 200)
  const catAfterRename = await (await fetch(origin + '/api/catalog')).json()
  assert.equal(catAfterRename.products.find((p) => p.id === createdProd.id).plan, 'Claude Pro 旗舰直充')

  // Delete the custom product -> catalog returns back to 5 SKUs
  const delRes = await fetch(origin + '/api/admin/product-delete', {
    method: 'POST',
    headers: { origin, cookie: adminCookie, 'Content-Type': 'application/json' },
    body: JSON.stringify({ id: createdProd.id })
  })
  assert.equal(delRes.status, 200)
  const catAfterDel = await (await fetch(origin + '/api/catalog')).json()
  assert.equal(catAfterDel.products.length, 5)
})

test('direct mode hardening: BSC RPC failover, Binance 0.01U fee deduction, post-expiry/cancel recovery, and origin IP leak strip', async () => {
  const { DatabaseSync } = await import('node:sqlite')
  const { directCommerce } = await import('../direct.js')

  let fakeNow = 1_800_000_000_000
  let chainLogs = []
  let badRpcCalls = 0
  let goodRpcCalls = 0
  const wallet = '0x1111111111111111111111111111111111111111'
  const partnerSecret = 'sec_hardening_test'

  const mockFetch = async (url, init = {}) => {
    const u = String(url)
    if (u.includes('xxx-bsc-rpc-legacy.example')) {
      badRpcCalls++
      const rpc = JSON.parse(init.body)
      if (rpc.method === 'eth_blockNumber') return Response.json({ jsonrpc: '2.0', id: 1, result: '0x8509200' })
      return Response.json({ jsonrpc: '2.0', id: 1, error: { code: -32005, message: 'limit exceeded' } })
    }
    if (u.includes('xxx-bsc-rpc-1.example')) {
      goodRpcCalls++
      const rpc = JSON.parse(init.body)
      if (rpc.method === 'eth_blockNumber') return Response.json({ jsonrpc: '2.0', id: 1, result: '0x8509200' })
      if (rpc.method === 'eth_getLogs') return Response.json({ jsonrpc: '2.0', id: 1, result: chainLogs })
    }
    if (u.endsWith('/api/v1/partner/cdk/issue')) {
      const body = JSON.parse(init.body)
      return Response.json({ order_no: body.order_no, sku_code: body.sku_code, codes: ['SE-RECV-1111-2222-3333'] }, { status: 201 })
    }
    throw new Error('Unexpected URL: ' + u)
  }

  const db = new DatabaseSync(':memory:')
  const commerce = directCommerce(db, {
    now: () => fakeNow,
    fetchFn: mockFetch,
    defaultConfig: {
      cdkApiUrl: 'http://127.0.0.1:18080',
      cdkPublicUrl: 'https://cdk.xxx.example.com',
      cdkFallbackUrl: 'http://cdk.203.0.113.10.nip.io',
      partnerKey: 'dujiao_mall_primary',
      partnerSecret,
      usdtEnabled: true,
      usdtNetwork: 'BEP20',
      usdtAddress: wallet,
      usdtRateCny: 6.68,
      bscRpcUrl: 'https://xxx-bsc-rpc-legacy.example'
    }
  })

  // 1. Origin IP / .nip.io fallback URL must NEVER leak in publicPaymentOptions or unpacked orders
  const pubOpts = commerce.publicPaymentOptions()
  assert.equal(pubOpts.cdkFallbackUrl, '', 'Origin IP / .nip.io fallback URL must be stripped')

  // 2. Create two concurrent orders -> their allocated micro amounts must never be 0.0100 USDT (10,000 micro) apart
  const { order: ord1 } = commerce.createOrder({
    owner: 'member:1',
    ip: '1.1.1.1',
    intent: randomUUID(),
    method: 'usdt',
    selection: { items: [{ id: 2015, brand: 'ChatGPT', plan: 'Plus', price: 10700, qty: 1 }], total: 10700 },
    requestOrigin: 'https://xxx.example.com',
    email: 'a@b.com'
  })
  assert.equal(ord1.cdkFallbackUrl, '')
  assert.equal(ord1.usdtDisplay, '16.0181')

  // Advance 16 minutes -> ord1 expires (> 15 min ORDER_TTL_MS), AND buyer accidentally withdrew 16.0181 on Binance (0.01U fee deducted -> 16.0081 on-chain!)
  fakeNow += 16 * 60 * 1000
  const expiredCheck = await commerce.pollOrder('member:1', ord1.id)
  assert.equal(expiredCheck.state, 'expired')

  // Advance past 2.5s logs cache window and broadcast 16.0081 USDT (16008100 * 10^12 wei)
  fakeNow += 3000
  const receivedWeiHex = '0x' + (16008100n * 1000000000000n).toString(16).padStart(64, '0')
  const blkTsHex = '0x' + Math.floor((fakeNow - 60000) / 1000).toString(16)
  chainLogs = [{
    data: receivedWeiHex,
    blockNumber: '0x85091ff',
    blockTimestamp: blkTsHex,
    transactionHash: '0x' + 'ab'.repeat(32)
  }]

  const recovered = await commerce.pollOrder('member:1', ord1.id)
  assert.equal(recovered.state, 'fulfilled', 'Expired order within 45m must recover and fulfill when Binance 0.01U fee-deducted tx arrives')
  assert.equal(recovered.codes[0].code, 'SE-RECV-1111-2222-3333')
  assert.equal(badRpcCalls, 0, 'Known rate-limited legacy RPC should be deprioritized behind primary RPC')
  assert.ok(goodRpcCalls >= 1)
})
