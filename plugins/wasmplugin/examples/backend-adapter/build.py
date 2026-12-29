"""Generate the tiny, deterministic standard-protocol forwarding guest using only Python 3.
The equivalent WebAssembly text is in forward.wat. No production endpoints or keys."""
from pathlib import Path
import json,zipfile
root=Path(__file__).resolve().parent
def u(n):
 out=bytearray()
 while n>127:out.append((n&127)|128);n>>=7
 return bytes(out)+bytes([n])
def si(n):
 b=n&127;n>>=7
 return bytes([b]) if (n==0 and b<64) or (n==-1 and b>=64) else bytes([b|128])+si(n)
def vec(x):return u(len(x))+b''.join(x)
def s(v):return u(len(v))+v
def seg(k,v):return bytes([k])+s(v)
def typ(args,ret):return b'\x60'+s(args)+s(ret)
def i(n):return b'\x41'+si(n)
def module(aliases=False):
 req=json.dumps({'method':'upstream.forward','params':{'use_field_aliases':True} if aliases else {}},separators=(',',':')).encode()
 ok=b'{"ok":true}'
 b=b'\x00asm\x01\x00\x00\x00'
 b+=seg(1,vec([typ(b'\x7f'*4,b'\x7f'),typ(b'\x7f',b'\x7f'),typ(b'\x7f'*2,b'\x7e')]))
 b+=seg(2,vec([s(b'lezi_host_v2')+s(b'call')+b'\x00\x00']))
 b+=seg(3,vec([u(1),u(2)]))
 b+=seg(5,vec([b'\x01\x02\x02']))
 b+=seg(7,vec([s(b'memory')+b'\x02\x00',s(b'alloc')+b'\x00\x01',s(b'invoke')+b'\x00\x02']))
 b+=seg(10,vec([s(b'\x00'+i(2048)+b'\x0b'),s(b'\x00'+i(64)+i(len(req))+i(512)+i(128)+b'\x10\x00\x1a\x42'+si(256<<32|len(ok))+b'\x0b')]))
 b+=seg(11,vec([b'\x00'+i(at)+b'\x0b'+s(text) for at,text in [(64,req),(256,ok)]]))
 return b
b=module()
(root/'forward.wasm').write_bytes(b)
for cap,keys in [('registrar',['state','create','set_ns','release']),('oauth',['authorize','token','userinfo']),('payment',['create','verify']),('mapped',['state','create','set_ns','release'])]:
 spec={'endpoints':{k:'https://api.example.net/v1/'+k for k in keys}}
 if cap=='mapped':spec.update(field_aliases={'domain':'fqdn','owner_ref':'account','nameservers':'delegation','revision':'serial'})
 if cap in ('registrar','mapped'):spec.update(suffixes=['example.net'],order_schema={'type':'object','additionalProperties':False,'properties':{'region':{'type':'string','enum':['ap','eu'],'title':'Region'}},'required':['region']})
 md={'schema_version':2,'id':'demo-'+cap,'name':'Demo '+cap.capitalize(),'description':'Example protocol adapter','version':'1.0.0','runtime':'wasm','entrypoint':'plugin.wasm','host_api':'3.0.0','capabilities':['backend.'+('registrar' if cap=='mapped' else cap)],'backend':spec,'permissions':{},'config':{'admin':'config.schema.json'}}
 with zipfile.ZipFile(root/(cap+'.ldplugin'),'w') as z:
  for k,v in [('manifest.json',json.dumps(md)),('plugin.wasm',module(cap=='mapped')),('config.schema.json','{"type":"object","additionalProperties":false,"properties":{}}')]:
   info=zipfile.ZipInfo(k,(2020,1,1,0,0,0));info.external_attr=0o100644<<16;z.writestr(info,v)

# Versioned, reviewable FreeDNS profile. Only the server-supplied action selector
# and checked account/domain fields go to the pinned HTTPS endpoint.
fd={'schema_version':2,'id':'freedns-registry','name':'FreeDNS','version':'1.0.0','description':'FreeDNS registrar; your confirmed root records are retained on the delegated zone.','icon':'globe','runtime':'wasm','entrypoint':'plugin.wasm','host_api':'3.0.0','capabilities':['backend.registrar'],'permissions':{},'config':{'admin':'config.schema.json'},'backend':{'protocol':'freedns-v1','endpoints':{'api':'https://dash.freedns.my/api.php'},'suffixes':['us.ci','kz.ci','xyz.ci'],'order_schema':{'type':'object','additionalProperties':False,'properties':{'apex_ipv4':{'type':'string','title':'根记录 IPv4 (A)','description':'至少填写一项 IPv4 或 IPv6。'},'apex_ipv6':{'type':'string','title':'根记录 IPv6 (AAAA)'},'apex_txt':{'type':'string','title':'根记录 TXT（可选）','maxLength':255}}}}}
with zipfile.ZipFile(root/'freedns.ldplugin','w') as z:
 for k,v in [('manifest.json',json.dumps(fd,ensure_ascii=False)),('plugin.wasm',module()),('config.schema.json','{"type":"object","additionalProperties":false,"properties":{}}')]:
  info=zipfile.ZipInfo(k,(2020,1,1,0,0,0));info.external_attr=0o100644<<16;z.writestr(info,v)
