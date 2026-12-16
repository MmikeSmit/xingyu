// Review against the public XXX AI storefront (7ERVJPUS) before changing codes.
// Separate IDs keep the earlier SHIER preview prices and visibility out of this channel.
const listings=[
  {id:1015,itemCode:'orve2r',plan:'Plus',price:13000,theme:'mint',intro:'日常问答、写作与学习'},
  {id:1017,itemCode:'wis0o0',plan:'Pro 100',price:65000,edition:'10x',theme:'blue',intro:'适合频繁编程和长文分析'},
  {id:1018,itemCode:'2zpp64',plan:'Pro 200',price:110000,edition:'20x',theme:'purple',intro:'适合高频专业工作'},
  {id:1016,itemCode:'tsfzwr',plan:'GO',price:5000,theme:'orange',intro:'轻量使用，入门体验'},
  {id:1020,itemCode:'hc9ia3',brand:'Grok',plan:'+ X 3合一',price:6300,days:30,theme:'slate',intro:'Grok + X 3合一，订阅时长 30 天。'}
]

export async function cloudOffers(){
  return listings.map(({itemCode,...item})=>({
    brand:'ChatGPT',days:30,...item,eligible:true,reference:null,reason:'云猫确认'
  }))
}

export function cloudDestination(products,id,price){
  const match=products.find(item=>item.id===id&&item.available&&item.price===price)
  const item=listings.find(row=>row.id===id)
  if(!match||!item||!/^[a-z0-9]{6}$/.test(item.itemCode))return null
  return 'https://xxx-shop-a.example/item/'+item.itemCode
}
