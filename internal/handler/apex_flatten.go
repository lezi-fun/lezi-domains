package handler

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"opendomain/internal/models"
	"opendomain/pkg/powerdns"
	"opendomain/pkg/timeutil"
	"opendomain/plugins"
)

// 根域 CNAME 拉平：后端定时解析目标，把 A/AAAA 写进用户 zone（TTL 300）。
// 普通 A/AAAA 任何解析器都认，不需要 DNSSEC；代价是目标 IP 变化有刷新延迟。
// 与 LUA 动态合成（需 DNSSEC）并存，用户在面板二选一，默认推荐拉平。
const apexFlattenTTL = 300
const apexFlattenMarkerPrefix = "feok-apex-flatten:record-"

func apexFlattenMarker(recordID uint) string {
	return fmt.Sprintf("%s%d", apexFlattenMarkerPrefix, recordID)
}

func isApexFlatten(record *models.DNSRecord) bool {
	return record.Type == "CNAME" && isApexRecord(record.Name) && record.ApexMode == "flatten"
}

// normalizeApexMode 只对根域 CNAME 保留模式；新建根域 CNAME 未指定时默认拉平（推荐）。
func normalizeApexMode(recordType, name, mode string, isNew bool) string {
	if recordType != "CNAME" || !isApexRecord(name) {
		return ""
	}
	if mode == "flatten" || mode == "lua" {
		return mode
	}
	if isNew {
		return "flatten"
	}
	return ""
}

// apexFlattenResolve 可替换以便测试；生产走与外部域名拉平相同的校验解析器
//（DoT 1.1.1.1、只收公网地址、拒绝循环与私有地址）。
var apexFlattenResolve = func(ctx context.Context, zone, target string) ([]ExternalRRset, error) {
	sets, _, _, err := resolveFlat(ctx, nil, zone, ExternalRRset{
		Name: "@", Type: "ALIAS", TTL: apexFlattenTTL, Values: []string{target},
	})
	return sets, err
}

// buildApexFlattenPatch 根据解析结果与 zone 现状生成写入计划。
// 现有根域 A/AAAA 若不是本记录拉平写入的（无标记或标记属于其他记录），
// 视为用户手写记录冲突，拒绝覆盖。
func buildApexFlattenPatch(zone *powerdns.Zone, fqdn string, recordID uint, sets []ExternalRRset) ([]powerdns.RRset, error) {
	marker := apexFlattenMarker(recordID)
	want := map[string][]string{}
	for _, s := range sets {
		want[s.Type] = s.Values
	}
	existing := map[string]*powerdns.RRset{}
	for i := range zone.RRsets {
		r := &zone.RRsets[i]
		if !strings.EqualFold(r.Name, fqdn+".") {
			continue
		}
		if r.Type == "A" || r.Type == "AAAA" {
			existing[r.Type] = r
		}
	}
	patch := []powerdns.RRset{}
	for _, typ := range []string{"A", "AAAA"} {
		if old, ok := existing[typ]; ok {
			owned := false
			for _, c := range old.Comments {
				if c.Content == marker {
					owned = true
				}
			}
			if !owned {
				return nil, fmt.Errorf("根域已有手写的 %s 记录，与 CNAME 拉平冲突，未覆盖", typ)
			}
		}
		if values, ok := want[typ]; ok {
			records := make([]powerdns.Record, 0, len(values))
			for _, v := range values {
				records = append(records, powerdns.Record{Content: v})
			}
			patch = append(patch, powerdns.RRset{
				Name: fqdn + ".", Type: typ, TTL: apexFlattenTTL, ChangeType: "REPLACE",
				Records:  records,
				Comments: []powerdns.Comment{{Content: marker, Account: "feok"}},
			})
		} else if _, ok := existing[typ]; ok {
			// 目标该地址族已消失：删掉自己上次写的，避免留过期地址。
			patch = append(patch, powerdns.RRset{Name: fqdn + ".", Type: typ, ChangeType: "DELETE"})
		}
	}
	// 从 LUA 模式切换过来时清掉动态合成记录，避免与拉平 A/AAAA 并存。
	for i := range zone.RRsets {
		r := &zone.RRsets[i]
		if strings.EqualFold(r.Name, fqdn+".") && r.Type == "LUA" {
			patch = append(patch, powerdns.RRset{Name: fqdn + ".", Type: "LUA", ChangeType: "DELETE"})
		}
	}
	return patch, nil
}

// syncApexFlatten 解析目标并写入拉平 A/AAAA。解析失败时不写任何记录，
// 保留上次地址，只把错误记到记录上。
func (h *DNSHandler) syncApexFlatten(record *models.DNSRecord, domain *models.Domain, pdns *powerdns.Client) error {
	target := strings.TrimSuffix(strings.Trim(record.Content, "'\"` "), ".") + "."
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sets, err := apexFlattenResolve(ctx, domain.FullDomain, target)
	if err != nil {
		return fmt.Errorf("CNAME 拉平解析目标失败，保留上次地址：%w", err)
	}
	zone, err := pdns.GetZone(domain.FullDomain)
	if err != nil {
		return err
	}
	patch, err := buildApexFlattenPatch(zone, domain.FullDomain, record.ID, sets)
	if err != nil {
		return err
	}
	if len(patch) == 0 {
		return nil
	}
	return pdns.ReplaceExternalSets(domain.FullDomain, patch)
}

// deleteApexFlattenSets 只删本记录拉平写入的 A/AAAA（带标记），不动手写记录。
func (h *DNSHandler) deleteApexFlattenSets(record *models.DNSRecord, domain *models.Domain, pdns *powerdns.Client) {
	zone, err := pdns.GetZone(domain.FullDomain)
	if err != nil {
		return
	}
	marker := apexFlattenMarker(record.ID)
	patch := []powerdns.RRset{}
	for _, r := range zone.RRsets {
		if !strings.EqualFold(r.Name, domain.FullDomain+".") || (r.Type != "A" && r.Type != "AAAA") {
			continue
		}
		for _, c := range r.Comments {
			if c.Content == marker {
				patch = append(patch, powerdns.RRset{Name: r.Name, Type: r.Type, ChangeType: "DELETE"})
			}
		}
	}
	if len(patch) > 0 {
		_ = pdns.ReplaceExternalSets(domain.FullDomain, patch)
	}
}

// StartApexFlattenRefresh 定时刷新全部拉平记录，目标 IP 变化自动跟随。
func (h *DNSHandler) StartApexFlattenRefresh(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			h.refreshApexFlattenOnce(ctx)
		}
	}
}

func (h *DNSHandler) refreshApexFlattenOnce(ctx context.Context) {
	var records []models.DNSRecord
	if err := h.db.WithContext(ctx).
		Where("type = ? AND apex_mode = ? AND is_active = ? AND name IN ?", "CNAME", "flatten", true, []string{"@", ""}).
		Find(&records).Error; err != nil {
		log.Printf("apex flatten refresh query failed: %v", err)
		return
	}
	for i := range records {
		record := &records[i]
		var domain models.Domain
		if err := h.db.Preload("RootDomain").First(&domain, record.DomainID).Error; err != nil {
			continue
		}
		if domain.RootDomain == nil || domain.Status != "active" || !domain.UseDefaultNameservers {
			continue
		}
		pdns, err := plugins.DNSForDomain(h.db, h.cfg, &domain, h.pdns)
		if err != nil {
			continue
		}
		if err := h.syncApexFlatten(record, &domain, pdns); err != nil {
			msg := err.Error()
			h.db.Model(&models.DNSRecord{}).Where("id = ?", record.ID).
				Updates(map[string]interface{}{"sync_error": &msg, "synced_to_powerdns": false})
			continue
		}
		now := timeutil.Now()
		h.db.Model(&models.DNSRecord{}).Where("id = ?", record.ID).
			Updates(map[string]interface{}{"sync_error": nil, "synced_to_powerdns": true, "last_synced_at": &now})
	}
}
