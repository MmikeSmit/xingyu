import { createHash,createHmac } from 'node:crypto'

// Only reviewed pairings are listed. Retail prices are independently set in fen.
const listings = [
  {product:11,id:15,plan:'Plus',country:'菲律宾',price:10700,theme:'mint',intro:'日常问答、写作与学习',spec:'Plus'},
  {product:13,id:17,plan:'Pro 100',country:'智利',price:58500,theme:'blue',intro:'适合频繁编程和长文分析',spec:'Pro 100（5x）'},
  {product:14,id:18,plan:'Pro 200',country:'菲律宾',price:98000,theme:'purple',intro:'适合高频专业工作',spec:'Pro 200（20x）'},
  {product:12,id:16,plan:'GO',country:'埃及',price:3200,theme:'orange',intro:'轻量使用，入门体验',spec:'GO'},
  {product:15,id:19,plan:'Pro 500',country:'智利',price:290000,theme:'blue',paused:true,spec:'Pro 500（50x）'},
  {product:27,id:31,plan:'310 亿 Token',price:3800,theme:'purple',paused:true},
  {product:24,id:28,plan:'10 亿 Token',price:1200,theme:'blue',paused:true}
]

export function mapOffers(items){
  const products = []
  for(const listing of listings){
    const {product,id,plan,country,theme,price,spec,paused,intro} = listing
    const source = items.find(p=>p.id===product)
    const sku = source?.skus?.find(s=>s.id===id)
    if(!sku || source.is_active===false || !sku.is_active) continue
    const fields = sku.spec_values
    const title = source.title?.['zh-CN'] || ''
    const correct = spec && fields?.地区===country && fields?.套餐===spec &&
      title.startsWith('ChatGPT '+plan+'｜') && /30天/.test(title) && !title.includes('不可售')
    const cost = /^\d+(?:\.\d{1,2})?$/.test(sku.price_amount) ? Math.round(Number(sku.price_amount)*100) : NaN
    const stock = sku.stock_status
    const sold = stock==='out_of_stock' || sku.is_sold_out===true || source.is_sold_out===true
    const eligible=!!(!paused && correct && source.fulfillment_type==='auto' && cost>0 && !sold &&
      ['unlimited','in_stock','low_stock'].includes(stock) && sku.stock_quantity!==0)
    const reason=sold?'已售罄':paused?'暂停销售':!correct?'规格待核对':!eligible?'库存待核对':stock==='low_stock'?'库存紧张':'有货'
    products.push({id,plan,brand:spec?'ChatGPT':'Muse AI',country,theme,price,eligible,
      reference:Number.isSafeInteger(cost)&&cost>0?cost:null,reason,
      intro:intro || '暂未开放购买',days:spec && /30天/.test(title)?30:null})
  }
  return products
}

export function withPricing(offers,settings=new Map(),stocks=new Map()){
  return offers.map(offer=>{
    const override=settings.get(offer.id)
    const price=override?.price??offer.price
    const below=offer.reference!=null && price<offer.reference
    const visible=override?.visible??true
    const stock=stocks.has(offer.id)?stocks.get(offer.id):null
    const soldOutByStock=stock!==null && stock<=0
    const available=!!(visible && !below && !soldOutByStock && (offer.eligible??offer.available))
    const status=!visible?'已下架':below?'暂停销售':soldOutByStock?'已售罄':offer.reason??offer.status
    return {...offer,price,visible,stock,available,status,version:override?.version??0}
  })
}

// Serialize only the fields used by the storefront. Cost, rules and revision stay private.
export function retail(products){
  return products.filter(p=>p.visible).map(({id,plan,brand,country,theme,price,stock,available,status,intro,days,edition,detailText,confirmTerms})=>
    ({id,plan,brand,country,theme,price,available,status,intro,days,edition,...(Number.isInteger(stock)?{stock}:{}),...(detailText?{detailText}:{}),...(confirmTerms?{confirmTerms}:{})}))
}

export const mapProducts=items=>retail(withPricing(mapOffers(items)))
export const loadCatalog=async(auth,request)=>retail(withPricing(await loadOffers(auth,request)))


export async function loadOffers({key,secret},request=fetch){
  if(!!key!==!!secret) throw Error('Incomplete API configuration')
  const path = key?'/api/v1/upstream/products':'/api/v1/public/products'
  const items = []
  for(let page=1;page<=20;page++){
    const headers = {Accept:'application/json'}
    if(key){
      const ts = String(Math.floor(Date.now()/1000))
      const bodyMD5 = createHash('md5').update('').digest('hex')
      const sign = createHmac('sha256',secret).update(['GET',path,ts,bodyMD5].join('\n')).digest('hex')
      Object.assign(headers,{'Dujiao-Next-Api-Key':key,'Dujiao-Next-Timestamp':ts,'Dujiao-Next-Signature':sign})
    }
    const url = 'https://xxx-upstream.example.com'+path+'?page='+page+'&page_size=100'
    const result = await request(url,{method:'GET',redirect:'error',headers,signal:AbortSignal.timeout(9000)})
    if(!result.ok) throw Error('Catalog connection failed')
    const body = await result.json()
    const rows = key ? body.ok && body.items : body.data
    if(!Array.isArray(rows)) throw Error('Invalid catalog')
    items.push(...rows)
    const total = key?body.total:body.pagination?.total
    if(items.length>=total || (total==null && rows.length<100)) return mapOffers(items)
    if(!rows.length) break
  }
  throw Error('Incomplete catalog')
}

export function quote(products,ids,expected){
  if(!Array.isArray(ids) || !ids.length || new Set(ids).size!==ids.length || ids.length>listings.length) throw Error('Invalid selection')
  const items = ids.map(id=>{
    const item = products.find(p=>p.id===id && p.available)
    if(!item) throw Error('Unavailable')
    const {brand,plan,country,price,days}=item
    return {id,brand,plan,country,price,days}
  })
  const total = items.reduce((sum,p)=>sum+p.price,0)
  if(expected!==total) throw Error('Price changed')
  return {items,total}
}
