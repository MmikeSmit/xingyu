import {readFileSync,writeFileSync,existsSync} from 'node:fs'
import {randomBytes} from 'node:crypto'
import {storefront} from './server.js'
import {join} from 'node:path'

const state=process.env.STATE_DIRECTORY
if(!state||!state.startsWith('/'))throw Error('Missing service state directory')
const keyPath=join(state,'verify.key')
if(!existsSync(keyPath))writeFileSync(keyPath,randomBytes(32),{flag:'wx',mode:0o600})

const mode=process.env.STORE_MODE||'direct'
const hosted=mode==='catfk'
const direct=mode==='direct'

const allowedHosts=(process.env.STORE_ALLOWED_HOSTS||'xxx.example.com,www.xxx.example.com,xxx2.example.com,www.xxx2.example.com')
  .split(',')
  .map((s)=>s.trim().toLowerCase())
  .filter(Boolean)

const server=storefront({
  hosted,
  direct,
  allowedHosts,
  directOptions:{allowDevSimulate:false,enableBackgroundSweep:true},
  verifyOptions:{key:readFileSync(keyPath)},
  dbPath:join(state,'store.db')
})
const bind=(srv,port)=>srv.listen(port,'127.0.0.1',()=>console.log('Loopback ready',port,'mode='+mode))
bind(server,14187)
bind(server.publicWeb,14188)
function close(){
  server.publicWeb.close(()=>server.close())
}
process.once('SIGINT',close)
process.once('SIGTERM',close)
