import test from 'node:test'
import assert from 'node:assert/strict'
import { createHash, createHmac } from 'node:crypto'
import { loadCatalog, mapProducts, quote } from '../catalog.js'

const item = {
  id:12, slug:'chatgpt-go-ph-cdk', title:{'zh-CN':'ChatGPT GO｜埃及官方卡充｜30天'},
  fulfillment_type:'auto', is_active:true, content:{'zh-CN':'<script>bad()</script>'},
  skus:[{id:16, spec_values:{地区:'埃及',套餐:'GO'}, price_amount:'11.00', stock_status:'unlimited',is_active:true}]
}
const withSku = patch => ({...item,skus:[{...item.skus[0],...patch}]})
test('signed GET uses the path without query, never sends the secret or exposes upstream contents', async () => {
  const auth = {key:crypto.randomUUID(),secret:crypto.randomUUID()}
  let calls = 0
  const catalog = await loadCatalog(auth,async (url, options)=>{
    calls++
    const u = new URL(url)
    assert.equal(u.origin,'https://xxx-upstream.example.com')
    assert.equal(u.pathname,'/api/v1/upstream/products')
    assert.equal(options.method,'GET')
    assert.equal(options.redirect,'error')
    const h = options.headers
    assert.equal(h['Dujiao-Next-Api-Key'],auth.key)
    const input = ['GET',u.pathname,h['Dujiao-Next-Timestamp'],createHash('md5').update('').digest('hex')].join('\n')
    assert.equal(h['Dujiao-Next-Signature'],createHmac('sha256',auth.secret).update(input).digest('hex'))
    assert.ok(!JSON.stringify(options).includes(auth.secret))
    return Response.json({ok:true,items:[item],total:1})
  })
  assert.equal(calls,1)
  assert.equal(catalog[0].country,'埃及')
  assert.equal(catalog[0].price,3200)
  assert.equal(catalog[0].available,true)
  assert.doesNotMatch(JSON.stringify(catalog),/11\.00|script|price_amount/)
})
test('no silent downgrade or simulated data when credentials or upstream fail',async()=>{
  await assert.rejects(loadCatalog({key:'partial'}))
  await assert.rejects(loadCatalog({key:'a',secret:'b'},async()=>Response.json({ok:false})))
})
test('unmapped or reassigned SKU, changed region or plan, inactive, unknown stock, cost over retail block sales',()=>{
  for(const patch of [{id:18},{spec_values:{地区:'菲律宾',套餐:'GO'}},{spec_values:{地区:'埃及',套餐:'Pro'}},{is_active:false},{stock_status:'out_of_stock'},{stock_status:'new'},{price_amount:'48'},{price_amount:'bad'}]){
    assert.ok(!mapProducts([withSku(patch)])[0]?.available)
  }
  assert.ok(!mapProducts([{...item,is_active:false}])[0]?.available)
  assert.ok(!mapProducts([{...item,fulfillment_type:'manual'}])[0]?.available)
})
test('quote recalculates in cents and rejects duplicates, stale prices and missing inventory',()=>{
  const products = mapProducts([item])
  assert.equal(quote(products,[16],3200).total,3200)
  for(const [ids,price] of [[[16,16],6400],[[16],1],[[18],3200],[[],0],[['16'],3200]]) assert.throws(()=>quote(products,ids,price))
  assert.throws(()=>quote(mapProducts([withSku({stock_status:'out_of_stock'})]),[16],3200))
})
