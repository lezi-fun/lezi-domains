"""Build a TEST-ONLY guest. Dispatch standard create/query to the host. For a
callback demand host HMAC of the exact raw body and return a fixed fixture
transaction. Not a real payment adapter; no code or keys for actual gateways."""
from pathlib import Path
import json, zipfile
def u(n):
 out=bytearray()
 while n>127:out.append((n&127)|128);n>>=7
 return bytes(out)+bytes([n])
def si(n):
 a=n&127;n>>=7
 return bytes([a]) if (n==0 and a<64) or (n==-1 and a>=64) else bytes([a|128])+si(n)
def s(b):return u(len(b))+b
def v(xs):return u(len(xs))+b''.join(xs)
def sec(i,b):return bytes([i])+s(b)
def i(n):return b'\x41'+si(n)
def j(n):return b'\x42'+si(n)
def typ(a,b):return b'\x60'+s(a)+s(b)
forward=b'{"method":"upstream.forward","params":{}}'
verify=b'{"method":"payment.verify_hmac","params":{}}'
ack=b'{"ok":true}'
ok=b'{"verified":true,"transaction_id":"fixture-guest-tx"}'
def invoke(start,req,rsp,res):
 return i(start)+i(len(req))+i(700)+i(256)+b'\x10\x00\x1a'+j(rsp<<32|len(res))
# Load the first differing byte of checkout create vs callback: "payment.ca"
# vs "payment.cr" vs "payment.ve".
off=len(b'{"action":"payment.c')
select=b'\x20\x00'+i(off)+b'\x6a\x2d\x00\x00'+i(97)+b'\x46\x04\x7e'
entry=select+invoke(160,verify,420,ok)+b'\x05'+invoke(64,forward,300,ack)+b'\x0b'
mod=b'\x00asm\x01\x00\x00\x00'+sec(1,v([typ(b'\x7f'*4,b'\x7f'),typ(b'\x7f',b'\x7f'),typ(b'\x7f'*2,b'\x7e')]))
mod+=sec(2,v([s(b'lezi_host_v2')+s(b'call')+b'\x00\x00']))+sec(3,v([u(1),u(2)]))+sec(5,v([b'\x01\x02\x02']))
mod+=sec(7,v([s(b'memory')+b'\x02\x00',s(b'alloc')+b'\x00\x01',s(b'invoke')+b'\x00\x02']))
mod+=sec(10,v([s(b'\x00'+i(2048)+b'\x0b'),s(b'\x00'+entry+b'\x0b')]))
mod+=sec(11,v([b'\x00'+i(offset)+b'\x0b'+s(val) for offset,val in [(64,forward),(160,verify),(300,ack),(420,ok)]]))
md={'schema_version':2,'id':'demo-guestpay','name':'Callback test fixture','version':'1.0.0','runtime':'wasm','entrypoint':'plugin.wasm','host_api':'3.0.0','capabilities':['backend.payment'],'backend':{'callback_verification':'guest','endpoints':{'create':'https://api.example.net/v1/create','verify':'https://api.example.net/v1/verify'}},'permissions':{},'config':{'admin':'config.schema.json'}}
with zipfile.ZipFile(Path(__file__).with_name("adapter.testfixture"),"w") as z:
 for k,val in [('manifest.json',json.dumps(md)),('plugin.wasm',mod),('config.schema.json','{"type":"object","additionalProperties":false,"properties":{}}')]:
  info=zipfile.ZipInfo(k,(2020,1,1,0,0,0));info.external_attr=0o100644<<16;z.writestr(info,val)
