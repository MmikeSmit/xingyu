import {verification} from './verification.js'
import http from 'node:http'
import net from 'node:net'
import { readFile, mkdir } from 'node:fs/promises'
import { existsSync } from 'node:fs'
import { randomBytes } from 'node:crypto'
import { DatabaseSync } from 'node:sqlite'
import { pathToFileURL } from 'node:url'
import { loadOffers,quote } from './catalog.js'
import { accounts,sha } from './accounts.js'
import { cloudOffers,cloudDestination } from './cloud.js'
import { directOffers,directCommerce,quoteDirectSelection } from './direct.js'
import { management } from './management.js'
import { sealEnvelopeObject, tryOpenEnvelopeObject } from './envelope.js'

const assets = {
 '/grok.svg':'image/svg+xml','/claude.svg':'image/svg+xml','/gemini.svg':'image/svg+xml','/cloud-ui.js':'text/javascript; charset=utf-8','/qr.js':'text/javascript; charset=utf-8',
 '/admin':'text/html; charset=utf-8','/admin.js':'text/javascript; charset=utf-8','/admin.css':'text/css; charset=utf-8',
 '/':'text/html; charset=utf-8','/app.js':'text/javascript; charset=utf-8','/style.css':'text/css; charset=utf-8',
 '/openai.svg':'image/svg+xml','/logo.svg':'image/svg+xml','/sky.png':'image/png'
}

const writes=new Set(['/api/login','/api/logout','/api/send-code','/api/register','/api/send-reset-code','/api/reset-password'])
const publicPaths=new Set(['/api/session','/api/auth-options','/api/human-challenge','/','/api/catalog','/app.js','/cloud-ui.js','/qr.js','/style.css','/logo.svg','/grok.svg','/claude.svg','/gemini.svg','/openai.svg','/sky.png'])

const cfEdgeBlocks=new net.BlockList()
for(const cidr of [
  '173.245.48.0/20','103.21.244.0/22','103.22.200.0/22','103.31.4.0/22',
  '141.101.64.0/18','108.162.192.0/18','190.93.240.0/20','188.114.96.0/20',
  '197.234.240.0/22','198.41.128.0/17','162.158.0.0/15','104.16.0.0/13',
  '104.24.0.0/14','172.64.0.0/13','131.0.72.0/22'
]){const [addr,p]=cidr.split('/');cfEdgeBlocks.addSubnet(addr,Number(p),'ipv4')}
for(const cidr of [
  '2400:cb00::/32','2606:4700::/32','2803:f800::/32','2405:b500::/32',
  '2405:8100::/32','2a06:98c0::/29','2c0f:f248::/32'
]){const [addr,p]=cidr.split('/');cfEdgeBlocks.addSubnet(addr,Number(p),'ipv6')}

function resolvePublicClientIp(headers){
  const peerRaw=String(headers['x-store-client']||'127.0.0.1').trim().replace(/^::ffff:/i,'')
  const peerVer=net.isIP(peerRaw)
  if(peerVer && cfEdgeBlocks.check(peerRaw,peerVer===6?'ipv6':'ipv4')){
    const cfRaw=String(headers['x-cf-connecting-ip']||'').trim().replace(/^::ffff:/i,'')
    if(net.isIP(cfRaw))return cfRaw
  }
  return peerRaw||'127.0.0.1'
}

function pageContent(file,url,hosted,direct,isPublic){
  if(direct && ['/','/admin'].includes(url)){
    const html=file.toString().replace('<body>','<body data-shop="direct"'+(isPublic?' data-public':'')+'>')
    return isPublic ? html.replaceAll('href="/','href="./').replaceAll('src="/','src="./') : html
  }
  if(!hosted || !['/','/admin'].includes(url))return file
  const html=file.toString()
  if(!isPublic)return html.replace('<body>','<body data-shop="cloud">')
  return html.replace('<body>','<body data-shop="cloud" data-public>')
    .replaceAll('href="/','href="./').replaceAll('src="/','src="./')
}

export function storefront({
  dbPath=':memory:',
  getProducts,
  signed=false,
  hosted=false,
  direct=false,
  directOptions={},
  allowedHosts=['xxx.example.com','www.xxx.example.com','xxx2.example.com','www.xxx2.example.com'],
  verifyOptions,
  verifier
}){
  const db=new DatabaseSync(dbPath)
  db.exec('PRAGMA busy_timeout = 5000;')
  if(dbPath!==':memory:'){
    try{db.exec('PRAGMA journal_mode = WAL;')}catch{}
  }
  db.exec(`CREATE TABLE IF NOT EXISTS previews(
   id TEXT PRIMARY KEY, owner TEXT NOT NULL, request TEXT NOT NULL, created INTEGER NOT NULL,
   state TEXT NOT NULL, snapshot TEXT NOT NULL, UNIQUE(owner,request))`)
  const orderRow=(owner,id)=>db.prepare('SELECT id,created,state,snapshot FROM previews WHERE owner=? AND id=?').get(owner,id)
  const unpack=({id,created,state,snapshot})=>({id,created,state,...JSON.parse(snapshot)})
  const verify=verifier??verification(db,verifyOptions)
  const users=accounts(db,verify,{direct})
  const commerce=direct?directCommerce(db,{sealKey:verifyOptions?.key,...directOptions}):null
  const productSource=direct?commerce.offers:(hosted?cloudOffers:getProducts)
  const shop=management(db,productSource,signed,hosted,commerce)

  async function handle(req,res,isPublic=false){
    const method=req.method==='HEAD'?'GET':req.method
    const parsedUrl=new URL(req.url,'http://127.0.0.1')
    const pathname=parsedUrl.pathname
    const url=isPublic&&req.url.startsWith('/?')?'/':req.url
    const host=req.headers.host
    const address='127.0.0.1:'+req.socket.localPort
    res.setHeader('Cache-Control','no-store, no-cache, must-revalidate, max-age=0')
    res.setHeader('Pragma','no-cache')
    res.setHeader('Content-Security-Policy',"default-src 'self'; connect-src 'self' https://cloudflareinsights.com; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'; object-src 'none'; base-uri 'none'; form-action 'self'"+(pathname==='/'?"; script-src 'self' https://challenges.cloudflare.com https://static.cloudflareinsights.com; frame-src https://challenges.cloudflare.com":""))
    res.setHeader('X-Content-Type-Options','nosniff')
    res.setHeader('Referrer-Policy','no-referrer')
    if(isPublic && process.env.NODE_ENV==='production'){
      res.setHeader('Strict-Transport-Security','max-age=31536000; includeSubDomains')
    }
    const useEnvelope=(isPublic && process.env.NODE_ENV==='production') || req.headers['x-xl-envelope']==='1'
    const reply=(code,value={})=>{
      res.writeHead(code,{'Content-Type':'application/json; charset=utf-8'})
      const outObj=useEnvelope?sealEnvelopeObject(value):value
      res.end(JSON.stringify(outObj))
    }
    if(host!==address)return reply(403)
    req.clientIp=isPublic?resolvePublicClientIp(req.headers):req.socket.remoteAddress
    req.publicHost=isPublic?req.headers['x-store-host']:null

    // Asynchronous EPay (支付宝/微信聚合支付) server-to-server callback (no browser Origin header; verified by timingSafeEqual MD5 + exact amount!)
    if(direct && pathname==='/api/pay/notify' && (method==='GET'||method==='POST')){
      const notifyParams=Object.fromEntries(parsedUrl.searchParams.entries())
      if(method==='POST'){
        let rawForm=''
        req.setEncoding('utf8')
        for await(const chunk of req){
          rawForm+=chunk
          if(rawForm.length>8192)return reply(413)
        }
        const ct=req.headers['content-type']||''
        if(ct.includes('application/json')){
          try{Object.assign(notifyParams,JSON.parse(rawForm))}catch{return reply(400)}
        }else if(rawForm){
          for(const [k,v] of new URLSearchParams(rawForm))notifyParams[k]=v
        }
      }
      try{
        await commerce.handleEpayNotify(notifyParams)
        res.writeHead(200,{'Content-Type':'text/plain; charset=utf-8'})
        return res.end('success')
      }catch(err){
        res.writeHead(err.status||400,{'Content-Type':'text/plain; charset=utf-8'})
        return res.end('fail')
      }
    }

    const isDirectPublicGet=direct && (
      pathname==='/api/pay-options' ||
      pathname==='/api/orders' ||
      /^\/api\/orders\/XY[A-F0-9]{14}$/.test(pathname)
    )
    const isDirectPublicPost=direct && (
      pathname==='/api/orders' ||
      pathname==='/api/orders/lookup' ||
      /^\/api\/orders\/XY[A-F0-9]{14}\/(cancel|dev-pay)$/.test(pathname)
    )

    if(isPublic){
      if(method==='GET'){
        if(!publicPaths.has(url)&&!url.startsWith('/go/')&&!isDirectPublicGet)return reply(404)
      }else if(method!=='POST'||(!writes.has(url)&&!isDirectPublicPost))return reply(405)
      else if(!allowedHosts.includes(req.publicHost))return reply(403)
    }else if(req.headers.origin && req.headers.origin!=='http://'+address)return reply(403)

    if(method==='GET' && Object.hasOwn(assets,pathname) && (pathname===url || pathname==='/')){
      const assetPath=pathname==='/'?'/index.html':pathname==='/admin'?'/admin.html':pathname
      const distCandidate=new URL('./public-dist'+assetPath,import.meta.url)
      const srcUrl=(isPublic && existsSync(distCandidate))?distCandidate:new URL('./public'+assetPath,import.meta.url)
      const file = await readFile(srcUrl)
      if(pathname==='/sky.png') res.setHeader('Cache-Control','private, max-age=300')
      res.writeHead(200,{'Content-Type':assets[pathname]})
      return res.end(pageContent(file,pathname,hosted,direct,isPublic))
    }

    if(hosted && method==='GET' && url.startsWith('/go/')){
      const parts=url.match(/^\/go\/([1-9]\d{0,6})\/([1-9]\d{0,7})$/)
      if(!parts)return reply(404)
      const {products}=await shop.catalog()
      const link=cloudDestination(products,Number(parts[1]),Number(parts[2]))
      if(!link){
        res.writeHead(409,{'Content-Type':'text/html; charset=utf-8'})
        return res.end('<!doctype html><html lang="zh-CN"><meta name="viewport" content="width=device-width"><title>请重新选择套餐</title><h2>商品已下架或参考价已更新</h2><p>未创建订单，请返回XXX商城重新核对。</p><a href="../../">返回商城</a></html>')
      }
      res.writeHead(302,{Location:link})
      return res.end()
    }

    if(method==='GET' && url==='/api/catalog'){
      try{return reply(200,await shop.catalog())}catch{return reply(503,{error:'商品同步失败，请稍后再试。'})}
    }
    if(direct && method==='GET' && pathname==='/api/pay-options'){
      return reply(200,commerce.publicPaymentOptions())
    }

    let payload
    if(method==='POST'){
      const validOrigins=isPublic?['https://'+req.publicHost,'http://'+req.publicHost]:['http://'+address]
      if(!validOrigins.includes(req.headers.origin) || req.headers['content-type']!=='application/json') return reply(403)
      let raw=''
      req.setEncoding('utf8')
      for await(const part of req){
        raw+=part
        if(raw.length>32768) return reply(413)
      }
      try{
        const parsed=JSON.parse(raw)
        const envRes=tryOpenEnvelopeObject(parsed)
        if(isPublic && process.env.NODE_ENV==='production' && !envRes.wasSealed)return reply(400)
        payload=envRes.opened
      }catch{return reply(400)}
    }

    if(method==='GET'&&url==='/api/auth-options')return reply(200,{...verify.options(),directPasswordAuth:Boolean(direct&&!verify.options().ready)})
    if(method==='GET'&&url==='/api/human-challenge')return reply(200,verify.issueChallenge(req.clientIp))
    const admin=url.startsWith('/api/admin/')
    const op=url.slice(admin?11:5)
    if(url.startsWith('/api/') && ((op==='session' && method==='GET') ||
       (method==='POST' && (admin?['login','logout','setup'].includes(op):writes.has(url)))))
      return users.auth(req,res,reply,admin,op,payload)

    if(admin){
      if(!users.current(req,true))return reply(401,{error:'请重新登录店主后台。'})
      if(op==='verification'&&method==='GET')return reply(200,verify.status())
      if(op==='verification'&&method==='POST'){
        if(payload?.action==='save')return reply(200,verify.save(payload))
        if(payload?.action==='start')return reply(200,verify.start())
        if(payload?.action==='activate')return reply(200,verify.activate(payload.code))
        return reply(400)
      }
      if(direct && op==='gateway' && method==='GET')return reply(200,commerce.adminSettingsView())
      if(direct && op==='gateway' && method==='POST')return reply(200,commerce.saveAdminSettings(payload||{}))
      if(direct && op==='fulfill' && method==='POST'){
        if(typeof payload?.id!=='string')return reply(400,{error:'缺少订单号'})
        return reply(200,await commerce.adminConfirmOrRetryOrder(payload.id))
      }
      if(direct && op==='product-upsert' && method==='POST'){
        const resObj=commerce.upsertProduct(payload||{})
        await shop.catalog(true,true)
        return reply(200,resObj)
      }
      if(direct && op==='product-delete' && method==='POST'){
        const resObj=commerce.deleteProduct(payload?.id)
        await shop.catalog(true,true)
        return reply(200,resObj)
      }
      if(method==='GET' && (op==='products'||op==='refresh')){
        try{return reply(200,await shop.catalog(op==='refresh',true))}
        catch{return reply(503,{error:'未能读取上游商品，请检查连接后重试。'})}
      }
      if(method==='GET' && op==='orders')return reply(200,shop.orders())
      if(method==='POST' && op==='update')return shop.update(payload,reply)
      return reply(404)
    }

    // Resolve browser guest / member owner cookie
    const ensureOwner=()=>{
      let sid=req.headers.cookie?.match(/(?:^|; *)xy_preview=([a-f0-9]{64})(?:;|$)/)?.[1]
      if(!sid){
        sid=randomBytes(32).toString('hex')
        const isPlainHttp=req.headers.origin?.startsWith('http://') || req.headers.referer?.startsWith('http://')
        const sec=(req.publicHost && !isPlainHttp)?'; Secure':''
        res.setHeader('Set-Cookie','xy_preview='+sid+'; Path=/; HttpOnly; SameSite=Strict; Max-Age=2592000'+sec)
      }
      const account=users.current(req)
      return {account,owner:account?'member:'+account.id:sha(sid)}
    }

    // SELF-OPERATED DIRECT COMMERCE ROUTES (USDT + Alipay/WeChat + Go CDK Station HMAC Fulfillment)
    if(direct && pathname.startsWith('/api/orders')){
      const {account,owner}=ensureOwner()
      if(method==='GET' && pathname==='/api/orders'){
        if(!account)return reply(200,[])
        return reply(200,await commerce.listOwnerOrders(owner))
      }
      const singleMatch=pathname.match(/^\/api\/orders\/(XY[A-F0-9]{14})$/)
      if(method==='GET' && singleMatch){
        if(!account)return reply(401,{error:'请先登录会员账号后再查看订单。'})
        const ord=await commerce.pollOrder(owner,singleMatch[1])
        return ord?reply(200,ord):reply(404,{error:'未找到该订单'})
      }
      if(method==='POST' && pathname==='/api/orders/lookup'){
        const found=await commerce.lookupOrdersByCredentials({
          query:payload?.query,
          queryPassword:payload?.queryPassword,
          ip:req.clientIp
        })
        return reply(200,found)
      }
      if(method==='POST' && pathname==='/api/orders'){
        if(!account)return reply(401,{error:'请先登录会员账号后再下单购买。'})
        if(payload?.account!==undefined && payload.account!==account.name)
          return reply(409,{error:'登录状态已变更，请刷新后重新确认订单。'})
        const {intent,method:payMethod,queryPassword}=payload||{}
        if(typeof intent!=='string'||!/^[0-9a-f-]{36}$/.test(intent))return reply(400)
        let products,selection
        try{products=(await shop.catalog(true)).products}catch{return reply(503,{error:'暂时无法核实库存，请稍后再试。'})}
        try{selection=quoteDirectSelection(products,payload||{})}catch(e){return reply(409,{error:e.message||'商品状态或价格已变动，请重新选择。'})}
        const reqOrigin=isPublic?(req.headers.origin||('https://'+req.publicHost)):'http://'+address
        const {created,order}=commerce.createOrder({
          owner,
          ip:req.clientIp,
          intent,
          method:payMethod||'usdt',
          selection,
          requestOrigin:reqOrigin,
          email:account.name,
          queryPassword
        })
        return reply(created?201:200,order)
      }
      const actMatch=pathname.match(/^\/api\/orders\/(XY[A-F0-9]{14})\/(cancel|dev-pay)$/)
      if(method==='POST' && actMatch){
        if(!account)return reply(401,{error:'请先登录会员账号后再操作订单。'})
        const [,ordId,act]=actMatch
        if(act==='cancel'){
          const ord=commerce.cancelOrder(owner,ordId)
          if(!ord)return reply(404)
          return reply(ord.state==='cancelled'?200:409,ord)
        }
        if(act==='dev-pay'){
          if(!directOptions.allowDevSimulate)return reply(403,{error:'生产环境已禁用模拟支付'})
          const check=await commerce.pollOrder(owner,ordId)
          if(!check)return reply(404)
          const paid=await commerce.markPaidAndFulfill(ordId,`devsim:${ordId}`)
          return reply(200,paid)
        }
      }
      return reply(404)
    }

    // LEGACY PREVIEW ORDERS (preserved 100% for backward compatibility & existing tests)
    if(!url.startsWith('/api/preview-orders'))return reply(404)
    const {account,owner}=ensureOwner()
    if(method==='GET' && url==='/api/preview-orders'){
      const all=db.prepare('SELECT id,created,state,snapshot FROM previews WHERE owner=? ORDER BY created DESC LIMIT 100').all(owner)
      return reply(200,all.map(unpack))
    }
    if(method!=='POST')return reply(403)
    if(hosted)return reply(409,{error:'云猫订单请在云猫查询和处理，本站不再创建模拟订单。'})
    if(url==='/api/preview-orders'){
      if(payload?.account!==undefined && payload.account!==(account?.name??null))
        return reply(409,{error:'登录状态已变更，请刷新后重新确认订单。'})
      const {intent,ids,total}=payload||{}
      if(typeof intent!=='string'|| !/^[0-9a-f-]{36}$/.test(intent)) return reply(400)
      const previous=()=>db.prepare('SELECT id,created,state,snapshot FROM previews WHERE owner=? AND request=?').get(owner,intent)
      const existing=previous()
      if(existing) return reply(200,unpack(existing))
      let products,selection
      try{products=(await shop.catalog(true)).products}catch{return reply(503,{error:'暂时无法核实库存，请稍后再试。'})}
      try{selection=quote(products,ids,total)}catch{return reply(409,{error:'商品状态或价格已变动，请重新选择。'})}
      const id='XY'+randomBytes(6).toString('hex').toUpperCase()
      db.prepare("INSERT OR IGNORE INTO previews VALUES(?,?,?,?,'pending',?)").run(id,owner,intent,Date.now(),JSON.stringify(selection))
      return reply(201,unpack(previous()))
    }
    const action=url.match(/^\/api\/preview-orders\/(XY[A-F0-9]{12})\/(simulate|cancel)$/)
    if(!action) return reply(404)
    const [,id,operation]=action
    const state=operation==='simulate'?'simulated':'cancelled'
    db.prepare("UPDATE previews SET state=? WHERE owner=? AND id=? AND state='pending'").run(state,owner,id)
    const row=orderRow(owner,id)
    if(!row) return reply(404)
    return reply(row.state===state?200:409,unpack(row))
  }
  const listener=isPublic=>{
    const srv=http.createServer((req,res)=>handle(req,res,isPublic).catch(err=>{
      if(res.headersSent)return res.end()
      const expected=[400,403,404,409,429,503].includes(err.status)
      const useEnv=(isPublic && process.env.NODE_ENV==='production') || req.headers['x-xl-envelope']==='1'
      const errBody={error:expected?err.message:'操作未完成，请稍后重试。'}
      res.writeHead(expected?err.status:500,{'Content-Type':'application/json; charset=utf-8'})
      res.end(JSON.stringify(useEnv?sealEnvelopeObject(errBody):errBody))
    }))
    srv.headersTimeout=15000
    srv.requestTimeout=30000
    srv.keepAliveTimeout=65000
    return srv
  }
  const server=listener(false)
  if(hosted||direct)server.publicWeb=listener(true)
  server.on('close',()=>{
    try{commerce?.stopBackgroundSweep?.()}catch{}
    db.close()
  })
  return server
}
if(process.argv[1] && pathToFileURL(process.argv[1]).href===import.meta.url){
  const port=Number(process.env.PORT||4187)
  const auth={key:process.env.SHIER_API_KEY,secret:process.env.SHIER_API_SECRET}
  await mkdir(new URL('./data/',import.meta.url),{recursive:true})
  const keyFile=new URL('./data/verify.key',import.meta.url)
  let sealKey
  try{sealKey=await readFile(keyFile)}catch{
    const {writeFile}=await import('node:fs/promises')
    sealKey=randomBytes(32)
    await writeFile(keyFile,sealKey,{mode:0o600})
  }
  const mode=process.env.STORE_MODE||'direct'
  if(!['direct','catfk','preview'].includes(mode))throw Error('STORE_MODE must be direct, catfk or preview')
  const hosted=mode==='catfk'
  const direct=mode==='direct'
  const allowDevSimulate=process.env.NODE_ENV!=='production' && process.env.ALLOW_DEV_SIMULATE!=='false'
  const server=storefront({
    hosted,
    direct,
    directOptions:{allowDevSimulate},
    verifyOptions:{key:sealKey},
    dbPath:new URL('./data/store.db',import.meta.url),
    signed:!hosted&&!direct&&!!auth.key,
    getProducts:()=>loadOffers(auth)
  })
  server.listen(port,'127.0.0.1',()=>console.log(`Xingyu Storefront http://127.0.0.1:${port} (Admin: http://127.0.0.1:${port}/admin) · Mode: ${mode}`))
}
