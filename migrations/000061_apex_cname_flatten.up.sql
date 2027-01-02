-- 根域 CNAME 模式：flatten=后端定时解析写 A/AAAA（免 DNSSEC，推荐）；
-- lua=PowerDNS LUA 动态合成（需 DNSSEC）；空=历史记录，按 lua 处理，不改变现有用户。
ALTER TABLE dns_records ADD COLUMN apex_mode VARCHAR(20) NOT NULL DEFAULT '';
