#!/usr/bin/env python3
"""Run the pinned upstream PHP API and validators with synthetic SQLite + publication.
Usage: python3 scripts/freedns-contract/check.py /path/to/freedns-my/freedns
Requires PHP 8 and pdo_sqlite, ctype. No network beyond a temporary loopback port.
The real controller, API functions, token checks, NS and DNS validators are unmodified.
"""
import pathlib, os, sqlite3, tempfile, subprocess, hashlib, urllib.request, urllib.error, json, socket, time, sys, re, shutil, shlex
if len(sys.argv)!=2:raise SystemExit(__doc__)
source=pathlib.Path(sys.argv[1]).resolve()
pin='1d5e8ea5cef45f1269dc7eca7b60739f9c5316b1'
def source_text(path):
    # Read committed blobs, not a possibly modified working checkout.
    return subprocess.run(['git','-C',str(source),'show',pin+':'+path],check=True,stdout=subprocess.PIPE).stdout.decode()
temp=tempfile.TemporaryDirectory(prefix='lezi-freedns-contract-')
root=pathlib.Path(temp.name)
inc=root/'inc';inc.mkdir()
(root/'api.php').write_text(source_text('api.php'))
(inc/'api.php').write_text(source_text('inc/api.php'))
shutil.copyfile(pathlib.Path(__file__).with_name('bootstrap.php'),inc/'bootstrap.php')
# The original application’s bootstrap wires real database, registrar and DNS
# side effects. Instead load only the official pure validation/owner routines those
# routes actually invoke, leaving publication and storage synthetic.
sources={}
for file in ['functions','instant','ns','whois','users']:
    for m in re.finditer(r'^function (\w+)\(.*?^\}',source_text('inc/'+file+'.php'),re.M|re.S):sources[m[1]]=m[0]
roots=['instant_validate_new','validate_record_set','normalize_record_sub','record_sub_display','user_owns_domain','user_domain','ns_validate','ns_of_domain','whois_valid_domain']
skip=set('config setting settings t forbidden_prefixes reserved_labels instant_limit_errors db_one db_value db_query db_all db user_email_verified ns_zone_allows whois_own_zone users_table_ready user_from_id log_action user_is_merchant user_is_admin setting_bool instant_reserve instant_publish reserved_table_ready reserved_name_is_listed domain_recyclable provider_record_types_for'.split())
used=set()
def walk(n):
    if n not in sources or n in used or n in skip:return
    used.add(n)
    for k in re.findall(r'(?<![\w:>])([a-zA-Z_]\w*)\s*\(',sources[n]):walk(k)
for n in roots:walk(n)
(inc/'pure.php').write_text('<?php\n'+'\n'.join(sources[n] for n in sorted(used)))
data=inc/'fixture.sqlite'
c=sqlite3.connect(data)
c.executescript('''CREATE TABLE users(id INTEGER PRIMARY KEY,username TEXT,email TEXT,status TEXT);CREATE TABLE api_tokens(id INTEGER PRIMARY KEY,token_hash TEXT,user_id INTEGER,revoked_at TEXT,calls INTEGER DEFAULT 0,last_used_at TEXT,last_ip TEXT); CREATE TABLE domains(id INTEGER PRIMARY KEY,name TEXT UNIQUE,label TEXT,zone TEXT,status TEXT,registrant_email TEXT,request_code TEXT,created_at TEXT,proxied INTEGER DEFAULT 0,delegated INTEGER DEFAULT 0,nameservers TEXT DEFAULT ''); CREATE TABLE records(id INTEGER PRIMARY KEY,domain_id INTEGER,sub TEXT,type TEXT,value TEXT,ttl INTEGER);''')
for i in [1,2]:c.execute("INSERT INTO users VALUES(?,?,?,'active')",(i,'merchant'+str(i),'merchant'+str(i)+'@example.net'));c.execute('INSERT INTO api_tokens(id,token_hash,user_id) VALUES(?,?,?)',(i,hashlib.sha256(('synthetic-merchant-'+str(i)).encode()).hexdigest(),i))
c.commit();c.close()
name='sample.kz.ci'; rows=[dict(name='@',type=t,value=v,ttl=3600) for t,v in [('A','1.1.1.1'),('AAAA','2606:4700:4700::1111'),('TXT','key=sample')]]; ns=['ns'+str(n)+'.example.net' for n in range(1,5)]
socketprobe=socket.socket();socketprobe.bind(('127.0.0.1',0));port=socketprobe.getsockname()[1];socketprobe.close()
# PHP_BIN / PHP_ARGS allow a locally extracted runtime, never a shell command.
php=os.getenv('PHP_BIN','php');args=shlex.split(os.getenv('PHP_ARGS',''))
log=open(root/'php.log','wb')
p=subprocess.Popen([php,*args,'-d','display_errors=0','-d','log_errors=1','-S','127.0.0.1:'+str(port),'-t',str(root)],stdout=log,stderr=log)
def req(action,data=None,tenant=1,query=''):
 u='http://127.0.0.1:'+str(port)+'/api.php?action='+action+query
 r=urllib.request.Request(u,data=json.dumps(data).encode() if data is not None else None,headers={'Authorization':'Bearer synthetic-merchant-'+str(tenant),'Content-Type':'application/json'})
 try:resp=urllib.request.urlopen(r,timeout=4)
 except urllib.error.HTTPError as e:resp=e
 body=resp.read()
 if not body:raise AssertionError((resp.status,action,'empty body'))
 return resp.status,json.loads(body)
try:
 for _ in range(40):
  try:
   if req('me')[0]==200:break
  except OSError:time.sleep(.05)
 assert req('me',tenant=9)[0]==401
 assert req('domain.nameservers',query='&domain='+name)[1]['error']=='nohost'
 status,bad=req('domain.create',dict(name=name,records=[dict(name='@',type='A',value='192.0.2.20',ttl=3600)]));assert status==400 and bad['error']=='invalid'
 status,reply=req('domain.create',dict(name=name,records=rows))
 assert status==200 and reply['ok'] and reply['created'] and reply['domain_id']>0 and reply['domain']['name']==name and reply['domain']['status']=='active', (status,reply)
 for q in [reply['records'],req('records',query='&domain='+name)[1]['records']]: assert [{k:r[k] for k in rows[0]} for r in q]==rows,q
 assert req('records',tenant=2,query='&domain='+name)[0]==404
 state=req('domain.nameservers',query='&domain='+name)[1]
 assert not state['state']['delegated'] and state['state']['zone_allows_nameservers']
 assert req('domain.nameservers',dict(domain=name,nameservers=ns),tenant=2)[0]==404
 status,reply=req('domain.nameservers',dict(domain=name,nameservers=ns));assert status==200 and reply['nameservers']==ns,(status,reply)
 state=req('domain.nameservers',query='&domain='+name)[1]
 assert state['state']['delegated'] and state['state']['nameservers']==ns and state['domain_info']['nameservers']==ns
 print('PASS actual upstream PHP controller + API/validators/owner checks; HTTP bearer, domain.create with exact A/AAAA/TXT, foreign-merchant 404, NS update and four-NS readback. SQLite and publish backend are synthetic.')
except BaseException:
 log.flush()
 sys.stderr.write((root/'php.log').read_text()[-2400:])
 raise
finally:
 p.terminate();p.wait();log.close();temp.cleanup()
