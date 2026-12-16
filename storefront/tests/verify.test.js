import test from 'node:test'
import assert from 'node:assert/strict'
import {randomBytes} from 'node:crypto'
import {DatabaseSync} from 'node:sqlite'
import {verification,normalizeEmail} from '../verification.js'
const rand=()=>randomBytes(20).toString('hex')
const owner='test@example.org'
const cfg=()=>({siteKey:rand(),secret:rand(),secretId:rand(),secretKey:rand(),testEmail:owner})
function setup(t){
  const db=new DatabaseSync(':memory:'), key=randomBytes(32)
  t.after(()=>db.close())
  const state={time:Date.now(),hostname:'xxx2.example.com',action:'signup',out:[]}
  const options={key,now:()=>state.time,post:async(path,options)=>{
    if(path==='/human')return {success:true,hostname:state.hostname,action:state.action}
    assert.equal(path,'/mail')
    const mail=JSON.parse(options.body)
    assert.equal(mail.Template.TemplateID,243939)
    state.out.push({to:mail.Destination[0],code:JSON.parse(mail.Template.TemplateData).code})
    return state.error?{Error:{Code:'FailedOperation'}}:{MessageId:rand()}
  }}
  const v=verification(db,options)
  const save=()=>v.save(cfg())
  const send=(email=owner,proof)=>v.send({email,human:rand(),proof},'xxx2.example.com','127.0.0.1')
  const activate=async()=>{const {proof}=save();await send(owner,proof);v.activate(state.out.at(-1).code)}
  return {v,state,db,options,save,send,activate}
}
test('email validation rejects usernames, markup, empty labels and multiline headers',()=>{
  assert.equal(normalizeEmail(' AbC+01@Example.ORG '),'abc+01@example.org')
  for(const email of ['name','用户','a@x','a@.org','a@a-.com','a..b@x.com','<img>@a.org','a@x.com\nb@x.com',null])
    assert.equal(normalizeEmail(email),'')
})
test('owner-only smoke check, strict challenge validation and activation gate',async t=>{
  const {v,state,db,options,save,send}=setup(t)
  const {proof}=save()
  assert.equal(v.options().ready,false)
  await assert.rejects(send())
  await assert.rejects(send('other@example.org',proof))
  state.hostname='other.example'
  await assert.rejects(send(owner,proof))
  state.hostname='xxx2.example.com';state.action='login'
  await assert.rejects(send(owner,proof))
  assert.equal(state.out.length,0)
  state.action='signup'
  await send(owner,proof)
  const code=state.out[0].code
  assert.throws(()=>v.consume(owner,code))
  v.activate(code)
  assert.equal(v.options().ready,true)
  assert.throws(()=>v.consume(owner,code))
  assert.equal(verification(db,options).options().ready,true)
  assert.deepEqual(Object.keys(v.options()).sort(),['ready','siteKey'])
  save()
  assert.equal(v.options().ready,false)
})
test('email binding, cooldown, one use, expiry, failures, guessing and persistent budget',async t=>{
  const {v,state,db,options,send,activate}=setup(t)
  await activate()
  const email='alice@example.org'
  await send(email)
  const code=state.out.at(-1).code
  assert.throws(()=>v.consume(owner,code))
  await assert.rejects(send(email))
  v.consume(email,code)
  assert.throws(()=>v.consume(email,code))
  state.time+=61000
  await send(email)
  const expired=state.out.at(-1).code
  state.time+=301000
  assert.throws(()=>v.consume(email,expired))
  await send(email)
  const valid=state.out.at(-1).code
  for(let i=0;i<5;i++)assert.throws(()=>v.consume(email,String((Number(valid)+1)%1000000).padStart(6,'0')))
  assert.throws(()=>v.consume(email,valid))
  state.time+=3601000
  state.error=true
  await assert.rejects(send(email))
  assert.throws(()=>v.consume(email,state.out.at(-1).code))
  assert.equal(verification(db,options).status().total,5)
  db.exec('UPDATE mail_budget SET total=900')
  state.time+=61000;state.error=false
  await assert.rejects(send('other@example.org'))
  assert.equal(state.out.length,5)
})
