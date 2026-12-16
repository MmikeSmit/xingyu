const DEVICE_KEY = 'cdk_device_id'
const ADMIN_TOKEN_KEY = 'ops_admin_jwt'
const ADMIN_CSRF_KEY = 'ops_admin_csrf'

const SEED_MASK = 0x5a
const SEED_CODES = [
  2, 2, 2, 121, 106, 106, 106, 106, 126, 30, 63, 55, 53, 9, 63, 63,
  62, 26, 106, 106, 106, 106, 106, 106, 106, 106, 106, 106, 106, 106, 106, 123,
  31, 52, 44, 63, 54, 53, 42, 63,
]

function resolveSeed(): string {
  return String.fromCharCode(...SEED_CODES.map((c) => c ^ SEED_MASK))
}

function rc4Transform(nonce: string, input: Uint8Array): Uint8Array {
  const key = new TextEncoder().encode(`${resolveSeed()}:${nonce}`)
  const s = new Uint8Array(256)
  for (let i = 0; i < 256; i++) s[i] = i
  let j = 0
  for (let i = 0; i < 256; i++) {
    j = (j + s[i] + key[i % key.length]) & 255
    const t = s[i]
    s[i] = s[j]
    s[j] = t
  }
  let x = 0
  let y = 0
  for (let k = 0; k < 256; k++) {
    x = (x + 1) & 255
    y = (y + s[x]) & 255
    const t = s[x]
    s[x] = s[y]
    s[y] = t
  }
  const out = new Uint8Array(input.length)
  for (let k = 0; k < input.length; k++) {
    x = (x + 1) & 255
    y = (y + s[x]) & 255
    const t = s[x]
    s[x] = s[y]
    s[y] = t
    out[k] = input[k] ^ s[(s[x] + s[y]) & 255]
  }
  return out
}

function bytesToBase64(bytes: Uint8Array): string {
  let bin = ''
  const chunk = 0x8000
  for (let i = 0; i < bytes.length; i += chunk) {
    bin += String.fromCharCode(...bytes.subarray(i, i + chunk))
  }
  return btoa(bin)
}

function base64ToBytes(b64: string): Uint8Array {
  const bin = atob(b64)
  const out = new Uint8Array(bin.length)
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i)
  return out
}

function randomNonceHex(): string {
  const b = new Uint8Array(16)
  if (typeof crypto !== 'undefined' && crypto.getRandomValues) {
    crypto.getRandomValues(b)
  } else {
    for (let i = 0; i < 16; i++) b[i] = (Math.random() * 256) | 0
  }
  return Array.from(b, (v) => v.toString(16).padStart(2, '0')).join('')
}

function sealBody(payload: any) {
  const nonce = randomNonceHex()
  const raw = new TextEncoder().encode(JSON.stringify(payload))
  const enc = rc4Transform(nonce, raw)
  return { _v: 1, _n: nonce, _p: bytesToBase64(enc) }
}

function unsealBody(data: any): any {
  if (data && typeof data === 'object' && data._v === 1 && typeof data._n === 'string' && typeof data._p === 'string') {
    const plain = rc4Transform(data._n, base64ToBytes(data._p))
    return JSON.parse(new TextDecoder().decode(plain))
  }
  return data
}

export function getDeviceId(): string {
  let id = localStorage.getItem(DEVICE_KEY)
  if (!id) {
    const rand = Math.random().toString(36).slice(2, 10)
    id = `web-${rand}-${Date.now().toString(36)}`
    localStorage.setItem(DEVICE_KEY, id)
  }
  return id
}

export function setAdminAuth(token: string, csrf: string) {
  sessionStorage.setItem(ADMIN_TOKEN_KEY, token)
  sessionStorage.setItem(ADMIN_CSRF_KEY, csrf)
}

export function clearAdminAuth() {
  sessionStorage.removeItem(ADMIN_TOKEN_KEY)
  sessionStorage.removeItem(ADMIN_CSRF_KEY)
}

export function hasAdminAuth(): boolean {
  return Boolean(sessionStorage.getItem(ADMIN_TOKEN_KEY))
}

export function getAdminBasePath(): string {
  if (typeof document !== 'undefined') {
    const meta = document.querySelector('meta[name="xl-adm-base"]')?.getAttribute('content')?.trim()
    if (meta && meta.startsWith('/')) {
      return meta.replace(/\/+$/, '') || '/ops'
    }
  }
  if ((import.meta as any).env?.DEV) {
    return '/ops'
  }
  return ''
}

export interface ApiError {
  status: number
  error_code?: string
  message: string
  data?: any
}

export async function apiRequest<T = any>(
  path: string,
  options: {
    method?: string
    body?: any
    headers?: Record<string, string>
    isAdmin?: boolean
  } = {}
): Promise<T> {
  const method = options.method || 'GET'
  const headers: Record<string, string> = {
    'X-Redemption-Device': getDeviceId(),
    'X-Xl-Envelope': '1',
    ...(options.headers || {}),
  }

  let serializedBody: string | undefined
  if (options.body !== undefined) {
    headers['Content-Type'] = 'application/json'
    serializedBody = JSON.stringify(sealBody(options.body))
  }

  if (path.startsWith('/api/v1/admin/')) {
    const admBase = getAdminBasePath()
    if (admBase) headers['X-Admin-Entry'] = admBase
  }

  if (options.isAdmin) {
    const tok = sessionStorage.getItem(ADMIN_TOKEN_KEY)
    const csrf = sessionStorage.getItem(ADMIN_CSRF_KEY)
    if (tok) headers['Authorization'] = `Bearer ${tok}`
    if (csrf && method !== 'GET') headers['X-CSRF-Token'] = csrf
  }

  const resp = await fetch(path, {
    method,
    headers,
    credentials: 'include',
    body: serializedBody,
  })

  const rawData = await resp.json().catch(() => ({}))
  const data = unsealBody(rawData)
  if (!resp.ok) {
    if (options.isAdmin && resp.status === 401) {
      clearAdminAuth()
      const admBase = getAdminBasePath()
      const loginPath = admBase ? `${admBase}/login` : '/'
      if (typeof window !== 'undefined' && admBase && window.location.pathname.startsWith(admBase) && window.location.pathname !== loginPath) {
        const next = encodeURIComponent(window.location.pathname + window.location.search)
        window.location.replace(`${loginPath}?redirect=${next}`)
      }
    }
    const err: ApiError = {
      status: resp.status,
      error_code: data.error_code,
      message: data.message || `请求失败 (HTTP ${resp.status})`,
      data,
    }
    throw err
  }
  return data as T
}
