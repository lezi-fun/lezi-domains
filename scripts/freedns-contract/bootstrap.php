<?php
// Disposable fixture: upstream controller, API functions, validators and owner checks
// remain unmodified. SQLite and these adapter functions replace external publication
// and deployment services. Two synthetic tokens exercise tenant isolation.
require __DIR__.'/pure.php';
require __DIR__.'/api.php';
$GLOBALS['FD_API_TABLE']=true;
function db(){static $p;if(!$p){ $p=new PDO('sqlite:'.__DIR__.'/fixture.sqlite',null,null,[PDO::ATTR_ERRMODE=>PDO::ERRMODE_EXCEPTION]); $p->sqliteCreateFunction('NOW',fn()=>'2026-02-03 04:05:06',0); }return $p;}
function db_query($sql,$args=[]){$q=db()->prepare($sql);$q->execute($args);return $q;}
function db_one($sql,$args=[]){return db_query($sql,$args)->fetch(PDO::FETCH_ASSOC)?:null;}
function db_value($sql,$args=[],$default=null){$v=db_query($sql,$args)->fetchColumn();return $v===false?$default:$v;}
function db_all($sql,$args=[]){return db_query($sql,$args)->fetchAll(PDO::FETCH_ASSOC);}
function client_ip(){return '127.0.0.1';}
function users_table_ready(){return true;}
function setting_bool($k,$d){return $d;}
function setting($k,$d=null){return $d;}
function config($k,$d=null){return $d;}
function quota_columns_ready(){return true;}
function publish_zone_ready($zone){return $zone==='kz.ci';}
function ns_columns_ready(){return true;}
function ns_zone_allows($zone){return $zone==='kz.ci';}
function zone_dns_frozen($zone){return false;}
function ns_domain_delegated($id){return !!db_value('SELECT delegated FROM domains WHERE id=?',[$id]);}
function t($key,...$args){return $key;}
function whois_own_zone($name){return str_ends_with($name,'.kz.ci')?'kz.ci':'';}
function log_action(...$a){}
function instant_zones(){return ['kz.ci'=>['name'=>'kz.ci']];}
function instant_enabled(){return true;}
function forbidden_prefixes(){return [];}
function reserved_labels(){return [];}
function reserved_table_ready(){return false;}
function instant_limit_errors(...$args){return [];}
function user_email_verified($u){return $u['status']==='active';}
function domain_records($id){return db_all('SELECT sub,type,value,ttl FROM records WHERE domain_id=? ORDER BY id',[$id]);}
function instant_reserve($user,$plan){db_query("INSERT INTO domains(name,label,zone,status,registrant_email,request_code,created_at) VALUES(?,?,?,'pending',?,'only-this-reservation','2026-02-03 04:05:06')",[$plan['name'],$plan['label'],$plan['zone'],$user['email']]);$id=db()->lastInsertId();foreach($plan['records'] as $r){db_query('INSERT INTO records(domain_id,sub,type,value,ttl) VALUES(?,?,?,?,?)',[$id,$r['sub'],$r['type'],$r['value'],$r['ttl']]);}return ['ok'=>true,'domain_id'=>$id,'request_code'=>'only-this-reservation'];}
function instant_publish($id,$code){db_query("UPDATE domains SET status='active' WHERE id=? AND request_code=?",[$id,$code]);return ['ok'=>true];}
function ns_apply($d,$ns){db_query('UPDATE domains SET delegated=1,nameservers=? WHERE id=?',[$ns,$d['id']]);return ['ok'=>true];}
function ns_clear($d){throw new LogicException('clear is not deletion');}
