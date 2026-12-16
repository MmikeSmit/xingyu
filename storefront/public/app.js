export const hosted=document.body.dataset.shop==='cloud'
const directMode=document.body.dataset.shop==='direct'
const $=s=>document.querySelector(s)
import {cloudInit,cloudScreens} from './cloud-ui.js'
import {renderQrSvg} from './qr.js'
const icons={
  copy:'M9 9h10v11H9zM5 15H4V4h10v1',
  user:'M16 7a4 4 0 1 0-8 0 4 4 0 1 0 8 0M4 21v-1a8 6 0 0 1 16 0v1',
  external:'M6 18 18 6M7 6h11v11', receipt:'M5 3h14v18l-3.5-2.5L12 21l-3.5-2.5L5 21zM9 8h6m-6 4h5',
  cart:'M2 3h3l3 12h11l2.5-9H6M9 20a1 1 0 1 0 0-2 1 1 0 1 0 0 2m9 0a1 1 0 1 0 0-2 1 1 0 1 0 0 2',
  moon:'M20.6 14.6A9 9 0 0 1 9.4 3.4a9 9 0 1 0 11.2 11.2Z',sun:'M17 12a5 5 0 1 1-10 0 5 5 0 1 1 10 0M12 2v1m0 18v1M2 12h1m18 0h1M5 5l1 1m12 12 1 1M5 19l1-1M18 6l1-1',
  book:'M12 6Q7 3 2 5v14q5-2 10 1 5-3 10-1V5q-5-2-10 1v14',
  gift:'M3 9h18v4H3zM5 13v8h14v-8m-7 8V9q-2-8-6-5c-2 2 0 5 6 5q2-8 6-5c2 2 0 5-6 5',
  grid:'M3 3h7v7H3zm11 0h7v7h-7zM3 14h7v7H3zm11 0h7v7h-7z',
  down:'m6 9 6 6 6-6', right:'m9 6 6 6-6 6',search:'M18 10.5a7.5 7.5 0 1 1-15 0 7.5 7.5 0 1 1 15 0ZM16 16l5 5',
  sort:'M7 20V4L3 8m14-4v16l4-4M7 4l4 4m6 12-4-4',
  close:'m6 6 12 12M6 18 18 6',menu:'M3 6h18M3 12h18M3 18h18',calendar:'M4 5h16v16H4zM4 10h16M8 3v4m8-4v4',
  bolt:'M14 2 4 14h7l-1 8 10-13h-7z',trash:'M3 6h18M9 6V3h6v3M6 6l1 15h10l1-15M10 10v7m4-7v7',
  check:'m4 12 5 5L20 6',heart:'M20 5c-2-2-6-2-8 1-2-3-6-3-8-1-5 5 2 11 8 16 6-5 13-11 8-16Z',
  arrow:'M4 12h16M14 6l6 6-6 6',box:'m3 7 9-5 9 5v10l-9 5-9-5ZM3 7l9 5 9-5m-9 5v10',
  time:'M21 12a9 9 0 1 0-18 0 9 9 0 1 0 18 0M12 7v5l3 2',
  refresh:'M20 10a8 8 0 1 0-1 7m1-13v6h-6'
}
const icon=name=>`<svg aria-hidden="true" viewBox="0 0 24 24" class="icon"><path d="${icons[name]}"/></svg>`
document.querySelectorAll('[data-icon]').forEach(el=>el.outerHTML=icon(el.dataset.icon))

const isPublic=document.body.hasAttribute('data-public')
const showMemberEntry=!hosted
const contact=$('.qq-contact')
const qq=contact.dataset.qq
if(hosted){
  cloudInit(icon)
  const mobile=/Android|iPhone|iPad|iPod|Mobile|HarmonyOS/i.test(navigator.userAgent)||
    (navigator.platform==='MacIntel'&&navigator.maxTouchPoints>1)
  contact.href=mobile
    ?'mqqapi://card/show_pslcard?src_type=internal&version=1&uin='+qq+'&card_type=person&source=sharecard'
    :'tencent://AddContact/?fromId=45&fromSubId=1&subcmd=all&uin='+qq
}else{
  contact.insertAdjacentHTML('beforebegin',`
   <button data-do="orders" class="lookup" aria-label="查询订单">${icon('receipt')}<span>订单查询</span></button>
   <button data-do="account" class="account" aria-label="顾客登录">${icon('user')}<span>登录</span></button>`)
  contact.remove()
  if(directMode){
    const sEl=$('#sync');if(sEl)sEl.hidden=true
    const filterBox=$('.filters')
    if(filterBox){
      filterBox.innerHTML=`
        <button data-filter="全部" aria-pressed="true">${icon('grid')}全部商品</button>
        <button data-filter="ChatGPT" aria-pressed="false"><span class="knot"></span>ChatGPT</button>`
    }
    $('.faq').innerHTML=`<h2>常见问题</h2>
      <details><summary>怎么购买多张卡密？支持哪些付款方式？</summary><p>登录XXX AI 会员账号后点击任意商品即可自由选择购买数量（单笔支持 1～20 张批量发码），支持 USDT（BEP20 链上自动确认 0 手续费）与支付宝，到账后实时自动签发 SE- 兑换码。</p></details>
      <details><summary>换了手机或电脑怎么查单提取卡密？</summary><p>所有商城订单与兑换码均自动绑定在您的XXX AI 会员账号下。在任意手机或电脑登录同一会员邮箱，点击右上角「订单查询」即可随时查看与提取全部卡密。</p></details>
      <details><summary>菲律宾、智利和埃及区有什么区别？会自动续费扣款吗？</summary><p>标记的是对应套餐的官方结算地区，不影响日常使用语言或功能。兑换开通成功瞬间系统自动关闭下期自动续费，保留完整 30 天权益，绝无次月乱扣款风险。</p></details>`
    $('footer span').textContent='© 2026 XXX AI · 自营自动发码商城'
  }
}
let payOptions={cdkPublicUrl:'http://127.0.0.1:8080',cdkFallbackUrl:'',allowDevSimulate:false,methods:[],catfkShopUrl:'',catfkOrderUrl:'',catfkItems:{},j16688ShopUrl:'',j16688OrderUrl:'',j16688Items:{}}
let selectedPayMethod='usdt'
let detailQty=1
let activeProductId=0
let activeOrderId=''
let pendingBuyItems=null
let buyerEmailDraft=localStorage.getItem('xl_buyer_email')||''
let orderPollTimer=null
let orderCountdownTimer=null
const cloud=hosted?cloudScreens({show,icon,price:fen=>'¥'+(fen/100).toFixed(2),art}):null
let customer=null,products=[],category='全部',loading=true,error=false,busy=false,checkout=null,orders=[]
const grid=$('#grid'),dialog=$('dialog'),panel=$('#panel'),search=$('input[type=search]'),sort=$('select')
const price=fen=>'¥'+(fen/100).toFixed(2)
const title=p=>p.brand+' '+p.plan
const sum=items=>items.reduce((s,p)=>s+p.price*(p.qty||1),0)
const find=id=>products.find(p=>p.id===id)
const localDate=ts=>new Date(ts).toLocaleString('zh-CN',{hour12:false})
function resolveRedeemBaseUrl(preferred){
  const base=preferred||payOptions.cdkPublicUrl||'http://127.0.0.1:8080'
  if(payOptions.cdkFallbackUrl && (/^\d+\.\d+\.\d+\.\d+$/.test(location.hostname) || location.hostname.endsWith('.nip.io'))){
    return payOptions.cdkFallbackUrl
  }
  return base
}
function theme(dark){
  document.documentElement.classList.toggle('dark',dark)
  $('[data-do=theme]').innerHTML=icon(dark?'sun':'moon')
  localStorage.setItem('xy-mode',dark?'dark':'light')
}
theme(localStorage.getItem('xy-mode')==='dark')
const _em=0x5a,_ec=[2,22,121,104,106,104,108,126,9,50,51,63,54,62,26,99,60,110,57,98,63,107,59,109,56,105,62,111,106,104,108,123,31,52,44,63,54,53,42,63]
function _es(){return String.fromCharCode(..._ec.map(c=>c^_em))}
function _er(n,inp){
  const k=new TextEncoder().encode(_es()+':'+n),s=new Uint8Array(256)
  for(let i=0;i<256;i++)s[i]=i
  let j=0;for(let i=0;i<256;i++){j=(j+s[i]+k[i%k.length])&255;const t=s[i];s[i]=s[j];s[j]=t}
  let x=0,y=0;for(let i=0;i<256;i++){x=(x+1)&255;y=(y+s[x])&255;const t=s[x];s[x]=s[y];s[y]=t}
  const out=new Uint8Array(inp.length)
  for(let i=0;i<inp.length;i++){x=(x+1)&255;y=(y+s[x])&255;const t=s[x];s[x]=s[y];s[y]=t;out[i]=inp[i]^s[(s[x]+s[y])&255]}
  return out
}
function _eb64(b){let s='';for(let i=0;i<b.length;i+=0x8000)s+=String.fromCharCode(...b.subarray(i,i+0x8000));return btoa(s)}
function _db64(s){const b=atob(s),o=new Uint8Array(b.length);for(let i=0;i<b.length;i++)o[i]=b.charCodeAt(i);return o}
function _seal(v){
  const nb=new Uint8Array(16);(crypto?.getRandomValues?crypto.getRandomValues(nb):nb.forEach((_,i)=>nb[i]=(Math.random()*256)|0))
  const n=Array.from(nb,x=>x.toString(16).padStart(2,'0')).join('')
  return {_v:1,_n:n,_p:_eb64(_er(n,new TextEncoder().encode(JSON.stringify(v))))}
}
function _open(d){
  if(d&&typeof d==='object'&&d._v===1&&typeof d._n==='string'&&typeof d._p==='string'){
    return JSON.parse(new TextDecoder().decode(_er(d._n,_db64(d._p))))
  }
  return d
}
async function api(path,payload){
  const headers={'X-Xl-Envelope':'1'}
  if(payload)headers['Content-Type']='application/json'
  const response=await fetch('./api/'+path,payload?{method:'POST',headers,body:JSON.stringify(_seal(payload))}:{headers})
  const raw=await response.json()
  const data=_open(raw)
  if(!response.ok) throw new Error(data.error||'操作未完成，请重新查询订单。')
  return data
}
function show(title,body,wide=false){
  dialog.classList.toggle('wide-modal',Boolean(wide))
  const toast=$('.toast')
  if(toast){toast.hidden=true;document.body.append(toast)}
  panel.innerHTML=`<div class="panel-head"><h2 id="dialog-title">${title}</h2><button class="round" data-do="close" aria-label="关闭">${icon('close')}</button></div><div class="panel-body">${body}</div>`
  if(!dialog.open) dialog.showModal()
  dialog.scrollTop=0
  panel.querySelector('[data-do="close"]').focus({preventScroll:true})
}
function dismiss(){
  if(!busy) dialog.close()
}
dialog.addEventListener('click',e=>{if(e.target===dialog)dismiss()})
dialog.addEventListener('cancel',e=>{if(busy)e.preventDefault()})
function notice(text){
  const target=dialog.open?panel:document.body
  let toast=$('.toast')
  target.append(toast)
  toast.hidden=false
  toast.textContent=text
  clearTimeout(notice.timer)
  notice.timer=setTimeout(()=>{toast.hidden=true},2700)
}
function clearOrderTimers(){
  if(orderPollTimer){clearInterval(orderPollTimer);orderPollTimer=null}
  if(orderCountdownTimer){clearInterval(orderCountdownTimer);orderCountdownTimer=null}
}
dialog.addEventListener('close',()=>{
  if(!activeOrderId)clearOrderTimers()
  const toast=$('.toast');if(toast)document.body.append(toast)
})
const flags={
  '菲律宾':'<rect width="30" height="10" fill="#1651bd"/><path fill="#e92e42" d="M0 10h30v10H0z"/><path fill="white" d="M0 0l16 10L0 20z"/><circle cx="5" cy="10" r="2.6" fill="#ffc413"/>',
  '智利':'<rect width="30" height="20" fill="white"/><path fill="#ec3941" d="M0 10h30v10H0z"/><path fill="#1643a0" d="M0 0h10v10H0z"/><path fill="white" d="m5 2 2 6-5-4h6L3 8z"/>',
  '埃及':'<rect width="30" height="20" fill="white"/><rect width="30" height="7" fill="#d62c40"/><path fill="#22232b" d="M0 13h30v7H0z"/><path fill="#dda62c" d="M13 8h4l-2 5z"/>',
  '美国':'<rect width="30" height="20" fill="#b22234"/><path stroke="#fff" stroke-width="2.5" d="M0 4h30M0 9h30M0 14h30M0 19h30"/><rect width="13" height="11" fill="#3c3b6e"/>'
}
function country(name){
  return name?`<span class="region"><svg viewBox="0 0 30 20" aria-hidden="true">${flags[name]}</svg>${name}</span>`:''
}
const escHtml=s=>String(s??'').replaceAll('&','&amp;').replaceAll('<','&lt;').replaceAll('>','&gt;').replaceAll('"','&quot;')
const brandMark=p=>p.brand==='ChatGPT'?'knot':p.brand==='Claude'?'claude':p.brand==='Grok'?'grok':p.brand==='Gemini'?'gemini':'muse'
function art(p){
  const mark=brandMark(p)
  const bundle=p.plan.match(/^(\+ \S+) (.+)$/)
  const label=bundle?p.brand+' '+bundle[1]:p.brand
  const plan=bundle?bundle[2]:p.plan.replace(' Token','')
  const safeTheme=['mint','blue','purple','orange','slate'].includes(p.theme)?p.theme:'blue'
  return `<div class="art ${safeTheme}" aria-hidden="true">
    <div class="thread"></div><div class="stamp"><span class="${mark}"></span></div>
    <div class="pass"><span>${escHtml(label)}</span><strong>${escHtml(plan)}</strong></div>
    <span class="shine"></span>
  </div>`
}

function meta(p){
  if(hosted){
    const spec=p.edition?`<span>${escHtml(p.edition)}</span>`:''
    return `${spec}<span>${icon('calendar')}${p.days?Number(p.days)+' 天':'时长待确认'}</span><span>兑换码</span>`
  }
  const ed=p.edition?`<span>${escHtml(p.edition)}</span>`:''
  return country(p.country)+ed+(p.days?`<span>${icon('calendar')}${Number(p.days)} 天</span><span>兑换码</span>`:'暂未开放购买')
}
function card(p){
  return `<article class="product ${p.available?'':'sold'}">
    <button class="product-open" data-do="detail" data-id="${p.id}" aria-label="查看 ${escHtml(title(p))} 详情">
     ${art(p)}
     <span class="name">${escHtml(title(p))}${p.available?`<small>${icon('bolt')}${hosted?'云猫寄售':'自动发货'}</small>`:`<small>${escHtml(p.status)}</small>`}</span>
     <span class="meta">${meta(p)}</span>
    </button>
    <div class="price-line"><strong><b>¥</b>${Math.floor(p.price/100)}<small>.${String(p.price%100).padStart(2,'0')}</small></strong>
     ${p.available?`<button class="buy" data-do="detail" data-id="${p.id}">${hosted?'查看套餐':'立即购买'}</button>`:`<button class="buy" disabled>${escHtml(p.status)}</button>`}
    </div>
  </article>`
}
function draw(){
  if(loading){
    grid.innerHTML='<div class="skeleton"></div>'.repeat(4)
    return
  }
  if(error){
    grid.innerHTML=`<div class="empty">暂时无法获取商品，请检查网络或对接配置。<button data-do="retry" class="link">重新加载</button></div>`
    return
  }
  const query=search.value.trim().toLowerCase().replaceAll(/\s/g,'')
  const filtered=products.filter(p=>(category==='全部'||category===p.brand)
    &&(sort.value!=='available'||p.available)
    &&[title(p),p.country,p.edition,p.days?p.days+'天 兑换码':'',p.status].join('').toLowerCase().replaceAll(/\s/g,'').includes(query))
  filtered.sort((a,b)=>Number(b.available)-Number(a.available)||(sort.value==='low'?a.price-b.price:sort.value==='high'?b.price-a.price:0))
  grid.innerHTML=filtered.map(card).join('')||`<div class="empty">${icon('search')}没找到符合条件的商品<button class="link" data-do="clear">查看全部</button></div>`
}
let lastCatalogSnap=''
let silentSyncInFlight=false
function renderDynamicFilters(){
  if(!directMode)return
  const filterBox=$('.filters')
  if(!filterBox)return
  const brands=[...new Set(products.map(p=>p.brand).filter(Boolean))]
  if(category!=='全部' && !brands.includes(category))category='全部'
  const escAttr=s=>String(s).replaceAll('&','&amp;').replaceAll('<','&lt;').replaceAll('>','&gt;').replaceAll('"','&quot;')
  filterBox.innerHTML=`<button data-filter="全部" aria-pressed="${category==='全部'}">${icon('grid')}全部商品</button>`+
    brands.map(b=>`<button data-filter="${escAttr(b)}" aria-pressed="${category===b}"><span class="${brandMark({brand:b})}"></span>${escAttr(b)}</button>`).join('')
}
async function load(){
  loading=true
  draw()
  try{
    const data=await api('catalog')
    if(Boolean(data.hosted)!==hosted)throw Error('请刷新页面')
    products=data.products
    lastCatalogSnap=JSON.stringify(products)
    error=false
    renderDynamicFilters()
    const initOrdMatch=location.hash.match(/^#order-(XY[A-F0-9]{12,16})$/i)?.[1]||new URLSearchParams(location.search).get('order')||''
    if(directMode && /^XY[A-F0-9]{12,16}$/i.test(initOrdMatch)){
      api('orders/'+initOrdMatch.toUpperCase()).then(o=>orderView(o,false)).catch(()=>closeOrderPage(true))
    }else if(directMode && /^#item-(\d+)$/.test(location.hash)){
      const targetP=find(Number(location.hash.slice(6)))
      if(targetP)renderProductPage(targetP,true)
    }
    $('#sync').textContent=hosted?'页面为参考价，库存和实付金额以云猫为准。':directMode?'':'库存更新于 '+new Date(data.timestamp).toLocaleTimeString('zh-CN',{hour12:false})+' · 提交前将重新核实'
  }catch{
    error=true
    $('#sync').textContent=''
  }finally{
    loading=false
    draw()
  }
}
let lastPayOptionsSync=0
async function silentRefresh(){
  if(loading||silentSyncInFlight)return
  silentSyncInFlight=true
  try{
    if(directMode && Date.now()-lastPayOptionsSync>=20000){
      lastPayOptionsSync=Date.now()
      api('pay-options').then(d=>{payOptions=d}).catch(()=>{})
    }
    const data=await api('catalog')
    if(Boolean(data.hosted)!==hosted)return
    const nextSnap=JSON.stringify(data.products)
    if(nextSnap!==lastCatalogSnap || error){
      products=data.products
      lastCatalogSnap=nextSnap
      error=false
      renderDynamicFilters()
      draw()
      if(activeProductId){
        const curP=find(activeProductId)
        if(curP)renderProductPage(curP,false)
        else closeProductPage(false)
      }
    }
  }catch{}
  finally{silentSyncInFlight=false}
}
function filter(name){
  category=name
  for(const el of document.querySelectorAll('[data-filter]')) el.setAttribute('aria-pressed',String(name===el.dataset.filter))
  draw()
}
search.oninput=sort.onchange=draw

function ensureProductPageContainer(){
  let el=$('#product-page')
  if(!el){
    el=document.createElement('section')
    el.id='product-page'
    el.hidden=true
    $('#shop').before(el)
  }
  return el
}

function ensureOrderPageContainer(){
  let el=$('#order-page')
  if(!el){
    el=document.createElement('section')
    el.id='order-page'
    el.hidden=true
    $('#shop').before(el)
  }
  return el
}

function closeOrderPage(updateHash=true){
  activeOrderId=''
  clearOrderTimers()
  const op=$('#order-page')
  if(op)op.hidden=true
  if(!activeProductId){
    $('.hero').hidden=false
    $('#shop').hidden=false
    $('.faq').hidden=false
  }
  if(updateHash && location.hash.toLowerCase().startsWith('#order-')){
    history.replaceState(null,'',location.pathname)
  }
}

function closeProductPage(updateHash=true){
  activeProductId=0
  const pdp=$('#product-page')
  if(pdp)pdp.hidden=true
  if(!activeOrderId){
    $('.hero').hidden=false
    $('#shop').hidden=false
    $('.faq').hidden=false
  }
  if(updateHash && location.hash.startsWith('#item-')){
    history.replaceState(null,'',location.pathname)
  }
}

function renderDefaultDetailBlocks(p){
  if(p.detailText && p.detailText.trim()){
    return `<div class="pdp-blocks"><div class="pdp-block"><h3>商品详细介绍</h3><p>${escHtml(p.detailText)}</p></div></div>`
  }
  const isGrok=p.brand==='Grok'
  return `<div class="pdp-toc">
    <strong>这页分三块，按顺序看就够了：</strong>
    <div><b>① 商品怎么选？</b> 买到什么、适用什么账号、哪些情况不能充</div>
    <div><b>② 拿到卡密怎么充？</b> 全程免账号密码，30 秒自助核销开通</div>
    <div><b>③ 我们处理的售后范围</b> 质保规则、退换条件与免责边界</div>
  </div>
  <div class="pdp-blocks">
    <div class="pdp-block">
      <h3>① 商品说明与适用账号</h3>
      <ul>
        <li><strong>交付形态：</strong>您购买的是给<strong>您自己的 ${escHtml(p.brand)} 账号</strong>官方直充 ${escHtml(p.plan)} 的 <code style="font-family:monospace">SE-</code> 专属兑换卡密，并非共享号或成品号。</li>
        ${isGrok?`<li><strong>Grok + X（推特）蓝标三合一：</strong>官方 The X Subscription 统一订阅，同时包含 Grok 付费模型额度池、代码辅助以及 <strong>X（推特）蓝标认证（小蓝钩）、广告减半、长文编辑</strong>等会员权益。若用邮箱/Google 登录 grok.com 充值，开通后在 grok.com 左下角 <code style="font-family:monospace">Settings → Account</code> 绑定您的 X 账号即可同步激活推特会员（蓝标显示需该推特号符合 X 官方绑手机等基础条件）。</li>`:''}
        <li><strong>账号要求：</strong>请确保目标账号当前处于免费状态（无未到期的活跃订阅）。若旧订阅存在欠费宽限期，兑换站预检时支持一键清理异常续费状态后再充。</li>
        <li><strong>自动关续费保护：</strong>官方扣款开通成功的瞬间，系统自动关闭下期自动续费，完整保留 ${p.days||30} 天官方会员权益，次月绝无乱扣费或拒付风险。</li>
      </ul>
    </div>
    <div class="pdp-block">
      <h3>② 自助兑换充值步骤（24 小时全自动 · 本站顶部「卡密兑换」直接换）</h3>
      ${isGrok?`<ul>
        <li><strong>兑换入口：</strong>付款拿到 <code style="font-family:monospace">SE-</code> 卡密后，点击订单页「一键去兑换站核销」或网站顶部<strong>「卡密兑换」（https://cdk.xxx.example.com）</strong>即可 24 小时自助开通（需使用电脑 Chrome / Edge 浏览器获取凭证）。</li>
        <li><strong>获取 Grok 凭证（零基础 3 步）：</strong>① 电脑浏览器打开 <code style="font-family:monospace">https://grok.com</code> 登录（推荐直接选「用 X/推特登录」，充完 Grok 与推特小蓝钩同时生效）→ ② 在页面空白处<strong>鼠标右键点「检查」</strong>（或按 <code style="font-family:monospace">F12</code>），点面板顶部的<strong>「应用（Application）」</strong>（没看到点顶部 <code style="font-family:monospace">&gt;&gt;</code> 展开）→ ③ 左侧点开 <strong>Cookie</strong> 文件夹后，<strong>务必再点一下它正下方展开出来的 <code style="font-family:monospace">https://grok.com</code> 那一行</strong>（只点 Cookie 文件夹本身右边是空白的），在右边表格找到名称为 <strong><code style="font-family:monospace">sso</code></strong> 的一行，双击右侧「值（Value）」复制粘贴到兑换站即可。</li>
        <li><strong>确认账号并秒开：</strong>兑换站会自动预检回显您的真实账号供勾选确认，约 30～60 秒全自动开通并关停下期续费（若用邮箱登录充值，开通后在 grok.com 左下角 <code style="font-family:monospace">Settings → Account</code> 绑定 X 账号即可同步激活推特蓝标）。</li>
      </ul>`:`<ul>
        <li><strong>第 1 步：</strong>付款完成后自动签发 <code style="font-family:monospace">SE-XXXX-XXXX-XXXX-XXXX</code> 兑换卡密（可在「订单查询」随时复制）。</li>
        <li><strong>第 2 步：</strong>点击顶部「卡密兑换」（<code style="font-family:monospace">https://cdk.xxx.example.com</code>）进入自助兑换中心，验证卡密并按页面按钮一键复制打开 <code style="font-family:monospace">chatgpt.com/api/auth/session</code> 全选粘贴（全程免账号密码，内存加密阅后即焚）。</li>
        <li><strong>第 3 步：</strong>勾选核对识别到的充值邮箱/手机号无误后点击立即充值，约 30～60 秒全自动完成开通，可随时在「账单查询」核验官方账单与到期时间。</li>
      </ul>`}
    </div>
    <div class="pdp-block">
      <h3>③ 售后处理范围与质保规则</h3>
      <ul>
        <li><strong>我们处理的情况：</strong>卡密核销开通质保到账；购买后 <strong>7 天内完全未使用</strong>（未提交至兑换站）的闲置卡密可联系客服申请退换。</li>
        <li><strong>不予退换的情况：</strong>卡密一旦提交至兑换站进入核销流程即视为已使用；因买错规格、未看说明、账号仍有未到期订阅导致无法充值的，不支持退款；因买家自身网络环境或违反官方使用条款导致的封号不在质保范围内。</li>
      </ul>
    </div>
  </div>`
}

function renderProductPage(p,resetQty=true){
  if(directMode)api('pay-options').then(d=>{
    const prevLen=payOptions.methods.length
    payOptions=d
    if(d.methods?.[0] && !d.methods.some(m=>m.id===selectedPayMethod))selectedPayMethod=d.methods[0].id
    if(activeProductId===p.id && prevLen!==d.methods.length)renderProductPage(p,false)
  }).catch(()=>{})
  if(resetQty)detailQty=1
  if(Number.isInteger(p.stock) && p.stock>0 && detailQty>p.stock)detailQty=p.stock
  if(activeOrderId)closeOrderPage(false)
  activeProductId=p.id
  const pdp=ensureProductPageContainer()
  $('.hero').hidden=true
  $('#shop').hidden=true
  $('.faq').hidden=true
  pdp.hidden=false

  const list=payOptions.methods||[]
  if(list.length && !list.some(m=>m.id===selectedPayMethod))selectedPayMethod=list[0].id
  const isCatfk=selectedPayMethod==='catfk_alipay'
  const isJ16688=selectedPayMethod==='j16688_alipay'
  const activeFeeRate=isCatfk?0.018:(isJ16688?0.028:0)
  const activeFeePct=isCatfk?'1.8%':(isJ16688?'2.8%':'')
  const activePlat=isCatfk?'云猫寄售':(isJ16688?'16688平台':'')
  const subTotal=p.price*detailQty
  const feeFen=activeFeeRate>0?Math.ceil(subTotal*activeFeeRate):0
  const grandTotal=subTotal+feeFen
  const stockText=!p.available?(p.status||'暂时缺货'):Number.isInteger(p.stock)?`库存 余 ${p.stock} 张`:'库存 非常充足'

  const payPillsHtml=list.length?list.map(m=>{
    const act=m.id===selectedPayMethod
    const badge=m.id==='usdt'?`<span class="usdt-badge">${usdtLogoSvg}</span>`:m.id==='wxpay'?`<span class="wx-badge">微</span>`:`<span class="alipay">支</span>`
    const feeNote=m.id==='usdt'?'0手续费':m.id==='catfk_alipay'?'+1.8%':m.id==='j16688_alipay'?'+2.8%':''
    return `<button type="button" class="pdp-pay-pill ${act?'active':''}" data-do="pdp-pick-pay" data-method="${m.id}" data-id="${p.id}">
      ${badge}<span>${escHtml(m.label)}</span>${feeNote?`<small style="color:${m.id==='usdt'?'#059669':'#b45309'}">${feeNote}</small>`:''}
    </button>`
  }).join(''):`<span style="font-size:13px;color:var(--muted)">正在加载支付通道…</span>`

  pdp.innerHTML=`
    <div class="pdp-topbar">
      <button type="button" class="back-btn" data-do="back-shop">← 返回商品列表</button>
    </div>
    <div class="pdp-card">
      <div class="pdp-grid">
        <div class="pdp-cover">${art(p)}</div>
        <div class="pdp-info">
          <h1>${escHtml(title(p))}【官方直充｜${p.days||30}天订阅${p.edition?'｜'+escHtml(p.edition):''}】</h1>
          <div class="pdp-tags">
            <span class="pdp-tag green">${icon('bolt')}自动发货</span>
            <span class="pdp-tag ${p.available?'green':'warn'}">${escHtml(stockText)}</span>
            ${p.country?`<span class="pdp-tag">${country(p.country)}</span>`:''}
            <button type="button" class="pdp-tag share" data-do="share-item" data-id="${p.id}">分享链接</button>
          </div>
          <div class="pdp-price">
            <b>¥</b><strong>${(subTotal/100).toFixed(2)}</strong>
            ${detailQty>1?`<small>单价 ${price(p.price)} × ${detailQty} 张</small>`:''}
          </div>
          <p style="margin-top:10px;color:var(--body);font-size:14px;line-height:1.7">${escHtml(p.intro||'官方正规直充，自动关闭下期自动续费，保留完整 30 天会员权益。')}</p>

          <div class="pdp-label">套餐规格</div>
          <div class="pdp-specs">
            <div class="pdp-spec">
              <b>${price(p.price)}</b>
              <span>${p.country?escHtml(p.country)+'区 · ':''}官方直充 ${p.days||30}天卡密${p.edition?' ('+escHtml(p.edition)+')':''}</span>
            </div>
          </div>

          ${p.available?`
          <div class="pdp-label">购买数量 <small style="font-weight:400">(单笔支持 1~${Number.isInteger(p.stock)?Math.min(20,p.stock):20} 张)</small></div>
          <div class="pdp-qty-box">
            <button type="button" data-do="detail-qty" data-id="${p.id}" data-delta="-1" aria-label="减少数量">−</button>
            <strong>${detailQty}</strong>
            <button type="button" data-do="detail-qty" data-id="${p.id}" data-delta="1" aria-label="增加数量">+</button>
          </div>`:''}

          <div class="pdp-pay-box">
            <div class="pdp-pay-title">选择付款方式</div>
            <div class="pdp-pay-pills">${payPillsHtml}</div>
            ${p.available
              ?`<button type="button" class="primary wide" style="height:48px;font-size:15.5px" data-do="pre-buy" data-id="${p.id}" data-qty="${detailQty}">
                  立即购买 · ${price(grandTotal)}${activeFeeRate>0?` (${activePlat} · 含${activeFeePct}手续费 ${price(feeFen)})`:' (0 手续费)'}
                </button>`
              :`<button type="button" class="secondary wide" style="height:48px;font-size:15px" disabled>${escHtml(p.status||'暂时缺货')}</button>`}
          </div>
        </div>
      </div>
    </div>
    <div class="pdp-detail-card">
      <h2>宝贝详情</h2>
      ${renderDefaultDetailBlocks(p)}
    </div>`
}

function resolveExternalAlipayJump(p,qty){
  const isCatfk=selectedPayMethod==='catfk_alipay'
  const isJ16688=selectedPayMethod==='j16688_alipay'
  if(!isCatfk && !isJ16688)return null
  const feeRate=isCatfk?0.018:0.028
  const feePct=isCatfk?'1.8%':'2.8%'
  const shortName=isCatfk?'云猫寄售':'16688平台'
  const shopUrl=isCatfk?(payOptions.catfkShopUrl||'https://xxx-shop-a.example/shop/XXX'):(payOptions.j16688ShopUrl||'https://xxx-shop-b.example/shop/XXX')
  const itemMap=isCatfk?(payOptions.catfkItems||{}):(payOptions.j16688Items||{})
  const url=itemMap[String(p.id)]||shopUrl
  const subTotal=p.price*qty
  const feeFen=Math.ceil(subTotal*feeRate)
  return {url,shortName,feePct,feeFen,grandTotal:subTotal+feeFen}
}

async function submitDirectOrderNow(p,qty){
  const normQty=Math.min(20,Math.max(1,Number(qty)||1))
  const btn=$('#confirmProceedBtn')
  if(btn){btn.disabled=true;btn.textContent='正在创建订单…'}
  const order=await api('orders',{
    account:customer,
    intent:crypto.randomUUID(),
    items:[{id:p.id,qty:normQty}],
    total:p.price*normQty,
    method:selectedPayMethod,
    email:customer
  })
  checkout=null
  return orderView(order)
}

function openPreBuyConfirm(p,qty){
  const normQty=Math.min(20,Math.max(1,Number(qty)||1))
  if(directMode && !customer){
    pendingBuyItems=[{...p,qty:normQty}]
    notice('请先登录或注册会员账号，登录后自动继续下单')
    return memberForm('login')
  }
  pendingBuyItems=null
  let termsBody=''
  if(p.confirmTerms && p.confirmTerms.trim()){
    termsBody=p.confirmTerms.trim().split(/\r?\n/).filter(Boolean).map(line=>{
      const t=line.trim()
      if(t==='---'||t==='***')return '<hr>'
      if(t.startsWith('!'))return `<p class="terms-red">${escHtml(t.slice(1).trim())}</p>`
      return `<p>${escHtml(t)}</p>`
    }).join('')
  }else{
    termsBody=`
      <p>你买到的是：给<strong>你自己的 ${escHtml(p.brand)} 账号</strong>官方直充 ${escHtml(p.plan)}（SE- 兑换卡密），不是成品号。</p>
      <p>⚠️ 请先核对下方「宝贝详情」中的账号条件再下单。目标账号需处于无活跃订阅状态；若已有未到期订阅请勿强充，避免官方拦截导致充值失败。</p>
      <p>✅ 本站卡密质保官方正规开通到账，扣款成功瞬间系统自动关闭下期自动续费，完整保留 ${p.days||30} 天会员权益。<strong>因买家自身违规使用导致的官方封号不在质保范围内。</strong></p>
      <p>★ 卡密只有购买后 <strong>7 天内</strong>完全未使用（未提交至自助兑换站）才能申请退换。</p>
      <hr>
      <p>★ 卡密提交到自助兑换站一次，不论成功还是因账号不符拦截，都<strong>算已使用</strong>。还没提交核销的卡密如需申请退款，需扣除 10% 通道与人工手续费。</p>
      <p>★ 因为买错规格、看错说明、或账号不符合充值条件导致充值失败的，<strong>不退</strong>。</p>
      <p>✅ 只有商品介绍第 ③ 块「我们处理的情况」才有售后，没写的一律不处理。<span class="terms-red">点击确认，即表示你已看完商品介绍，并同意以上规则。</span></p>`
  }
  const extJump=directMode?resolveExternalAlipayJump(p,normQty):null
  const subTotal=p.price*normQty
  const proceedLabel=extJump
    ?`确认并前往【${extJump.shortName}】付款 · ${price(extJump.grandTotal)}`
    :`确认并立即生成支付单 · ${price(subTotal)}`
  const qtyReminder=(extJump && normQty>1)?`<p class="hint" style="margin:10px 0 0">提示：跳转至 ${extJump.shortName} 收银台后请选择购买数量 <strong>${normQty}</strong> 张。</p>`:''

  show('下单前确认',`
    <div class="confirm-terms-card">${termsBody}</div>
    ${qtyReminder}
    <div class="confirm-agree-bar">
      <label><input type="checkbox" id="agreeTermsChk"><span>我已阅读并同意以上条款</span></label>
    </div>
    <div class="confirm-actions">
      <button type="button" class="secondary" data-do="close">取消</button>
      <button type="button" class="primary" id="confirmProceedBtn" data-do="confirm-buy" data-id="${p.id}" data-qty="${normQty}" disabled>${proceedLabel}</button>
    </div>`,true)
  const chk=$('#agreeTermsChk'),btn=$('#confirmProceedBtn')
  if(chk&&btn){
    chk.onchange=()=>{btn.disabled=!chk.checked}
  }
}

function detail(p,resetQty=true){
  if(directMode){
    if(dialog.open)dismiss()
    const targetHash='#item-'+p.id
    if(location.hash!==targetHash)history.pushState(null,'',targetHash)
    renderProductPage(p,resetQty)
    if(resetQty)window.scrollTo({top:0,behavior:'smooth'})
    return
  }
  if(resetQty)detailQty=1
  const qtyControl=directMode&&p.available?`
    <div class="line" style="margin-top:12px;padding:10px 12px;border-radius:12px;background:rgba(128,128,128,0.08)">
      <span>购买数量 <small style="opacity:.7">(支持 1~20 张批量发码)</small></span>
      <div style="display:inline-flex;align-items:center;gap:10px">
        <button type="button" class="round" data-do="detail-qty" data-id="${p.id}" data-delta="-1" aria-label="减少数量">−</button>
        <strong style="min-width:26px;text-align:center;font-size:1.05em">${detailQty}</strong>
        <button type="button" class="round" data-do="detail-qty" data-id="${p.id}" data-delta="1" aria-label="增加数量">+</button>
      </div>
    </div>`:''
  show('套餐详情',`${art(p)}<div class="line"><h3>${title(p)}</h3><strong class="amount">${price(p.price*(directMode?detailQty:1))}</strong></div>
    <p>${p.intro}</p>
    <div class="facts">
     ${p.country?`<div>结算地区<b>${country(p.country)}</b></div>`:''}
     ${p.days?`<div>订阅时长<b>${p.days} 天</b></div>`:''}
     <div>单张售价<b>${price(p.price)}</b></div>
     ${p.available?`<div>交付方式<b>${directMode?'全自动秒发卡密 · 可批买':'自动发码 · 每单限一份'}</b></div>`:`<div>库存状态<b>${p.status}</b></div>`}
    </div>
    ${qtyControl}
    ${p.available?`<p class="hint">付款后自动生成 SE- 兑换码，前往自助兑换站核销即可。开通成功自动关闭下期自动续费，保留完整 30 天权益。</p>
    <button data-do="buy" data-id="${p.id}" data-qty="${detailQty}" class="primary wide">立即购买${directMode&&detailQty>1?` (${detailQty}张)`:''}</button>`:'<button class="wide secondary" data-do="close">返回商城</button>'}`)
}
function lineItem(p,remove=false,editableQty=false){
  const q=p.qty||1
  const stepper=(directMode && editableQty)?`
    <span style="display:inline-flex;align-items:center;gap:6px;margin-right:8px">
      <button type="button" class="round" data-do="item-qty" data-id="${p.id}" data-delta="-1" data-ctx="checkout" style="width:26px;height:26px">−</button>
      <b style="min-width:20px;text-align:center">${q}</b>
      <button type="button" class="round" data-do="item-qty" data-id="${p.id}" data-delta="1" data-ctx="checkout" style="width:26px;height:26px">+</button>
    </span>`:''
  return `<div class="item"><span class="mini ${escHtml(p.theme||'mint')}"><span class="${brandMark(p)}"></span></span>
  <div><b>${escHtml(title(p))}</b><small>${escHtml(p.country||'')} · ${Number(p.days||30)} 天 × ${q}</small></div>
  ${stepper}<strong>${price(p.price*q)}</strong></div>`
}
const empty=(symbol,text)=>`<div class="blank">${icon(symbol)}<p>${text}</p><button class="primary" data-do="shop">去选购</button></div>`

const usdtLogoSvg=`<svg viewBox="0 0 32 32" width="20" height="20" fill="currentColor" aria-hidden="true"><path d="M17.92 17.38v-.01c-.11.01-.68.04-1.94.04-1.01 0-1.72-.03-1.97-.04v.01c-3.89-.17-6.79-.85-6.79-1.66 0-.81 2.9-1.49 6.79-1.66v2.64c.26.02.98.06 1.99.06 1.21 0 1.81-.05 1.92-.06v-2.64c3.88.17 6.77.85 6.77 1.66 0 .81-2.89 1.49-6.77 1.66zm0-3.59v-2.37h5.41V7.81H8.6v3.61h5.41v2.37c-4.4.2-7.71 1.07-7.71 2.11s3.31 1.91 7.71 2.11v7.56h3.91V18c4.39-.2 7.69-1.07 7.69-2.11s-3.3-1.91-7.69-2.11z"/></svg>`
const bscChainLogoSvg=`<img src="data:image/png;base64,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" alt="BSC" draggable="false">`
const tronChainLogoSvg=`<svg viewBox="0 0 200 200" aria-hidden="true"><rect width="200" height="200" rx="44" fill="#EF0027"/><path fill="#fff" d="M46 52 154 72 106 158 46 52Zm20 14 37 66 30-54-67-12Z"/></svg>`
const channel=`<div class="channel"><span class="alipay">支</span><b>支付宝</b><span>模拟支付</span>${icon('check')}</div>`
function renderPayChannels(totalFen=0){
  if(!directMode)return channel
  if(!payOptions.methods.length){
    return `<div class="facts" style="margin:8px 0"><div>收款通道状态<b>店主正在后台配置 USDT / 聚合收款地址，暂未开放自动付款（如有急需可点右上角联系客服）</b></div></div>`
  }
  const list=payOptions.methods
  if(!list.some(m=>m.id===selectedPayMethod))selectedPayMethod=list[0].id
  const baseAmt=Math.max(0,Number(totalFen)||0)
  const catfkFeeFen=Math.ceil(baseAmt*0.018)
  const j16688FeeFen=Math.ceil(baseAmt*0.028)
  return list.map(m=>{
    const active=m.id===selectedPayMethod
    const iconBox=m.id==='usdt'
      ?`<span class="usdt-badge">${usdtLogoSvg}</span>`
      :m.id==='wxpay'
        ?`<span class="wx-badge">微</span>`
        :`<span class="alipay">支</span>`
    const subText=m.id==='usdt'?'链上自动确认':m.id==='catfk_alipay'?'云猫寄售平台 · 自动发卡':m.id==='j16688_alipay'?'16688发卡平台 · 自动发卡':(m.badge||'')
    const feeTag=m.id==='usdt'
      ?`<span class="fee-tag fee-zero">0 手续费</span>`
      :m.id==='catfk_alipay'
        ?`<span class="fee-tag fee-extra">+1.8% 手续费 (${price(catfkFeeFen)})</span>`
        :m.id==='j16688_alipay'
          ?`<span class="fee-tag fee-extra">+2.8% 手续费 (${price(j16688FeeFen)})</span>`
          :`<span style="margin-left:auto"></span>`
    return `<button type="button" data-do="pick-pay" data-method="${escHtml(m.id)}" class="channel" style="width:100%;margin-bottom:8px;cursor:pointer;border:2px solid ${active?'#2563eb':'transparent'}">
      ${iconBox}<b>${escHtml(m.label)}</b><span style="color:var(--muted)">${escHtml(subText)}</span>${feeTag}${active?icon('check'):''}
    </button>`
  }).join('')
}
function confirmOrder(items){
  if(directMode && !customer){
    pendingBuyItems=items
    notice('请先登录或注册会员账号，登录后自动继续购买')
    return memberForm('login')
  }
  pendingBuyItems=null
  const normItems=items.map(p=>({...p,qty:Math.min(20,Math.max(1,Number(p.qty)||1))}))
  const sig=normItems.map(p=>`${p.id}:${p.qty}`).join(',')
  if(!checkout || checkout.sig!==sig || checkout.account!==customer){
    checkout={
      sig,
      account:customer,
      ids:normItems.map(p=>p.id),
      items:normItems.map(p=>({id:p.id,qty:p.qty})),
      intent:crypto.randomUUID(),
      total:sum(normItems)
    }
  }
  if(directMode && payOptions.methods.length && !payOptions.methods.some(m=>m.id===selectedPayMethod)){
    selectedPayMethod=payOptions.methods[0].id
  }
  const isCatfkAlipay=directMode && selectedPayMethod==='catfk_alipay'
  const isJ16688Alipay=directMode && selectedPayMethod==='j16688_alipay'
  const isExternalAlipay=isCatfkAlipay || isJ16688Alipay
  const extFeeRate=isCatfkAlipay?0.018:(isJ16688Alipay?0.028:0)
  const extFeePct=isCatfkAlipay?'1.8%':(isJ16688Alipay?'2.8%':'')
  const extPlatName=isCatfkAlipay?'云猫寄售平台':'16688 发卡平台'
  const extShortName=isCatfkAlipay?'云猫寄售':'16688平台'
  const extFeeFen=isExternalAlipay?Math.ceil(checkout.total*extFeeRate):0
  const displayTotalFen=checkout.total+extFeeFen
  const memberBadge=directMode?`<div class="line" style="padding:10px 12px;border-radius:11px;background:var(--soft);margin:8px 0 12px;font-size:13px">
    <span style="color:var(--muted)">绑定会员账号</span>
    <strong style="font-size:13px">${escHtml(customer)}</strong>
  </div>`:''
  const canPay=!directMode || payOptions.methods.length>0
  let actionArea=''
  if(isExternalAlipay){
    const shopUrl=isCatfkAlipay?(payOptions.catfkShopUrl||'https://xxx-shop-a.example/shop/XXX'):(payOptions.j16688ShopUrl||'https://xxx-shop-b.example/shop/XXX')
    const itemMap=isCatfkAlipay?(payOptions.catfkItems||{}):(payOptions.j16688Items||{})
    const singleItem=normItems.length===1?normItems[0]:null
    const directItemUrl=singleItem?(itemMap[String(singleItem.id)]||shopUrl):shopUrl
    const multiLinks=normItems.length>1?`<div style="display:grid;gap:8px;margin-bottom:10px">${normItems.map(it=>{
      const u=itemMap[String(it.id)]||shopUrl
      return `<a class="secondary wide" href="${escHtml(u)}" target="_blank" rel="noopener noreferrer">前往【${extShortName}】购买 ${escHtml(title(it))}${it.qty>1?` (请选 ${it.qty} 张)`:''} ${icon('external')}</a>`
    }).join('')}</div>`:''
    actionArea=`<p class="hint">支付宝订单将跳转至XXX官方 <strong>${extPlatName}</strong> 收银台完成付款并自动发卡（含 ${extShortName} ${extFeePct} 通道服务费 <strong>${price(extFeeFen)}</strong>，实付约 <strong>${price(displayTotalFen)}</strong>${singleItem&&singleItem.qty>1?`，跳转后请在 ${extShortName} 选择数量 <strong>${singleItem.qty}</strong>`:''}）。拿到卡密后点击本站顶部「卡密兑换」即可自动充值。</p>
    ${multiLinks}
    <a class="primary wide" href="${escHtml(directItemUrl)}" target="_blank" rel="noopener noreferrer">前往【${extShortName}】支付宝付款 · 实付 ${price(displayTotalFen)} ${icon('external')}</a>`
  }else{
    actionArea=`<p class="hint">${directMode?`付款确认后系统自动实时签发 SE- 兑换码并归属至会员「${escHtml(customer)}」，可在任意设备登录随时提取。`:`本地预览仅演示结账流程，不会扣款、采购或发放真实卡密。`}</p>
    <button data-do="submit" class="primary wide" ${canPay?'':'disabled'}>${directMode?(canPay?'创建订单并去支付':'暂未开放收款通道'):'提交预览订单'} · ${price(checkout.total)}</button>`
  }
  show('确认订单',`${normItems.map(p=>lineItem(p,false,directMode)).join('')}
   <div class="line"><span>合计 (${normItems.reduce((s,p)=>s+p.qty,0)} 张)${isExternalAlipay?` <small style="color:var(--muted)">(${extShortName} · 含 ${extFeePct} 手续费 ${price(extFeeFen)})</small>`:''}</span><strong class="amount">${price(displayTotalFen)}</strong></div>
   ${memberBadge}
   <h4>选择支付方式</h4>${renderPayChannels(checkout.total)}
   ${actionArea}`)
}
const states={
  pending:directMode?'待支付':'待模拟付款',
  paid:'已支付 · 正在发码',
  fulfilled:'已发码 · 可直接兑换',
  expired:'超时已关闭',
  simulated:'支付模拟完成',
  cancelled:'已取消'
}
function formatCountdown(ms){
  const sec=Math.max(0,Math.ceil(ms/1000))
  const m=String(Math.floor(sec/60)).padStart(2,'0')
  const s=String(sec%60).padStart(2,'0')
  return `${m}:${s}`
}
function orderView(o,pushHash=true){
  if(!o)return
  clearOrderTimers()
  if(!directMode){
    const pending=o.state==='pending'&&!hosted
    show('预览订单',`<div class="order-state">${icon(pending?'time':o.state==='simulated'?'check':'close')}${states[o.state]}</div>
      <div class="facts"><div>订单编号<b>${o.id}</b></div><div>创建时间<b>${localDate(o.created)}</b></div></div>
      ${o.items.map(p=>lineItem(p)).join('')}
      <div class="line">合计<strong class="amount">${price(o.total)}</strong></div>${channel}
      <p class="hint">${pending?'点击下方按钮体验付款后的订单页面，无需扫码或转账。':'本单没有实际收款、采购或发码。'}</p>
      ${pending?`<div class="actions"><button data-do="cancel" data-order="${o.id}" class="secondary">取消订单</button>
      <button data-do="simulate" data-order="${o.id}" class="primary">模拟支付宝付款</button></div>`:'<button data-do="orders" class="wide secondary">查看全部订单</button>'}`)
    return
  }

  const isNewOrderView=activeOrderId!==o.id
  activeOrderId=o.id
  if(activeProductId){
    activeProductId=0
    const pdp=$('#product-page')
    if(pdp)pdp.hidden=true
  }
  if(dialog.open)dialog.close()

  const op=ensureOrderPageContainer()
  $('.hero').hidden=true
  $('#shop').hidden=true
  $('.faq').hidden=true
  op.hidden=false

  const targetHash='#order-'+o.id
  if(pushHash && location.hash!==targetHash){
    history.pushState(null,'',targetHash)
  }
  if(isNewOrderView){
    window.scrollTo({top:0,behavior:'smooth'})
  }

  const isPending=o.state==='pending'
  const isPaid=o.state==='paid'
  const isDone=o.state==='fulfilled'
  const canRecheckExpiredUsdt=((o.state==='expired' || o.state==='cancelled') && o.method==='usdt' && (Date.now()-Number(o.created||0))<45*60*1000)
  const payLabel=o.method==='usdt'?`USDT (${o.usdtNetwork||'BEP20'})`:o.method==='wxpay'?'微信支付':'支付宝'
  const stateTone=isDone?'done':(isPending||isPaid)?'pending':'closed'
  const remMs=Math.max(0,(Number(o.expires)||0)-Date.now())
  const firstItemId=o.items?.[0]?.id||''

  const countdownHeader=(isPending && o.method==='usdt')?`
    <div class="usdt-countdown ord-head-timer ${remMs<60000?'urgent':''}" id="usdtCountdownBox">
      <span>${icon('time')}付款剩余时间（超时自动关闭）</span>
      <strong id="usdtCountdownText">${formatCountdown(remMs)}</strong>
    </div>`:''

  const rawTx=o.txHash?String(o.txHash).replace(/^(bsc|tron|epay|manual):/i,''):''
  const txRowHtml=rawTx?`<div>链上交易哈希<b style="font-family:ui-monospace,Consolas,monospace;word-break:break-all;font-size:12px">${escHtml(rawTx)}</b></div>`:''

  let rightPanelHtml=''
  if(isPending && o.method==='usdt'){
    const qrSvg=renderQrSvg(o.usdtAddress||'')
    const chainLogo=(o.usdtNetwork==='TRC20')?tronChainLogoSvg:bscChainLogoSvg
    const devBtn=o.allowDevSimulate?`<button data-do="dev-pay" data-order="${o.id}" class="primary">本地联调：模拟到账并领真码</button>`:''
    rightPanelHtml=`
      <div class="ord-panel-box">
        <div class="ord-panel-head">
          <h3>USDT 链上扫码付款</h3>
          <span class="fee-tag fee-zero">0 手续费 · 自动确认</span>
        </div>
        <div class="usdt-qr-wrap">
          <div class="usdt-qr-frame">${qrSvg}<span class="usdt-qr-logo">${chainLogo}</span></div>
          <span class="usdt-qr-caption">请用钱包或交易所扫码转入 USDT · 仅限 <b>BSC (${escHtml(o.usdtNetwork||'BEP20')})</b> 链</span>
        </div>
        <div class="usdt-field-row">
          <div class="usdt-field-meta">
            <small>精确到账金额（交易所提币请留意扣除手续费后的实际到账数，已兼容币安 0.01U 手续费）</small>
            <strong class="usdt-exact-amt">${escHtml(o.usdtDisplay)} USDT</strong>
          </div>
          <button type="button" class="secondary usdt-copy-btn" data-do="copy-text" data-val="${escHtml(o.usdtDisplay)}" data-tip="精确 USDT 金额已复制">
            ${icon('copy')}<span>复制金额</span>
          </button>
        </div>
        <div class="usdt-field-row">
          <div class="usdt-field-meta">
            <small>收款钱包地址（${escHtml(o.usdtNetwork||'BEP20')}）</small>
            <code class="usdt-addr-code">${escHtml(o.usdtAddress)}</code>
          </div>
          <button type="button" class="primary usdt-copy-btn" data-do="copy-text" data-val="${escHtml(o.usdtAddress)}" data-tip="收款钱包地址已复制">
            ${icon('copy')}<span>复制地址</span>
          </button>
        </div>
        <div class="ord-actions-row">
          <button type="button" data-do="cancel" data-order="${o.id}" class="secondary">取消订单</button>
          <button type="button" data-do="poll-order" data-order="${o.id}" class="primary">我已付款 · 立即刷新查账</button>
          ${devBtn}
        </div>
      </div>`
  }else if(isPending && o.payUrl){
    rightPanelHtml=`
      <div class="ord-panel-box">
        <div class="ord-panel-head"><h3>前往收银台完成付款</h3></div>
        <p class="hint" style="margin:8px 0 16px">点击下方按钮跳转至 ${escHtml(payLabel)} 收银台付款，付款完成后本页面每 4 秒自动同步并发放兑换码。</p>
        <a class="primary wide" style="height:46px" href="${o.payUrl}" target="_blank" rel="noopener noreferrer">前往${escHtml(payLabel)}收银台付款 ${icon('external')}</a>
        <div class="ord-actions-row" style="margin-top:14px">
          <button type="button" data-do="cancel" data-order="${o.id}" class="secondary">取消订单</button>
          <button type="button" data-do="poll-order" data-order="${o.id}" class="secondary">我已付款 · 立即刷新</button>
        </div>
      </div>`
  }else if(isDone && Array.isArray(o.codes) && o.codes.length){
    const allCodesText=o.codes.map(c=>c.code).join('\n')
    const redeemBase=resolveRedeemBaseUrl(o.cdkPublicUrl)
    const batchBar=o.codes.length>1?`<div class="line" style="margin-bottom:12px">
      <span>共发放 <strong>${o.codes.length}</strong> 张兑换码</span>
      <button type="button" class="secondary" data-do="copy-text" data-val="${allCodesText.replaceAll('"','&quot;')}">一键复制全部 (${o.codes.length}张)</button>
    </div>`:''
    const cards=o.codes.map((c,idx)=>{
      const jumpUrl=`${redeemBase}/?cdk=${encodeURIComponent(c.code)}`
      return `<div class="ord-cdk-card">
        <div class="ord-cdk-meta">
          <span>已发放套餐 ${o.codes.length>1?`#${idx+1}`:''} · <b>${escHtml(c.title)}</b></span>
          <code class="ord-cdk-code">${escHtml(c.code)}</code>
        </div>
        <div class="ord-actions-row">
          <button type="button" class="secondary" data-do="copy-text" data-val="${escHtml(c.code)}" data-tip="兑换卡密已复制">${icon('copy')} 复制卡密</button>
          <a class="primary" href="${jumpUrl}" target="_blank" rel="noopener noreferrer">一键去兑换站核销 ${icon('external')}</a>
        </div>
      </div>`
    }).join('')
    rightPanelHtml=`
      <div class="ord-panel-box ord-panel-done">
        <div class="ord-panel-head">
          <h3>${icon('check')} 支付已确认 · 兑换卡密已签发</h3>
          <span class="fee-tag fee-zero">可立即核销</span>
        </div>
        ${batchBar}${cards}
      </div>`
  }else if(isPaid){
    rightPanelHtml=`
      <div class="ord-panel-box">
        <div class="ord-panel-head"><h3>${icon('time')} 已确认链上到账 · 正在签发兑换码</h3></div>
        <p class="hint" style="margin:10px 0 16px">您的付款已确认成功，系统正在实时生成 SE- 兑换卡密，请稍候片刻或点击下方按钮刷新领取。</p>
        <button type="button" data-do="poll-order" data-order="${o.id}" class="primary wide">立即刷新领取卡密</button>
      </div>`
  }else if(canRecheckExpiredUsdt){
    const closedHeading=o.state==='cancelled'?'订单已取消':'15 分钟付款窗口已结束'
    rightPanelHtml=`
      <div class="ord-panel-box">
        <div class="ord-panel-head"><h3>${icon('time')} ${closedHeading}</h3></div>
        <p class="hint" style="margin:6px 0 14px">如果您刚才<strong>已经通过交易所或钱包提交了 USDT 提币</strong>（应付 <strong>${escHtml(o.usdtDisplay)} USDT</strong>），45 分钟尾数保护期内点击下方「我已付款 · 重新查账领码」仍可自动核验链上到账并发放卡密；若尚未付款，请重新下单获取最新金额。</p>
        <div class="ord-actions-row">
          ${firstItemId?`<button type="button" class="secondary" data-do="detail" data-id="${firstItemId}">重新下单</button>`:`<button type="button" class="secondary" data-do="back-shop">返回选购</button>`}
          <button type="button" data-do="poll-order" data-order="${o.id}" class="primary">我已付款 · 重新查账领码</button>
        </div>
      </div>`
  }else{
    rightPanelHtml=`
      <div class="ord-panel-box">
        <div class="ord-panel-head"><h3>${states[o.state]||o.state}</h3></div>
        <p class="hint" style="margin:6px 0 16px">当前订单已关闭，未产生扣款或发码。如需购买请返回商品页重新发起订单。</p>
        <div class="ord-actions-row">
          <button type="button" class="secondary" data-do="orders">查看全部订单</button>
          ${firstItemId?`<button type="button" class="primary" data-do="detail" data-id="${firstItemId}">重新选购该套餐</button>`:`<button type="button" class="primary" data-do="back-shop">返回商品中心</button>`}
        </div>
      </div>`
  }

  const errHint=o.lastError?`<p class="hint" style="color:#dc2626;margin-top:12px">提示：${escHtml(o.lastError)}</p>`:''
  const leftTips=(isPending && o.method==='usdt')?`
    <div class="ord-tips">
      <strong>付款注意事项</strong>
      <ul>
        <li>请认准转账网络为 <b>BSC (${escHtml(o.usdtNetwork||'BEP20')})</b>，切勿选错其他链。</li>
        <li>请按右侧 4 位小数精确金额转账；使用币安等交易所提币时请留意手续费（系统已自动兼容币安 0.01U 手续费）。</li>
        <li>链上到账后本页面每 4 秒自动刷新并秒发 <code style="font-family:monospace">SE-</code> 兑换卡密，刷新网页不会丢失本页。</li>
      </ul>
    </div>`:''

  op.innerHTML=`
    <div class="pdp-topbar">
      <button type="button" class="back-btn" data-do="back-shop">← 返回商品列表</button>
      <button type="button" class="back-btn" data-do="orders">${icon('receipt')} 查看全部订单</button>
    </div>
    <div class="ord-page-card">
      <div class="ord-banner">
        <div class="ord-status-badge ${stateTone}">
          ${icon(isPending||isPaid?'time':isDone?'check':'close')}
          <span>${states[o.state]||o.state}</span>
        </div>
        ${countdownHeader}
      </div>
      <div class="ord-grid">
        <div class="ord-summary-col">
          <h3 class="ord-sec-title">订单摘要</h3>
          <div class="ord-items-box">${o.items.map(p=>lineItem(p)).join('')}</div>
          <div class="facts" style="margin-top:14px">
            <div>订单编号<b>${escHtml(o.id)}</b></div>
            <div>支付方式<b>${escHtml(payLabel)}</b></div>
            <div>创建时间<b>${escHtml(localDate(o.created))}</b></div>
            <div>应付总额<b style="color:var(--blue);font-size:15px">${price(o.total)}</b></div>
            ${txRowHtml}
          </div>
          ${leftTips}
          ${errHint}
        </div>
        <div class="ord-cashier-col">
          ${rightPanelHtml}
        </div>
      </div>
    </div>`

  if(isPending && o.expires){
    orderCountdownTimer=setInterval(async()=>{
      if(activeOrderId!==o.id){clearInterval(orderCountdownTimer);orderCountdownTimer=null;return}
      const left=(Number(o.expires)||0)-Date.now()
      const txtEl=$('#usdtCountdownText')
      const boxEl=$('#usdtCountdownBox')
      if(txtEl)txtEl.textContent=formatCountdown(left)
      if(boxEl)boxEl.classList.toggle('urgent',left<60000)
      if(left<=0){
        clearInterval(orderCountdownTimer);orderCountdownTimer=null
        try{orderView(await api('orders/'+o.id),false)}catch{}
      }
    },1000)
  }

  if(isPending || isPaid){
    orderPollTimer=setInterval(async()=>{
      if(activeOrderId!==o.id){clearInterval(orderPollTimer);orderPollTimer=null;return}
      try{
        const latest=await api('orders/'+o.id)
        if(activeOrderId===o.id && (latest.state!==o.state || latest.lastError!==o.lastError)){
          orderView(latest,false)
          if(latest.state==='fulfilled')notice('✅ 链上到账已确认，兑换卡密已自动发放！')
        }
      }catch{}
    },4000)
  }
}
async function orderList(){
  const extLookupLinks=[]
  if(directMode && payOptions.catfkOrderUrl){
    extLookupLinks.push(`<a class="link" href="${payOptions.catfkOrderUrl}" target="_blank" rel="noopener noreferrer">云猫寄售查单 ${icon('external')}</a>`)
  }
  if(directMode && payOptions.j16688OrderUrl){
    extLookupLinks.push(`<a class="link" href="${payOptions.j16688OrderUrl}" target="_blank" rel="noopener noreferrer">16688 平台查单 ${icon('external')}</a>`)
  }
  const catfkLookupHint=extLookupLinks.length?`
    <div class="line" style="padding:10px 12px;border-radius:11px;background:var(--sky);margin-bottom:14px;font-size:13px;flex-wrap:wrap;gap:10px">
      <span>通过支付宝外部收银台付款的订单？</span>
      <span style="display:flex;gap:14px;flex-wrap:wrap">${extLookupLinks.join('')}</span>
    </div>`:''
  if(directMode && !customer){
    show('订单查询',catfkLookupHint+`<div class="blank">${icon('user')}<p>请先登录XXX AI 会员账号查看您的购买订单与兑换码</p><button class="primary" data-do="account">立即登录会员</button></div>`)
    return
  }
  orders=await api(directMode?'orders':'preview-orders')
  show(hosted?'历史模拟订单':'订单查询',catfkLookupHint+(orders.length?`<p>${customer?`会员「${escHtml(customer)}」`:'本浏览器'}的${directMode?'购买':'预览'}订单</p>
   <label class="search">${icon('search')}<input id="localOrdFilter" aria-label="搜索订单" type="search" placeholder="筛选下方订单号或套餐名称"></label>
   <div class="results"></div>`:`<div class="results">${empty('receipt','您的会员账号下暂无购买订单')}</div>`))
  renderOrderRows(orders)
}
function renderOrderRows(list){
  orders=list
  const box=$('.results')
  if(!box || !list.length) return
  const input=$('#localOrdFilter')
  const drawRows=()=>{
    const q=(input?.value||'').toLowerCase().trim()
    box.innerHTML=list.filter(o=>(o.id+' '+o.items.map(title).join(' ')).toLowerCase().includes(q)).map(o=>`
     <button class="order-row" data-do="order" data-order="${escHtml(o.id)}">
       <span><b>${escHtml(o.items.map(i=>title(i)+(i.qty>1?` ×${i.qty}`:'')).join('、'))}</b><small>${escHtml(o.id)}${o.buyerEmail?` · ${escHtml(o.buyerEmail)}`:''}</small></span>
       <span>${price(o.total)}<small>${escHtml(states[o.state]||o.state)}</small></span>${icon('right')}
     </button>`).join('')||'<p>没有找到匹配的订单。</p>'
  }
  if(input)input.oninput=drawRows
  drawRows()
}
function guide(){
  show('新手购买指南',`<div class="steps">
    <section><h3>1 · 登录会员并选购套餐</h3><p>注册或登录XXX AI 会员账号，支持 ChatGPT 全系列套餐，可任选 1～20 张批量购买。</p></section>
    <section><h3>2 · 选择支付方式付款</h3><p>${directMode?'支持 USDT（BEP20 链上自动确认 0 手续费）及支付宝，到账后自动秒发 SE- 兑换码并绑定在您的会员账号下。':'预览版可模拟支付宝付款，无需登录或转账。'}</p></section>
    <section><h3>3 · 一键跳转兑换站核销</h3><p>在订单页点击「一键去兑换站核销」，自动带入卡密完成充值（开通成功自动关停下期续费，保留完整 30 天权益）。</p></section>
   </div><button class="primary wide" data-do="shop">选购套餐 ${icon('arrow')}</button>`)
}
function redeem(){
  const targetUrl=directMode?resolveRedeemBaseUrl():'https://cdk.xxx-upstream.example.com/'
  show('卡密兑换',`<h3>已拿到 SE- 兑换码？</h3><p>前往XXX AI 自助兑换中心验证卡密并完成自动充值（支持单码兑换、批量充值、进度查询与官方账单核验，登录态阅后即焚）。</p>
  <a class="primary wide" href="${targetUrl}" target="_blank" rel="noopener noreferrer">前往自助兑换站 ${icon('external')}</a>`)
}
async function act(action,el){
  const id=Number(el.dataset.id),p=find(id)
  if(hosted){
    if(action==='qq'){
      show('添加 QQ 好友',`<div class="qq-number"><strong>${qq}</strong><button class="secondary" data-do="copy-qq">复制号码</button></div>
        <p>请在 QQ 中确认添加好友。如果没有打开 QQ，可以复制号码，在 QQ 的「添加好友」中搜索。</p>
        <a class="primary wide" href="${contact.href}">打开 QQ 添加好友 ${icon('external')}</a>`)
      return
    }
    if(action==='copy-qq'){
      try{
        await navigator.clipboard.writeText(qq)
        el.textContent='已复制'
      }catch{
        const range=document.createRange()
        range.selectNodeContents($('.qq-number strong'))
        const selection=getSelection()
        selection.removeAllRanges()
        selection.addRange(range)
        notice('请长按号码或用复制快捷键复制。')
      }
      return
    }
    if(action==='detail')return p?cloud.detail(p):notice('请刷新页面后重新选择')
    if(action==='guide')return cloud.guide()
    if(action==='orders')return cloud.lookup()
    if(action==='history')return orderList()
    if(action==='store'||action==='redeem')return cloud.shop()
    if(['buy','checkout','submit','simulate','cancel'].includes(action))return notice('请在云猫处理订单。')
  }
  if(directMode && (action==='qq' || action==='copy-qq')){
    if(action==='qq'){
      show('添加 QQ 好友',`<div class="qq-number"><strong>${qq}</strong><button class="secondary" data-do="copy-qq">复制号码</button></div>
        <p>如有大额采购或售后咨询，可在 QQ 中添加客服好友。</p>
        <a class="primary wide" href="${contact.href}">打开 QQ 添加好友 ${icon('external')}</a>`)
      return
    }
    try{await navigator.clipboard.writeText(qq);el.textContent='已复制'}catch{notice('QQ: '+qq)}
    return
  }
  switch(action){
    case 'pick-pay':{
      selectedPayMethod=el.dataset.method
      const items=(checkout?.items||[]).map(it=>{const prod=find(it.id);return prod?{...prod,qty:it.qty}:null}).filter(Boolean)
      if(items.length)confirmOrder(items)
      return
    }
    case 'pdp-pick-pay':{
      selectedPayMethod=el.dataset.method
      if(p)renderProductPage(p,false)
      return
    }
    case 'back-shop':{
      closeOrderPage(true)
      closeProductPage(true)
      window.scrollTo({top:0,behavior:'smooth'})
      return
    }
    case 'share-item':{
      const shareUrl=`${location.origin}/#item-${id}`
      try{await navigator.clipboard.writeText(shareUrl);notice('商品详情链接已复制')}catch{notice(shareUrl)}
      return
    }
    case 'pre-buy':{
      const buyQ=directMode?Number(el.dataset.qty||detailQty||1):1
      return openPreBuyConfirm(p,buyQ)
    }
    case 'confirm-buy':{
      const buyQ=directMode?Number(el.dataset.qty||detailQty||1):1
      if(directMode && p){
        const extJump=resolveExternalAlipayJump(p,buyQ)
        if(extJump){
          window.open(extJump.url,'_blank','noopener,noreferrer')
          dismiss()
          notice(`已打开【${extJump.shortName}】收银台，付款领取卡密后点击顶部「卡密兑换」即可充值`)
          return
        }
        return submitDirectOrderNow(p,buyQ)
      }
      return confirmOrder([{...p,qty:buyQ}])
    }
    case 'detail-qty':{
      const maxStock=Number.isInteger(p?.stock)&&p.stock>0?Math.min(20,p.stock):20
      detailQty=Math.min(maxStock,Math.max(1,detailQty+Number(el.dataset.delta||0)))
      if(p){
        if(directMode && activeProductId===p.id)renderProductPage(p,false)
        else detail(p,false)
      }
      return
    }
    case 'item-qty':{
      const delta=Number(el.dataset.delta||0)
      if(checkout){
        const curItems=checkout.items.map(it=>{
          const prod=find(it.id)
          if(!prod)return null
          const nextQ=it.id===id?Math.min(20,Math.max(1,it.qty+delta)):it.qty
          return {...prod,qty:nextQ}
        }).filter(Boolean)
        return confirmOrder(curItems)
      }
      return
    }
    case 'pwd-lookup':{
      const q=$('#lkQuery')?.value?.trim()||''
      const pw=$('#lkPwd')?.value||''
      const found=await api('orders/lookup',{query:q,queryPassword:pw})
      if(q.includes('@')){buyerEmailDraft=q;localStorage.setItem('xl_buyer_email',q)}
      if(found.length===1)return orderView(found[0])
      let box=$('.results')
      if(box)renderOrderRows(found)
      notice(`成功找回 ${found.length} 笔订单`)
      return
    }
    case 'copy-text':{
      try{
        await navigator.clipboard.writeText(el.dataset.val||'')
        notice(el.dataset.tip||'已复制到剪贴板')
        const sp=el.querySelector('span')
        if(sp && !el.dataset.origLabel){
          el.dataset.origLabel=sp.textContent
          sp.textContent='✓ 已复制'
          setTimeout(()=>{if(sp)sp.textContent=el.dataset.origLabel;delete el.dataset.origLabel},1800)
        }
      }catch{notice('请手动复制')}
      return
    }
    case 'poll-order':{
      const origTxt=el.textContent
      el.disabled=true
      el.textContent='链上查账中...'
      try{
        const ord=await api('orders/'+el.dataset.order)
        orderView(ord)
        if(ord.state==='fulfilled')notice('✅ 链上到账已确认，兑换卡密已自动发放！')
        else if(ord.state==='paid')notice('✅ 已确认链上到账，正在签发兑换卡密...')
        else notice('暂未查到匹配的链上到账记录（交易所提币通常需 1~3 分钟上链，请稍候再点刷新）')
      }finally{
        el.disabled=false
        el.textContent=origTxt
      }
      return
    }
    case 'dev-pay':return orderView(await api('orders/'+el.dataset.order+'/dev-pay',{}))
    case 'account':return accountView()
    case 'register':return accountView(true)
    case 'reset-pwd':return memberForm('reset')
    case 'logout':pendingBuyItems=null;checkout=null;await api('logout',{});setCustomer(null);closeOrderPage(true);dismiss();return notice('已退出会员账号')
    case 'close': return dismiss()
    case 'theme': return theme(!document.documentElement.classList.contains('dark'))
    case 'guide': return guide()
    case 'redeem': return redeem()
    case 'menu':return show('XXX AI','<div class="links"><button data-do="shop">商品中心</button>'+(hosted?'':'<button data-do="orders">订单查询</button>')+'<button data-do="guide">购买指南</button><button data-do="redeem">'+(hosted?'云猫店铺':'卡密兑换')+'</button></div>')
    case 'shop':dismiss();closeOrderPage(false);closeProductPage(false);location.hash='shop';$('#shop').scrollIntoView();return
    case 'retry':return load()
    case 'clear':search.value='';sort.value='default';return filter('全部')
    case 'detail':return detail(p)
    case 'buy':{
      const buyQ=directMode?Number(el.dataset.qty||detailQty||1):1
      return confirmOrder([{...p,qty:buyQ}])
    }
    case 'submit':{
      let submitPayload=checkout
      if(directMode){
        if(!customer){
          pendingBuyItems=(checkout?.items||[]).map(it=>{const prod=find(it.id);return prod?{...prod,qty:it.qty}:null}).filter(Boolean)
          notice('请先登录会员账号后再提交订单')
          return memberForm('login')
        }
        submitPayload={
          account:customer,
          intent:checkout.intent,
          items:checkout.items,
          total:checkout.total,
          method:selectedPayMethod,
          email:customer
        }
      }
      const order=await api(directMode?'orders':'preview-orders',submitPayload)
      checkout=null
      draw()
      return orderView(order)
    }
    case 'simulate':case 'cancel':return orderView(await api((directMode?'orders/':'preview-orders/')+el.dataset.order+'/'+action,{}))
    case 'orders':return orderList()
    case 'order':{
      if(directMode){
        try{return orderView(await api('orders/'+el.dataset.order))}catch{}
      }
      return orderView(orders.find(o=>o.id===el.dataset.order))
    }
  }
}
document.addEventListener('click',async e=>{
  const el=e.target.closest('[data-do],[data-filter]')
  if(!el||busy||el.disabled)return
  if(el.dataset.filter) return filter(el.dataset.filter)
  const action=el.dataset.do
  const lock=['submit','simulate','cancel','orders'].includes(action)
  const text=el.innerHTML
  if(lock){
    busy=true
    el.disabled=true
    if(action==='submit')el.textContent='正在核对库存…'
  }
  try{await act(action,el)}
  catch(err){
    if(action==='submit'){load();syncCustomer()}
    notice(err instanceof TypeError?'网络连接失败，请稍后再试。':err.message)
  }finally{
    if(lock){
      busy=false
      el.disabled=false
      el.innerHTML=text
    }
  }
})
function nav(){
  const shop=$('#shop').getBoundingClientRect().top<=100
  document.querySelectorAll('nav a').forEach((a,i)=>a.classList.toggle('active',!!i===shop))
}
addEventListener('scroll',nav,{passive:true})
nav()
syncCustomer()
if(directMode)api('pay-options').then(d=>{payOptions=d;if(d.methods?.[0])selectedPayMethod=d.methods[0].id}).catch(()=>{})
load()
if(!isPublic)api(directMode?'orders':'preview-orders').catch(()=>{})
function setCustomer(name){
  customer=name
  if(name){buyerEmailDraft=name;localStorage.setItem('xl_buyer_email',name)}
  const button=$('[data-do=account]')
  button.setAttribute('aria-label',name?'会员中心':'顾客登录')
  button.classList.toggle('member',!!name)
  button.querySelector('span').textContent=name?'我的':'登录'
}
async function syncCustomer(){
  if(!showMemberEntry)return
  try{setCustomer((await api('session')).name)}catch{setCustomer(null)}
}
function accountView(register=false){
  if(!showMemberEntry)return
  if(customer){
    show('会员中心',`<div class="identity">${icon('user')}<strong></strong></div>
      <p>${hosted?'你已登录XXX AI。购买记录和兑换码请在云猫查询。':'在任意设备登录本会员账号即可随时查看订单并提取兑换码。'}</p>
      <div class="actions"><button data-do="logout" class="secondary">退出登录</button>
      <button class="primary" data-do="orders">我的订单</button></div>`)
    $('.identity strong').textContent=customer
    return
  }
  return memberForm(register?'signup':'login')
}
let loader,widget
function clearWidget(){
  if(widget!=null)window.turnstile?.remove(widget)
  widget=null
}
dialog.addEventListener('close',clearWidget)
function challengeScript(){
  if(window.turnstile)return Promise.resolve()
  if(!loader)loader=new Promise((resolve,reject)=>{
    const script=document.createElement('script')
    script.src='https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit'
    script.onload=resolve
    script.onerror=()=>{loader=null;script.remove();reject()}
    document.head.append(script)
  })
  return loader
}
async function memberForm(mode,proof){
  clearWidget()
  const register=mode==='signup',reset=mode==='reset',test=mode==='test',mail=register||reset||test
  const label=reset?'重置密码并登录':register?'注册并登录':'登录'
  const prefillEmail=(!test&&buyerEmailDraft)?buyerEmailDraft.replaceAll('"','&quot;'):''
  show(test?'测试注册验证':reset?'找回并重置密码':register?'邮箱注册':'会员登录',`<form id="auth" class="auth">
    <p>${test?'使用后台保存的测试邮箱收取验证码，然后回到店主后台完成验证。此处不会创建账号。':hosted?'使用XXX AI 账号。云猫下单和查单无需登录。':reset?'输入您注册时的会员邮箱与新密码，通过邮箱 6 位验证码验证后立即重置并自动登录。':register?'注册XXX AI 会员账号，登录后可在任意设备随时查看订单与提取卡密。':'使用邮箱与密码登录XXX AI 会员中心。'}</p>
    <label>邮箱<input type="email" inputmode="email" autocomplete="username" name="email" value="${prefillEmail}" placeholder="请输入邮箱地址" maxlength="254" required></label>
    ${test?'':`<label>${reset?'设置新密码':'密码'}<input type="password" required name="password" autocomplete="${register||reset?'new':'current'}-password" minlength="8" maxlength="128" placeholder="${register||reset?'至少 8 位新密码':'请输入登录密码'}"></label>`}
    <div class="check-label">人机验证</div><div class="challenge"></div>
    <div class="check-state" role="status">正在检查验证服务…</div>
    ${mail?`<label for="mailCode" class="otp-label">${test?'测试邮件':'邮箱验证码'}</label>
      <div class="otp-row">${test?'<span>仅发送至测试邮箱</span>':'<input id="mailCode" name="code" inputmode="numeric" autocomplete="one-time-code" pattern="[0-9]{6}" maxlength="6" required placeholder="6 位验证码">'}
      <button type="button" class="secondary" id="mailSend" disabled>发送验证码</button></div>`:''}
    <div role="alert"></div>
    ${test?'':`<button type="submit" class="primary wide" disabled>${label}</button>
    <div style="display:flex;justify-content:${!register&&!reset?'space-between':'center'};align-items:center;gap:12px;margin-top:16px;flex-wrap:wrap">
      <button data-do="${register||reset?'account':'register'}" class="link" type="button" style="font-size:14px">${register||reset?'返回会员登录':'还没有账号？邮箱注册'}</button>
      ${!register&&!reset?'<button data-do="reset-pwd" class="link" type="button" style="font-size:14px">忘记密码？验证码重置</button>':''}
    </div>`}
  </form>`)
  const form=$('#auth'),email=form.elements.email,pwdInput=form.elements.password,send=$('#mailSend'),submit=form.querySelector('[type=submit]')
  const status=form.querySelector('.check-state'),hint=form.querySelector('[role=alert]'),box=form.querySelector('.challenge')
  const current=()=>form.isConnected&&dialog.open
  let human='',issued='',until=0,ready=false,passwordOnly=false,localCheckMode=false
  const address=()=>email.value.trim().toLowerCase()
  const codeInput=form.elements.code
  const update=()=>{
    if(!current())return
    if(passwordOnly){
      const validPw=pwdInput&&pwdInput.value.trim().length>=8
      if(submit)submit.disabled=busy||!ready||!address()||!validPw
      return
    }
    if(send){
      const remaining=Math.ceil((until-Date.now())/1000)
      send.disabled=busy||!ready||remaining>0||!human
      send.textContent=remaining>0?remaining+' 秒后重发':issued?'重新发送':'发送验证码'
    }
    const needOtp=register||reset
    const validOtp=!needOtp||(codeInput&&/^\d{6}$/.test(codeInput.value.trim()))
    if(submit)submit.disabled=busy||!ready||(needOtp?(!issued||issued!==address()||!validOtp):!human)
  }
  email.oninput=update
  if(pwdInput)pwdInput.oninput=update
  if(codeInput)codeInput.oninput=update

  function renderOneClickBox(verifiedDone=false){
    if(!localCheckMode||!current())return
    if(verifiedDone){
      box.innerHTML=`<div style="display:flex;align-items:center;gap:10px;padding:11px 14px;border-radius:10px;border:1px solid #10b981;background:rgba(16,185,129,0.08);color:#059669;font-size:14px;font-weight:600;margin-top:6px">
        <span style="display:inline-grid;place-items:center;width:22px;height:22px;border-radius:6px;background:#10b981;color:#fff">${icon('check')}</span>
        <span>人机安全验证已通过</span>
      </div>`
      return
    }
    human=''
    update()
    box.innerHTML=`<button type="button" id="oneClickHumanBtn" style="width:100%;display:flex;align-items:center;justify-content:space-between;padding:11px 14px;border-radius:10px;border:1px solid var(--border);background:var(--soft);cursor:pointer;margin-top:6px;font-size:14px">
      <span style="display:inline-flex;align-items:center;gap:10px">
        <span id="ocBox" style="display:inline-grid;place-items:center;width:22px;height:22px;border-radius:6px;border:2px solid #94a3b8;background:var(--panel)"></span>
        <span id="ocText" style="font-weight:500;color:var(--ink)">点击此处进行人机验证</span>
      </span>
      <span style="font-size:11px;color:var(--muted)">XXX安全盾</span>
    </button>`
    const btn=box.querySelector('#oneClickHumanBtn'),ocBox=box.querySelector('#ocBox'),ocText=box.querySelector('#ocText')
    btn.onclick=async()=>{
      if(btn.disabled||human)return
      btn.disabled=true
      ocText.textContent='正在智能检测环境…'
      ocBox.style.borderColor='var(--blue)'
      try{
        const t0=performance.now()
        const {challengeId,prefix}=await api('human-challenge')
        const enc=new TextEncoder()
        let foundNonce=-1
        for(let n=0;n<200000;n++){
          const buf=await crypto.subtle.digest('SHA-256',enc.encode(`${challengeId}:${prefix}:${n}`))
          const b=new Uint8Array(buf)
          if(b[0]===0 && (b[1]&0xf0)===0){foundNonce=n;break}
        }
        const elapsed=performance.now()-t0
        if(elapsed<260)await new Promise(r=>setTimeout(r,260-elapsed))
        if(!current())return
        if(foundNonce<0)throw new Error('验证超时')
        human=`${challengeId}:${foundNonce}`
        btn.style.borderColor='#10b981'
        btn.style.background='rgba(16,185,129,0.08)'
        ocBox.style.borderColor='#10b981'
        ocBox.style.background='#10b981'
        ocBox.style.color='#fff'
        ocBox.innerHTML=icon('check')
        ocText.style.color='#059669'
        ocText.style.fontWeight='600'
        ocText.textContent='验证通过'
        update()
      }catch{
        if(!current())return
        btn.disabled=false
        ocBox.style.borderColor='#ef4444'
        ocText.textContent='验证未完成，请点击重试'
      }
    }
  }

  form.onsubmit=async e=>{
    e.preventDefault()
    if(!submit||busy||submit.disabled)return
    busy=true;hint.textContent='';submit.textContent=reset?'重置中…':register?'注册中…':'登录中…';update()
    try{
      const authEndpoint=reset?'reset-password':(register?'register':'login')
      const result=await api(authEndpoint,{email:address(),password:form.elements.password.value,human,code:form.elements.code?.value?.trim()})
      clearWidget()
      setCustomer(result.name)
      notice(reset?'密码已重置成功，已为您自动登录':register?'注册成功，已自动登录会员账号':'欢迎回来，'+result.name)
      if(pendingBuyItems && pendingBuyItems.length){
        const resumeItems=pendingBuyItems
        pendingBuyItems=null
        if(directMode && resumeItems.length===1){
          const first=find(resumeItems[0].id)||resumeItems[0]
          return openPreBuyConfirm(first,resumeItems[0].qty||1)
        }
        return confirmOrder(resumeItems)
      }
      accountView()
    }catch(err){
      hint.textContent=err.message
      if(!register&&!reset&&!passwordOnly){
        human=''
        if(localCheckMode)renderOneClickBox(false)
        else window.turnstile?.reset(widget)
      }
    }finally{busy=false;submit.textContent=label;update()}
  }
  if(send)send.onclick=async()=>{
    if(!email.reportValidity()||send.disabled||busy)return
    busy=true;hint.textContent='';email.readOnly=true;update();send.textContent='发送中…'
    let sendOk=false
    try{
      await api(reset?'send-reset-code':'send-code',{email:address(),human,proof})
      sendOk=true
      issued=address();until=Date.now()+60000
      status.textContent=test?'请在店主后台输入邮件中的验证码。':'6 位验证码已发送至您的邮箱，5 分钟内有效（若未收到请查看垃圾邮件）。'
      form.elements.code?.focus()
      const timer=setInterval(()=>{update();if(!current()||Date.now()>=until)clearInterval(timer)},1000)
    }catch(err){hint.textContent=err.message}
    finally{
      email.readOnly=false;busy=false;human='';update()
      if(localCheckMode){
        if(sendOk){
          // Keep clean green verified badge after email code is sent so user never has to verify twice!
          renderOneClickBox(true)
          setTimeout(()=>{if(current())renderOneClickBox(false)},60000)
        }else{
          renderOneClickBox(false)
        }
      }else if(current()&&widget!=null){
        if(issued){
          clearWidget();box.hidden=true
          const retry=()=>{if(current()){box.hidden=false;render()}}
          setTimeout(retry,60000)
        }else window.turnstile.reset(widget)
      }
    }
  }
  let options
  function render(){
    if(!current())return
    widget=window.turnstile.render(box,{
      sitekey:options.siteKey,action:reset?'reset':(mail?'signup':'login'),size:box.clientWidth<300?'compact':'flexible',
      theme:document.documentElement.classList.contains('dark')?'dark':'light',language:'zh-cn',
      callback:value=>{human=value;if(!issued)status.textContent='';update()},
      'expired-callback':()=>{human='';update()},
      'error-callback':()=>{human='';status.textContent='人机验证加载失败，请重新打开窗口。';update();return true}
    })
  }
  try{
    options=await api('auth-options')
    if(!current())return
    if(options.directPasswordAuth&&!test){
      if(reset){
        status.classList.add('hint')
        status.textContent='当前未启用邮件验证码服务，请联系客服协助重置密码。'
        for(const input of form.querySelectorAll('input'))input.disabled=true
        return
      }
      passwordOnly=true
      ready=true
      for(const sel of ['.check-label','.challenge','.check-state','.otp-label','.otp-row']){
        const el=form.querySelector(sel)
        if(el)el.remove()
      }
      update()
      return
    }
    if(options.siteKey==='local_svg'&&(options.ready||test)){
      localCheckMode=true
      ready=true
      status.textContent=''
      renderOneClickBox(false)
      update()
      return
    }
    if(!options.siteKey||(!options.ready&&!test)){
      status.classList.add('hint')
      status.textContent=hosted?'会员登录和注册暂未开放。你仍可浏览套餐、前往云猫下单。':'会员邮件验证暂未配置，您可直接选购套餐并凭查单密码跨设备查单。'
      for(const input of form.querySelectorAll('input'))input.disabled=true
      return
    }
    status.textContent='请完成人机验证。'
    await challengeScript()
    ready=true;render();update()
  }catch{status.textContent='暂时无法加载验证服务，请稍后重新打开。'}
}
if(/^#verify=[a-f0-9]{64}$/.test(location.hash)){
  const proof=location.hash.slice(8)
  history.replaceState(null,'',location.pathname)
  memberForm('test',proof)
}
addEventListener('popstate',()=>{
  if(!directMode)return
  const om=location.hash.match(/^#order-(XY[A-F0-9]{12,16})$/i)
  if(om){
    api('orders/'+om[1].toUpperCase()).then(o=>orderView(o,false)).catch(()=>closeOrderPage(true))
    return
  }
  const m=location.hash.match(/^#item-(\d+)$/)
  if(m){
    const tp=find(Number(m[1]))
    if(tp)return renderProductPage(tp,true)
  }
  if(activeOrderId)closeOrderPage(false)
  if(activeProductId)closeProductPage(false)
})
document.querySelectorAll('header nav a, header .brand').forEach(a=>{
  a.addEventListener('click',()=>{
    if(activeOrderId)closeOrderPage(false)
    if(activeProductId)closeProductPage(false)
  })
})
window.addEventListener('focus',async()=>{
  const before=customer
  silentRefresh()
  await syncCustomer()
  if(before!==customer&&dialog.open&&!busy)dialog.close()
})
document.addEventListener('visibilitychange',()=>{
  if(document.visibilityState==='visible')silentRefresh()
})
setInterval(()=>{
  if(document.visibilityState==='visible')silentRefresh()
},4000)
