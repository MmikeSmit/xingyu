from urllib.request import Request,build_opener, HTTPRedirectHandler,ProxyHandler
from urllib.error import HTTPError
import sys,json
class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self,*args):
        return None
client=build_opener(ProxyHandler({}),NoRedirect())
base=sys.argv[1].rstrip('/')
def request(path,status):
    try:
        r=client.open(Request(base+path),timeout=8)
    except HTTPError as e:
        r=e
    assert r.code==status,(path,status,r.code)
    assert not r.getheader('Set-Cookie')
    return r
assert b'data-public' in request('/',200).read()
assert json.load(request('/api/session',200)) == {'name':None}
assert 'ready' in json.load(request('/api/auth-options',200))
products=json.load(request('/api/catalog',200))['products']
expected={1015:'orve2r',1017:'wis0o0',1018:'2zpp64',1016:'tsfzwr',1020:'hc9ia3'}
assert len(products)==5
for p in products:
    r=request('/go/%d/%d'%(p['id'],p['price']),302)
    assert r.getheader('Location')=='https://xxx-shop-a.example/item/'+expected[p['id']]
for path in ['admin','admin.js','admin.css','api/admin/session','api/admin/verification','api/preview-orders','api/register','.env','data/store.db']:
    request('/'+path,404)
for path in ['app.js','cloud-ui.js','style.css','sky.png','logo.svg','grok.svg','openai.svg']:
    assert len(request('/'+path,200).read())>50
print('OK',base,'public assets, 5 products, 5 exact redirects, 9 private paths unavailable')
