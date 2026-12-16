import test from 'node:test'
import assert from 'node:assert/strict'
import {storefront} from '../server.js'

test('preview checkout remains local, idempotent and scoped to the browser',async t=>{
  let checks=0
  const server=storefront({getProducts:async()=>{
    checks++
    return [{id:15,brand:'ChatGPT',plan:'Plus',days:30,price:10700,available:true,country:'菲律宾'}]
  }})
  await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve))
  t.after(()=>server.close())
  const origin='http://127.0.0.1:'+server.address().port
  const url=origin+'/api/preview-orders'
  const start=await fetch(url)
  const cookie=start.headers.get('set-cookie').split(';')[0]
  assert.deepEqual(await start.json(),[])
  const write=(path,body={},headers={})=>fetch(url+path,{method:'POST',headers:{origin,cookie,'Content-Type':'application/json',...headers},body:JSON.stringify(body)})
  const order={intent:crypto.randomUUID(),ids:[15],total:10700}
  assert.equal((await write('',order,{origin:'https://example.com'})).status,403)
  assert.equal((await write('',{...order,total:0})).status,409)
  const a=await (await write('',order)).json()
  const b=await (await write('',order)).json()
  assert.equal(a.id,b.id)
  assert.equal(a.state,'pending')
  assert.equal(checks,2)
  const pay='/'+a.id+'/simulate'
  assert.equal((await write(pay,{},{cookie:''})).status,404)
  assert.deepEqual(await (await fetch(url)).json(),[])
  assert.equal((await (await write(pay)).json()).state,'simulated')
  assert.equal((await write('/'+a.id+'/cancel')).status,409)
  assert.equal((await fetch(origin+'/.env')).status,404)
  assert.equal((await fetch(origin+'/data/store.db')).status,404)
  assert.equal(checks,2)
})
