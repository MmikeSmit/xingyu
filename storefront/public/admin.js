import {hosted,store} from './cloud-ui.js'
const directMode=document.body.dataset.shop==='direct'
const $=s=>document.querySelector(s)
const icons={
 box:'m3 7 9-5 9 5v10l-9 5-9-5ZM3 7l9 5 9-5m-9 5v10M7 5l10 5',
 orders:'M5 3h14v18l-3.5-2.5L12 21l-3.5-2.5L5 21zM9 8h6m-6 4h5',
 people:'M14 8a4 4 0 1 0-8 0 4 4 0 1 0 8 0ZM3 21v-2c0-6 14-6 14 0v2M18 5q4 3 0 6m1 4q3 1 3 5',
 time:'M3 12a9 9 0 1 0 2-6l-2 3m0-5v5h5m4-2v5l3 2',
 external:'M13 4h7v7m0-7-10 10m-1-9H4v15h15v-5',
 exit:'M10 4H4v16h6M9 12h12m-4-4 4 4-4 4',
 search:'M18 10.5a7.5 7.5 0 1 1-15 0 7.5 7.5 0 1 1 15 0ZM16 16l5 5',
 refresh:'M20 10a8 8 0 1 0-1 7m1-13v6h-6',close:'M6 6l12 12M6 18 18 6',
 check:'M21 12a9 9 0 1 0-18 0 9 9 0 1 0 18 0M8 12l3 3 5-6',
 alarm:'M11 4 2 20h20L13 4q-1-2-2 0ZM12 10v3m0 3v.3',
 hidden:'M3 3l18 18M3 8l-2 4q6 9 15 6m-8-12q8-3 15 6l-3 4M10 10a3 3 0 0 0 4 4',
 edit:'M4 20l4-1L21 6l-3-3L5 16zm11-14 3 3M3 21h17'
}
const icon=name=>`<svg class="icon" aria-hidden="true" viewBox="0 0 24 24"><path d="${icons[name]}"/></svg>`
document.querySelectorAll('[data-icon]').forEach(el=>el.outerHTML=icon(el.dataset.icon))
const pages={
 products:['商品管理','box','搜索商品或地区'],
 orders:['订单管理','orders','搜索订单号、商品或会员'],
 members:['会员列表','people','搜索邮箱'],
 changes:['操作记录','time','搜索商品']
}
if(hosted){
  pages.products[2]='搜索套餐或规格'
  pages.orders[0]='历史模拟订单'
  $('.source b').textContent='云猫 · XXX AI'
  $('.source p').textContent='支付宝付款由云猫处理'
  $('.pilot').textContent='店主管理'
  const jump=document.createElement('a')
  jump.href='https://xxx-shop-a.example/merchant/XXX'
  jump.rel='noopener noreferrer'
  jump.target='_blank'
  jump.className='link cloud-admin'
  jump.innerHTML='云猫商户后台 '+icon('external')
  $('.heading').after(jump)
}
if(directMode){
  $('.source b').textContent='自营核销站直连'
  $('.source p').textContent='USDT + 支付宝/微信自动发码'
  $('.pilot').textContent='自营正式模式'
  const gwBtn=$('#gatewayBtn')
  if(gwBtn)gwBtn.hidden=false
}
const labels=directMode
  ?{pending:'待支付',paid:'已付待发码',fulfilled:'已自动发码',expired:'已超时',cancelled:'已取消'}
  :{pending:'待模拟付款',simulated:'模拟完成',cancelled:'已取消'}
const money=n=>n==null?'—':'¥'+(n/100).toFixed(2)
const date=n=>n?new Date(n).toLocaleString('zh-CN',{hour12:false}):'—'
const esc=s=>String(s).replaceAll('&','&amp;').replaceAll('<','&lt;').replaceAll('>','&gt;').replaceAll('"','&quot;')
const text=(selector,s)=>{$(selector).textContent=s}
const chip=(label,tone='')=>`<span class="chip ${tone}">${label}</span>`
const title=p=>p.brand+' '+p.plan
const auth=$('#signin'),dlg=$('dialog'),search=$('.search input')
let page='products',selection='',setup=false,loading=false,stockError='',reportError='',member=null
let stock={products:[]},report={orders:[],members:[],changes:[]}
function flash(msg){
  const el=$('#message')
  el.textContent=msg
  el.hidden=false
  clearTimeout(flash.timer)
  flash.timer=setTimeout(()=>el.hidden=true,3000)
}
async function api(path,body){
  const r=await fetch('/api/admin/'+path,body?{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)}:{})
  const data=await r.json()
  if(!r.ok){
    if(r.status===401 && path!=='login')location.reload()
    throw Error(data.error||'请求失败，请重试。')
  }
  return data
}
async function openGate(){
  try{
    const s=await api('session')
    if(s.active)return start()
    setup=s.setup
    text('#entry-title',setup?'设置店主密码':'登录商家后台')
    text('#entry-hint',setup?'首次使用，请为商城设置独立管理密码。':'使用店主密码管理商品、会员和订单。')
    $('#repeat').hidden=!setup
    auth.elements.repeat.required=setup
    auth.elements.password.autocomplete=setup?'new-password':'current-password'
    auth.elements.password.placeholder=setup?'至少 12 位，请单独设置':'输入店主密码'
    auth.hidden=false
    text('#signin button',setup?'设置密码并进入后台':'登录后台')
  }catch{text('#entry-hint','暂时无法连接本地服务，请刷新重试。')}
}
auth.onsubmit=async e=>{
  e.preventDefault()
  const password=auth.elements.password.value
  if(setup&&password!==auth.elements.repeat.value)return text('#signin [role=alert]','两次输入的密码不一致。')
  $('#signin button').disabled=true
  try{
    await api(setup?'setup':'login',{password})
    auth.reset()
    start()
  }catch(err){text('#signin [role=alert]',err.message)}
  finally{$('#signin button').disabled=false}
}
$('#logout').onclick=async()=>{
  try{await api('logout',{});location.reload()}catch(err){flash(err.message)}
}
function start(){
  $('.gate').hidden=true
  document.body.classList.add('ready')
  $('#sections').innerHTML=Object.entries(pages).map(([key,[name,symbol]])=>`<button data-page="${key}">${icon(symbol)}${name}</button>`).join('')
  switchPage('products')
  refresh()
}
function switchPage(key){
  page=key; selection='';member=null;search.value=''
  text('#title',pages[page][0]);search.placeholder=pages[page][2]
  document.querySelectorAll('[data-page]').forEach(el=>el.setAttribute('aria-current',String(el.dataset.page===page)))
  render()
}
async function refresh(force=false){
  if(loading)return
  loading=true
  $('#syncBtn').disabled=true
  render()
  const [a,b]=await Promise.allSettled([api(force?'refresh':'products'),api('orders')])
  stockError=a.status==='rejected'?a.reason.message:''
  reportError=b.status==='rejected'?b.reason.message:''
  stock=a.value||{products:[]}
  report=b.value||{orders:[],changes:[],members:[]}
  text('#connection',stockError?'加载失败':directMode?'核销站商品目录已就绪':hosted?'本地展示目录':stock.signed?'代理接口已连接':'公开目录已连接')
  loading=false
  $('#syncBtn').disabled=false
  render()
}
$('#syncBtn').onclick=()=>refresh(true)
function metric([label,count,symbol]){
  return `<div class="metric"><i>${icon(symbol)}</i><div>${label}<strong>${count}</strong></div></div>`
}
const stockGroup=p=>!p.visible?'已下架':p.available?'可售':p.reason==='已售罄'?'已售罄':'需核对'
function render(){
  const products=stock.products,{orders,changes,members}=report
  const sale=products.filter(p=>p.available).length
  const sold=products.filter(p=>stockGroup(p)==='已售罄').length
  const hidden=products.filter(p=>!p.visible).length
  const counts=key=>orders.filter(o=>o.state===key).length
  const tabs={products:['全部','可售','已售罄','已下架','需核对'],orders:['全部',...Object.values(labels)],members:['全部','已下单','未下单'],changes:['全部','调价','上架','下架']}
  const metrics={
   products:[['同步商品',products.length,'box'],['可售',sale,'check'],['已售罄',sold,'time'],['已下架',hidden,'hidden']],
   orders:directMode
     ?[['订单总数',orders.length,'orders'],['已自动发码',counts('fulfilled'),'check'],['待支付/待发码',counts('pending')+counts('paid'),'time'],['已取消/超时',counts('cancelled')+counts('expired'),'close']]
     :[['预览订单',orders.length,'orders'],['模拟完成',counts('simulated'),'check'],['待模拟付款',counts('pending'),'time'],['已取消',counts('cancelled'),'close']],
   members:[],changes:[]
  }
  const captions={
   products:stock.timestamp?'最近刷新于 '+date(stock.timestamp):(directMode?'XXX自营商品目录与成本底线保护':'从上游同步商品与库存'),
   orders:directMode
     ?(member?'会员「'+member+'」的自营购买订单 · 顶部数字为最近 500 单统计':'最近 500 笔自营真实订单（支持核查收款与手动补发卡密）')
     :(member?'会员「'+member+'」的预览订单 · 顶部数字为最近 500 单统计':'最近 500 笔预览订单，仅含模拟支付'),
   members:directMode?'展示最近注册的 500 位XXX会员及自动发码订单统计':'展示最近注册的 500 位会员，订单数包含所有预览状态',
   changes:'最近 100 次商品改动，按操作时间倒序排列'
  }
  if(hosted){
    metrics.products=[['套餐总数',products.length,'box'],['展示中',sale,'check'],['已隐藏',hidden,'hidden']]
    tabs.products=['全部','展示中','已隐藏']
    captions.products='售价和库存由云猫管理。这里可调整XXX页面上的参考价和展示状态。'
    captions.orders='云猫订单和收款请在云猫商户后台查看。这里只列出本地模拟订单。'
    captions.members='XXX会员及模拟订单统计，不包含云猫买家信息。'
    captions.changes='本地参考价和展示状态的修改记录，不影响云猫店铺。'
  }
  text('#subtitle',captions[page])
  const failure=page==='products'?stockError:reportError
  $('#metrics').hidden=!!failure||!metrics[page].length||loading
  $('#metrics').innerHTML=metrics[page].map(metric).join('')
  $('#switches').innerHTML=tabs[page].map(label=>`<button data-tab="${label}" aria-pressed="${label===(selection||'全部')}">${label}</button>`).join('')+(member?'<button data-page="orders">清除会员筛选 ×</button>':'')+(directMode&&page==='products'?'<button data-create-product="1" style="margin-left:auto;background:#2563eb;color:#fff;border-color:#2563eb">+ 新增商品</button>':'')
  text('#footnote',page==='products'?(directMode?'成本参考价用于防亏本调价保护（商城上架售价不得低于成本参考底线）。':stock.signed?'价差按代理拿货价计算，未扣支付和售后费用。':'上游公开价仅供参考。价差按公开价计算，实际拿货成本和利润需另行核对。'):'')
  if(hosted)text('#footnote',page==='products'?'库存以云猫为准。云猫调价后，请在这里同步更新展示的参考价。':'')
  if(loading||failure){
    $('#list').innerHTML=`<div class="nothing">${loading?'正在加载…':esc(failure)}</div>`
    return
  }
  rows()
}
function table(columns,entries){
  const th=columns.map(s=>`<th>${s}</th>`).join('')
  const body=entries.map(values=>`<tr>${values.map((v,i)=>`<td data-label="${columns[i]}">${v}</td>`).join('')}</tr>`).join('')
  $('#list').innerHTML=entries.length?`<table><thead><tr>${th}</tr></thead><tbody>${body}</tbody></table>`:'<div class="nothing">暂无符合条件的记录</div>'
}
const brandMark=p=>p.brand==='ChatGPT'?'knot':p.brand==='Claude'?'claude':p.brand==='Grok'?'grok':p.brand==='Gemini'?'gemini':'muse'
const safeTheme=t=>['mint','blue','purple','orange','slate'].includes(t)?t:'blue'
const thumbnail=p=>`<div class="namecell"><i class="mini ${safeTheme(p.theme)}"><span class="${brandMark(p)}"></span></i><div><strong>${esc(title(p))}</strong><small>${hosted?esc([p.edition,p.days?p.days+' 天':'时长未标注'].filter(Boolean).join(' · ')):esc(p.country?p.country+(p.days?' · '+p.days+' 天':''):p.brand)} · #${Number(p.id)}</small></div></div>`
function rows(){
  const q=search.value.trim().toLowerCase()
  const match=(...values)=>values.join(' ').toLowerCase().includes(q)
  const selected=label=>!selection||selection==='全部'||selection===label
  if(page==='products'){
    if(hosted){
      const display=p=>p.visible?'展示中':'已隐藏'
      const filtered=stock.products.filter(p=>match(title(p),p.edition,p.id)&&selected(display(p)))
      table(['套餐','本地参考价','云猫商品页','展示状态','操作'],filtered.map(p=>[
        thumbnail(p),`<b>${money(p.price)}</b>`,
        p.visible?`<a class="link" target="_blank" rel="noopener noreferrer" href="/go/${p.id}/${p.price}">核对商品 ${icon('external')}</a>`:`<a class="link" target="_blank" rel="noopener noreferrer" href="${store}">访问店铺</a>`,
        chip(display(p),p.visible?'good':''),
        `<span style="display:inline-flex;gap:10px;align-items:center"><button class="link" style="color:${p.visible?'#dc2626':'#059669'};font-weight:600" data-toggle-shelf="${p.id}">${p.visible?'下架':'上架'}</button><button class="link" data-edit="${p.id}">${icon('edit')}编辑</button></span>`]))
      return
    }
    const products=stock.products.filter(p=>match(title(p),p.country,p.id)&&selected(stockGroup(p)))
    table(['套餐',directMode?'成本参考底线':stock.signed?'代理拿货价':'上游公开价','店铺售价','单份价差','销售状态','操作'],products.map(p=>{
      const difference=p.price-p.reference
      const state=stockGroup(p)
      const label=state==='需核对'?(p.reference>p.price?'售价偏低':p.reason):p.available&&p.status==='库存紧张'?p.status:state
      const stockBadge=p.stock===0?'缺货(0张)':Number.isInteger(p.stock)?`余 ${p.stock} 张`:'不限库存'
      return [thumbnail(p),money(p.reference),`<b>${money(p.price)}</b>`,p.reference?`<span class="${difference>0?'positive':difference<0?'negative':'muted'}">${difference>0?'+':''}${money(difference)}</span>`:'—',
       chip(`${label} · ${stockBadge}`,p.available?'good':state==='需核对'?'warn':''),
       `<span style="display:inline-flex;gap:10px;align-items:center"><button class="link" style="color:${p.stock===0?'#059669':'#d97706'};font-weight:600" data-toggle-stock="${p.id}">${p.stock===0?'恢复有货':'设为缺货'}</button><button class="link" style="color:${p.visible?'#dc2626':'#059669'};font-weight:600" data-toggle-shelf="${p.id}">${p.visible?'下架':'上架'}</button><button class="link" data-edit="${p.id}">${icon('edit')}编辑</button>${directMode?`<button class="link" style="color:#dc2626" data-del-prod="${p.id}">删除</button>`:''}</span>`]
    }))
  }else if(page==='orders'){
    const orders=report.orders.filter(o=>(!member||o.member===member)&&selected(labels[o.state])&&match(o.id,o.member,...o.items.map(title)))
    table([directMode?'订单号':'预览单号','商品','下单人',directMode?'支付 / 金额':'订单金额','状态','操作'],orders.map(o=>[
      `<b>${esc(o.id)}</b><small>${date(o.created)}</small>`,
      esc(title(o.items[0])+(o.items.length>1?' 等 '+o.items.length+' 件':'')),
      esc(o.member||'游客'),
      directMode?`${esc((o.method||'').toUpperCase())} · ${money(o.total)}`:money(o.total),
      chip(esc(labels[o.state]||o.state),(o.state==='simulated'||o.state==='fulfilled')?'good':(o.state==='pending'||o.state==='paid')?'warn':''),
      `<button class="link" data-order="${esc(o.id)}">详情</button>`]))
  }else if(page==='members'){
    const members=report.members.filter(m=>selected(m.total?'已下单':'未下单')&&match(m.name))
    table(['邮箱','订单数',directMode?'已自动发码':'模拟完成','最近下单','操作'],members.map(m=>[esc(m.name),m.total,m.simulated||0,date(m.latest),
      `<button class="link" data-member="${esc(m.name)}">查看订单</button>`]))
  }else{
    const changes=report.changes.filter(c=>match(c.title,c.sku)&&((c.prevPrice!==c.price&&selected('调价'))||(c.prevVisible!==c.visible&&selected(c.visible?'上架':'下架'))))
    table(['商品','修改前','修改后','操作时间'],changes.map(c=>[esc(c.title),money(c.prevPrice)+(c.prevVisible?' · 展示':' · 隐藏'),money(c.price)+(c.visible?' · 展示':' · 隐藏'),date(c.changed)]))
  }
}
search.oninput=()=>{if(!loading&&!(page==='products'?stockError:reportError))rows()}

function modal(name,body){
  $('#modal').innerHTML=`<div class="panel-head"><h2 id="modal-title">${name}</h2><button class="round" data-close aria-label="关闭">${icon('close')}</button></div><div class="panel-body">${body}</div>`
  dlg.showModal()
}
function orderDetail(o){
  if(directMode){
    const codesHtml=(o.codes||[]).map(c=>`<div class="item"><div><b>${esc(c.title)}</b><small style="font-family:monospace">${esc(c.code)}</small></div></div>`).join('')
    const canFulfill=o.state!=='fulfilled'
    modal('订单详情',`<div class="facts">
     <div>订单号<b>${esc(o.id)}</b></div><div>下单人<b>${esc(o.member||o.buyerEmail||'游客')}</b></div>
     <div>支付方式<b>${esc((o.method||'').toUpperCase())}${o.usdtDisplay?` (${esc(o.usdtDisplay)} USDT)`:''}</b></div><div>订单状态<b>${esc(labels[o.state]||o.state)}</b></div></div>
     ${o.items.map(p=>`<div class="item"><div><b>${esc(title(p))}</b><small>${esc(p.country||'')} · ${Number(p.days||30)} 天 × ${Number(p.qty||1)}</small></div><strong>${money(p.price*(p.qty||1))}</strong></div>`).join('')}
     ${codesHtml}
     ${o.lastError?`<p class="hint" style="color:#dc2626">${esc(o.lastError)}</p>`:''}
     <div class="line">合计<strong class="amount">${money(o.total)}</strong></div>
     ${canFulfill?`<button class="primary wide" data-fulfill="${esc(o.id)}">手动确认到账并调用核销站补发卡密</button>`:''}`)
    return
  }
  modal('预览订单详情',`<div class="facts">
   <div>订单号<b>${esc(o.id)}</b></div><div>下单人<b>${esc(o.member||'游客')}</b></div>
   <div>下单时间<b>${date(o.created)}</b></div><div>付款状态<b>${esc(labels[o.state])}</b></div></div>
   ${o.items.map(p=>`<div class="item"><div><b>${esc(title(p))}</b><small>${esc(p.country||'')} · ${Number(p.days||30)} 天 × 1</small></div><strong>${money(p.price)}</strong></div>`).join('')}
   <div class="line">合计<strong class="amount">${money(o.total)}</strong></div>
   <p class="hint">仅供核对预览流程，本单不涉及实际收款、上游采购或发货。</p>`)
}
function editDirectProduct(p=null){
  const isNew=!p
  const item=p||{id:0,skuCode:'plus-ph',brand:'ChatGPT',plan:'',edition:'',country:'菲律宾',days:30,price:10700,reference:9500,theme:'blue',sortOrder:100,catfkUrl:'',intro:'官方直充自动关续费，付款秒发 SE- 兑换码',stock:null,visible:true}
  modal(isNew?'新增商城商品':`编辑商品 #${item.id}`,`<form id="directProdForm" class="auth">
    <label>关联核销站发码规格 (SKU Code)
      <select name="skuCode">
        ${['plus-ph','pro_5x-cl','pro_20x-ph','pro_50x-cl','pro_20x_renew-ph','go-eg','claude_pro-us','claude_max_5x-us','claude_max_20x-us','gemini-pro'].map(k=>`<option value="${k}" ${item.skuCode===k?'selected':''}>${k}</option>`).join('')}
      </select>
    </label>
    <label>品牌 / 分类标签<input name="brand" required maxlength="40" value="${esc(item.brand)}"></label>
    <label>商品套餐名称<input name="plan" required maxlength="60" value="${esc(item.plan)}"></label>
    <label>规格角标 (选填，如 5x / 20x)<input name="edition" maxlength="24" value="${esc(item.edition||'')}"></label>
    <label>结算地区展示<input name="country" maxlength="32" value="${esc(item.country||'')}"></label>
    <label>订阅天数<input name="days" type="number" min="1" max="3650" value="${Number(item.days||30)}"></label>
    <label>商城售价（元）<input name="price" type="number" step="0.01" required value="${(item.price/100).toFixed(2)}"></label>
    <label>成本参考底线（元）<input name="reference" type="number" step="0.01" required value="${((item.reference||100)/100).toFixed(2)}"></label>
    <label>限量库存（张，留空=不限，填 0=缺货）<input name="stock" type="number" min="0" step="1" placeholder="留空 = 不限库存" value="${Number.isInteger(item.stock)?item.stock:''}"></label>
    <label>卡片配色
      <select name="theme">
        ${[['mint','薄荷青'],['blue','星空蓝'],['purple','流光紫'],['orange','暖阳橙']].map(([v,l])=>`<option value="${v}" ${item.theme===v?'selected':''}>${l}</option>`).join('')}
      </select>
    </label>
    <label>云猫支付宝单品直跳链接 (选填)<input name="catfkUrl" placeholder="https://xxx-shop-a.example/item/xxxxxx" value="${esc(item.catfkUrl||'')}"></label>
    <label>16688 平台单品直跳链接 (选填)<input name="j16688Url" placeholder="https://xxx-shop-b.example/goods/Gxxxxxxxx" value="${esc(item.j16688Url||'')}"></label>
    <label>商品副标题简介<input name="intro" maxlength="400" value="${esc(item.intro||'')}"></label>
    <label>详情页「宝贝详情」自定义文案 (留空使用内置三段式模板)<textarea name="detailText" rows="3" style="width:100%;padding:10px;border-radius:10px;border:1px solid #cbd5e1;font:inherit">${esc(item.detailText||'')}</textarea></label>
    <label>「下单前确认」弹窗自定义条款 (留空使用内置标准条款)<textarea name="confirmTerms" rows="3" style="width:100%;padding:10px;border-radius:10px;border:1px solid #cbd5e1;font:inherit">${esc(item.confirmTerms||'')}</textarea></label>
    <label class="toggle"><input type="checkbox" name="visible" ${item.visible?'checked':''}>在商城前台展示</label>
    <div role="alert"></div>
    <div class="actions"><button class="secondary" type="button" data-close>取消</button><button class="primary" type="submit">${isNew?'创建商品':'保存修改'}</button></div>
  </form>`)
  const f=$('#directProdForm')
  f.onsubmit=async e=>{
    e.preventDefault()
    const btn=f.querySelector('[type=submit]')
    btn.disabled=true;btn.textContent='保存中…'
    const rawStock=f.elements.stock.value.trim()
    try{
      await api('product-upsert',{
        id:item.id||0,
        skuCode:f.elements.skuCode.value,
        brand:f.elements.brand.value,
        plan:f.elements.plan.value,
        edition:f.elements.edition.value,
        country:f.elements.country.value,
        days:Number(f.elements.days.value||30),
        price:Math.round(Number(f.elements.price.value)*100),
        reference:Math.round(Number(f.elements.reference.value)*100),
        stock:rawStock===''?null:Math.max(0,Math.round(Number(rawStock)||0)),
        hasStock:true,
        theme:f.elements.theme.value,
        catfkUrl:f.elements.catfkUrl.value,
        j16688Url:f.elements.j16688Url.value,
        intro:f.elements.intro.value,
        detailText:f.elements.detailText.value,
        confirmTerms:f.elements.confirmTerms.value,
        visible:f.elements.visible.checked
      })
      dlg.close()
      await refresh(true)
      flash(isNew?'已成功新增商城商品':'已保存商品修改')
    }catch(err){
      f.querySelector('[role=alert]').textContent=err.message
      btn.disabled=false;btn.textContent=isNew?'创建商品':'保存修改'
    }
  }
}
function edit(p){
  if(directMode)return editDirectProduct(p)
  modal('编辑商品',`${thumbnail(p)}
    <form id="edit" class="auth">
    <div class="facts"><div>${stock.signed?'代理拿货价':'上游公开价'}<b>${money(p.reference)}</b></div>
    <div>上游状态<b>${p.reason}</b></div></div>
    <label>店铺售价（元）<input type="text" name="price" inputmode="decimal" required maxlength="9" value="${(p.price/100).toFixed(2)}"></label>
    <div class="difference"></div>
    <label>限量库存（张，留空表示不限库存，填 0 表示缺货禁购但保留展示）<input type="number" name="stock" min="0" max="999999" step="1" placeholder="留空 = 不限库存" value="${Number.isInteger(p.stock)?p.stock:''}"></label>
    <label class="toggle"><input type="checkbox" name="visible" ${p.visible?'checked':''}>在商城展示</label>
    <p class="hint"></p><div role="alert"></div>
    <div class="actions"><button class="secondary" type="button" data-close>取消</button><button class="primary" type="submit">保存修改</button></div></form>`)
  const form=$('#edit'),input=form.elements.price
  if(hosted){
    form.querySelector('.facts').remove()
    form.querySelector('label').firstChild.textContent='XXX参考价（元）'
    text('#modal-title','编辑本地展示')
  }
  const amount=()=>/^\d{1,6}(\.\d{1,2})?$/.test(input.value.trim())?Math.round(Number(input.value)*100):0
  const update=()=>{
    const visible=form.elements.visible.checked,price=amount()
    if(hosted){
      text('.difference',price?'应与云猫店铺当前标价一致。':'请输入大于零的金额，最多两位小数。')
      text('#edit .hint',visible?'保存后仅更新XXX商城展示。实际售价、库存和付款均由云猫处理。':'保存后XXX页面将隐藏此套餐，云猫仍可独立出售。')
      $('#edit [type=submit]').disabled=!price
      return
    }
    const valid=price>0&&(!visible||(p.reference&&price>=p.reference))
    text('.difference',!price?'请输入大于零的价格，最多两位小数。':!p.reference?'暂时没有可核对的参考价。':price<p.reference?'低于参考价，暂不能上架。':'单份价差 '+money(price-p.reference)+'，未扣费用')
    text('#edit .hint',!visible?'保存后将从商城隐藏，历史订单保留。':!p.eligible?'商品会在商城展示，当前不可购买。':'保存后新订单使用新售价，已有订单金额保持不变。')
    $('#edit [type=submit]').disabled=!valid
  }
  form.oninput=update
  update()
  form.onsubmit=async e=>{
    e.preventDefault()
    const btn=$('#edit [type=submit]')
    if(btn.disabled)return
    btn.disabled=true;btn.textContent=hosted?'保存中…':'核对库存中…'
    const visible=form.elements.visible.checked
    const rawStock=form.elements.stock?.value?.trim()??''
    const parsedStock=rawStock===''?null:Math.max(0,Math.round(Number(rawStock)||0))
    for(const el of dlg.querySelectorAll('button,input'))el.disabled=true
    dlg.oncancel=e=>e.preventDefault()
    try{
      await api('update',{id:p.id,price:amount(),visible,version:p.version,stock:parsedStock})
      dlg.close()
      await refresh()
      flash(stockError?'已保存，请重新刷新核对库存。':'已保存 '+title(p)+' 的修改')
    }catch(err){text('#edit [role=alert]',err.message)}
    finally{
      dlg.oncancel=null
      for(const el of dlg.querySelectorAll('button,input'))el.disabled=false
      btn.textContent='保存修改'
    }
  }
}
document.addEventListener('click',e=>{
  const button=e.target.closest('button')
  if(!button||button.disabled)return
  const d=button.dataset
  if('close' in d)return dlg.close()
  if(d.page)return switchPage(d.page)
  if(d.tab){selection=d.tab;return render()}
  if(d.toggleStock){
    const p=stock.products.find(x=>x.id===Number(d.toggleStock))
    if(!p)return
    const nextStock=p.stock===0?null:0
    button.disabled=true;button.textContent='处理中…'
    api('update',{id:p.id,price:p.price,visible:p.visible,version:p.version,stock:nextStock}).then(async()=>{
      await refresh()
      flash(nextStock===0?`已将 ${title(p)} 设为缺货（商城保留展示但暂停下单）`:`已恢复 ${title(p)} 为有货（不限库存）`)
    }).catch(err=>{
      flash(err.message)
      button.disabled=false;button.textContent=p.stock===0?'恢复有货':'设为缺货'
    })
    return
  }
  if(d.toggleShelf){
    const p=stock.products.find(x=>x.id===Number(d.toggleShelf))
    if(!p)return
    const nextVis=!p.visible
    button.disabled=true;button.textContent=nextVis?'上架中…':'下架中…'
    api('update',{id:p.id,price:p.price,visible:nextVis,version:p.version}).then(async()=>{
      await refresh()
      flash(`${nextVis?'已重新上架':'已下架'} ${title(p)}`)
    }).catch(err=>{
      flash(err.message)
      button.disabled=false;button.textContent=p.visible?'下架':'上架'
    })
    return
  }
  if(d.createProduct)return editDirectProduct(null)
  if(d.delProd){
    const p=stock.products.find(x=>x.id===Number(d.delProd))
    if(!p||!confirm(`确定删除商品「${title(p)}」吗？`))return
    button.disabled=true
    api('product-delete',{id:p.id}).then(async()=>{await refresh(true);flash('已删除 '+title(p))}).catch(err=>{flash(err.message);button.disabled=false})
    return
  }
  if(d.edit)return edit(stock.products.find(p=>p.id===Number(d.edit)))
  if(d.order)return orderDetail(report.orders.find(o=>o.id===d.order))
  if(d.fulfill){
    button.disabled=true;button.textContent='正在签发卡密…'
    api('fulfill',{id:d.fulfill}).then(async updated=>{
      dlg.close();await refresh();orderDetail(updated);flash('已执行发码同步')
    }).catch(err=>{flash(err.message);button.disabled=false;button.textContent='重试补发卡密'})
    return
  }
  if(d.member){switchPage('orders');member=d.member;render()}
})
const gwTrigger=$('#gatewayBtn')
if(gwTrigger)gwTrigger.onclick=async()=>{
  let gw
  try{gw=await api('gateway')}catch(err){return flash(err.message)}
  modal('收款通道与核销站加密对接',`<form class="auth" id="gwForm" autocomplete="off">
    <p class="hint">所有密钥均使用 AES-256-GCM 加密写入 store.db，前端永不回显明文。</p>
    <label>Go 核销站内网 API 地址<input name="cdkApiUrl" required value="${esc(gw.cdkApiUrl)}"></label>
    <label>前台兑换站跳转网址<input name="cdkPublicUrl" required value="${esc(gw.cdkPublicUrl)}"></label>
    <label>核销站 Partner AppKey<input name="partnerKey" required value="${esc(gw.partnerKey)}"></label>
    <label>核销站 Partner AppSecret (${esc(gw.partnerSecretMasked||'未配置')})<input name="partnerSecret" type="password" placeholder="留空不修改，填入新密钥加密保存"></label>
    <hr style="border:none;border-top:1px solid #e2e8f0;margin:8px 0">
    <label class="toggle"><input type="checkbox" name="usdtEnabled" ${gw.usdtEnabled?'checked':''}>启用 USDT 链上自动收款 (0 手续费)</label>
    <label>USDT 网络 (BEP20 或 TRC20)<input name="usdtNetwork" value="${esc(gw.usdtNetwork)}"></label>
    <label>USDT 收款钱包地址<input name="usdtAddress" value="${esc(gw.usdtAddress)}" placeholder="0x... (BEP20) 或 T... (TRC20)"></label>
    <label>USDT 折算汇率 (CNY / 1 USDT)<input name="usdtRateCny" type="number" step="0.01" value="${gw.usdtRateCny}"></label>
    <label>BSC 链上查询 RPC 节点<input name="bscRpcUrl" value="${esc(gw.bscRpcUrl||'https://xxx-bsc-rpc-1.example')}" placeholder="https://xxx-bsc-rpc-1.example"></label>
    <hr style="border:none;border-top:1px solid #e2e8f0;margin:8px 0">
    <label class="toggle"><input type="checkbox" name="catfkAlipayEnabled" ${gw.catfkAlipayEnabled!==false?'checked':''}>启用支付宝跳转云猫收银台 (无需企业易支付)</label>
    <label>云猫店铺主页地址<input name="catfkShopUrl" value="${esc(gw.catfkShopUrl||'https://xxx-shop-a.example/shop/XXX')}" placeholder="https://xxx-shop-a.example/shop/XXX"></label>
    <label>云猫单品链接 — ChatGPT Pro 500 (#2019，选填)<input name="catfkItem2019" value="${esc(gw.catfkItems?.['2019']||'')}" placeholder="https://xxx-shop-a.example/item/xxxxxx (留空跳店铺首页)"></label>
    <hr style="border:none;border-top:1px solid #e2e8f0;margin:8px 0">
    <label class="toggle"><input type="checkbox" name="epayEnabled" ${gw.epayEnabled?'checked':''}>启用自有易支付网关 (开启后接管支付宝/微信直连)</label>
    <label>易支付网关地址 (如 https://pay.xxx.com)<input name="epayApiUrl" value="${esc(gw.epayApiUrl)}"></label>
    <label>商户 ID (PID)<input name="epayPid" value="${esc(gw.epayPid)}"></label>
    <label>商户密钥 Key (${esc(gw.epayKeyMasked||'未配置')})<input name="epayKey" type="password" placeholder="留空不修改，填入新密钥加密保存"></label>
    <label class="toggle"><input type="checkbox" name="alipayEnabled" ${gw.alipayEnabled?'checked':''}>开放支付宝</label>
    <label class="toggle"><input type="checkbox" name="wxpayEnabled" ${gw.wxpayEnabled?'checked':''}>开放微信支付</label>
    <div role="alert" id="gwErr"></div>
    <button class="primary wide" type="submit">加密保存全部配置</button>
  </form>`)
  $('#gwForm').onsubmit=async e=>{
    e.preventDefault()
    const f=e.target
    const btn=f.querySelector('button')
    btn.disabled=true
    try{
      await api('gateway',{
        cdkApiUrl:f.elements.cdkApiUrl.value,
        cdkPublicUrl:f.elements.cdkPublicUrl.value,
        partnerKey:f.elements.partnerKey.value,
        partnerSecret:f.elements.partnerSecret.value,
        usdtEnabled:f.elements.usdtEnabled.checked,
        usdtNetwork:f.elements.usdtNetwork.value.trim().toUpperCase(),
        usdtAddress:f.elements.usdtAddress.value,
        usdtRateCny:Number(f.elements.usdtRateCny.value),
        bscRpcUrl:f.elements.bscRpcUrl.value,
        catfkAlipayEnabled:f.elements.catfkAlipayEnabled.checked,
        catfkShopUrl:f.elements.catfkShopUrl.value,
        catfkItems:{
          ...(gw.catfkItems||{}),
          ...(f.elements.catfkItem2019.value.trim()?{'2019':f.elements.catfkItem2019.value.trim()}:{}),
          ...(f.elements.catfkItem2025.value.trim()?{'2025':f.elements.catfkItem2025.value.trim()}:{})
        },
        epayEnabled:f.elements.epayEnabled.checked,
        epayApiUrl:f.elements.epayApiUrl.value,
        epayPid:f.elements.epayPid.value,
        epayKey:f.elements.epayKey.value,
        alipayEnabled:f.elements.alipayEnabled.checked,
        wxpayEnabled:f.elements.wxpayEnabled.checked
      })
      dlg.close();flash('收款通道与核销站密钥已加密保存')
    }catch(err){text('#gwErr',err.message)}
    finally{btn.disabled=false}
  }
}
window.addEventListener('pageshow',e=>{if(e.persisted)location.reload()})
openGate()
$('#verification').onclick=async()=>{
  let state
  try{state=await api('verification')}catch(err){return flash(err.message)}
  const entry=`<p>使用 Resend 邮件 API（每月免费 3,000 封）发送 6 位邮箱验证码。Turnstile 密钥可留空（留空时自动启用内置单次防重放 4 位图形人机验证码）。</p>
  <form class="auth" id="verifyForm" autocomplete="off">
    <label>Resend API Key (re_...)<input name="resendApiKey" type="password" autocomplete="off" placeholder="re_xxxxxxxxx" required></label>
    <label>发件邮箱地址 (需已在 Resend 验证域名)<input name="fromEmail" type="email" value="noreply@xxx.example.com" required></label>
    <label>Cloudflare Turnstile 站点密钥 (选填，留空启用内置图形码)<input name="siteKey" placeholder="留空即启用内置图形人机验证"></label>
    <label>Turnstile 私密密钥 (选填)<input name="secret" type="password" autocomplete="off" placeholder="留空即启用内置图形人机验证"></label>
    <label>店主测试收信邮箱<input name="testEmail" type="email" placeholder="填写你能收信的个人邮箱" required></label>
    <label class="toggle"><input type="checkbox" name="autoActivate" checked>保存后立即开放前台「邮箱验证码注册 + 登录人机验证」</label>
    <button class="primary wide" type="submit">加密保存并立即生效</button>
  </form>`
  modal('注册验证',`<div class="facts"><div>会员注册<b>${state.ready?'已开放':state.configured?'待验证':'未配置'}</b></div>
    <div>今日发送请求<b>${state.daily} / ${state.maxDaily||150}</b></div><div>累计发送请求<b>${state.total} / ${state.maxTotal||300000}</b></div></div>
    <div id="verifySteps">${!state.enabled?'<p>请通过 SSH 连接线上管理后台配置。</p>':
    state.configured?`${state.ready?'':'<button id="verifyResume" class="primary wide">继续收信测试</button>'}<details><summary>更换发信或验证密钥</summary>${entry}</details>`:entry}</div>
    <p id="verifyError" role="alert"></p>`)
  const form=$('#verifyForm'),resume=$('#verifyResume')
  async function begin(button,fields){
    button.disabled=true
    try{
      const res=await api('verification',fields)
      if(res.ready){
        dlg.close()
        flash('已加密保存并启用「邮箱验证码注册 + 登录人机验证」')
        return
      }
      const {proof}=res
      if(!dlg.open||!button.isConnected)return
      $('#verifySteps').innerHTML=`<p>在商城完成人机验证，填写刚才指定的测试邮箱并发送验证码。测试不会创建会员。</p>
        <a target="_blank" class="secondary wide" rel="noreferrer noopener" href="https://xxx.example.com/#verify=${proof}">打开测试页（15 分钟内有效）</a>
        <form class="auth" id="activate">
          <label>测试邮箱收到的验证码<input required name="code" inputmode="numeric" autocomplete="one-time-code" maxlength="6" pattern="[0-9]{6}"></label>
          <button class="primary wide">验证并开放会员注册和登录</button>
        </form>`
      text('#verifyError','')
      $('#activate').onsubmit=async e=>{
        e.preventDefault()
        const button=e.target.querySelector('button')
        button.disabled=true
        try{
          await api('verification',{action:'activate',code:e.target.elements.code.value})
          dlg.close();flash('邮箱和人机验证通过，会员注册已开放。')
        }catch(err){if($('#verifyError'))text('#verifyError',err.message)}
        finally{button.disabled=false}
      }
    }catch(err){if($('#verifyError'))text('#verifyError',err.message)}
    finally{button.disabled=false}
  }
  if(form)form.onsubmit=e=>{
    e.preventDefault()
    begin(form.querySelector('button'),{action:'save',...Object.fromEntries(new FormData(form))})
  }
  if(resume)resume.onclick=()=>begin(resume,{action:'start'})
}
dlg.addEventListener('close',()=>{if($('#verifySteps'))$('#modal').replaceChildren()})
