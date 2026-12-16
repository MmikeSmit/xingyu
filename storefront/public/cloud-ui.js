export const hosted=document.body.dataset.shop==='cloud'
export const store='https://xxx-shop-a.example/shop/XXX'
const orders='https://xxx-shop-a.example/order'
const outside='target="_blank" rel="noopener noreferrer"'
const summary=p=>[p.edition,p.days?p.days+' 天':'时长请咨询商家','兑换码'].filter(Boolean).join(' · ')
const title=p=>p.brand+' '+p.plan

export function cloudInit(icon){
  const $=s=>document.querySelector(s)
  const grok=$('[data-filter="Muse AI"]')
  grok.dataset.filter='Grok'
  grok.innerHTML='<span class="grok"></span>Grok'
  $('.search input').placeholder='搜索套餐或规格'
  $('.search input').setAttribute('aria-label','搜索套餐或规格')
  $('option[value=available]').remove()
  $('.hero p').innerHTML='精选 AI 会员套餐，<span>云猫下单，随时查单。</span>'
  for(const el of document.querySelectorAll('[data-do=redeem]')){
    el.dataset.do='store'
    el.innerHTML=(el.closest('.hero')?icon('gift'):'')+'云猫店铺'+icon('external')
  }
  $('.faq').innerHTML=`<h2>常见问题</h2>
   <details><summary>哪里付款？实际价格以哪里为准？</summary><p>选择套餐后打开「XXX AI」云猫商品页，核对店名、套餐、数量、库存和含手续费的应付总额。本站展示参考价，不代收款。</p></details>
   <details><summary>在哪里查询订单、领取兑换码？</summary><p>前往<a class="link" href="${orders}" ${outside}>云猫查单</a>，用下单时填写的联系方式或订单信息查询。请保存订单号。支付后若暂未发货，先核对原订单并联系店铺，请勿重复付款。</p></details>
   <details><summary>兑换时要提供账号信息吗？</summary><p>请勿提交登录会话、密码或验证码。请在付款前向商家确认无需分享登录凭证的兑换方式，若无法确认，请勿购买。</p></details>`
  $('footer span').textContent='© 2026 XXX AI · 交易由云猫寄售处理'
}

export function cloudScreens({show,icon,price,art}){
  const external=(url,label)=>`<a class="primary wide" href="${url}" ${outside}>${label} ${icon('external')}</a>`
  function detail(p){
    show('核对套餐',`${art(p)}
      <div class="line"><h3>${title(p)}</h3><strong class="amount">${price(p.price)}</strong></div>
      <p>${summary(p)}</p>
      <div class="facts"><div>交易店铺<b>XXX AI · 云猫寄售</b></div><div>付款方式<b>支付宝</b></div><div>库存与实付金额<b>以云猫结账页为准</b></div></div>
      <a class="primary wide" data-cloud-item="${p.id}" href="./go/${p.id}/${p.price}" ${outside}>去云猫查看 ${icon('external')}</a>`)
  }
  function guide(){
    show('新手购买指南',`<div class="steps">
      <section><h3>先确认兑换条件</h3><p>核对套餐、时长和账号要求。若商品要求提供登录凭证，请勿付款，先向店铺咨询安全的兑换方式。</p></section>
      <section><h3>在云猫核对商品</h3><p>确认店名为「XXX AI」，核实库存和最后的应付金额。付款前请保留下单联系方式和订单号。</p></section>
      <section><h3>到云猫查单</h3><p>前往<a class="link" href="${orders}" ${outside}>云猫查单</a>，查看付款与发货状态。如有异常，请先查询原订单，避免重复付款。</p></section>
      </div><button class="primary wide" data-do="shop">查看套餐 ${icon('arrow')}</button>`)
  }
  function lookup(){
    show('订单查询',`<h3>在云猫查询订单</h3>
      <p>请使用下单时填写的联系方式或订单信息，在云猫查看付款、发货和售后记录。</p>
      ${external(orders,'去云猫查单')}
      <p class="hint">XXX账号与云猫订单相互独立。跳转商品页不会创建本地订单，也不代表已经付款。</p>
      ${document.body.hasAttribute('data-public')?'':'<button class="secondary wide" data-do="history">历史模拟订单</button>'}`)
  }
  function shop(){
    show('XXX AI · 云猫店铺',`<p>在店铺首页点「联系TA」咨询套餐和兑换条件。请认准域名 xxx-shop-a.example 和店名「XXX AI」。</p>${external(store,'查看XXX AI 店铺')}`)
  }
  return {detail,guide,lookup,shop}
}
