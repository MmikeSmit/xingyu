import { randomBytes } from 'node:crypto'

// XOR-masked char codes for "XXX#0000$DemoSeed@0000000000000!Envelope"
const MASK = 0x5a
const CODES = [
  2, 2, 2, 121, 106, 106, 106, 106, 126, 30, 63, 55, 53, 9, 63, 63,
  62, 26, 106, 106, 106, 106, 106, 106, 106, 106, 106, 106, 106, 106, 106, 123,
  31, 52, 44, 63, 54, 53, 42, 63
]

function getSeed() {
  return String.fromCharCode(...CODES.map((c) => c ^ MASK))
}

export function rc4Drop256(seed, nonce, inputBuf) {
  const key = Buffer.from(`${seed}:${nonce}`, 'utf8')
  const s = new Uint8Array(256)
  for (let i = 0; i < 256; i++) s[i] = i
  let j = 0
  for (let i = 0; i < 256; i++) {
    j = (j + s[i] + key[i % key.length]) & 255
    const t = s[i]; s[i] = s[j]; s[j] = t
  }
  let x = 0
  let y = 0
  for (let k = 0; k < 256; k++) {
    x = (x + 1) & 255
    y = (y + s[x]) & 255
    const t = s[x]; s[x] = s[y]; s[y] = t
  }
  const out = Buffer.allocUnsafe(inputBuf.length)
  for (let k = 0; k < inputBuf.length; k++) {
    x = (x + 1) & 255
    y = (y + s[x]) & 255
    const t = s[x]; s[x] = s[y]; s[y] = t
    out[k] = inputBuf[k] ^ s[(s[x] + s[y]) & 255]
  }
  return out
}

export function sealEnvelopeObject(value) {
  const nonce = randomBytes(16).toString('hex')
  const raw = Buffer.from(JSON.stringify(value), 'utf8')
  const enc = rc4Drop256(getSeed(), nonce, raw)
  return { _v: 1, _n: nonce, _p: enc.toString('base64') }
}

export function tryOpenEnvelopeObject(obj) {
  if (!obj || typeof obj !== 'object' || obj._v !== 1 || typeof obj._n !== 'string' || typeof obj._p !== 'string') {
    return { opened: obj, wasSealed: false }
  }
  const cipher = Buffer.from(obj._p, 'base64')
  const plain = rc4Drop256(getSeed(), obj._n, cipher)
  return { opened: JSON.parse(plain.toString('utf8')), wasSealed: true }
}
