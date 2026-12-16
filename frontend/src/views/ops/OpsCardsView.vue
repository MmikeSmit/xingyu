<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { apiRequest } from '../../api/client'

const providers = ref<any[]>([])
const rules = ref<any[]>([])
const poolPolicy = ref<any>(null)
const pooledCards = ref<any[]>([])
const poolActiveCount = ref(0)
const poolTotalFloat = ref(0)
const proxyCfg = ref<any>(null)
const proxyPasswordEdit = ref('')
const probeRegion = ref('PH')
const probeLoading = ref(false)
const probeResult = ref<any>(null)
const probeError = ref('')
const egressHint = ref('')
const apiKeyEdits = ref<Record<number, string>>({})
const whSecretEdits = ref<Record<number, string>>({})
const vccProbeInfo = ref<Record<number, any>>({})
const msg = ref('')

async function loadAll() {
  const [pRes, rRes, pxRes, poolRes] = await Promise.all([
    apiRequest('/api/v1/admin/cardplatform/providers', { isAdmin: true }),
    apiRequest('/api/v1/admin/cardplatform/rules', { isAdmin: true }),
    apiRequest('/api/v1/admin/network/proxy', { isAdmin: true }),
    apiRequest('/api/v1/admin/cardplatform/pool', { isAdmin: true }),
  ])
  providers.value = pRes.providers || []
  egressHint.value = pRes.egress_ip_hint || ''
  rules.value = rRes.items || []
  proxyCfg.value = pxRes.config
  poolPolicy.value = poolRes.policy
  pooledCards.value = poolRes.cards || []
  poolActiveCount.value = poolRes.active_cards || 0
  poolTotalFloat.value = poolRes.total_float_usd || 0
}

async function saveProxy() {
  msg.value = ''
  probeError.value = ''
  const res = await apiRequest('/api/v1/admin/network/proxy', {
    method: 'PUT',
    isAdmin: true,
    body: {
      ...proxyCfg.value,
      password_plain: proxyPasswordEdit.value,
    },
  })
  proxyPasswordEdit.value = ''
  msg.value = res.message
  await loadAll()
}

async function testProxyExit(region: string) {
  probeRegion.value = region
  probeLoading.value = true
  probeError.value = ''
  probeResult.value = null
  try {
    const res = await apiRequest('/api/v1/admin/network/proxy/probe', {
      method: 'POST',
      isAdmin: true,
      body: {
        region,
        password_plain: proxyPasswordEdit.value,
      },
    })
    probeResult.value = res.probe
  } catch (err: any) {
    probeError.value = err.message
  } finally {
    probeLoading.value = false
  }
}

async function saveProvider(p: any) {
  msg.value = ''
  const res = await apiRequest(`/api/v1/admin/cardplatform/providers/${p.id}`, {
    method: 'PUT',
    isAdmin: true,
    body: {
      ...p,
      api_key_plain: apiKeyEdits.value[p.id] || '',
      webhook_secret_plain: whSecretEdits.value[p.id] || '',
    },
  })
  apiKeyEdits.value[p.id] = ''
  whSecretEdits.value[p.id] = ''
  msg.value = res.message
  await loadAll()
}

async function probeProviderBalance(p: any) {
  msg.value = ''
  try {
    const res = await apiRequest(`/api/v1/admin/cardplatform/providers/${p.id}/probe`, {
      method: 'POST',
      isAdmin: true,
    })
    vccProbeInfo.value[p.id] = { ok: true, ...res.balance, text: res.message }
  } catch (err: any) {
    vccProbeInfo.value[p.id] = { ok: false, text: err.message }
  }
}

async function saveRule(r: any) {
  msg.value = ''
  const res = await apiRequest('/api/v1/admin/cardplatform/rules', {
    method: 'POST',
    isAdmin: true,
    body: r,
  })
  msg.value = res.message
  await loadAll()
}

async function savePoolPolicy() {
  msg.value = ''
  const res = await apiRequest('/api/v1/admin/cardplatform/pool/policy', {
    method: 'PUT',
    isAdmin: true,
    body: poolPolicy.value,
  })
  msg.value = res.message
  await loadAll()
}

async function retireCards(id?: number) {
  msg.value = ''
  const res = await apiRequest('/api/v1/admin/cardplatform/pool/retire', {
    method: 'POST',
    isAdmin: true,
    body: id ? { id } : { all: true },
  })
  msg.value = res.message
  await loadAll()
}

onMounted(loadAll)
</script>

<template>
  <div>
    <h2 style="margin-top: 0">住宅代理 IP 池调度 · 虚拟卡台 OpenAPI · BIN 选卡路由</h2>

    <div v-if="msg" class="alert alert-success">{{ msg }}</div>

    <!-- RESIDENTIAL PROXY POOL SCHEDULER -->
    <div v-if="proxyCfg" class="card">
      <div style="display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 10px; margin-bottom: 10px">
        <div>
          <h3 class="card-title" style="margin: 0">
            海外粘性住宅代理调度器
          </h3>
          <p class="card-sub" style="margin: 4px 0 0 0">
            按卡密区域（PH / CL / EG / JP / US）与订单号自动生成 15 分钟粘性会话（不带 <code class="mono">-pre-1</code>，防止结账中途静默跳 IP 触发 Stripe 拒付），支持香港→新加坡→美国→德国四网关自动故障切换。
          </p>
        </div>
        <label style="display: flex; align-items: center; gap: 6px; font-size: 13.5px; font-weight: 600">
          <input v-model="proxyCfg.enabled" type="checkbox" /> 启用代理调度器
        </label>
      </div>

      <div class="grid-4" style="align-items: end; margin-bottom: 12px">
        <div>
          <label style="font-size: 12px; color: var(--text-muted)">代理池子账号</label>
          <input v-model="proxyCfg.sub_username" class="input mono" style="margin-top: 4px" />
        </div>
        <div>
          <label style="font-size: 12px; color: var(--text-muted)">子账号密码（当前：{{ proxyCfg.password_masked }}）</label>
          <input
            v-model="proxyPasswordEdit"
            type="password"
            class="input mono"
            style="margin-top: 4px"
            placeholder="填入代理池子账号密码加密保存"
          />
        </div>
        <div>
          <label style="font-size: 12px; color: var(--text-muted)">协议 / 粘性时长(分钟)</label>
          <div style="display: flex; gap: 6px; margin-top: 4px">
            <select v-model="proxyCfg.protocol" class="select" style="width: 110px">
              <option value="http">HTTP</option>
              <option value="socks5">SOCKS5</option>
            </select>
            <input v-model.number="proxyCfg.sticky_ttl_min" type="number" min="5" max="180" class="input mono" />
          </div>
        </div>
        <div>
          <button class="btn btn-primary" style="width: 100%" @click="saveProxy">加密保存代理配置</button>
        </div>
      </div>

      <div class="grid-2" style="margin-bottom: 12px">
        <div>
          <label style="font-size: 12px; color: var(--text-muted)">多网关容灾节点列表 (香港, 新加坡, 美国, 德国)</label>
          <input v-model="proxyCfg.gateways_csv" class="input mono" style="margin-top: 4px" />
        </div>
        <div>
          <label style="font-size: 12px; color: var(--text-muted)">动态参数拼接模板</label>
          <input v-model="proxyCfg.username_pattern" class="input mono" style="margin-top: 4px" />
        </div>
      </div>

      <div style="display: flex; align-items: center; gap: 8px; flex-wrap: wrap">
        <span style="font-size: 12.5px; color: var(--text-muted)">一键实测住宅出口 IP 归属与运营商 (ASN)：</span>
        <button class="btn btn-ghost btn-sm" :disabled="probeLoading" @click="testProxyExit('PH')">测菲律宾 (PH)</button>
        <button class="btn btn-ghost btn-sm" :disabled="probeLoading" @click="testProxyExit('CL')">测智利 (CL)</button>
        <button class="btn btn-ghost btn-sm" :disabled="probeLoading" @click="testProxyExit('EG')">测埃及 (EG)</button>
        <button class="btn btn-ghost btn-sm" :disabled="probeLoading" @click="testProxyExit('JP')">测日本 (JP)</button>
        <button class="btn btn-ghost btn-sm" :disabled="probeLoading" @click="testProxyExit('US')">测美国 (US)</button>
      </div>

      <div v-if="probeError" class="alert alert-warn" style="margin-top: 12px; margin-bottom: 0">{{ probeError }}</div>
      <div v-if="probeResult" class="alert alert-success mono" style="margin-top: 12px; margin-bottom: 0; font-size: 12.5px">
        <div>✓ 出口探测成功 ({{ probeResult.latency_ms }} ms) · 命中网关: {{ probeResult.gateway }}</div>
        <div>生成账号串: {{ probeResult.formatted_username }}</div>
        <div>住宅出口 IP: <strong>{{ probeResult.exit_ip }}</strong> · 地区: {{ probeResult.country }} / {{ probeResult.region }} / {{ probeResult.city }}</div>
        <div>当地宽带运营商 (ASN): {{ probeResult.org }}</div>
      </div>
    </div>

    <div class="alert alert-info">
      <strong>卡台出口白名单提示：</strong>正式接入上游卡台 OpenAPI 时，请将本服务器固定公网出口 IP（当前连接：
      <code class="mono">{{ egressHint }}</code>）添加至上游卡台白名单（注意：调卡台 OpenAPI 走服务器本机直连白名单 IP，调 OpenAI/Stripe 结账走上方住宅代理池）。
    </div>

    <div class="card">
      <h3 class="card-title">多卡台通道配置（含内置多模式联调沙盒）</h3>
      <div style="display: flex; flex-direction: column; gap: 14px">
        <div v-for="p in providers" :key="p.id" class="step-box" style="color: var(--text)">
          <div style="display: flex; justify-content: space-between; align-items: center; margin-bottom: 10px; flex-wrap: wrap; gap: 8px">
            <div>
              <strong>{{ p.display_name }}</strong>
              <span class="badge badge-info" style="margin-left: 8px">{{ p.provider_code }}</span>
              <span class="badge badge-warn" style="margin-left: 6px">通道槽位: {{ p.issuer_slot }}</span>
            </div>
            <label style="display: flex; align-items: center; gap: 6px; font-size: 13px">
              <input v-model="p.enabled" type="checkbox" /> 启用该通道
            </label>
          </div>

          <div class="grid-4" style="align-items: end">
            <div>
              <label style="font-size: 12px; color: var(--text-muted)">OpenAPI Base URL</label>
              <input v-model="p.api_base_url" class="input mono" style="margin-top: 4px" />
            </div>
            <div>
              <label style="font-size: 12px; color: var(--text-muted)">AppSecret / API Key ({{ p.api_key_masked }})</label>
              <input
                v-model="apiKeyEdits[p.id]"
                type="password"
                class="input mono"
                style="margin-top: 4px"
                placeholder="填入 sk_... 密钥加密保存"
              />
            </div>
            <div v-if="p.provider_code === 'mock_sandbox'">
              <label style="font-size: 12px; color: var(--text-muted)">沙盒行为模拟模式</label>
              <select v-model="p.sandbox_mode" class="select" style="margin-top: 4px">
                <option value="auto_pass">正常秒开卡扣款成功 (auto_pass)</option>
                <option value="require_3ds">强制触发 3DS 前端透传弹窗 (require_3ds)</option>
                <option value="simulate_decline">模拟支付拒付 (测试拒付率熔断器)</option>
                <option value="low_balance">模拟卡台余额不足转审核 (low_balance)</option>
              </select>
            </div>
            <div v-else-if="p.provider_code !== 'mock_sandbox'">
              <label style="font-size: 12px; color: var(--text-muted)">AppID (ak_...) & Webhook (whsec_...)</label>
              <div style="display: flex; gap: 6px; margin-top: 4px">
                <input v-model="p.app_id" class="input mono" placeholder="ak_... (可选)" />
                <input
                  v-model="whSecretEdits[p.id]"
                  type="password"
                  class="input mono"
                  :placeholder="p.webhook_secret_masked || 'whsec_...'"
                />
              </div>
            </div>
            <div v-else>
              <label style="font-size: 12px; color: var(--text-muted)">单卡开卡费 ($ USD)</label>
              <input v-model.number="p.open_card_fee_usd" type="number" step="0.05" class="input" style="margin-top: 4px" />
            </div>
            <div style="display: flex; gap: 6px">
              <button class="btn btn-primary" style="flex: 1" @click="saveProvider(p)">保存</button>
              <button class="btn btn-ghost" @click="probeProviderBalance(p)">测连通查余额</button>
            </div>
          </div>

          <div
            v-if="vccProbeInfo[p.id]"
            class="alert mono"
            :class="vccProbeInfo[p.id].ok ? 'alert-success' : 'alert-warn'"
            style="margin-top: 10px; margin-bottom: 0; font-size: 12.5px"
          >
            <div v-if="vccProbeInfo[p.id].ok">
              ✓ {{ vccProbeInfo[p.id].text }}
              <template v-if="vccProbeInfo[p.id].cumulative_recharge !== undefined">
                · 累计总充值: <strong>${{ Number(vccProbeInfo[p.id].cumulative_recharge || 0).toFixed(2) }} USDT</strong>
              </template>
              · 账户总余额: <strong>${{ Number(vccProbeInfo[p.id].balance || 0).toFixed(2) }}</strong> ·
              实际可用余额: <strong>${{ Number(vccProbeInfo[p.id].spendable_balance || 0).toFixed(2) }}</strong>
              (冻结备用金: ${{ Number(vccProbeInfo[p.id].account_reserve_amount || 0).toFixed(2) }})
            </div>
            <div v-else>{{ vccProbeInfo[p.id].text }}</div>
          </div>
        </div>
      </div>
    </div>

    <div v-if="poolPolicy" class="card">
      <div style="display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 10px; margin-bottom: 12px">
        <div>
          <h3 class="card-title" style="margin: 0">
            受控限次复用卡池 + 扣款秒关自动续费（双保险策略）
          </h3>
          <p class="card-sub" style="margin: 4px 0 0 0">
            普通档限刷 <strong>{{ poolPolicy.light_max_uses }}</strong> 次（$1.50 摊薄至 $0.30/单）、Pro 200 限刷
            <strong>{{ poolPolicy.pro20_max_uses }}</strong> 次（摊薄至 $0.50/单），0% 充值费动态补额，满次或拒付立即自动
            <code class="mono">DELETE</code> 销卡退回残余美金；扣款成功瞬间自动执行 <code class="mono">cancel-renewal</code> 关停下期续费，彻底杜绝次月 $0.30 拒付罚金。
          </p>
        </div>
        <div style="display: flex; gap: 12px; align-items: center; flex-wrap: wrap">
          <label style="display: flex; align-items: center; gap: 6px; font-size: 13px; font-weight: 600">
            <input v-model="poolPolicy.enabled" type="checkbox" /> 启用受控限次卡池
          </label>
          <label style="display: flex; align-items: center; gap: 6px; font-size: 13px; font-weight: 600">
            <input v-model="poolPolicy.auto_cancel_renewal" type="checkbox" /> 开通成功秒关自动续费
          </label>
          <label style="display: flex; align-items: center; gap: 6px; font-size: 13px">
            <input v-model="poolPolicy.use_upstream_direct" type="checkbox" /> 启用上游直充托管结账
          </label>
        </div>
      </div>

      <div class="grid-4" style="align-items: end; margin-bottom: 14px">
        <div>
          <label style="font-size: 12px; color: var(--text-muted)">普通档单卡上限 (Plus / Pro 5x / Go)</label>
          <input v-model.number="poolPolicy.light_max_uses" type="number" min="1" max="10" class="input mono" style="margin-top: 4px" />
        </div>
        <div>
          <label style="font-size: 12px; color: var(--text-muted)">高额档单卡上限 (Pro 200 / Pro 50x)</label>
          <input v-model.number="poolPolicy.pro20_max_uses" type="number" min="1" max="10" class="input mono" style="margin-top: 4px" />
        </div>
        <div>
          <label style="font-size: 12px; color: var(--text-muted)">刷卡间隔冷却(秒) / 闲置自动回收(分)</label>
          <div style="display: flex; gap: 6px; margin-top: 4px">
            <input v-model.number="poolPolicy.cooldown_seconds" type="number" min="0" max="600" class="input mono" />
            <input v-model.number="poolPolicy.max_idle_sweep_minutes" type="number" min="0" max="1440" class="input mono" />
          </div>
        </div>
        <div style="display: flex; gap: 6px">
          <button class="btn btn-primary" style="flex: 1" @click="savePoolPolicy">保存并同步规则</button>
          <button class="btn btn-ghost" @click="retireCards()">一键销卡退余</button>
        </div>
      </div>

      <div style="display: flex; gap: 10px; align-items: center; margin-bottom: 10px; font-size: 12.5px">
        <span class="badge badge-info">在池活跃虚拟卡: {{ poolActiveCount }} 张</span>
        <span class="badge badge-warn">在池卡片预估残余安全垫: ${{ poolTotalFloat }} USD（满次/退役 100% 自动退回钱包）</span>
      </div>

      <div v-if="pooledCards.length > 0" class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>ID</th>
              <th>通道 / 卡头尾号</th>
              <th>受控已用次数</th>
              <th>卡内残余安全垫</th>
              <th>状态</th>
              <th>退役/备注说明</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="c in pooledCards.slice(0, 12)" :key="c.id">
              <td>#{{ c.id }}</td>
              <td class="mono">{{ c.provider_code }} · {{ c.bin }} •••• {{ c.last_four }}</td>
              <td class="mono">
                <strong>{{ c.used_count }} / {{ c.max_uses }}</strong> 次
                <span v-if="c.in_use" class="badge badge-warn" style="margin-left: 6px">占用中</span>
              </td>
              <td class="mono">${{ c.estimated_float_usd }}</td>
              <td>
                <span
                  class="badge"
                  :class="c.status === 'active' ? 'badge-success' : c.status === 'renewal_bound' ? 'badge-info' : 'badge-ghost'"
                >
                  {{ c.status }}
                </span>
              </td>
              <td class="mono" style="font-size: 12px">{{ c.retired_reason || '受控限次复用中' }}</td>
              <td>
                <button
                  v-if="c.status === 'active' && !c.in_use"
                  class="btn btn-ghost btn-sm"
                  @click="retireCards(c.id)"
                >
                  立即销卡退余
                </button>
                <span v-else style="color: var(--text-muted); font-size: 12px">-</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <div class="card">
      <h3 class="card-title">业务场景 → BIN 卡段路由规则</h3>
      <p class="card-sub">兑换流水线自动从匹配规则中挑选首个未触发拒付熔断的 BIN 卡头执行定额开卡。</p>
      <div class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>规则编码</th>
              <th>场景名称</th>
              <th>产品 / 套餐 / 区域</th>
              <th>发卡通道</th>
              <th>允许 BIN 列表 (逗号分隔)</th>
              <th>3DS</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="r in rules" :key="r.id">
              <td class="mono">{{ r.rule_code }}</td>
              <td><input v-model="r.scene_name" class="input" /></td>
              <td class="mono">{{ r.product }} / {{ r.plan_type }} / {{ r.region }}</td>
              <td>
                <select v-model="r.provider_code" class="select">
                  <option v-for="p in providers" :key="p.provider_code" :value="p.provider_code">
                    {{ p.provider_code }}
                  </option>
                </select>
              </td>
              <td><input v-model="r.allowed_bins" class="input mono" /></td>
              <td><input v-model="r.require_3ds" type="checkbox" /></td>
              <td><button class="btn btn-ghost btn-sm" @click="saveRule(r)">保存</button></td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
  </div>
</template>
