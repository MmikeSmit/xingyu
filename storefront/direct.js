import {
  randomBytes,
  createHash,
  createHmac,
  createCipheriv,
  createDecipheriv,
  scryptSync,
  timingSafeEqual
} from 'node:crypto'

const BSC_USDT_CONTRACT = '0x55d398326f99059fF775485246999027B3197955'
const TRANSFER_TOPIC = '0xddf252ad1be2c89b69c2b068fc378daa952ba7f163c4a11628f55a4df523b3ef'
const TRON_USDT_CONTRACT = 'TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t'
const ORDER_TTL_MS = 15 * 60 * 1000
const TAIL_QUARANTINE_MS = 45 * 60 * 1000 // Quarantine 4-decimal USDT tails for 45 mins (> 30-min RPC window) to prevent late-transfer cross-order collision!

const DEFAULT_CATFK_ITEMS = {
  '2015': 'https://xxx-shop-a.example/item/XXX1', // ChatGPT Plus (云猫自营)
  '2017': 'https://xxx-shop-a.example/item/XXX2', // ChatGPT Pro 100 (云猫自营)
  '2018': 'https://xxx-shop-a.example/item/XXX3', // ChatGPT Pro 200 (云猫自营)
  '2019': 'https://xxx-shop-a.example/item/XXX4', // ChatGPT Pro 500 (云猫自营)
  '2016': 'https://xxx-shop-a.example/item/XXX5'  // ChatGPT GO (云猫自营)
}

const DEFAULT_J16688_ITEMS = {
  '2015': 'https://xxx-shop-b.example/goods/GXXX1', // ChatGPT Plus (16688自营)
  '2017': 'https://xxx-shop-b.example/goods/GXXX2', // ChatGPT Pro 100 (16688自营)
  '2018': 'https://xxx-shop-b.example/goods/GXXX3', // ChatGPT Pro 200 (16688自营)
  '2019': 'https://xxx-shop-b.example/shop/XXX',    // ChatGPT Pro 500 (16688店铺主页)
  '2016': 'https://xxx-shop-b.example/goods/GXXX4'  // ChatGPT GO (16688自营)
}

// Self-operated direct catalog mapped 1:1 to our hardened Go CDK Redemption Station SKUs
export const directListings = [
  { id: 2015, skuCode: 'plus-ph', brand: 'ChatGPT', plan: 'Plus', country: '菲律宾', days: 30, price: 10700, reference: 9750, theme: 'mint', intro: '日常问答、写作与学习，官方直充自动关续费，付款秒发 SE- 兑换码' },
  { id: 2017, skuCode: 'pro_5x-cl', brand: 'ChatGPT', plan: 'Pro 100', edition: '5x', country: '智利', days: 30, price: 58500, reference: 57100, theme: 'blue', intro: '适合频繁编程和长文分析，5 倍高阶配额，30 天官方订阅' },
  { id: 2018, skuCode: 'pro_20x-ph', brand: 'ChatGPT', plan: 'Pro 200', edition: '20x', country: '菲律宾', days: 30, price: 98000, reference: 94500, theme: 'purple', intro: '适合高频深度推理与 Codex 开发，20 倍满血配额，30 天官方订阅' },
  { id: 2019, skuCode: 'pro_50x-cl', brand: 'ChatGPT', plan: 'Pro 500', edition: '50x', country: '智利', days: 30, price: 310000, reference: 278200, theme: 'purple', intro: '旗舰级 50 倍超大配额（pro_50x），适合极高强度研发团队与重度调用' },
  { id: 2016, skuCode: 'go-eg', brand: 'ChatGPT', plan: 'GO', country: '埃及', days: 30, price: 3200, reference: 2950, theme: 'orange', intro: '轻量使用与日常入门体验，30 天官方订阅' }
]

export function quoteDirectSelection(products, payload = {}) {
  let normalizedReq = []
  if (Array.isArray(payload.items) && payload.items.length > 0) {
    normalizedReq = payload.items.map((it) => ({
      id: Number(it?.id),
      qty: Number(it?.qty ?? 1)
    }))
  } else if (Array.isArray(payload.ids) && payload.ids.length > 0) {
    normalizedReq = payload.ids.map((id) => ({ id: Number(id), qty: 1 }))
  } else {
    throw new Error('请选择要购买的商品')
  }

  if (normalizedReq.length > 20) throw new Error('单笔订单商品种类超出上限')
  const seen = new Set()
  let totalQty = 0
  let totalFen = 0
  const items = []

  for (const entry of normalizedReq) {
    if (!Number.isInteger(entry.id) || seen.has(entry.id)) throw new Error('商品选择重复或无效')
    if (!Number.isInteger(entry.qty) || entry.qty < 1 || entry.qty > 20) {
      throw new Error('单个套餐单次购买数量需在 1 ~ 20 张之间')
    }
    seen.add(entry.id)
    totalQty += entry.qty
    if (totalQty > 20) throw new Error('单笔订单最多同时购买 20 张卡密，大额批卡请分批下单')

    const prod = products.find((p) => p.id === entry.id && p.available)
    if (!prod) throw new Error('部分商品已下架或暂时缺货，请刷新后重试')
    if (Number.isInteger(prod.stock) && entry.qty > prod.stock) {
      throw new Error(`${prod.brand} ${prod.plan} 当前剩余库存仅 ${prod.stock} 张，请调整购买数量`)
    }
    const subtotal = prod.price * entry.qty
    totalFen += subtotal
    items.push({
      id: prod.id,
      brand: prod.brand,
      plan: prod.plan,
      country: prod.country,
      price: prod.price,
      days: prod.days,
      qty: entry.qty,
      subtotal
    })
  }

  if (payload.total !== totalFen) throw new Error('商品价格已更新，请重新确认订单总额')
  return { items, total: totalFen, totalQty }
}

export async function directOffers() {
  return directListings.map(({ skuCode, ...item }) => ({
    ...item,
    eligible: true,
    reason: '自动发码'
  }))
}

function md5Hex(input) {
  return createHash('md5').update(input, 'utf8').digest('hex')
}

function hmacSha256Hex(secret, input) {
  return createHmac('sha256', secret).update(input, 'utf8').digest('hex')
}

function safeEqualHex(a, b) {
  if (typeof a !== 'string' || typeof b !== 'string') return false
  const normA = a.trim().toLowerCase()
  const normB = b.trim().toLowerCase()
  if (normA.length !== normB.length || normA.length === 0) return false
  return timingSafeEqual(Buffer.from(normA, 'utf8'), Buffer.from(normB, 'utf8'))
}

// Compute standard EPay (易支付/聚合支付) MD5 signature over sorted non-empty params excluding sign & sign_type
export function signEpayParams(params, merchantKey) {
  const canonical = Object.keys(params)
    .filter((k) => k !== 'sign' && k !== 'sign_type' && params[k] !== '' && params[k] != null)
    .sort()
    .map((k) => `${k}=${params[k]}`)
    .join('&')
  return md5Hex(canonical + merchantKey)
}

export function directCommerce(db, {
  sealKey,
  allowDevSimulate = false,
  enableBackgroundSweep = false,
  sweepIntervalMs = 15000,
  fetchFn = fetch,
  now = Date.now,
  defaultConfig = {}
} = {}) {
  const masterKey = Buffer.isBuffer(sealKey) && sealKey.length === 32 ? sealKey : randomBytes(32)

  db.exec(`
    CREATE TABLE IF NOT EXISTS gateway_settings(
      id INTEGER PRIMARY KEY CHECK(id=1),
      sealed BLOB NOT NULL
    );
    CREATE TABLE IF NOT EXISTS sku_stock(
      sku INTEGER PRIMARY KEY,
      stock INTEGER
    );
    CREATE TABLE IF NOT EXISTS direct_orders(
      id TEXT PRIMARY KEY,
      owner TEXT NOT NULL,
      ip TEXT NOT NULL,
      intent TEXT NOT NULL,
      method TEXT NOT NULL,
      created INTEGER NOT NULL,
      expires INTEGER NOT NULL,
      paid_at INTEGER,
      fulfilled_at INTEGER,
      state TEXT NOT NULL,
      total INTEGER NOT NULL,
      usdt_network TEXT,
      usdt_address TEXT,
      usdt_micro INTEGER,
      usdt_display TEXT,
      pay_url TEXT,
      tx_hash TEXT UNIQUE,
      snapshot TEXT NOT NULL,
      codes_json TEXT,
      last_error TEXT,
      UNIQUE(owner, intent)
    );
    CREATE INDEX IF NOT EXISTS idx_direct_owner ON direct_orders(owner, created DESC);
    CREATE INDEX IF NOT EXISTS idx_direct_state ON direct_orders(state, expires);
    CREATE TABLE IF NOT EXISTS direct_products (
      id INTEGER PRIMARY KEY,
      sku_code TEXT NOT NULL,
      brand TEXT NOT NULL,
      plan TEXT NOT NULL,
      edition TEXT NOT NULL DEFAULT '',
      country TEXT NOT NULL DEFAULT '',
      days INTEGER NOT NULL DEFAULT 30,
      price INTEGER NOT NULL,
      reference INTEGER NOT NULL DEFAULT 100,
      theme TEXT NOT NULL DEFAULT 'blue',
      intro TEXT NOT NULL DEFAULT '',
      sort_order INTEGER NOT NULL DEFAULT 100,
      deleted INTEGER NOT NULL DEFAULT 0,
      updated_at INTEGER NOT NULL
    );
  `)
  try { db.exec('ALTER TABLE direct_orders ADD COLUMN buyer_email TEXT') } catch {}
  try { db.exec('ALTER TABLE direct_orders ADD COLUMN query_pwd_hash TEXT') } catch {}
  try { db.exec('CREATE INDEX IF NOT EXISTS idx_direct_email ON direct_orders(buyer_email, created DESC)') } catch {}
  try { db.exec("ALTER TABLE direct_products ADD COLUMN detail_text TEXT NOT NULL DEFAULT ''") } catch {}
  try { db.exec("ALTER TABLE direct_products ADD COLUMN confirm_terms TEXT NOT NULL DEFAULT ''") } catch {}

  const existingProdCount = db.prepare('SELECT count(*) AS n FROM direct_products').get().n
  if (existingProdCount === 0) {
    const seedStmt = db.prepare(`
      INSERT INTO direct_products(id, sku_code, brand, plan, edition, country, days, price, reference, theme, intro, sort_order, deleted, updated_at)
      VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?)
    `)
    directListings.forEach((item, idx) => {
      seedStmt.run(
        item.id,
        item.skuCode,
        item.brand,
        item.plan,
        item.edition || '',
        item.country || '',
        item.days || 30,
        item.price,
        item.reference || 100,
        item.theme || 'blue',
        item.intro || '',
        (idx + 1) * 10,
        now()
      )
    })
  }

  function listActiveDefs() {
    return db.prepare('SELECT * FROM direct_products WHERE deleted = 0 ORDER BY sort_order ASC, id ASC').all().map((r) => ({
      id: Number(r.id),
      skuCode: r.sku_code,
      brand: r.brand,
      plan: r.plan,
      ...(r.edition ? { edition: r.edition } : {}),
      country: r.country || '',
      days: Number(r.days || 30),
      price: Number(r.price),
      reference: Number(r.reference || 100),
      theme: r.theme || 'blue',
      intro: r.intro || '',
      detailText: r.detail_text || '',
      confirmTerms: r.confirm_terms || '',
      sortOrder: Number(r.sort_order || 100)
    }))
  }

  const lookupFailures = new Map() // ip -> number[] timestamps

  function hashQueryPassword(pwd) {
    const salt = randomBytes(16).toString('hex')
    const derived = scryptSync(pwd, salt, 32).toString('hex')
    return `${salt}:${derived}`
  }

  function verifyQueryPassword(pwd, stored) {
    if (!pwd || !stored || typeof stored !== 'string' || !stored.includes(':')) return false
    const [salt, hexHash] = stored.split(':')
    if (!salt || !hexHash || hexHash.length !== 64) return false
    const derived = scryptSync(pwd, salt, 32)
    return timingSafeEqual(derived, Buffer.from(hexHash, 'hex'))
  }

  const baseDefaults = {
    cdkApiUrl: process.env.CDK_API_URL || 'http://127.0.0.1:8080',
    cdkPublicUrl: process.env.CDK_PUBLIC_URL || 'http://127.0.0.1:8080',
    cdkFallbackUrl: process.env.CDK_FALLBACK_URL || '',
    partnerKey: process.env.CDK_PARTNER_KEY || 'dujiao_mall_primary',
    partnerSecret: process.env.CDK_PARTNER_SECRET || '',

    usdtEnabled: true,
    usdtNetwork: process.env.USDT_NETWORK || 'BEP20', // BEP20 or TRC20
    usdtAddress: process.env.USDT_ADDRESS || '',
    usdtRateCny: Number(process.env.USDT_RATE_CNY || 6.68),
    bscRpcUrl: process.env.BSC_RPC_URL || 'https://xxx-bsc-rpc-1.example',
    tronApiUrl: process.env.TRON_API_URL || 'https://xxx-tron-rpc.example',

    epayEnabled: Boolean(process.env.EPAY_API_URL),
    epayApiUrl: process.env.EPAY_API_URL || '',
    epayPid: process.env.EPAY_PID || '',
    epayKey: process.env.EPAY_KEY || '',
    epayNotifyOrigin: process.env.EPAY_NOTIFY_ORIGIN || '',
    alipayEnabled: true,
    wxpayEnabled: true,

    catfkAlipayEnabled: process.env.CATFK_ALIPAY_ENABLED !== 'false',
    catfkShopUrl: process.env.CATFK_SHOP_URL || 'https://xxx-shop-a.example/shop/XXX',
    catfkOrderUrl: process.env.CATFK_ORDER_URL || 'https://xxx-shop-a.example/order',
    catfkItems: {},

    j16688AlipayEnabled: process.env.J16688_ALIPAY_ENABLED !== 'false',
    j16688ShopUrl: process.env.J16688_SHOP_URL || 'https://xxx-shop-b.example/shop/XXX',
    j16688OrderUrl: process.env.J16688_ORDER_URL || 'https://xxx-shop-b.example/order',
    j16688Items: {},
    ...defaultConfig
  }

  function sealSettings(cfg) {
    const nonce = randomBytes(12)
    const cipher = createCipheriv('aes-256-gcm', masterKey, nonce)
    const enc = Buffer.concat([cipher.update(JSON.stringify(cfg), 'utf8'), cipher.final()])
    const blob = Buffer.concat([nonce, cipher.getAuthTag(), enc])
    db.prepare('INSERT OR REPLACE INTO gateway_settings(id, sealed) VALUES(1, ?)').run(blob)
  }

  function loadSettings() {
    const row = db.prepare('SELECT sealed FROM gateway_settings WHERE id=1').get()
    if (!row?.sealed) return { ...baseDefaults }
    try {
      const buf = row.sealed
      const decipher = createDecipheriv('aes-256-gcm', masterKey, buf.subarray(0, 12))
      decipher.setAuthTag(buf.subarray(12, 28))
      const parsed = JSON.parse(Buffer.concat([decipher.update(buf.subarray(28)), decipher.final()]).toString('utf8'))
      return { ...baseDefaults, ...parsed }
    } catch {
      return { ...baseDefaults }
    }
  }

  let cfg = loadSettings()

  function maskSecret(s) {
    if (!s || typeof s !== 'string') return ''
    if (s.length <= 8) return '已加密保存'
    return s.slice(0, 4) + '****' + s.slice(-3)
  }

  function safePublicFallbackUrl(rawUrl) {
    if (!rawUrl || typeof rawUrl !== 'string') return ''
    if (process.env.NODE_ENV === 'production') return ''
    if (/\.nip\.io\b|\b\d{1,3}(?:\.\d{1,3}){3}\b/i.test(rawUrl)) return ''
    return rawUrl
  }

  function publicPaymentOptions() {
    expireStaleOrders()
    const methods = []
    if (cfg.usdtEnabled && cfg.usdtAddress) {
      methods.push({ id: 'usdt', label: `USDT (${cfg.usdtNetwork})`, badge: '链上自动确认 · 0 手续费' })
    } else if (allowDevSimulate && cfg.usdtEnabled) {
      methods.push({ id: 'usdt', label: `USDT (${cfg.usdtNetwork})`, badge: '本地沙盒联调模式' })
    }
    if ((cfg.epayEnabled && cfg.epayApiUrl && cfg.epayPid && cfg.epayKey) || allowDevSimulate) {
      if (cfg.alipayEnabled) methods.push({ id: 'alipay', label: '支付宝', badge: '扫码 / 跳转即时到账' })
      if (cfg.wxpayEnabled) methods.push({ id: 'wxpay', label: '微信支付', badge: '微信扫码即时到账' })
    } else {
      if (cfg.catfkAlipayEnabled && cfg.catfkShopUrl) {
        methods.push({ id: 'catfk_alipay', label: '支付宝（云猫寄售）', platform: '云猫寄售', feeRate: 0.018, badge: '云猫平台 · 自动发卡' })
      }
      if (cfg.j16688AlipayEnabled !== false && (cfg.j16688ShopUrl || DEFAULT_J16688_ITEMS['2015'])) {
        methods.push({ id: 'j16688_alipay', label: '支付宝（16688平台）', platform: '16688平台', feeRate: 0.028, badge: '16688平台 · 自动发卡' })
      }
    }
    return {
      cdkPublicUrl: cfg.cdkPublicUrl,
      cdkFallbackUrl: safePublicFallbackUrl(cfg.cdkFallbackUrl),
      allowDevSimulate,
      methods,
      catfkShopUrl: cfg.catfkAlipayEnabled ? (cfg.catfkShopUrl || 'https://xxx-shop-a.example/shop/XXX') : '',
      catfkOrderUrl: cfg.catfkAlipayEnabled ? (cfg.catfkOrderUrl || 'https://xxx-shop-a.example/order') : '',
      catfkItems: { ...DEFAULT_CATFK_ITEMS, ...(cfg.catfkItems || {}) },
      j16688ShopUrl: cfg.j16688AlipayEnabled !== false ? (cfg.j16688ShopUrl || 'https://xxx-shop-b.example/shop/XXX') : '',
      j16688OrderUrl: cfg.j16688AlipayEnabled !== false ? (cfg.j16688OrderUrl || 'https://xxx-shop-b.example/order') : '',
      j16688Items: { ...DEFAULT_J16688_ITEMS, ...(cfg.j16688Items || {}) }
    }
  }

  function adminSettingsView() {
    return {
      cdkApiUrl: cfg.cdkApiUrl,
      cdkPublicUrl: cfg.cdkPublicUrl,
      partnerKey: cfg.partnerKey,
      partnerSecretMasked: maskSecret(cfg.partnerSecret),
      hasPartnerSecret: Boolean(cfg.partnerSecret),

      usdtEnabled: Boolean(cfg.usdtEnabled),
      usdtNetwork: cfg.usdtNetwork,
      usdtAddress: cfg.usdtAddress,
      usdtRateCny: cfg.usdtRateCny,
      bscRpcUrl: cfg.bscRpcUrl,
      tronApiUrl: cfg.tronApiUrl,

      epayEnabled: Boolean(cfg.epayEnabled),
      epayApiUrl: cfg.epayApiUrl,
      epayPid: cfg.epayPid,
      epayKeyMasked: maskSecret(cfg.epayKey),
      hasEpayKey: Boolean(cfg.epayKey),
      epayNotifyOrigin: cfg.epayNotifyOrigin,
      alipayEnabled: Boolean(cfg.alipayEnabled),
      wxpayEnabled: Boolean(cfg.wxpayEnabled),

      catfkAlipayEnabled: Boolean(cfg.catfkAlipayEnabled),
      catfkShopUrl: cfg.catfkShopUrl || 'https://xxx-shop-a.example/shop/XXX',
      catfkOrderUrl: cfg.catfkOrderUrl || 'https://xxx-shop-a.example/order',
      catfkItems: { ...DEFAULT_CATFK_ITEMS, ...(cfg.catfkItems || {}) },

      j16688AlipayEnabled: cfg.j16688AlipayEnabled !== false,
      j16688ShopUrl: cfg.j16688ShopUrl || 'https://xxx-shop-b.example/shop/XXX',
      j16688OrderUrl: cfg.j16688OrderUrl || 'https://xxx-shop-b.example/order',
      j16688Items: { ...DEFAULT_J16688_ITEMS, ...(cfg.j16688Items || {}) }
    }
  }

  function saveAdminSettings(body) {
    const next = { ...cfg }
    if (typeof body.cdkApiUrl === 'string' && body.cdkApiUrl.trim()) next.cdkApiUrl = body.cdkApiUrl.trim().replace(/\/+$/, '')
    if (typeof body.cdkPublicUrl === 'string' && body.cdkPublicUrl.trim()) next.cdkPublicUrl = body.cdkPublicUrl.trim().replace(/\/+$/, '')
    if (typeof body.partnerKey === 'string' && body.partnerKey.trim()) next.partnerKey = body.partnerKey.trim()
    if (typeof body.partnerSecret === 'string' && body.partnerSecret.trim()) next.partnerSecret = body.partnerSecret.trim()

    if (typeof body.usdtEnabled === 'boolean') next.usdtEnabled = body.usdtEnabled
    if (['BEP20', 'TRC20'].includes(body.usdtNetwork)) next.usdtNetwork = body.usdtNetwork
    if (typeof body.usdtAddress === 'string') next.usdtAddress = body.usdtAddress.trim()
    if (Number(body.usdtRateCny) > 0) next.usdtRateCny = Number(body.usdtRateCny)
    if (typeof body.bscRpcUrl === 'string' && body.bscRpcUrl.trim()) next.bscRpcUrl = body.bscRpcUrl.trim()
    if (typeof body.tronApiUrl === 'string' && body.tronApiUrl.trim()) next.tronApiUrl = body.tronApiUrl.trim()

    if (typeof body.epayEnabled === 'boolean') next.epayEnabled = body.epayEnabled
    if (typeof body.epayApiUrl === 'string') next.epayApiUrl = body.epayApiUrl.trim().replace(/\/+$/, '')
    if (typeof body.epayPid === 'string') next.epayPid = body.epayPid.trim()
    if (typeof body.epayKey === 'string' && body.epayKey.trim()) next.epayKey = body.epayKey.trim()
    if (typeof body.epayNotifyOrigin === 'string') next.epayNotifyOrigin = body.epayNotifyOrigin.trim().replace(/\/+$/, '')
    if (typeof body.alipayEnabled === 'boolean') next.alipayEnabled = body.alipayEnabled
    if (typeof body.wxpayEnabled === 'boolean') next.wxpayEnabled = body.wxpayEnabled

    if (typeof body.catfkAlipayEnabled === 'boolean') next.catfkAlipayEnabled = body.catfkAlipayEnabled
    if (typeof body.catfkShopUrl === 'string' && body.catfkShopUrl.trim()) next.catfkShopUrl = body.catfkShopUrl.trim().replace(/\/+$/, '')
    if (typeof body.catfkOrderUrl === 'string' && body.catfkOrderUrl.trim()) next.catfkOrderUrl = body.catfkOrderUrl.trim().replace(/\/+$/, '')
    if (body.catfkItems && typeof body.catfkItems === 'object') {
      const cleaned = {}
      for (const [k, v] of Object.entries(body.catfkItems)) {
        if (typeof v === 'string' && /^https:\/\//i.test(v.trim())) cleaned[String(k)] = v.trim()
      }
      next.catfkItems = cleaned
    }

    if (typeof body.j16688AlipayEnabled === 'boolean') next.j16688AlipayEnabled = body.j16688AlipayEnabled
    if (typeof body.j16688ShopUrl === 'string' && body.j16688ShopUrl.trim()) next.j16688ShopUrl = body.j16688ShopUrl.trim().replace(/\/+$/, '')
    if (typeof body.j16688OrderUrl === 'string' && body.j16688OrderUrl.trim()) next.j16688OrderUrl = body.j16688OrderUrl.trim().replace(/\/+$/, '')
    if (body.j16688Items && typeof body.j16688Items === 'object') {
      const cleaned16688 = {}
      for (const [k, v] of Object.entries(body.j16688Items)) {
        if (typeof v === 'string' && /^https:\/\//i.test(v.trim())) cleaned16688[String(k)] = v.trim()
      }
      next.j16688Items = cleaned16688
    }

    sealSettings(next)
    cfg = next
    return adminSettingsView()
  }

  function expireStaleOrders() {
    db.prepare("UPDATE direct_orders SET state='expired' WHERE state='pending' AND expires<=?").run(now())
  }

  // Allocate a globally unique 4-decimal USDT amount (in micro-USDT, steps of 100 = 0.0001 USDT) among active pending orders
  function allocateUniqueUsdtAmount(totalFen) {
    const rate = cfg.usdtRateCny > 0 ? cfg.usdtRateCny : 6.68
    const baseUsdt = totalFen / 100 / rate
    const baseUnits1e4 = Math.max(100, Math.round(baseUsdt * 10000)) // 1 unit = 0.0001 USDT

    // Quarantine all USDT decimal tails created in the last 45 minutes (even if expired/cancelled/paid)
    // so a delayed blockchain transfer from Buyer A can NEVER accidentally credit Buyer B's newer order!
    const activeRows = db.prepare(
      "SELECT usdt_micro FROM direct_orders WHERE method='usdt' AND ((state='pending' AND expires>?) OR created>?)"
    ).all(now(), now() - TAIL_QUARANTINE_MS)
    const taken = new Set()
    for (const r of activeRows) {
      const m = Number(r.usdt_micro)
      if (!Number.isFinite(m)) continue
      taken.add(m)
      // Reserve ±0.0100 USDT (10,000 micro-USDT, Binance BSC withdrawal fee) so fee-deducted transfers remain 100% collision-free
      taken.add(m - 10000)
      taken.add(m + 10000)
    }

    for (let offset = 1; offset <= 950; offset++) {
      const candidateMicro = (baseUnits1e4 + offset) * 100 // micro-USDT (10^-6)
      if (!taken.has(candidateMicro)) {
        const display = ((baseUnits1e4 + offset) / 10000).toFixed(4)
        return { micro: candidateMicro, display }
      }
    }
    throw Object.assign(new Error('当前并发 USDT 待支付订单已满，请 1 分钟后再试'), { status: 429 })
  }

  function buildEpayRedirectUrl(orderId, method, totalFen, requestOrigin) {
    if (!cfg.epayEnabled || !cfg.epayApiUrl || !cfg.epayPid || !cfg.epayKey) {
      return ''
    }
    const notifyBase = cfg.epayNotifyOrigin || requestOrigin
    const params = {
      pid: cfg.epayPid,
      type: method === 'wxpay' ? 'wxpay' : 'alipay',
      out_trade_no: orderId,
      notify_url: `${notifyBase}/api/pay/notify`,
      return_url: `${notifyBase}/?order=${orderId}`,
      name: `XXXAI订阅兑换码-${orderId}`,
      money: (totalFen / 100).toFixed(2)
    }
    const sign = signEpayParams(params, cfg.epayKey)
    const qs = new URLSearchParams({ ...params, sign, sign_type: 'MD5' })
    return `${cfg.epayApiUrl}/submit.php?${qs.toString()}`
  }

  function unpackOrder(row) {
    if (!row) return null
    const snap = JSON.parse(row.snapshot)
    const codes = row.codes_json ? JSON.parse(row.codes_json) : []
    return {
      id: row.id,
      method: row.method,
      created: row.created,
      expires: row.expires,
      paidAt: row.paid_at,
      fulfilledAt: row.fulfilled_at,
      state: row.state,
      total: row.total,
      items: snap.items,
      buyerEmail: row.buyer_email || '',
      hasQueryPassword: Boolean(row.query_pwd_hash),
      usdtNetwork: row.usdt_network,
      usdtAddress: row.usdt_address,
      usdtDisplay: row.usdt_display,
      payUrl: row.pay_url,
      txHash: row.tx_hash,
      codes,
      cdkPublicUrl: cfg.cdkPublicUrl,
      cdkFallbackUrl: safePublicFallbackUrl(cfg.cdkFallbackUrl),
      allowDevSimulate,
      lastError: row.last_error || ''
    }
  }

  function createOrder({ owner, ip, intent, method, selection, requestOrigin, email, queryPassword }) {
    expireStaleOrders()

    if (!['usdt', 'alipay', 'wxpay'].includes(method)) {
      throw Object.assign(new Error('请选择有效的支付方式（USDT / 支付宝 / 微信支付）'), { status: 400 })
    }

    // Idempotent replay by (owner, intent)
    const existing = db.prepare('SELECT * FROM direct_orders WHERE owner=? AND intent=?').get(owner, intent)
    if (existing) return { created: false, order: unpackOrder(existing) }

    // Anti-exhaustion DoS guard: max 3 active pending orders per owner or IP!
    const pendingCount = db.prepare("SELECT COUNT(*) AS c FROM direct_orders WHERE state='pending' AND (owner=? OR ip=?)").get(owner, ip).c
    if (pendingCount >= 3) {
      throw Object.assign(new Error('您有 3 笔未支付订单尚未完成，请先完成支付或取消旧订单后再下单'), { status: 429 })
    }

    let cleanEmail = null
    if (typeof email === 'string' && email.trim()) {
      cleanEmail = email.trim().toLowerCase()
      if (cleanEmail.length > 180 || !/^[^\s@<>]+@[^\s@<>]+\.[^\s@<>]+$/.test(cleanEmail)) {
        throw Object.assign(new Error('请输入有效的联系邮箱地址'), { status: 400 })
      }
    }
    let pwdHash = null
    if (typeof queryPassword === 'string' && queryPassword.trim()) {
      const trimmedPwd = queryPassword.trim()
      if (trimmedPwd.length < 4 || trimmedPwd.length > 64) {
        throw Object.assign(new Error('查单密码长度需在 4 ~ 64 位之间'), { status: 400 })
      }
      pwdHash = hashQueryPassword(trimmedPwd)
    }

    // Attach skuCode and qty to each item in snapshot, and reserve finite sku_stock across active pending orders
    const activeDefs = listActiveDefs()
    const pendingSnaps = db.prepare("SELECT snapshot FROM direct_orders WHERE state='pending' AND expires>?").all(now())
    const reservedBySku = new Map()
    for (const row of pendingSnaps) {
      try {
        const snap = JSON.parse(row.snapshot)
        for (const it of (snap.items || [])) {
          const sid = Number(it.id)
          const sq = Math.max(1, Number(it.qty || 1))
          reservedBySku.set(sid, (reservedBySku.get(sid) || 0) + sq)
        }
      } catch {}
    }

    const enrichedItems = selection.items.map((item) => {
      const def = activeDefs.find((d) => d.id === item.id)
      if (!def) throw Object.assign(new Error('商品规格映射不存在'), { status: 409 })
      const stockRow = db.prepare('SELECT stock FROM sku_stock WHERE sku = ?').get(item.id)
      if (stockRow && stockRow.stock !== null) {
        const finiteStock = Number(stockRow.stock)
        const alreadyReserved = reservedBySku.get(item.id) || 0
        const reqQty = Math.max(1, Number(item.qty || 1))
        if (alreadyReserved + reqQty > finiteStock) {
          const freeLeft = Math.max(0, finiteStock - alreadyReserved)
          throw Object.assign(
            new Error(freeLeft > 0
              ? `${item.brand} ${item.plan} 当前可下单库存仅余 ${freeLeft} 张（另有待支付锁定订单），请调整数量或稍后再试`
              : `${item.brand} ${item.plan} 最后库存正在由其他买家付款中，请 15 分钟后再试`),
            { status: 409 }
          )
        }
      }
      return { ...item, qty: item.qty || 1, skuCode: def.skuCode }
    })

    const id = 'XY' + randomBytes(7).toString('hex').toUpperCase()
    const created = now()
    const expires = created + ORDER_TTL_MS

    let usdtNet = null
    let usdtAddr = null
    let usdtMicro = null
    let usdtDisp = null
    let payUrl = null

    if (method === 'usdt') {
      if (!cfg.usdtEnabled || (!cfg.usdtAddress && !allowDevSimulate)) {
        throw Object.assign(new Error('USDT 收款通道暂未配置收款地址'), { status: 503 })
      }
      const alloc = allocateUniqueUsdtAmount(selection.total)
      usdtNet = cfg.usdtNetwork
      usdtAddr = cfg.usdtAddress || '0x000000000000000000000000000000000000dEaD (本地联调演示地址)'
      usdtMicro = alloc.micro
      usdtDisp = alloc.display
    } else {
      if ((method === 'alipay' && !cfg.alipayEnabled) || (method === 'wxpay' && !cfg.wxpayEnabled)) {
        throw Object.assign(new Error('该支付方式当前已关闭'), { status: 503 })
      }
      payUrl = buildEpayRedirectUrl(id, method, selection.total, requestOrigin)
      if (!payUrl && !allowDevSimulate) {
        throw Object.assign(new Error('聚合支付网关尚未配置完成，请改用 USDT 支付或联系客服'), { status: 503 })
      }
    }

    db.prepare(`
      INSERT INTO direct_orders(
        id, owner, ip, intent, method, created, expires, state, total,
        usdt_network, usdt_address, usdt_micro, usdt_display, pay_url, snapshot,
        buyer_email, query_pwd_hash
      ) VALUES(?, ?, ?, ?, ?, ?, ?, 'pending', ?, ?, ?, ?, ?, ?, ?, ?, ?)
    `).run(
      id, owner, ip, intent, method, created, expires, selection.total,
      usdtNet, usdtAddr, usdtMicro, usdtDisp, payUrl,
      JSON.stringify({ items: enrichedItems, total: selection.total }),
      cleanEmail, pwdHash
    )

    const saved = db.prepare('SELECT * FROM direct_orders WHERE id=?').get(id)
    return { created: true, order: unpackOrder(saved) }
  }

  const inFlightFulfill = new Map()

  // Issue real SE-XXXX-XXXX-XXXX-XXXX CDKs from our hardened Go CDK Redemption Station via HMAC-SHA256 + Idempotency-Key!
  async function fulfillPaidOrder(orderId) {
    if (inFlightFulfill.has(orderId)) return inFlightFulfill.get(orderId)
    const p = _doFulfillPaidOrder(orderId).finally(() => inFlightFulfill.delete(orderId))
    inFlightFulfill.set(orderId, p)
    return p
  }

  async function _doFulfillPaidOrder(orderId) {
    const row = db.prepare('SELECT * FROM direct_orders WHERE id=?').get(orderId)
    if (!row) return null
    if (row.state === 'fulfilled') return unpackOrder(row)
    if (row.state !== 'paid') return unpackOrder(row)

    if (!cfg.partnerSecret || !cfg.cdkApiUrl) {
      db.prepare('UPDATE direct_orders SET last_error=? WHERE id=?').run('尚未在后台配置核销站 HMAC 密钥，请进入店主后台配置后点击补发', orderId)
      return unpackOrder(db.prepare('SELECT * FROM direct_orders WHERE id=?').get(orderId))
    }

    const snap = JSON.parse(row.snapshot)
    const collectedCodes = row.codes_json ? JSON.parse(row.codes_json) : []

    try {
      for (const item of snap.items) {
        const targetQty = Math.max(1, Number(item.qty || 1))
        const alreadyIssued = collectedCodes.filter((c) => c.skuCode === item.skuCode).length
        const needed = targetQty - alreadyIssued
        if (needed <= 0) continue

        const idemKey = needed === 1 && targetQty === 1
          ? `${orderId}-${item.skuCode}`
          : `${orderId}-${item.skuCode}-${alreadyIssued}-${needed}`
        const ts = String(Math.floor(now() / 1000))
        const bodyStr = JSON.stringify({
          sku_code: item.skuCode,
          quantity: needed,
          order_no: orderId
        })
        const sig = hmacSha256Hex(cfg.partnerSecret, `${ts}\n${idemKey}\n${bodyStr}`)
        const resp = await fetchFn(`${cfg.cdkApiUrl}/api/v1/partner/cdk/issue`, {
          method: 'POST',
          redirect: 'error',
          headers: {
            'Content-Type': 'application/json',
            'X-Partner-Key': cfg.partnerKey,
            'X-Partner-Timestamp': ts,
            'Idempotency-Key': idemKey,
            'X-Partner-Signature': sig
          },
          body: bodyStr,
          signal: AbortSignal.timeout(10000)
        })
        const data = await resp.json().catch(() => ({}))
        if (!resp.ok || !Array.isArray(data.codes) || data.codes.length < needed) {
          throw new Error(data.message || `核销站制卡接口返回 HTTP ${resp.status}`)
        }
        for (const issuedCode of data.codes.slice(0, needed)) {
          collectedCodes.push({
            skuCode: item.skuCode,
            title: `${item.brand} ${item.plan}`,
            code: issuedCode,
            redeemUrl: `${cfg.cdkPublicUrl}/?cdk=${encodeURIComponent(issuedCode)}`
          })
        }
      }

      const decRes = db.prepare(`
        UPDATE direct_orders
        SET state='fulfilled', fulfilled_at=?, codes_json=?, last_error=NULL
        WHERE id=? AND state!='fulfilled'
      `).run(now(), JSON.stringify(collectedCodes), orderId)
      if (decRes.changes > 0) {
        try {
          for (const it of (snap.items || [])) {
            db.prepare('UPDATE sku_stock SET stock = MAX(0, stock - ?) WHERE sku = ? AND stock IS NOT NULL')
              .run(Math.max(1, Number(it.qty || 1)), Number(it.id))
          }
        } catch {}
      }
    } catch (err) {
      db.prepare('UPDATE direct_orders SET codes_json=?, last_error=? WHERE id=?')
        .run(JSON.stringify(collectedCodes), err.message || '自动领码暂未成功，请稍后刷新重试', orderId)
    }

    return unpackOrder(db.prepare('SELECT * FROM direct_orders WHERE id=?').get(orderId))
  }

  // Mark an order paid atomically (prevents double-spend / concurrent webhook races) and trigger CDK issuance
  async function markPaidAndFulfill(orderId, txRef) {
    const paidTime = now()
    try {
      const res = db.prepare(`
        UPDATE direct_orders
        SET state='paid', paid_at=?, tx_hash=COALESCE(?, tx_hash)
        WHERE id=? AND state IN ('pending', 'expired', 'cancelled')
      `).run(paidTime, txRef || null, orderId)
      if (res.changes === 0) {
        const cur = db.prepare('SELECT * FROM direct_orders WHERE id=?').get(orderId)
        if (cur?.state === 'paid') return fulfillPaidOrder(orderId)
        return unpackOrder(cur)
      }
    } catch (err) {
      // UNIQUE(tx_hash) violation blocks blockchain replay / double-spend attacks!
      throw Object.assign(new Error('该笔交易凭证已被其他订单核销，禁止重复使用'), { status: 409 })
    }
    return fulfillPaidOrder(orderId)
  }

  // Verify EPay (支付宝/微信聚合支付) callback with timing-safe signature + exact cent amount check!
  async function handleEpayNotify(params) {
    if (!cfg.epayEnabled || !cfg.epayKey || !cfg.epayPid) {
      throw Object.assign(new Error('EPay not enabled'), { status: 503 })
    }
    if (String(params.pid) !== String(cfg.epayPid)) {
      throw Object.assign(new Error('Merchant PID mismatch'), { status: 403 })
    }
    const expectedSign = signEpayParams(params, cfg.epayKey)
    if (!safeEqualHex(String(params.sign || ''), expectedSign)) {
      throw Object.assign(new Error('Invalid signature'), { status: 403 })
    }
    if (params.trade_status !== 'TRADE_SUCCESS') {
      return { ok: true, ignored: true }
    }

    const orderId = String(params.out_trade_no || '')
    const row = db.prepare('SELECT * FROM direct_orders WHERE id=?').get(orderId)
    if (!row) throw Object.assign(new Error('Order not found'), { status: 404 })

    // CRITICAL SECURITY CHECK: Verify exact paid amount in cents so attackers cannot pay ¥0.01 for a ¥980 order!
    const paidFen = Math.round(Number(params.money) * 100)
    if (!Number.isSafeInteger(paidFen) || paidFen !== row.total) {
      throw Object.assign(new Error('Paid amount mismatch'), { status: 403 })
    }

    const tradeNo = params.trade_no ? `epay:${params.trade_no}` : `epay:${orderId}`
    await markPaidAndFulfill(orderId, tradeNo)
    return { ok: true }
  }

  function isRecoverableUsdtOrder(orderRow) {
    if (!orderRow || orderRow.method !== 'usdt') return false
    if (orderRow.state === 'pending') return true
    if ((orderRow.state === 'expired' || orderRow.state === 'cancelled') && now() - Number(orderRow.created || 0) <= TAIL_QUARANTINE_MS) return true
    return false
  }

  let bscLogsCache = { addr: '', ts: 0, activeRpc: '', logsList: null }
  let bscLogsInflight = null

  function isUnambiguousFeeAdjustedMatch(orderRow, receivedMicroBig, targetMicroBig) {
    if (receivedMicroBig === targetMicroBig) return true
    // Binance BSC USDT withdrawal deducts 0.01 USDT (10,000 micro-USDT) network fee from input amount by default
    if (targetMicroBig - receivedMicroBig !== 10000n) return false
    const recNum = Number(receivedMicroBig)
    const tgtNum = Number(targetMicroBig)
    const winStart = Number(orderRow.created || 0) - TAIL_QUARANTINE_MS
    const winEnd = Number(orderRow.created || 0) + TAIL_QUARANTINE_MS
    const conflict = db.prepare(
      "SELECT 1 FROM direct_orders WHERE method='usdt' AND id!=? AND created BETWEEN ? AND ? AND (usdt_micro=? OR usdt_micro=?)"
    ).get(orderRow.id, winStart, winEnd, recNum, tgtNum)
    return !conflict
  }

  // Poll on-chain USDT transfers (BEP20 on BSC or TRC20 on TRON) matching exact unique 4-decimal micro-USDT amount!
  async function checkUsdtOnChain(orderRow) {
    if (!isRecoverableUsdtOrder(orderRow)) return null
    if (!cfg.usdtAddress || !/^0x[a-fA-F0-9]{40}$|^T[1-9A-HJ-NP-Za-km-z]{33}$/.test(cfg.usdtAddress)) return null

    if (orderRow.usdt_network === 'BEP20' && cfg.usdtAddress.startsWith('0x')) {
      const paddedTo = '0x000000000000000000000000' + cfg.usdtAddress.slice(2).toLowerCase()
      const candidateRpcs = [...new Set([
        ...(cfg.bscRpcUrl && !cfg.bscRpcUrl.includes('xxx-bsc-rpc-legacy.example') ? [cfg.bscRpcUrl] : []),
        'https://xxx-bsc-rpc-1.example',
        'https://xxx-bsc-rpc-2.example',
        'https://xxx-bsc-rpc-3.example',
        ...(cfg.bscRpcUrl ? [cfg.bscRpcUrl] : [])
      ])]

      const addrKey = cfg.usdtAddress.toLowerCase()
      let activeRpc = ''
      let logsList = null

      if (bscLogsCache.addr === addrKey && Array.isArray(bscLogsCache.logsList) && (now() - bscLogsCache.ts) >= 0 && (now() - bscLogsCache.ts) < 2500) {
        activeRpc = bscLogsCache.activeRpc
        logsList = bscLogsCache.logsList
      } else {
        if (!bscLogsInflight) {
          bscLogsInflight = (async () => {
            for (const rpcUrl of candidateRpcs) {
              try {
                const rpcCall = (method, params) => fetchFn(rpcUrl, {
                  method: 'POST',
                  headers: { 'Content-Type': 'application/json' },
                  body: JSON.stringify({ jsonrpc: '2.0', id: 1, method, params }),
                  signal: AbortSignal.timeout(6500)
                }).then((r) => r.json())

                const head = await rpcCall('eth_blockNumber', [])
                const latestBlock = parseInt(head?.result, 16)
                if (!Number.isFinite(latestBlock)) continue
                const fromBlock = '0x' + Math.max(0, latestBlock - 3600).toString(16) // ~45 mins on fast BSC blocks

                const logsRes = await rpcCall('eth_getLogs', [{
                  fromBlock,
                  toBlock: 'latest',
                  address: BSC_USDT_CONTRACT,
                  topics: [TRANSFER_TOPIC, null, paddedTo]
                }])
                if (Array.isArray(logsRes?.result)) {
                  bscLogsCache = { addr: addrKey, ts: now(), activeRpc: rpcUrl, logsList: logsRes.result }
                  return { activeRpc: rpcUrl, logsList: logsRes.result }
                }
              } catch {
                // Fail over to next BSC RPC endpoint
              }
            }
            return { activeRpc: '', logsList: null }
          })().finally(() => { bscLogsInflight = null })
        }
        const fetched = await bscLogsInflight
        activeRpc = fetched.activeRpc
        logsList = fetched.logsList
      }
      if (!Array.isArray(logsList)) return null

      const rpcReq = (method, params) => fetchFn(activeRpc, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ jsonrpc: '2.0', id: 1, method, params }),
        signal: AbortSignal.timeout(6500)
      }).then((r) => r.json())

      // BSC USDT has 18 decimals; our usdt_micro is 10^-6 -> 1 micro-USDT = 10^12 wei
      const targetMicroBig = BigInt(orderRow.usdt_micro)
      const scaleWei = 1000000000000n
      const expectedContract = BSC_USDT_CONTRACT.toLowerCase()
      for (const log of logsList) {
        if (!log?.data || !log?.transactionHash || log.removed) continue
        if (log.address && String(log.address).toLowerCase() !== expectedContract) continue
        if (Array.isArray(log.topics) && (String(log.topics[0] || '').toLowerCase() !== TRANSFER_TOPIC || String(log.topics[2] || '').toLowerCase() !== paddedTo)) continue
        const amountWei = BigInt(log.data)
        if (amountWei % scaleWei !== 0n) continue
        const receivedMicroBig = amountWei / scaleWei
        if (isUnambiguousFeeAdjustedMatch(orderRow, receivedMicroBig, targetMicroBig)) {
          // Verify block timestamp is NOT older than order creation (blocks pre-existing historical transfers!)
          let blkTsSec = log.blockTimestamp ? parseInt(log.blockTimestamp, 16) : NaN
          if (!Number.isFinite(blkTsSec) && log.blockNumber) {
            const blk = await rpcReq('eth_getBlockByNumber', [log.blockNumber, false]).catch(() => null)
            blkTsSec = parseInt(blk?.result?.timestamp, 16)
          }
          if (Number.isFinite(blkTsSec) && blkTsSec * 1000 < orderRow.created - 15000) {
            continue
          }
          const txRef = `bsc:${log.transactionHash.toLowerCase()}`
          const used = db.prepare('SELECT 1 FROM direct_orders WHERE tx_hash=?').get(txRef)
          if (!used) return markPaidAndFulfill(orderRow.id, txRef)
        }
      }
    } else if (orderRow.usdt_network === 'TRC20' && cfg.usdtAddress.startsWith('T')) {
      const url = `${cfg.tronApiUrl}/v1/accounts/${cfg.usdtAddress}/transactions/trc20?only_to=true&limit=30&contract_address=${TRON_USDT_CONTRACT}&min_timestamp=${orderRow.created}`
      const resp = await fetchFn(url, { headers: { Accept: 'application/json' }, signal: AbortSignal.timeout(8000) })
      const body = await resp.json().catch(() => ({}))
      if (!Array.isArray(body?.data)) return null

      // TRON USDT has 6 decimals == our usdt_micro!
      const targetMicro = BigInt(orderRow.usdt_micro)
      for (const tx of body.data) {
        if (tx.token_info?.address && tx.token_info.address !== TRON_USDT_CONTRACT) continue
        if (tx.to && tx.to !== cfg.usdtAddress) continue
        if (tx?.value && isUnambiguousFeeAdjustedMatch(orderRow, BigInt(tx.value), targetMicro) && tx.transaction_id) {
          const txRef = `tron:${tx.transaction_id}`
          const used = db.prepare('SELECT 1 FROM direct_orders WHERE tx_hash=?').get(txRef)
          if (!used) return markPaidAndFulfill(orderRow.id, txRef)
        }
      }
    }
    return null
  }

  async function pollOrder(owner, orderId) {
    expireStaleOrders()
    const row = db.prepare('SELECT * FROM direct_orders WHERE owner=? AND id=?').get(owner, orderId)
    if (!row) return null
    if (isRecoverableUsdtOrder(row)) {
      try {
        const matched = await checkUsdtOnChain(row)
        if (matched) return matched
      } catch {
        // ignore transient RPC timeout during user poll
      }
    } else if (row.state === 'paid') {
      return fulfillPaidOrder(orderId)
    }
    return unpackOrder(db.prepare('SELECT * FROM direct_orders WHERE id=?').get(orderId))
  }

  async function lookupOrdersByCredentials({ query, queryPassword, ip = '127.0.0.1' }) {
    expireStaleOrders()
    const cleanQuery = typeof query === 'string' ? query.trim() : ''
    const cleanPwd = typeof queryPassword === 'string' ? queryPassword.trim() : ''
    if (!cleanQuery || !cleanPwd) {
      throw Object.assign(new Error('请输入下单邮箱（或订单编号）以及查单密码'), { status: 400 })
    }

    // Brute-force guard: max 8 failed password checks per IP in 10 minutes (with automatic expired-IP pruning)
    const cutoff = now() - 10 * 60 * 1000
    for (const [k, tsList] of lookupFailures) {
      if (!tsList.length || tsList.at(-1) <= cutoff) lookupFailures.delete(k)
    }
    const recentFails = (lookupFailures.get(ip) || []).filter((ts) => ts > cutoff)
    if (recentFails.length >= 8 || lookupFailures.size > 4096) {
      throw Object.assign(new Error('查单密码尝试次数过多，请 10 分钟后再试'), { status: 429 })
    }

    let candidates = []
    if (/^XY[A-F0-9]{12,16}$/i.test(cleanQuery)) {
      const r = db.prepare('SELECT * FROM direct_orders WHERE id=?').get(cleanQuery.toUpperCase())
      if (r) candidates = [r]
    } else {
      candidates = db.prepare('SELECT * FROM direct_orders WHERE buyer_email=? ORDER BY created DESC LIMIT 30')
        .all(cleanQuery.toLowerCase())
    }

    const matchedRows = candidates.filter((r) => verifyQueryPassword(cleanPwd, r.query_pwd_hash))
    if (matchedRows.length === 0) {
      recentFails.push(now())
      lookupFailures.set(ip, recentFails)
      throw Object.assign(new Error('未找到匹配的订单或查单密码不正确'), { status: 403 })
    }

    const results = []
    for (const r of matchedRows) {
      if (isRecoverableUsdtOrder(r)) {
        try {
          const m = await checkUsdtOnChain(r)
          if (m) { results.push(m); continue }
        } catch {}
      } else if (r.state === 'paid') {
        results.push(await fulfillPaidOrder(r.id))
        continue
      }
      results.push(unpackOrder(db.prepare('SELECT * FROM direct_orders WHERE id=?').get(r.id)))
    }
    return results
  }

  async function listOwnerOrders(owner) {
    expireStaleOrders()
    const rows = db.prepare('SELECT * FROM direct_orders WHERE owner=? ORDER BY created DESC LIMIT 100').all(owner)
    const out = []
    for (const r of rows) {
      if (isRecoverableUsdtOrder(r)) {
        try {
          const m = await checkUsdtOnChain(r)
          if (m) { out.push(m); continue }
        } catch {}
      } else if (r.state === 'paid') {
        try {
          out.push(await fulfillPaidOrder(r.id))
          continue
        } catch {}
      }
      out.push(unpackOrder(r))
    }
    return out
  }

  function cancelOrder(owner, orderId) {
    db.prepare("UPDATE direct_orders SET state='cancelled' WHERE owner=? AND id=? AND state='pending'").run(owner, orderId)
    const row = db.prepare('SELECT * FROM direct_orders WHERE owner=? AND id=?').get(owner, orderId)
    return unpackOrder(row)
  }

  function adminOrdersReport() {
    expireStaleOrders()
    const rows = db.prepare(`
      SELECT d.*, a.name AS member
      FROM direct_orders d
      LEFT JOIN accounts a ON d.owner = 'member:' || a.id AND a.admin = 0
      ORDER BY d.created DESC, d.rowid DESC LIMIT 500
    `).all()
    return rows.map((r) => ({ ...unpackOrder(r), member: r.member || null }))
  }

  async function adminConfirmOrRetryOrder(orderId) {
    const row = db.prepare('SELECT * FROM direct_orders WHERE id=?').get(orderId)
    if (!row) throw Object.assign(new Error('订单不存在'), { status: 404 })
    if (row.state === 'fulfilled') return unpackOrder(row)
    if (row.state === 'paid') return fulfillPaidOrder(orderId)
    return markPaidAndFulfill(orderId, `manual:${orderId}:${now()}`)
  }

  async function offers() {
    const mergedCatfk = { ...DEFAULT_CATFK_ITEMS, ...(cfg.catfkItems || {}) }
    const mergedJ16688 = { ...DEFAULT_J16688_ITEMS, ...(cfg.j16688Items || {}) }
    return listActiveDefs().map((item) => ({
      ...item,
      catfkUrl: mergedCatfk[String(item.id)] || '',
      j16688Url: mergedJ16688[String(item.id)] || '',
      eligible: true,
      reason: '自动发码'
    }))
  }

  function upsertProduct(payload = {}) {
    const validThemes = new Set(['mint', 'blue', 'purple', 'orange'])
    const brand = String(payload.brand || '').trim()
    const plan = String(payload.plan || '').trim()
    const skuCode = String(payload.skuCode || '').trim()
    const edition = String(payload.edition || '').trim()
    const country = String(payload.country || '').trim()
    const intro = String(payload.intro || '').trim()
    const detailText = String(payload.detailText || '').trim()
    const confirmTerms = String(payload.confirmTerms || '').trim()
    const theme = validThemes.has(payload.theme) ? payload.theme : 'blue'
    const days = Math.min(3650, Math.max(1, Math.round(Number(payload.days || 30))))
    const price = Math.round(Number(payload.price || 0))
    const reference = Math.round(Number(payload.reference || 100))
    const sortOrder = Number.isFinite(Number(payload.sortOrder)) ? Math.round(Number(payload.sortOrder)) : 100
    const visible = payload.visible !== undefined ? Boolean(payload.visible) : true

    if (!brand || brand.length > 40) throw Object.assign(new Error('请填写有效的商品品牌/分类（1~40 字）'), { status: 400 })
    if (!plan || plan.length > 60) throw Object.assign(new Error('请填写有效的商品名称（1~60 字）'), { status: 400 })
    if (!skuCode || skuCode.length > 48) throw Object.assign(new Error('请选择关联的核销站发码规格 (SKU Code)'), { status: 400 })
    if (!Number.isSafeInteger(price) || price <= 0 || price > 99999999) {
      throw Object.assign(new Error('请填写有效的商品售价'), { status: 400 })
    }
    if (!Number.isSafeInteger(reference) || reference <= 0 || reference > 99999999) {
      throw Object.assign(new Error('请填写有效的成本参考底线'), { status: 400 })
    }
    if (visible && price < reference) {
      throw Object.assign(new Error('上架商品售价不能低于成本参考底线'), { status: 400 })
    }
    if (intro.length > 400) throw Object.assign(new Error('商品简介请控制在 400 字以内'), { status: 400 })
    if (detailText.length > 8000) throw Object.assign(new Error('宝贝详情内容请控制在 8000 字以内'), { status: 400 })
    if (confirmTerms.length > 4000) throw Object.assign(new Error('下单前确认条款请控制在 4000 字以内'), { status: 400 })

    let id = Number(payload.id || 0)
    const ts = now()
    if (Number.isSafeInteger(id) && id > 0) {
      const existing = db.prepare('SELECT * FROM direct_products WHERE id = ? AND deleted = 0').get(id)
      if (!existing) throw Object.assign(new Error('未找到该商品，请刷新后重试'), { status: 404 })
      db.prepare(`
        UPDATE direct_products
        SET sku_code=?, brand=?, plan=?, edition=?, country=?, days=?, price=?, reference=?, theme=?, intro=?, detail_text=?, confirm_terms=?, sort_order=?, updated_at=?
        WHERE id=?
      `).run(skuCode, brand, plan, edition, country, days, price, reference, theme, intro, detailText, confirmTerms, sortOrder, ts, id)
    } else {
      const maxRow = db.prepare('SELECT MAX(id) AS m FROM direct_products').get()
      id = Math.max(2030, Number(maxRow?.m || 2030) + 1)
      db.prepare(`
        INSERT INTO direct_products(id, sku_code, brand, plan, edition, country, days, price, reference, theme, intro, detail_text, confirm_terms, sort_order, deleted, updated_at)
        VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?)
      `).run(id, skuCode, brand, plan, edition, country, days, price, reference, theme, intro, detailText, confirmTerms, sortOrder, ts)
    }

    // Keep listing_history price & visibility aligned so withPricing() reflects exact price and shelf state
    try {
      const prevHist = db.prepare('SELECT price, visible FROM listing_history WHERE sku = ? ORDER BY seq DESC LIMIT 1').get(id)
      const prevPrice = prevHist ? Number(prevHist.price) : price
      const prevVis = prevHist ? Number(prevHist.visible) : 1
      if (!prevHist || prevPrice !== price || Boolean(prevVis) !== visible) {
        db.prepare('INSERT INTO listing_history(sku,price,visible,prevPrice,prevVisible,title,changed) VALUES(?,?,?,?,?,?,?)')
          .run(id, price, Number(visible), prevPrice, prevVis, `${brand} ${plan}`, ts)
      }
    } catch {}

    // Optional stock update
    if (payload.hasStock || payload.stock !== undefined) {
      if (payload.stock === null || payload.stock === '') {
        try { db.prepare('DELETE FROM sku_stock WHERE sku = ?').run(id) } catch {}
      } else {
        const st = Math.max(0, Math.round(Number(payload.stock) || 0))
        try { db.prepare('INSERT OR REPLACE INTO sku_stock(sku, stock) VALUES(?, ?)').run(id, st) } catch {}
      }
    }

    // Optional Yunmao & 16688 direct item link updates
    let settingsDirty = false
    let nextCfg = { ...cfg }
    if (payload.catfkUrl !== undefined) {
      const cleanUrl = String(payload.catfkUrl || '').trim()
      const nextItems = { ...(nextCfg.catfkItems || {}) }
      if (cleanUrl) {
        if (!/^https:\/\/[a-z0-9.-]+\//i.test(cleanUrl)) {
          throw Object.assign(new Error('云猫单品跳转链接需以 https:// 开头'), { status: 400 })
        }
        nextItems[String(id)] = cleanUrl
      } else {
        nextItems[String(id)] = ''
      }
      nextCfg.catfkItems = nextItems
      settingsDirty = true
    }
    if (payload.j16688Url !== undefined) {
      const clean16688 = String(payload.j16688Url || '').trim()
      const next16688 = { ...(nextCfg.j16688Items || {}) }
      if (clean16688) {
        if (!/^https:\/\/[a-z0-9.-]+\//i.test(clean16688)) {
          throw Object.assign(new Error('16688 单品跳转链接需以 https:// 开头'), { status: 400 })
        }
        next16688[String(id)] = clean16688
      } else {
        next16688[String(id)] = ''
      }
      nextCfg.j16688Items = next16688
      settingsDirty = true
    }
    if (settingsDirty) {
      cfg = nextCfg
      sealSettings(cfg)
    }

    return { id, saved: true }
  }

  function deleteProduct(rawId) {
    const id = Number(rawId || 0)
    if (!Number.isSafeInteger(id) || id <= 0) {
      throw Object.assign(new Error('无效的商品 ID'), { status: 400 })
    }
    const existing = db.prepare('SELECT id FROM direct_products WHERE id = ? AND deleted = 0').get(id)
    if (!existing) throw Object.assign(new Error('商品不存在或已删除'), { status: 404 })
    db.prepare('UPDATE direct_products SET deleted = 1, updated_at = ? WHERE id = ?').run(now(), id)
    try { db.prepare('DELETE FROM sku_stock WHERE sku = ?').run(id) } catch {}
    return { id, deleted: true }
  }

  let sweepTimer = null
  let sweepInFlight = false

  // Automatically verify paid USDT orders on-chain and retry CDK fulfillment even if the buyer closed their browser tab!
  async function sweepActiveOrders() {
    if (sweepInFlight) return
    sweepInFlight = true
    try {
      expireStaleOrders()
      const candidates = db.prepare(`
        SELECT * FROM direct_orders
        WHERE state = 'paid'
           OR (method = 'usdt' AND (state = 'pending' OR (state IN ('expired', 'cancelled') AND created >= ?)))
        ORDER BY created DESC
        LIMIT 30
      `).all(now() - TAIL_QUARANTINE_MS)

      for (const r of candidates) {
        try {
          if (r.state === 'paid') {
            await fulfillPaidOrder(r.id)
          } else if (isRecoverableUsdtOrder(r)) {
            await checkUsdtOnChain(r)
          }
        } catch {
          // Ignore transient upstream or RPC error; next sweep retries safely
        }
      }
    } finally {
      sweepInFlight = false
    }
  }

  function stopBackgroundSweep() {
    if (sweepTimer) {
      clearInterval(sweepTimer)
      sweepTimer = null
    }
  }

  if (enableBackgroundSweep && sweepIntervalMs > 0) {
    sweepTimer = setInterval(() => {
      sweepActiveOrders().catch(() => {})
    }, sweepIntervalMs)
    if (typeof sweepTimer.unref === 'function') sweepTimer.unref()
  }

  return {
    offers,
    upsertProduct,
    deleteProduct,
    publicPaymentOptions,
    adminSettingsView,
    saveAdminSettings,
    createOrder,
    pollOrder,
    lookupOrdersByCredentials,
    listOwnerOrders,
    cancelOrder,
    handleEpayNotify,
    markPaidAndFulfill,
    fulfillPaidOrder,
    sweepActiveOrders,
    stopBackgroundSweep,
    adminOrdersReport,
    adminConfirmOrRetryOrder
  }
}
