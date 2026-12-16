import test from 'node:test'
import assert from 'node:assert/strict'
import { storefront } from '../server.js'
import { randomUUID } from 'node:crypto'

const destinations=[
  [1015,'ChatGPT','Plus',13000,'orve2r'],
  [1017,'ChatGPT','Pro 100',65000,'wis0o0'],
  [1018,'ChatGPT','Pro 200',110000,'2zpp64'],
  [1016,'ChatGPT','GO',5000,'tsfzwr'],
  [1020,'Grok','+ X 3合一',6300,'hc9ia3']
]
async function local(t){
  const server=storefront({hosted:true,getProducts:async()=>{throw Error('must not call supplier')}})
  await new Promise(r=>server.listen(0,'127.0.0.1',r))
  t.after(()=>server.close())
  const origin='http://127.0.0.1:'+server.address().port
  let cookie=''
  return async(path,body)=>{
    const r=await fetch(origin+path,{redirect:'manual',method:body?'POST':'GET',
      headers:{origin,cookie,'Content-Type':'application/json'},body:JSON.stringify(body)})
    if(path==='/api/admin/setup')cookie=r.headers.get('set-cookie').split(';')[0]
    return r
  }
}
test('hosted mode routes only the verified five independent store listings and never simulates payment',async t=>{
  const request=await local(t)
  const data=await (await request('/api/catalog')).json()
  assert.equal(data.hosted,true)
  assert.equal(data.products.length,5)
  assert.doesNotMatch(JSON.stringify(data),/reference|country|itemCode|shierai|cost/)
  for(const [id,brand,plan,price,code] of destinations){
    const p=data.products.find(p=>p.id===id)
    assert.equal(p.brand,brand);assert.equal(p.plan,plan);assert.equal(p.price,price)
    if(id===1020)assert.equal(p.days,30)
    const redirect=await request('/go/'+id+'/'+price)
    assert.equal(redirect.status,302)
    assert.equal(redirect.headers.get('location'),'https://xxx-shop-a.example/item/'+code)
    assert.equal(redirect.headers.get('referrer-policy'),'no-referrer')
  }
  for(const path of ['/go/15/10700','/go/1015/13000?to=https://xxx-shop-a.example/shop/other','/go/1015/5000','/go/9999/1']){
    const r=await request(path)
    assert.ok(r.status>=400)
    assert.equal(r.headers.get('location'),null)
  }
  assert.equal((await request('/api/preview-orders',{ids:[1015],total:13000,intent:randomUUID()})).status,409)
  assert.equal((await request('/api/preview-orders/XY111111111111/simulate',{})).status,409)
  assert.deepEqual(await (await request('/api/preview-orders')).json(),[])
})
test('local edits never change upstream links, stale links fail closed, off-shelf items are hidden',async t=>{
  const request=await local(t)
  const save=body=>request('/api/admin/update',body)
  const item={id:1015,price:13500,visible:true,version:0}
  assert.equal((await save(item)).status,401)
  await request('/api/admin/setup',{password:randomUUID()})
  assert.equal((await save({...item,id:15})).status,409)
  assert.equal((await save({...item,itemCode:'something'})).status,200)
  assert.equal((await request('/go/1015/13000')).status,409)
  assert.equal((await request('/go/1015/13500')).headers.get('location'),'https://xxx-shop-a.example/item/orve2r')
  assert.equal((await save({...item,visible:false,version:1})).status,200)
  assert.equal((await request('/go/1015/13500')).status,409)
  assert.ok(!(await (await request('/api/catalog')).json()).products.some(p=>p.id===1015))
})
