<script setup lang="ts">
import { ref, reactive, onMounted } from 'vue'
import { apiRequest } from '../../api/client'

interface StoreProduct {
  id: number
  skuCode?: string
  brand: string
  plan: string
  edition?: string
  country?: string
  days?: number
  price: number
  reference: number
  theme?: string
  intro?: string
  sortOrder?: number
  catfkUrl?: string
  j16688Url?: string
  detailText?: string
  confirmTerms?: string
  stock?: number | null
  visible: boolean
  available: boolean
  status: string
  version: number
  priceYuan: string
  stockInput: string
}

interface SKUPreset {
  sku_code: string
  product: string
  plan_type: string
  plan_label: string
  region: string
}

const products = ref<StoreProduct[]>([])
const skuPresets = ref<SKUPreset[]>([])
const loading = ref(false)
const busyId = ref<number | null>(null)
const savingModal = ref(false)
const modalOpen = ref(false)
const msg = ref('')
const errMsg = ref('')

const form = reactive({
  id: 0,
  skuCode: 'plus-ph',
  brand: 'ChatGPT',
  plan: '',
  edition: '',
  country: '菲律宾',
  days: 30,
  priceYuan: '107.00',
  refYuan: '97.50',
  stockInput: '',
  theme: 'blue',
  sortOrder: 100,
  catfkUrl: '',
  j16688Url: '',
  intro: '',
  detailText: '',
  confirmTerms: '',
  visible: true,
})

const regionLabelMap: Record<string, string> = {
  PH: '菲律宾',
  CL: '智利',
  EG: '埃及',
  US: '美国',
}

const brandLabelMap: Record<string, string> = {
  chatgpt: 'ChatGPT',
  grok: 'Grok',
  claude: 'Claude',
  gemini: 'Gemini',
}

async function loadPresets() {
  try {
    const res = await apiRequest('/api/v1/admin/store/sku-presets', { isAdmin: true })
    skuPresets.value = res.presets || []
  } catch {
    // ignore
  }
}

async function loadProducts(force = false) {
  loading.value = true
  errMsg.value = ''
  try {
    const res = await apiRequest(`/api/v1/admin/store/products${force ? '?refresh=1' : ''}`, { isAdmin: true })
    products.value = (res.products || []).map((p: any) => ({
      ...p,
      priceYuan: (Number(p.price || 0) / 100).toFixed(2),
      stockInput: Number.isInteger(p.stock) ? String(p.stock) : '',
    }))
  } catch (e: any) {
    errMsg.value = e.message || '读取商城商品列表失败'
  } finally {
    loading.value = false
  }
}

function openCreateModal() {
  errMsg.value = ''
  msg.value = ''
  form.id = 0
  form.skuCode = 'plus-ph'
  form.brand = 'ChatGPT'
  form.plan = ''
  form.edition = ''
  form.country = '菲律宾'
  form.days = 30
  form.priceYuan = '107.00'
  form.refYuan = '95.00'
  form.stockInput = ''
  form.theme = 'blue'
  form.sortOrder = (products.value.length + 1) * 10
  form.catfkUrl = ''
  form.j16688Url = ''
  form.intro = '官方直充自动关续费，付款秒发 SE- 兑换码'
  form.detailText = ''
  form.confirmTerms = ''
  form.visible = true
  modalOpen.value = true
}

function openEditModal(p: StoreProduct) {
  errMsg.value = ''
  msg.value = ''
  form.id = p.id
  form.skuCode = p.skuCode || 'plus-ph'
  form.brand = p.brand || 'ChatGPT'
  form.plan = p.plan || ''
  form.edition = p.edition || ''
  form.country = p.country || ''
  form.days = Number(p.days || 30)
  form.priceYuan = (Number(p.price || 0) / 100).toFixed(2)
  form.refYuan = (Number(p.reference || 100) / 100).toFixed(2)
  form.stockInput = Number.isInteger(p.stock) ? String(p.stock) : ''
  form.theme = p.theme || 'blue'
  form.sortOrder = Number(p.sortOrder || 100)
  form.catfkUrl = p.catfkUrl || ''
  form.j16688Url = p.j16688Url || ''
  form.intro = p.intro || ''
  form.detailText = p.detailText || ''
  form.confirmTerms = p.confirmTerms || ''
  form.visible = Boolean(p.visible)
  modalOpen.value = true
}

function onPresetChange() {
  if (form.id > 0) return
  const hit = skuPresets.value.find((x) => x.sku_code === form.skuCode)
  if (!hit) return
  form.brand = brandLabelMap[hit.product] || hit.product
  form.country = regionLabelMap[hit.region] || '美国'
  if (!form.plan) {
    const shortName = hit.plan_label.split('｜')[0].replace(/^(ChatGPT|Google Gemini|Claude|xAI)\s*/i, '').trim()
    form.plan = shortName || hit.plan_type
  }
}

async function submitUpsert() {
  const priceNum = Number(form.priceYuan)
  const refNum = Number(form.refYuan)
  if (!form.brand.trim() || !form.plan.trim()) {
    errMsg.value = '请填写商品品牌分类与商品名称'
    return
  }
  if (!Number.isFinite(priceNum) || priceNum <= 0 || !Number.isFinite(refNum) || refNum <= 0) {
    errMsg.value = '请填写有效的售价与成本参考底线（元）'
    return
  }
  const rawStock = String(form.stockInput ?? '').trim()
  let parsedStock: number | null = null
  if (rawStock !== '') {
    const n = Number(rawStock)
    if (!Number.isInteger(n) || n < 0) {
      errMsg.value = '库存需为 0 以上的整数，留空表示不限库存'
      return
    }
    parsedStock = n
  }

  savingModal.value = true
  errMsg.value = ''
  try {
    await apiRequest('/api/v1/admin/store/products/upsert', {
      method: 'POST',
      isAdmin: true,
      body: {
        id: form.id || 0,
        skuCode: form.skuCode.trim(),
        brand: form.brand.trim(),
        plan: form.plan.trim(),
        edition: form.edition.trim(),
        country: form.country.trim(),
        days: Number(form.days || 30),
        price: Math.round(priceNum * 100),
        reference: Math.round(refNum * 100),
        theme: form.theme,
        sortOrder: Number(form.sortOrder || 100),
        catfkUrl: form.catfkUrl.trim(),
        j16688Url: form.j16688Url.trim(),
        intro: form.intro.trim(),
        detailText: form.detailText.trim(),
        confirmTerms: form.confirmTerms.trim(),
        visible: form.visible,
        hasStock: true,
        stock: parsedStock,
      },
    })
    modalOpen.value = false
    msg.value = form.id > 0 ? `已保存商品「${form.brand} ${form.plan}」的修改` : `已成功新增商城商品「${form.brand} ${form.plan}」`
    await loadProducts(true)
  } catch (e: any) {
    errMsg.value = e.message || '保存商品失败'
  } finally {
    savingModal.value = false
  }
}

async function handleDeleteProduct(p: StoreProduct) {
  if (!window.confirm(`确定要从商城删除商品「${p.brand} ${p.plan} (#${p.id})」吗？（历史已成交订单不受影响）`)) {
    return
  }
  busyId.value = p.id
  msg.value = ''
  errMsg.value = ''
  try {
    await apiRequest('/api/v1/admin/store/products/delete', {
      method: 'POST',
      isAdmin: true,
      body: { id: p.id },
    })
    msg.value = `已删除商城商品「${p.brand} ${p.plan}」`
    await loadProducts(true)
  } catch (e: any) {
    errMsg.value = e.message || '删除商品失败'
  } finally {
    busyId.value = null
  }
}

async function toggleStock(p: StoreProduct) {
  busyId.value = p.id
  msg.value = ''
  errMsg.value = ''
  const nextStock = p.stock === 0 ? null : 0
  try {
    await apiRequest('/api/v1/admin/store/products/update', {
      method: 'POST',
      isAdmin: true,
      body: {
        id: p.id,
        price: p.price,
        visible: p.visible,
        version: p.version,
        has_stock: true,
        stock: nextStock,
      },
    })
    msg.value =
      nextStock === 0
        ? `${p.brand} ${p.plan} 已设为「缺货」（商城前台保留展示，按钮变灰暂停购买）`
        : `${p.brand} ${p.plan} 已恢复为「有货（不限库存）」`
    await loadProducts(true)
  } catch (e: any) {
    errMsg.value = e.message || '设置库存失败'
  } finally {
    busyId.value = null
  }
}

async function saveStockCount(p: StoreProduct) {
  const raw = String(p.stockInput ?? '').trim()
  let nextStock: number | null = null
  if (raw !== '') {
    const n = Number(raw)
    if (!Number.isInteger(n) || n < 0 || n > 999999) {
      errMsg.value = '库存数量需为 0 以上的整数，留空表示不限库存'
      return
    }
    nextStock = n
  }
  busyId.value = p.id
  msg.value = ''
  errMsg.value = ''
  try {
    await apiRequest('/api/v1/admin/store/products/update', {
      method: 'POST',
      isAdmin: true,
      body: {
        id: p.id,
        price: p.price,
        visible: p.visible,
        version: p.version,
        has_stock: true,
        stock: nextStock,
      },
    })
    msg.value =
      nextStock === null
        ? `${p.brand} ${p.plan} 库存已设为「不限库存」`
        : `${p.brand} ${p.plan} 库存已设为 ${nextStock} 张${nextStock === 0 ? '（缺货禁购）' : '（售出自动扣减）'}`
    await loadProducts(true)
  } catch (e: any) {
    errMsg.value = e.message || '保存库存失败'
  } finally {
    busyId.value = null
  }
}

async function toggleShelf(p: StoreProduct) {
  busyId.value = p.id
  msg.value = ''
  errMsg.value = ''
  const nextVisible = !p.visible
  try {
    await apiRequest('/api/v1/admin/store/products/update', {
      method: 'POST',
      isAdmin: true,
      body: {
        id: p.id,
        price: p.price,
        visible: nextVisible,
        version: p.version,
      },
    })
    msg.value = `${p.brand} ${p.plan} 已${nextVisible ? '重新上架展示' : '从商城彻底隐藏下架'}`
    await loadProducts(true)
  } catch (e: any) {
    errMsg.value = e.message || '操作失败'
  } finally {
    busyId.value = null
  }
}

async function savePrice(p: StoreProduct) {
  const yuan = Number(p.priceYuan)
  if (!Number.isFinite(yuan) || yuan <= 0) {
    errMsg.value = '请输入有效的商品售价（元）'
    return
  }
  const fen = Math.round(yuan * 100)
  busyId.value = p.id
  msg.value = ''
  errMsg.value = ''
  try {
    await apiRequest('/api/v1/admin/store/products/update', {
      method: 'POST',
      isAdmin: true,
      body: {
        id: p.id,
        price: fen,
        visible: p.visible,
        version: p.version,
      },
    })
    msg.value = `${p.brand} ${p.plan} 售价已更新为 ¥${(fen / 100).toFixed(2)}`
    await loadProducts(true)
  } catch (e: any) {
    errMsg.value = e.message || '改价保存失败'
  } finally {
    busyId.value = null
  }
}

onMounted(() => {
  loadPresets()
  loadProducts(false)
})
</script>

<template>
  <div>
    <div style="display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 10px; margin-bottom: 14px">
      <div>
        <h2 style="margin: 0">XXX商城商品管理（新增 / 改名 / 库存 / 上下架 / 调价）</h2>
        <p style="color: var(--text-muted); font-size: 13.5px; margin: 4px 0 0">
          支持随时新增商品、修改商品名称/分类/简介/支付宝收银台跳转链接、设置库存或一键缺货/上下架，商城前台实时同步生效。
        </p>
      </div>
      <div style="display: flex; gap: 10px">
        <button class="btn btn-ghost btn-sm" :disabled="loading" @click="loadProducts(true)">
          {{ loading ? '同步中…' : '刷新商城状态' }}
        </button>
        <button class="btn btn-primary btn-sm" @click="openCreateModal">+ 新增商城商品</button>
      </div>
    </div>

    <div v-if="msg" class="alert alert-success">{{ msg }}</div>
    <div v-if="errMsg && !modalOpen" class="alert alert-danger">{{ errMsg }}</div>

    <div class="card">
      <div class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>商城套餐 / 发码规格</th>
              <th>当前售价 (¥)</th>
              <th>商城库存（留空=不限）</th>
              <th>前台状态</th>
              <th>操作（编辑 / 库存 / 上下架 / 删除）</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="p in products" :key="p.id">
              <td>
                <div>
                  <strong>{{ p.brand }} {{ p.plan }}</strong>
                  <span v-if="p.edition" class="badge badge-info" style="margin-left: 6px">{{ p.edition }}</span>
                  <span class="mono" style="font-size: 12px; color: var(--text-muted); margin-left: 6px">#{{ p.id }}</span>
                </div>
                <div style="font-size: 12px; color: var(--text-muted); margin-top: 2px">
                  {{ p.country || '—' }} · {{ p.days || 30 }}天 · 成本底线 ¥{{ ((p.reference || 0) / 100).toFixed(2) }}
                  <span v-if="p.skuCode" class="mono"> · 规格:{{ p.skuCode }}</span>
                </div>
              </td>
              <td>
                <div style="display: flex; gap: 6px; align-items: center; max-width: 175px">
                  <input v-model="p.priceYuan" type="number" step="0.5" class="input mono" style="padding: 6px 10px" />
                  <button class="btn btn-ghost btn-sm" :disabled="busyId === p.id" @click="savePrice(p)">改价</button>
                </div>
              </td>
              <td>
                <div style="display: flex; gap: 6px; align-items: center; max-width: 195px">
                  <input
                    v-model="p.stockInput"
                    type="number"
                    min="0"
                    step="1"
                    placeholder="不限库存"
                    class="input mono"
                    style="padding: 6px 10px"
                  />
                  <button class="btn btn-ghost btn-sm" :disabled="busyId === p.id" @click="saveStockCount(p)">设库存</button>
                </div>
              </td>
              <td>
                <span
                  class="badge"
                  :class="!p.visible ? 'badge-danger' : p.available ? 'badge-success' : 'badge-warn'"
                >
                  {{ !p.visible ? '已下架隐藏' : p.stock === 0 ? '缺货禁购 (展示中)' : Number.isInteger(p.stock) ? `在售 (余 ${p.stock} 张)` : '在售 (不限库存)' }}
                </span>
              </td>
              <td>
                <div style="display: flex; gap: 6px; flex-wrap: wrap">
                  <button class="btn btn-ghost btn-sm" :disabled="busyId === p.id" @click="openEditModal(p)">
                    编辑名称/详情
                  </button>
                  <button
                    class="btn btn-sm"
                    :class="p.stock === 0 ? 'btn-success' : 'btn-warn'"
                    :disabled="busyId === p.id"
                    @click="toggleStock(p)"
                  >
                    {{ p.stock === 0 ? '恢复有货' : '设为缺货' }}
                  </button>
                  <button
                    class="btn btn-sm"
                    :class="p.visible ? 'btn-danger' : 'btn-primary'"
                    :disabled="busyId === p.id"
                    @click="toggleShelf(p)"
                  >
                    {{ p.visible ? '一键下架' : '重新上架' }}
                  </button>
                  <button
                    class="btn btn-ghost btn-sm"
                    style="color: var(--danger)"
                    :disabled="busyId === p.id"
                    @click="handleDeleteProduct(p)"
                  >
                    删除
                  </button>
                </div>
              </td>
            </tr>
            <tr v-if="!loading && products.length === 0">
              <td colspan="5" style="text-align: center; color: var(--text-muted)">暂无商城商品，点击右上角「+ 新增商城商品」创建</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- CREATE / EDIT PRODUCT MODAL -->
    <div v-if="modalOpen" class="modal-backdrop" @click.self="!savingModal && (modalOpen = false)">
      <div class="modal-panel" style="max-width: 640px; width: 94%">
        <h3 style="margin: 0 0 12px">{{ form.id > 0 ? `编辑商城商品 #${form.id}` : '新增商城商品' }}</h3>

        <div v-if="errMsg" class="alert alert-danger" style="margin-bottom: 12px">{{ errMsg }}</div>

        <div class="grid-2" style="gap: 12px">
          <div style="grid-column: 1 / -1">
            <label style="font-size: 12.5px; color: var(--text-muted)">关联核销站自动发码规格 (付款后按此规格签发 SE- 卡密)</label>
            <select v-model="form.skuCode" class="select" style="margin-top: 4px" @change="onPresetChange">
              <option v-for="pr in skuPresets" :key="pr.sku_code" :value="pr.sku_code">
                {{ pr.sku_code }} — {{ pr.plan_label }} ({{ pr.region }})
              </option>
            </select>
          </div>

          <div>
            <label style="font-size: 12.5px; color: var(--text-muted)">品牌 / 分类标签 (如 ChatGPT、Grok、Claude)</label>
            <input v-model="form.brand" class="input" placeholder="如 ChatGPT 或 Grok" style="margin-top: 4px" />
          </div>

          <div>
            <label style="font-size: 12.5px; color: var(--text-muted)">商品套餐名称 (如 Plus、Pro 200、SuperGrok)</label>
            <input v-model="form.plan" class="input" placeholder="如 Plus 或 SuperGrok" style="margin-top: 4px" />
          </div>

          <div>
            <label style="font-size: 12.5px; color: var(--text-muted)">规格副标 (选填，如 5x / 20x / 50x)</label>
            <input v-model="form.edition" class="input" placeholder="选填，如 20x" style="margin-top: 4px" />
          </div>

          <div>
            <label style="font-size: 12.5px; color: var(--text-muted)">结算地区展示 (如 菲律宾、智利、埃及、美国)</label>
            <input v-model="form.country" class="input" placeholder="如 菲律宾" style="margin-top: 4px" />
          </div>

          <div>
            <label style="font-size: 12.5px; color: var(--text-muted)">商城售价 (¥ 元)</label>
            <input v-model="form.priceYuan" type="number" step="0.5" class="input mono" style="margin-top: 4px" />
          </div>

          <div>
            <label style="font-size: 12.5px; color: var(--text-muted)">防亏本成本参考底线 (¥ 元，售价不可低于此值)</label>
            <input v-model="form.refYuan" type="number" step="0.5" class="input mono" style="margin-top: 4px" />
          </div>

          <div>
            <label style="font-size: 12.5px; color: var(--text-muted)">订阅天数</label>
            <input v-model.number="form.days" type="number" min="1" class="input mono" style="margin-top: 4px" />
          </div>

          <div>
            <label style="font-size: 12.5px; color: var(--text-muted)">商城库存限制 (留空=不限库存，填 0=缺货)</label>
            <input v-model="form.stockInput" type="number" min="0" placeholder="留空 = 不限库存" class="input mono" style="margin-top: 4px" />
          </div>

          <div>
            <label style="font-size: 12.5px; color: var(--text-muted)">卡片视觉配色</label>
            <select v-model="form.theme" class="select" style="margin-top: 4px">
              <option value="mint">薄荷青 (mint)</option>
              <option value="blue">星空蓝 (blue)</option>
              <option value="purple">流光紫 (purple)</option>
              <option value="orange">暖阳橙 (orange)</option>
            </select>
          </div>

          <div>
            <label style="font-size: 12.5px; color: var(--text-muted)">排序权重 (数字越小越靠前)</label>
            <input v-model.number="form.sortOrder" type="number" step="1" class="input mono" style="margin-top: 4px" />
          </div>

          <div>
            <label style="font-size: 12.5px; color: var(--text-muted)">云猫寄售单品直跳链接 (选填，留空跳云猫店铺)</label>
            <input v-model="form.catfkUrl" class="input mono" placeholder="https://xxx-shop-a.example/item/xxxxxx" style="margin-top: 4px" />
          </div>

          <div>
            <label style="font-size: 12.5px; color: var(--text-muted)">16688 平台单品直跳链接 (选填，留空跳 16688 店铺)</label>
            <input v-model="form.j16688Url" class="input mono" placeholder="https://xxx-shop-b.example/goods/Gxxxxxxxx" style="margin-top: 4px" />
          </div>

          <div style="grid-column: 1 / -1">
            <label style="font-size: 12.5px; color: var(--text-muted)">商品一句话副标题 (展示在详情页价格下方)</label>
            <textarea v-model="form.intro" rows="2" class="textarea" placeholder="展示在商品详情页标题下方的简短介绍…" style="margin-top: 4px"></textarea>
          </div>

          <div style="grid-column: 1 / -1">
            <label style="font-size: 12.5px; color: var(--text-muted)">详情页底部「宝贝详情」长说明 (选填：留空自动使用内置 ①适用条件 ②兑换步骤 ③售后范围 标准模板)</label>
            <textarea v-model="form.detailText" rows="4" class="textarea" placeholder="留空则自动展示三段式标准宝贝详情；填写后将按您填写的自定义说明展示" style="margin-top: 4px"></textarea>
          </div>

          <div style="grid-column: 1 / -1">
            <label style="font-size: 12.5px; color: var(--text-muted)">「下单前确认」勾选弹窗条款 (选填：留空自动使用内置防纠纷确认条款；每行一条，输入 --- 显示虚线分割，! 开头显示红字强调)</label>
            <textarea v-model="form.confirmTerms" rows="4" class="textarea" placeholder="留空则自动展示内置的「下单前确认」条款与勾选框" style="margin-top: 4px"></textarea>
          </div>

          <div style="grid-column: 1 / -1">
            <label style="display: inline-flex; align-items: center; gap: 8px; cursor: pointer; font-size: 13.5px">
              <input v-model="form.visible" type="checkbox" />
              在商城前台公开上架展示
            </label>
          </div>
        </div>

        <div style="display: flex; justify-content: flex-end; gap: 10px; margin-top: 18px">
          <button class="btn btn-ghost" :disabled="savingModal" @click="modalOpen = false">取消</button>
          <button class="btn btn-primary" :disabled="savingModal" @click="submitUpsert">
            {{ savingModal ? '保存中…' : form.id > 0 ? '保存商品修改' : '立即创建商品' }}
          </button>
        </div>
      </div>
    </div>
  </div>
</template>
