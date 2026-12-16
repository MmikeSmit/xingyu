import {normalizeEmail} from './verification.js'
import {randomBytes,createHash,scrypt,timingSafeEqual} from 'node:crypto'
import {promisify} from 'node:util'

const derive=promisify(scrypt)
export const sha=s=>createHash('sha256').update(s).digest('hex')
const nonce=()=>randomBytes(32).toString('hex')
const deriveKey=(password,salt)=>derive(password,salt,64,{N:32768,r:8,p:1,maxmem:64*1024*1024})
const cookieName=admin=>admin?'xy_management':'xy_customer'
const cookie=(admin,value,ttl)=>cookieName(admin)+'='+value+'; Path='+(admin?'/api/admin':'/api')+'; HttpOnly; SameSite=Strict; Max-Age='+ttl
const sessionKey=(req,admin)=>{
  const prefix=cookieName(admin)+'='
  const value=req.headers.cookie?.split(/; */).find(v=>v.startsWith(prefix))?.slice(prefix.length)
  return value&&/^[a-f0-9]{64}$/.test(value)?sha(value):null
}
export function accounts(db,verify,{direct=false}={}){
  db.exec(`
    CREATE TABLE IF NOT EXISTS accounts(
      id INTEGER PRIMARY KEY, name TEXT NOT NULL, admin INTEGER NOT NULL,
      salt TEXT NOT NULL, digest BLOB NOT NULL, UNIQUE(admin,name COLLATE NOCASE));
    CREATE TABLE IF NOT EXISTS sessions(
      token TEXT PRIMARY KEY, account INTEGER NOT NULL REFERENCES accounts(id), expires INTEGER NOT NULL);
    CREATE TABLE IF NOT EXISTS admin_lockout(
      id INTEGER PRIMARY KEY CHECK(id=1), failed_attempts INTEGER NOT NULL DEFAULT 0, locked_at INTEGER);
    INSERT OR IGNORE INTO admin_lockout(id,failed_attempts,locked_at) VALUES(1,0,NULL);
  `)
  const getAdminLock=()=>db.prepare('SELECT failed_attempts,locked_at FROM admin_lockout WHERE id=1').get()||{failed_attempts:0,locked_at:null}
  const resetAdminLock=()=>db.prepare('UPDATE admin_lockout SET failed_attempts=0,locked_at=NULL WHERE id=1').run()
  const recordAdminFail=()=>{
    const cur=getAdminLock()
    const next=(cur.failed_attempts||0)+1
    const lockedAt=next>=3?(cur.locked_at||Date.now()):null
    db.prepare('UPDATE admin_lockout SET failed_attempts=?,locked_at=? WHERE id=1').run(next,lockedAt)
    return {failedAttempts:next,locked:next>=3}
  }
  const lookup=(name,admin)=>db.prepare('SELECT * FROM accounts WHERE name=? COLLATE NOCASE AND admin=?').get(name,Number(admin))
  function current(req,admin=false){
    const key=sessionKey(req,admin)
    if(!key)return null
    return db.prepare('SELECT a.id,a.name FROM accounts a JOIN sessions s ON a.id=s.account WHERE s.token=? AND s.expires>? AND a.admin=?').get(key,Date.now(),Number(admin))??null
  }
  let hashing=0
  async function passwordDigest(password,salt){
    hashing++
    try{return await deriveKey(password,salt)}finally{hashing--}
  }
  const attempts=new Map()
  async function auth(req,res,reply,admin,op,body){
    const isPlainHttp=req.headers.origin?.startsWith('http://')||req.headers.referer?.startsWith('http://')
    const sessionCookie=(value,ttl)=>cookie(admin,value,ttl)+(req.publicHost&&!isPlainHttp?'; Secure':'')
    const account=current(req,admin)
    if(op==='session')return reply(200,admin?{active:!!account,setup:!lookup('owner',true)}:{name:account?.name??null})
    const key=sessionKey(req,admin)
    const invalidate=()=>{if(key)db.prepare('DELETE FROM sessions WHERE token=?').run(key)}
    if(op==='logout'){
      invalidate()
      res.setHeader('Set-Cookie',sessionCookie('',0))
      return reply(200,{})
    }
    if(admin && op==='login'){
      const lk=getAdminLock()
      if(lk.locked_at || lk.failed_attempts>=3){
        return reply(423,{error:'管理密码连续错误已达 3 次，后台登录已永久锁死，请在本机运行 unlock-admin.ps1 解锁。'})
      }
    }
    const ip=req.clientIp
    const now=Date.now()
    const scope=admin?'owner':ip
    for(const [k,list] of attempts)if(list.at(-1)<=now-60000)attempts.delete(k)
    const recent=(attempts.get(scope)||[]).filter(time=>now-time<60000)
    if(recent.length>=(admin?8:20)||attempts.size>4096)return reply(429,{error:'尝试次数过多，请稍后再试。'})
    attempts.set(scope,[...recent,now])
    const otpEnabled=verify.options().ready
    if(!admin){
      if(op==='send-code')return reply(200,await verify.send(body,req.publicHost,ip,em=>Boolean(lookup(em,false)),'signup'))
      if(op==='send-reset-code'){
        if(!otpEnabled)return reply(503,{error:'邮箱验证服务暂未开启，请联系客服协助重置密码。'})
        return reply(200,await verify.send(body,req.publicHost,ip,em=>Boolean(lookup(em,false)),'reset'))
      }
      if(op==='reset-password'&&!otpEnabled)return reply(503,{error:'邮箱验证服务暂未开启，请联系客服协助重置密码。'})
      if(!otpEnabled&&!direct)return reply(503,{error:'会员验证暂未开放，请稍后再试。'})
    }
    const name=admin?'owner':normalizeEmail(body?.email)
    const pwd=body?.password
    if(!name)return reply(400,{error:'请填写有效邮箱。'})
    if(admin && op==='login'){
      if(typeof pwd!=='string'||!pwd.trim()||pwd.length>128)return reply(400,{error:'请输入管理密码。'})
    }else if(typeof pwd!=='string'||pwd.trim().length<(admin?12:8)||pwd.length>128){
      return reply(400,{error:admin?'管理密码需为 12 至 128 位。':'密码需为 8 至 128 位。'})
    }
    if(!admin&&otpEnabled&&op==='login')await verify.human(body?.human,'login',req.publicHost,ip)
    if(hashing>=3)return reply(429,{error:'请稍后重试。'})
    if(!admin&&otpEnabled&&op==='register')verify.consume(name,body?.code,false,'signup')
    if(!admin&&op==='reset-password')verify.consume(name,body?.code,false,'reset')
    let row=lookup(name,admin)
    if(!admin && op==='reset-password'){
      if(!row)return reply(404,{error:'该邮箱尚未注册会员账号，请直接注册。'})
      const salt=nonce()
      const digest=await passwordDigest(pwd,salt)
      db.prepare('UPDATE accounts SET salt=?,digest=? WHERE id=? AND admin=0').run(salt,digest,row.id)
      db.prepare('DELETE FROM sessions WHERE account=?').run(row.id)
      row=lookup(name,false)
    }else if(op==='register'||op==='setup'){
      const salt=nonce()
      const digest=await passwordDigest(pwd,salt)
      const created=db.prepare('INSERT OR IGNORE INTO accounts(name,admin,salt,digest) VALUES(?,?,?,?)').run(name,Number(admin),salt,digest)
      if(!created.changes)return reply(409,{error:admin?'店主已设置密码，请重新打开后台登录。':'该邮箱已注册，请登录。'})
      row=lookup(name,admin)
    }else{
      const digest=await passwordDigest(pwd,row?.salt||nonce())
      if(!row||!timingSafeEqual(digest,row.digest)){
        if(admin){
          const st=recordAdminFail()
          if(st.locked)return reply(423,{error:'管理密码连续错误已达 3 次，后台登录已永久锁死，请在本机运行 unlock-admin.ps1 解锁。'})
          return reply(401,{error:`账号或密码不正确（再错 ${3-st.failedAttempts} 次将永久锁死后台）。`})
        }
        return reply(401,{error:'账号或密码不正确。'})
      }
      if(admin)resetAdminLock()
    }
    invalidate()
    const token=nonce(),ttl=admin?8*3600:7*86400
    db.prepare('DELETE FROM sessions WHERE expires<=?').run(Date.now())
    db.prepare('INSERT INTO sessions VALUES(?,?,?)').run(sha(token),row.id,Date.now()+ttl*1000)
    res.setHeader('Set-Cookie',sessionCookie(token,ttl))
    return reply(200,admin?{active:true}:{name:row.name})
  }
  return {current,auth}
}
