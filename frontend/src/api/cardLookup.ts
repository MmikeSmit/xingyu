import { apiRequest } from './client'

export interface CardResult {
  cdk_code: string
  plan?: string
  status: string
  account_email?: string
  used_at?: string
  message?: string
}

export function isCardCode(code: string) {
  return /^SE-(?:[A-Z0-9]{4}-){3}[A-Z0-9]{4}$/.test(code)
}

// Use the existing POST route even for a single code, keeping it out of URLs.
export async function lookupCards(codes: string[]): Promise<CardResult[]> {
  if (!codes.length || codes.length > 50 || !codes.every(isCardCode)) {
    throw new Error('请检查卡密格式，每张卡密应以 SE- 开头，包含四组字符。')
  }
  const data = await apiRequest<{ results: CardResult[] }>('/api/v1/lookup/cdk/batch', {
    method: 'POST', body: { codes },
  })
  if (!Array.isArray(data.results) || !data.results.length) throw new Error('暂无查询结果，请稍后重试。')
  return data.results
}
