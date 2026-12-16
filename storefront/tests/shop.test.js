import test from 'node:test'
import assert from 'node:assert/strict'
import {storefront} from '../server.js'
import {mapOffers} from '../catalog.js'
import {randomUUID} from 'node:crypto'

const password=()=>randomUUID()
async function shop(t){
  const sku={id:16,spec_values:{地区:'埃及',套餐:'GO'},price_amount:'25.00',stock_status:'unlimited',is_active:true}
  const products=[{id:12,title:{'zh-CN':'ChatGPT GO｜埃及官方卡充｜30天'},fulfillment_type:'auto',is_active:true,skus:[sku]}]
  let online=true
  const verifier={options:()=>({ready:true}),human:async()=>{},consume:()=>{}}
  const s=storefront({verifier,getProducts:async()=>{
    if(!online)throw Error()
    return mapOffers(products)
  }})
  await new Promise(ok=>s.listen(0,'127.0.0.1',ok))
  t.after(()=>s.close())
  const origin='http://127.0.0.1:'+s.address().port
  function browser(){
    const jar=new Map()
    return async(path,body,expected=200)=>{
      const cookie=Array.from(jar.values()).join('; ')
      const r=await fetch(origin+'/api/'+path,{headers:{cookie,origin,'Content-Type':'application/json'},method:body?'POST':'GET',body:JSON.stringify(body)})
      for(const h of r.headers.getSetCookie()) jar.set(h.split('=')[0],h.split(';')[0])
      assert.equal(r.status,expected,path)
      return r.json()
    }
  }
  return {browser,sku,offline(){online=false}}
}

const order=(total=3200)=>({intent:randomUUID(),ids:[16],total})
const setup=async b=>b('admin/setup',{password:password()})
test('shopping as guest, registration, sign-in on a second browser, logout and ownership isolation',async t=>{
  const {browser}=await shop(t)
  const a=browser(),b=browser(),c=browser()
  const person={email:'member@example.org',password:password()}
  await a('session')
  const guest=await a('preview-orders',order(),201)
  await a('register',person)
  assert.equal((await a('session')).name,person.email)
  assert.deepEqual(await a('preview-orders'),[])
  const first=await a('preview-orders',order(),201)
  await b('login',{...person,password:password()},401)
  await b('login',person)
  assert.equal((await b('preview-orders'))[0].id,first.id)
  await c('register',person,409)
  await c('register',{...person,email:'other@example.org'})
  await c('preview-orders/'+first.id+'/simulate',{},404)
  const manager=browser()
  await setup(manager)
  const report=await manager('admin/orders')
  assert.equal(report.members.length,2)
  assert.equal(report.members.find(m=>m.name===person.email).total,1)
  assert.equal(report.orders.find(o=>o.id===first.id).member,person.email)
  assert.equal(report.orders.find(o=>o.id===guest.id).member,null)
  assert.doesNotMatch(JSON.stringify(report),/digest|salt|token|password/)
  await a('logout',{})
  assert.equal((await a('preview-orders'))[0].id,guest.id)
  assert.equal((await b('preview-orders'))[0].id,first.id)
  await a('preview-orders',{...order(),account:person.email},409)
})
test('admin is separate, setup once, store never exposes supplier metadata',async t=>{
  const {browser}=await shop(t)
  const a=browser(),b=browser()
  const pass=password()
  assert.equal((await a('admin/session')).setup,true)
  await a('admin/setup',{password:pass})
  await b('admin/setup',{password:password()},409)
  await b('register',{email:'admin@example.org',password:password()})
  await b('admin/orders',undefined,401)
  await b('admin/products',undefined,401)
  await b('admin/update',{},401)
  assert.equal((await a('session')).name,null)
  const response=await b('catalog')
  assert.doesNotMatch(JSON.stringify(response),/reference|2500|eligible|version|salt|hash/)
  await a('admin/logout',{})
  await a('admin/products',undefined,401)
  await a('admin/login',{password:pass})
  assert.equal((await a('admin/products')).products[0].reference,2500)
})
test('admin price and visibility take effect immediately, preserve snapshots and cannot override a stock block',async t=>{
  const {browser,sku,offline}=await shop(t)
  const a=browser(),b=browser()
  await setup(a)
  await b('session')
  await b('preview-orders',order(),201)
  const update={id:16,price:3600,visible:true,version:0}
  for(const price of [-1,0,2499,3240.7,'3600'])await a('admin/update',{...update,price},400)
  await a('admin/update',update)
  await a('admin/update',update,409)
  assert.equal((await b('catalog')).products[0].price,3600)
  await b('preview-orders',order(),409)
  await b('preview-orders',order(3600),201)
  await a('admin/update',{...update,visible:false,version:1})
  assert.deepEqual((await b('catalog')).products,[])
  await b('preview-orders',order(3600),409)
  sku.stock_status='out_of_stock'
  await a('admin/update',{...update,version:2})
  assert.equal((await b('catalog')).products[0].available,false)
  sku.stock_status='unlimited'
  sku.price_amount='39.00'
  await b('preview-orders',order(3600),409)
  assert.equal((await b('catalog')).products[0].available,false)
  offline()
  await a('admin/update',{...update,version:3},503)
  const history=await a('admin/orders')
  assert.deepEqual(history.orders.map(o=>o.total).sort(),[3200,3600])
  assert.equal(history.changes.length,3)
})
test('admin locks permanently after 3 wrong passwords without affecting customer shopping',async t=>{
  const {browser}=await shop(t)
  const adminClient=browser(),customerClient=browser()
  const pass=await setup(adminClient)
  await adminClient('admin/logout',{})
  await adminClient('admin/login',{password:'wrong-pass-1'},401)
  await adminClient('admin/login',{password:'wrong-pass-2'},401)
  await adminClient('admin/login',{password:'wrong-pass-3'},423)
  // Even the real password must remain 423 Locked until owner runs SSH unlock!
  await adminClient('admin/login',{password:pass},423)
  // Customer catalog & orders remain 100% unaffected!
  assert.equal((await customerClient('catalog')).products.length,1)
  await customerClient('preview-orders',order(),201)
})
