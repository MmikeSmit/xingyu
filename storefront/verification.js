import {randomBytes,randomInt,createHash,createHmac,createCipheriv,createDecipheriv,timingSafeEqual} from 'node:crypto'

const sha=x=>createHash('sha256').update(x).digest('hex')
const mac=(key,x)=>createHmac('sha256',key).update(x).digest()
const minute=60000
const error=(status,message)=>{throw Object.assign(new Error(message),{status})}
const unavailable=()=>error(503,'会员验证暂未开放，请稍后再试。')
const invalid=()=>error(400,'验证码不正确或已过期，请重新核对。')
const limited=()=>error(429,'发送次数已达上限，请稍后再试。')
export function normalizeEmail(input){
  if(typeof input!=='string')return ''
  const email=input.trim().toLowerCase()
  if(email.length>254||email.includes('..'))return ''
  const [id,domain,...extra]=email.split('@')
  if(extra.length||!domain||!id||id.length>64||!/^[a-z0-9_+.-]+$/.test(id)||id.startsWith('.')||id.endsWith('.'))return ''
  const labels=domain.split('.')
  return labels.length>1&&/^[a-z]{2,63}$/.test(labels.at(-1))&&
    labels.every(s=>/^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(s))?email:''
}

// Direct HTTPS upstream calls to Cloudflare Turnstile, Resend Email API, and Tencent SES (never follows redirects with credentials).
async function postLocal(path,init){
  if(path==='/human'){
    const r=await fetch('https://challenges.cloudflare.com/turnstile/v0/siteverify',{
      method:'POST',
      headers:{'Content-Type':'application/x-www-form-urlencoded'},
      body:init.body,
      redirect:'error',
      signal:AbortSignal.timeout(10000)
    })
    if(!r.ok)throw Error('Turnstile unavailable')
    return r.json()
  }
  if(path==='/resend'){
    const r=await fetch('https://api.xxx-mail.example/emails',{
      method:'POST',
      headers:init.headers,
      body:init.body,
      redirect:'error',
      signal:AbortSignal.timeout(10000)
    })
    const data=await r.json().catch(()=>({}))
    if(!r.ok||!data?.id)return {Error:{Message:data?.message||'Resend failed'}}
    return {MessageId:data.id}
  }
  if(path==='/mail'){
    const r=await fetch('https://api.xxx-ses.example/',{
      method:'POST',
      headers:init.headers,
      body:init.body,
      redirect:'error',
      signal:AbortSignal.timeout(10000)
    })
    const data=await r.json().catch(()=>({}))
    return data?.Response||data
  }
  throw Error('Unknown verification upstream')
}

  function buildResendEmail(config,email,code,purpose='signup'){
    const fromAddr=config.fromEmail||'noreply@xxx.example.com'
    const isReset=purpose==='reset'
    const subject=isReset?`【XXX AI】重置登录密码验证码：${code}`:`【XXX AI】您的邮箱验证码：${code}`
    const heading=isReset?'XXX AI 密码重置验证':'XXX AI 邮箱验证'
    const desc=isReset
      ?'您正在申请重置XXX AI 会员登录密码，请在 5 分钟内输入以下 6 位验证码完成密码修改：'
      :'您正在注册或验证XXX AI 会员账号，请在 5 分钟内输入以下 6 位验证码：'
    return {
      headers:{
        'Content-Type':'application/json',
        Authorization:`Bearer ${config.resendApiKey}`
      },
      body:JSON.stringify({
        from:`XXX AI <${fromAddr}>`,
        to:[email],
        subject,
        html:`<div style="font-family:system-ui,-apple-system,sans-serif;max-width:480px;margin:0 auto;padding:24px;border:1px solid #e5e7eb;border-radius:14px">
          <h2 style="margin:0 0 12px;color:#12203d">${heading}</h2>
          <p style="color:#475675;font-size:14px;line-height:1.6">${desc}</p>
          <div style="margin:18px 0;padding:14px;background:#f5f7fc;border-radius:10px;text-align:center;font-size:28px;font-weight:700;letter-spacing:6px;color:#315ff5">${code}</div>
          <p style="color:#6a7891;font-size:12px;margin:0">如非本人操作，请忽略此邮件，您的原密码不会被更改。</p>
        </div>`
      })
    }
  }
export function signedEmail(config,email,code,time){
  const timestamp=Math.floor(time/1000),date=new Date(time).toISOString().slice(0,10)
  const body=JSON.stringify({FromEmailAddress:'XXX AI <noreply@mail.xxx.example.com>',Destination:[email],
    Subject:'XXX AI 邮箱验证码',Template:{TemplateID:243939,TemplateData:JSON.stringify({code})}})
  const host='ses.tencentcloudapi.com',type='application/json; charset=utf-8'
  const scope=date+'/ses/tc3_request'
  const canonical=`POST\n/\n\ncontent-type:${type}\nhost:${host}\nx-tc-action:sendemail\n\ncontent-type;host;x-tc-action\n${sha(body)}`
  const stringToSign=`TC3-HMAC-SHA256\n${timestamp}\n${scope}\n${sha(canonical)}`
  const key=mac(mac(mac('TC3'+config.secretKey,date),'ses'),'tc3_request')
  const signature=mac(key,stringToSign).toString('hex')
  return {body,headers:{'Content-Type':type,'X-TC-Timestamp':String(timestamp),'X-TC-Action':'SendEmail',
    'X-TC-Version':'2020-10-02','X-TC-Region':'ap-hongkong',
    Authorization:`TC3-HMAC-SHA256 Credential=${config.secretId}/${scope}, SignedHeaders=content-type;host;x-tc-action, Signature=${signature}`}}
}

export function verification(db,{key,now=Date.now,post=postLocal}={}){
  db.exec(`CREATE TABLE IF NOT EXISTS verification_settings(id INTEGER PRIMARY KEY CHECK(id=1),sealed BLOB NOT NULL);
    CREATE TABLE IF NOT EXISTS mail_budget(id INTEGER PRIMARY KEY CHECK(id=1),day TEXT,daily INTEGER,total INTEGER);
    INSERT OR IGNORE INTO mail_budget VALUES(1,'',0,0);`)
  function store(config){
    const nonce=randomBytes(12),cipher=createCipheriv('aes-256-gcm',key,nonce)
    const data=Buffer.concat([cipher.update(JSON.stringify(config)),cipher.final()])
    db.prepare('INSERT OR REPLACE INTO verification_settings VALUES(1,?)').run(Buffer.concat([nonce,cipher.getAuthTag(),data]))
  }
  function read(){
    const data=db.prepare('SELECT sealed FROM verification_settings WHERE id=1').get()?.sealed
    if(!data||!key)return null
    const decipher=createDecipheriv('aes-256-gcm',key,data.subarray(0,12))
    decipher.setAuthTag(data.subarray(12,28))
    return JSON.parse(Buffer.concat([decipher.update(data.subarray(28)),decipher.final()]).toString())
  }
  let settings=null
  try{settings=read()}catch{console.error('Verification configuration unavailable. Registration closed.')}
  const tickets=new Map(),recent=new Map(),inflight=new Set(),used=new Map(),pepper=randomBytes(32)
  const localChallenges=new Map(),challengeHits=new Map()
  const CAPTCHA_CHARS='23456789ABCDEFGHJKLMNPQRSTUVWXYZ'

  function issueChallenge(ip='127.0.0.1'){
    const nowTs=now()
    for(const [cid,entry] of localChallenges)if(entry.expires<=nowTs)localChallenges.delete(cid)
    for(const [cip,list] of challengeHits)if(list.at(-1)<=nowTs-10*minute)challengeHits.delete(cip)
    const hits=(challengeHits.get(ip)||[]).filter(t=>nowTs-t<10*minute)
    if(hits.length>=60||localChallenges.size>=5000)limited()
    challengeHits.set(ip,[...hits,nowTs])

    const challengeId=randomBytes(16).toString('hex')
    const prefix=randomBytes(8).toString('hex')
    localChallenges.set(challengeId,{prefix,issuedAt:nowTs,expires:nowTs+5*minute})
    return {challengeId,prefix}
  }
  const day=()=>new Date(now()+8*3600000).toISOString().slice(0,10)
  const options=()=>({ready:!!settings?.active,siteKey:settings?.siteKey||''})
  function status(){
    const count=db.prepare('SELECT day,daily,total FROM mail_budget').get()
    const maxTotal=settings?.provider==='resend'?300000:900
    const maxDaily=settings?.provider==='resend'?150:100
    return {enabled:!!key,configured:!!settings,ready:!!settings?.active,daily:count.day===day()?count.daily:0,total:count.total,maxDaily,maxTotal}
  }
  function save(body){
    if(!key)unavailable()
    const {siteKey,secret,secretId,secretKey,resendApiKey,fromEmail,autoActivate}=body||{}
    const testEmail=normalizeEmail(body?.testEmail)
    const isResend=typeof resendApiKey==='string'&&resendApiKey.trim().length>=16
    if(isResend){
      const rk=resendApiKey.trim()
      const fe=normalizeEmail(fromEmail||'noreply@xxx.example.com')
      const useLocalSvg=!siteKey||siteKey==='local_svg'
      if(!testEmail||!fe||!/^[A-Za-z0-9_+=./-]{16,180}$/.test(rk))error(400,'请核对 Resend API Key 与发件/测试邮箱。')
      if(!useLocalSvg&&(!/^[A-Za-z0-9_+=./-]{16,180}$/.test(siteKey)||!/^[A-Za-z0-9_+=./-]{16,180}$/.test(secret)||[siteKey,secret].some(s=>/^\dx0{10}/.test(s)))){
        error(400,'请核对 Turnstile 站点密钥与私密密钥（或留空使用内置图形验证码）。')
      }
      const next={
        provider:'resend',
        humanMode:useLocalSvg?'local_svg':'turnstile',
        siteKey:useLocalSvg?'local_svg':siteKey,
        secret:useLocalSvg?'':secret,
        resendApiKey:rk,
        fromEmail:fe,
        testEmail,
        active:Boolean(autoActivate)
      }
      store(next)
      settings=next
      tickets.clear()
      return next.active?status():start()
    }
    if(!testEmail||![siteKey,secret,secretId,secretKey].every(s=>typeof s==='string'&&/^[A-Za-z0-9_+=/-]{16,160}$/.test(s))
      ||[siteKey,secret].some(s=>/^\dx0{10}/.test(s)))error(400,'请核对正式密钥和测试邮箱。')
    const next={siteKey,secret,secretId,secretKey,testEmail,active:false}
    store(next)
    settings=next
    tickets.clear()
    return start()
  }
  let challenge
  function start(){
    if(!settings||settings.active)unavailable()
    const proof=randomBytes(32).toString('hex')
    challenge={proof,expires:now()+15*minute}
    return {proof}
  }
  async function human(token,action,host,ip){
    const config=settings
    if(!config)unavailable()
    if(config.humanMode==='local_svg'){
      if(typeof token!=='string'||!/^[a-f0-9]{32}:[0-9]{1,9}$/.test(token))error(403,'请先点击完成人机安全验证。')
      const [cid,nonceStr]=token.split(':')
      const entry=localChallenges.get(cid)
      localChallenges.delete(cid) // Single-use burn prevents replay!
      if(!entry||entry.expires<=now()||!sha(`${cid}:${entry.prefix}:${nonceStr}`).startsWith('000')){
        error(403,'人机验证已过期，请重新点击验证框。')
      }
      return
    }
    const reject=()=>error(403,'人机验证未通过，请重试。')
    if(!['xxx.example.com','www.xxx.example.com','xxx2.example.com','www.xxx2.example.com'].includes(host)||typeof token!=='string'||!token||token.length>2048)reject()
    const id=sha(token)
    for(const [k,expiry] of used)if(expiry<=now())used.delete(k)
    if(used.has(id))reject()
    if(used.size>=5000)limited()
    used.set(id,now()+5*minute)
    const body=new URLSearchParams({secret:config.secret,response:token,remoteip:ip})
    let result
    try{result=await post('/human',{body})}catch{error(503,'人机验证服务暂时不可用，请稍后重试。')}
    if(config!==settings||result?.success!==true||result.action!==action||result.hostname!==host)reject()
  }
  function reserve(email,ip){
    const time=now()
    for(const [k,events] of recent)if(events.at(-1)<=time-60*minute)recent.delete(k)
    const keys=[sha(email),sha(ip)], lists=keys.map(k=>(recent.get(k)||[]).filter(t=>t>time-60*minute))
    if(time-lists[0].at(-1)<minute||lists[0].length>=5||lists[1].length>=15)limited()
    const maxTotal=settings?.provider==='resend'?300000:900
    const maxDaily=settings?.provider==='resend'?150:100
    const result=db.prepare(`UPDATE mail_budget SET daily=CASE WHEN day=? THEN daily+1 ELSE 1 END,day=?,total=total+1
       WHERE id=1 AND total<? AND (day<>? OR daily<?)`).run(day(),day(),maxTotal,day(),maxDaily)
    if(!result.changes)limited()
    keys.forEach((k,i)=>recent.set(k,[...lists[i],time]))
  }
  const digest=(id,code)=>mac(pepper,id+'/'+code)
  async function send(body,host,ip,isRegistered=null,purpose='signup'){
    const config=settings,email=normalizeEmail(body?.email)
    const isReset=purpose==='reset'
    const test=!isReset && !config?.active
    if(!config||(isReset&&!config.active)||(test&&(!challenge||challenge.expires<=now()||challenge.proof!==body?.proof||config.testEmail!==email)))unavailable()
    if(!email)error(400,'请填写有效邮箱。')
    const id=(test?'test/':isReset?'reset/':'member/')+email
    if(inflight.has(id)||inflight.size>=12)limited()
    inflight.add(id)
    try{
      await human(body?.human,isReset?'reset':'signup',host,ip)
      if(!test && typeof isRegistered==='function'){
        const exists=Boolean(isRegistered(email))
        if(!isReset && exists)error(409,'该邮箱已注册，请直接登录（如忘记密码可点击忘记密码重置）。')
        if(isReset && !exists)error(404,'该邮箱尚未注册会员账号，请直接注册。')
      }
      reserve(email,ip)
      const code=String(randomInt(1000000)).padStart(6,'0')
      let sent
      try{
        sent=config.provider==='resend'
          ?await post('/resend',buildResendEmail(config,email,code,purpose))
          :await post('/mail',signedEmail(config,email,code,now()))
      }catch{}
      if(config!==settings||sent?.Error||!sent?.MessageId)error(503,'暂时无法发信，请稍后再试。')
      for(const [k,ticket] of tickets)if(ticket.expires<=now())tickets.delete(k)
      tickets.set(id,{digest:digest(id,code),attempts:5,expires:now()+5*minute})
      return {sent:true}
    }finally{inflight.delete(id)}
  }
  function consume(email,code,test=false,purpose='signup'){
    if(!test&&!settings?.active)unavailable()
    const id=(test?'test/':purpose==='reset'?'reset/':'member/')+email
    const entry=tickets.get(id)
    if(!entry||entry.expires<=now()){tickets.delete(id);invalid()}
    if(--entry.attempts===0)tickets.delete(id)
    if(typeof code!=='string'||!/^\d{6}$/.test(code)||!timingSafeEqual(entry.digest,digest(id,code)))invalid()
    tickets.delete(id)
  }
  function activate(code){
    if(!settings||settings.active)unavailable()
    consume(settings.testEmail,code,true)
    const next={...settings,active:true}
    store(next)
    settings=next;challenge=null
    return status()
  }
  return {options,status,save,start,send,human,activate,consume,issueChallenge}
}
