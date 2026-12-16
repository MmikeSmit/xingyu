import test from 'node:test'
import assert from 'node:assert/strict'
import {storefront} from '../server.js'

async function listen(t,server){
  await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve))
  t.after(()=>server.close())
  return 'http://127.0.0.1:'+server.address().port
}
test('public listener allows only storefront and member access, isolated from store management and can serve a prefixed site',async t=>{
  const admin=storefront({hosted:true})
  const own=await listen(t,admin)
  const publicUrl=await listen(t,admin.publicWeb)
  const page=await (await fetch(publicUrl+'/')).text()
  assert.match(page,/data-public/)
  assert.match(page,/class="primary qq-contact"/)
  assert.doesNotMatch(page,/data-do="(account|register|cart|orders)"/)
  assert.doesNotMatch(await (await fetch(own+'/')).text(),/data-do="(account|register|cart|orders)"/)
  assert.match(await (await fetch(own+'/admin')).text(),/id="signin"/)
  assert.doesNotMatch(page,/(?:src|href)="\//)
  for(const path of ['/admin','/admin.css','/admin.js','/api/admin/verification','/api/admin/session','/api/admin/orders','/api/admin/setup','/api/preview-orders','/api/activate','/data/store.db','/server.js','/.env']){
    assert.equal((await fetch(publicUrl+path)).status,404,path)
    assert.equal((await fetch(publicUrl+path,{method:'POST',headers:{origin:publicUrl}})).status,405,path)
  }
  const catalog=await fetch(publicUrl+'/api/catalog')
  assert.equal(catalog.headers.get('set-cookie'),null)
  assert.equal((await catalog.json()).products.length,5)
  assert.equal((await fetch(publicUrl+'/go/1015/13000',{redirect:'manual'})).headers.get('location'),'https://xxx-shop-a.example/item/orve2r')
  assert.equal((await fetch(publicUrl+'/style.css',{method:'HEAD'})).status,200)
})
test('no configuration means no login, code or signup even through the private listener',async t=>{
  const site=storefront({hosted:true})
  const own=await listen(t,site),base=await listen(t,site.publicWeb)
  assert.deepEqual(await (await fetch(base+'/api/session')).json(),{name:null})
  assert.equal((await (await fetch(base+'/api/auth-options')).json()).ready,false)
  for(const url of [own,base]){
    const headers={'content-type':'application/json',origin:url===own?own:'https://xxx2.example.com','x-store-host':'xxx2.example.com'}
    for(const op of ['send-code','register','login','send-reset-code','reset-password']){
      const post=h=>fetch(url+'/api/'+op,{headers:h,method:'POST',body:'{}'})
      assert.equal((await post(headers)).status,503)
      assert.equal((await post({...headers,origin:'https://other.example'})).status,403)
    }
  }
})
test('public visitors register with an OTP, login needs a fresh challenge and the store cookie never grants admin access',async t=>{
  const {randomBytes,randomUUID}=await import('node:crypto')
  let code,action='signup',count=0,clock=Date.now()
  const admin=storefront({hosted:true,verifyOptions:{now:()=>clock,key:randomBytes(32),post:async(path,init)=>{
    if(path==='/human')return {success:true,action,hostname:'xxx2.example.com'}
    code=JSON.parse(JSON.parse(init.body).Template.TemplateData).code
    count++;return {MessageId:randomUUID()}
  }}})
  const own=await listen(t,admin),base=await listen(t,admin.publicWeb)
  const post=async(path,body,cookie='',privateRequest=false,clientIp='127.0.0.1')=>{
    const url=privateRequest?own:base
    return fetch(url+'/api/'+path,{method:'POST',headers:{cookie,origin:privateRequest?own:'https://xxx2.example.com','content-type':'application/json','x-store-host':'xxx2.example.com','x-store-client':clientIp},body:JSON.stringify(body)})
  }
  const adminPost=(op,body,cookie)=>post('admin/'+op,body,cookie,true)
  const ownerCookie=(await adminPost('setup',{password:randomUUID()})).headers.get('set-cookie').split(';')[0]
  const config={siteKey:randomUUID(),secret:randomUUID(),secretId:randomUUID(),secretKey:randomUUID(),action:'save',testEmail:'test@example.org'}
  assert.equal((await adminPost('verification',config)).status,401)
  const {proof}=await (await adminPost('verification',config,ownerCookie)).json()
  assert.equal((await post('send-code',{human:randomUUID(),proof,email:config.testEmail})).status,200)
  assert.equal((await adminPost('verification',{action:'activate',code},ownerCookie)).status,200)
  const email='person@example.org', password=randomUUID(),human=randomUUID()
  assert.equal((await post('register',{email,password,code})).status,400)
  assert.equal((await post('send-code',{email,human})).status,200)
  assert.equal((await post('send-code',{email,human})).status,403)
  const r=await post('register',{email:email.toUpperCase(),password,code})
  assert.equal(r.status,200)
  assert.equal((await r.json()).name,email)
  const raw=r.headers.get('set-cookie'),cookie=raw.split(';')[0]
  assert.ok(raw.includes('Secure')&&raw.includes('HttpOnly')&&raw.includes('SameSite=Strict'))
  assert.equal((await fetch(base+'/api/admin/session',{headers:{cookie:ownerCookie}})).status,404)
  assert.equal((await post('logout',{},cookie)).status,200)
  assert.equal((await post('login',{email,password,human:randomUUID()})).status,403)
  action='login'
  const loginRes=await post('login',{email,password,human:randomUUID()})
  assert.equal(loginRes.status,200)
  const oldLoginCookie=loginRes.headers.get('set-cookie').split(';')[0]
  assert.equal((await (await fetch(base+'/api/session',{headers:{cookie:oldLoginCookie}})).json()).name,email)
  assert.equal(count,2)

  // Password reset flow: Turnstile action isolation, unregistered 404, signup-code isolation, session revocation
  assert.equal((await post('send-reset-code',{email,human:randomUUID()})).status,403)
  action='reset'
  assert.equal((await post('send-reset-code',{email:'nobody@example.org',human:randomUUID()})).status,404)
  action='signup'
  assert.equal((await post('send-code',{email:'other@example.org',human:randomUUID()})).status,200)
  assert.equal((await post('reset-password',{email:'other@example.org',password:randomUUID(),code})).status,400)
  assert.equal((await post('reset-password',{email,password:randomUUID(),code})).status,400)
  action='reset'
  assert.equal((await post('send-reset-code',{email:email.toUpperCase(),human:randomUUID()})).status,429)
  clock+=61000
  assert.equal((await post('send-reset-code',{email:email.toUpperCase(),human:randomUUID()})).status,200)
  const newPassword=randomUUID()
  const resetRes=await post('reset-password',{email,password:newPassword,code})
  assert.equal(resetRes.status,200)
  const resetCookie=resetRes.headers.get('set-cookie').split(';')[0]
  assert.equal((await (await fetch(base+'/api/session',{headers:{cookie:oldLoginCookie}})).json()).name,null)
  assert.equal((await (await fetch(base+'/api/session',{headers:{cookie:resetCookie}})).json()).name,email)
  action='login'
  assert.equal((await post('login',{email,password,human:randomUUID()})).status,401)
  assert.equal((await post('login',{email,password:newPassword,human:randomUUID()})).status,200)
})
