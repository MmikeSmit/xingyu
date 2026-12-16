import {withPricing,retail} from './catalog.js'

export function management(db,getProducts,signed,hosted=false,direct=null){
  db.exec(`
    CREATE TABLE IF NOT EXISTS listing_history(
      seq INTEGER PRIMARY KEY, sku INTEGER NOT NULL, price INTEGER NOT NULL, visible INTEGER NOT NULL,
      prevPrice INTEGER NOT NULL, prevVisible INTEGER NOT NULL, title TEXT NOT NULL, changed INTEGER NOT NULL);
    CREATE INDEX IF NOT EXISTS history_sku ON listing_history(sku,seq);
    CREATE TABLE IF NOT EXISTS sku_stock(
      sku INTEGER PRIMARY KEY, stock INTEGER);
  `)
  function settings(){
    const latest=db.prepare('SELECT * FROM listing_history WHERE seq IN (SELECT max(seq) FROM listing_history GROUP BY sku)').all()
    return new Map(latest.map(x=>[x.sku,{price:x.price,visible:!!x.visible,version:x.seq}]))
  }
  function stocks(){
    const rows=db.prepare('SELECT sku,stock FROM sku_stock').all()
    return new Map(rows.map(r=>[r.sku,r.stock===null?null:Number(r.stock)]))
  }
  let cache,inFlight
  async function catalog(force=false,internal=false){
    if(force||!cache||Date.now()-cache.timestamp>=60000){
      if(!inFlight)inFlight=getProducts().then(offers=>cache={offers,timestamp:Date.now()}).finally(()=>{inFlight=null})
      await inFlight
    }
    const products=withPricing(cache.offers,settings(),stocks())
    const timestamp=cache.timestamp
    const modeFlags=direct?{direct:true,hosted:false}:{hosted}
    return internal?{products,timestamp,signed,...modeFlags}:{products:retail(products),timestamp,...modeFlags}
  }
  function orders(){
    if(direct){
      const directList=direct.adminOrdersReport()
      const members=db.prepare(`SELECT a.name,COUNT(d.id) AS total,MAX(d.created) AS latest,
        SUM(CASE WHEN d.state='fulfilled' THEN 1 ELSE 0 END) AS simulated
        FROM accounts a LEFT JOIN direct_orders d ON d.owner='member:'||a.id
        WHERE a.admin=0 GROUP BY a.id ORDER BY a.id DESC LIMIT 500`).all()
      const changes=db.prepare('SELECT * FROM listing_history ORDER BY seq DESC LIMIT 100').all()
      return {orders:directList,changes,members,direct:true}
    }
    const rows=db.prepare(`SELECT p.id,p.created,p.state,p.snapshot,a.name AS member
      FROM previews p LEFT JOIN accounts a ON p.owner='member:'||a.id AND a.admin=0
      ORDER BY p.created DESC,p.rowid DESC LIMIT 500`).all()
    const orders=rows.map(({id,created,state,snapshot,member})=>({id,created,state,member,...JSON.parse(snapshot)}))
    const members=db.prepare(`SELECT a.name,COUNT(p.id) AS total,MAX(p.created) AS latest,
      SUM(CASE WHEN p.state='simulated' THEN 1 ELSE 0 END) AS simulated
      FROM accounts a LEFT JOIN previews p ON p.owner='member:'||a.id
      WHERE a.admin=0 GROUP BY a.id ORDER BY a.id DESC LIMIT 500`).all()
    const changes=db.prepare('SELECT * FROM listing_history ORDER BY seq DESC LIMIT 100').all()
    return {orders,changes,members}
  }
  async function update(body,reply){
    const {id,price,visible,version,stock}=body||{}
    if(!Number.isSafeInteger(id)||!Number.isSafeInteger(price)||price<=0||price>99999999||typeof visible!=='boolean'||!Number.isSafeInteger(version))
      return reply(400,{error:'请填写有效的商品和价格，金额最多两位小数。'})
    if(stock!==undefined && stock!==null && (!Number.isSafeInteger(stock)||stock<0||stock>999999))
      return reply(400,{error:'库存数量需为 0 以上的整数，或留空表示不限库存。'})
    let current
    try{current=await catalog(true,true)}
    catch{return reply(503,{error:'上游暂时无法连接，本次修改未保存。'})}
    const row=current.products.find(p=>p.id===id)
    if(!row)return reply(409,{error:'上游商品已变化，请刷新后核对。'})
    if((settings().get(id)?.version??0)!==version)return reply(409,{error:'此商品已在其他窗口修改，请刷新后再试。'})
    const effRef=(direct && Number.isSafeInteger(body?.reference) && body.reference>0)?body.reference:row.reference
    if(!hosted && visible && (!effRef || price<effRef))return reply(400,{error:'上架价不能低于当前上游参考价，且参考价必须有效。'})
    if(row.price!==price||row.visible!==visible||(direct && effRef!==row.reference)){
      if(row.price!==price||row.visible!==visible){
        db.prepare('INSERT INTO listing_history(sku,price,visible,prevPrice,prevVisible,title,changed) VALUES(?,?,?,?,?,?,?)')
          .run(id,price,Number(visible),row.price,Number(row.visible),row.brand+' '+row.plan,Date.now())
      }
      if(direct && (row.price!==price || effRef!==row.reference)){
        try{db.prepare('UPDATE direct_products SET price=?, reference=?, updated_at=? WHERE id=?').run(price,effRef,Date.now(),id)}catch{}
      }
    }
    if(stock!==undefined){
      if(stock===null){
        db.prepare('DELETE FROM sku_stock WHERE sku=?').run(id)
      }else{
        db.prepare('INSERT OR REPLACE INTO sku_stock(sku,stock) VALUES(?,?)').run(id,stock)
      }
    }
    cache=null
    return reply(200,{saved:true})
  }
  return {catalog,orders,update}
}
