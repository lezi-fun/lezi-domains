import assert from 'node:assert/strict'
import {parseIPv4,parseIPv6,isPublicAddress,validSchemaFormat,recordProblems} from '../features/views/provider-checkout-validation.js'
for(const a of ['1.1.1.1','8.8.8.8','192.0.3.1'])assert(isPublicAddress(a,4),a)
for(const a of ['10.0.0.1','127.0.0.1','0.0.0.2','100.64.0.1','169.254.1.2','172.16.1.2','192.168.1.1','192.0.2.1','198.18.0.1','198.51.100.1','203.0.113.1','224.0.0.1','250.0.0.1','01.1.1.1','1.1.1.256',' 1.1.1.1'])assert(!isPublicAddress(a,4),a)
for(const a of ['2606:4700:4700::1111','2001:4860::8888','64:ff9b::1.1.1.1','2a00:1450:4009:81d::200e'])assert(isPublicAddress(a,6),a)
for(const a of ['::','::1','::192.0.2.1','::ffff:1.1.1.1','fd00::1','fc00::1','fe80::1','fec0::1','ff00::1','2001:db8::1','fe80::1%eth0','2606:::a','2606::1::2','2606:1:2:3:4:5:6','2606:1:2:3:4:5:6:7:8'])assert(!isPublicAddress(a,6),a)
assert(validSchemaFormat('192.168.1.1','ipv4'));assert(validSchemaFormat('fd00::1','ipv6'))
assert(validSchemaFormat('WWW.Example.net.','hostname'));assert(!validSchemaFormat('1.1.1.1','hostname'));assert(!validSchemaFormat('bad.localhost','hostname'))
assert.equal(recordProblems({apex_txt:'alone'},['apex_ipv4','apex_txt']).validAddress,false)
assert.equal(recordProblems({apex_ipv4:'1.1.1.1',apex_txt:'🌏'.repeat(64)},['apex_ipv4','apex_txt']).errors.apex_txt,'txt_invalid')
assert.equal(recordProblems({apex_ipv4:'192.0.2.1'},['apex_ipv4']).errors.apex_ipv4,'ipv4_public')
console.log('PASS checkout input validator: address syntax, public ranges, private generic formats, TXT bytes')
