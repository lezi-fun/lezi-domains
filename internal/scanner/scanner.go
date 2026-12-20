package scanner

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"opendomain/internal/config"
	"opendomain/internal/models"
	"opendomain/internal/services"
	"opendomain/pkg/noxc"
	"opendomain/pkg/powerdns"
	"opendomain/pkg/timeutil"
	"opendomain/pkg/zerexa"
)

type Scanner struct {
	db   *gorm.DB
	cfg  *config.Config
	pdns *powerdns.Client

	// VirusTotal 速率限制: 4 lookups/min, 500/day
	vtMu             sync.Mutex
	vtLastCall       time.Time
	vtDailyCount     int
	vtDailyResetDate string // 格式: YYYY-MM-DD

	// Google Safe Browsing 速率限制: 1 request/sec, 10000/day
	gsbMu             sync.Mutex
	gsbLastCall       time.Time
	gsbDailyCount     int
	gsbDailyResetDate string // 格式: YYYY-MM-DD
}

func NewScanner(db *gorm.DB, cfg *config.Config) *Scanner {
	s := &Scanner{
		db:   db,
		cfg:  cfg,
		pdns: powerdns.NewClientWithTSIG(cfg.PowerDNS.APIURL, cfg.PowerDNS.APIKey, cfg.PowerDNS.TSIGKeyName),
	}

	// 从数据库加载今天的配额使用情况
	s.loadQuotaFromDB()

	return s
}

// loadQuotaFromDB 从数据库加载今天的配额使用情况
func (s *Scanner) loadQuotaFromDB() {
	today := timeutil.Now().Format("2006-01-02")

	// 加载 Google Safe Browsing 配额
	var gsbQuota models.APIQuota
	if err := s.db.Where("api_name = ?", "google_safe_browsing").First(&gsbQuota).Error; err == nil {
		if gsbQuota.Date == today {
			s.gsbDailyCount = gsbQuota.UsedCount
			s.gsbDailyResetDate = today
			fmt.Printf("[INFO] Loaded Google Safe Browsing quota: %d/10000 for %s\n", s.gsbDailyCount, today)
		}
	} else if err != gorm.ErrRecordNotFound {
		// 如果是表不存在等其他错误，记录警告但不中断启动
		fmt.Printf("[WARNING] Failed to load Google Safe Browsing quota: %v\n", err)
	}

	// 加载 VirusTotal 配额
	var vtQuota models.APIQuota
	if err := s.db.Where("api_name = ?", "virustotal").First(&vtQuota).Error; err == nil {
		if vtQuota.Date == today {
			s.vtDailyCount = vtQuota.UsedCount
			s.vtDailyResetDate = today
			fmt.Printf("[INFO] Loaded VirusTotal quota: %d/500 for %s\n", s.vtDailyCount, today)
		}
	} else if err != gorm.ErrRecordNotFound {
		// 如果是表不存在等其他错误，记录警告但不中断启动
		fmt.Printf("[WARNING] Failed to load VirusTotal quota: %v\n", err)
	}
}

// saveQuotaToDB 保存配额使用情况到数据库
func (s *Scanner) saveQuotaToDB(apiName string, count int, limit int) {
	today := timeutil.Now().Format("2006-01-02")

	quota := models.APIQuota{
		APIName:    apiName,
		Date:       today,
		UsedCount:  count,
		DailyLimit: limit,
	}

	// 使用 upsert 更新或插入
	if err := s.db.Where("api_name = ?", apiName).Assign(quota).FirstOrCreate(&quota).Error; err != nil {
		// 如果表不存在或其他错误，记录警告但不中断运行
		fmt.Printf("[WARNING] Failed to save quota for %s: %v\n", apiName, err)
	}
}

// GetQuotaStatus 获取当前配额使用状态
func (s *Scanner) GetQuotaStatus() map[string]interface{} {
	return map[string]interface{}{
		"google_safe_browsing": map[string]interface{}{
			"used":  s.gsbDailyCount,
			"limit": 10000,
			"date":  s.gsbDailyResetDate,
		},
		"virustotal": map[string]interface{}{
			"used":  s.vtDailyCount,
			"limit": 500,
			"date":  s.vtDailyResetDate,
		},
	}
}

// vtRateLimit 等待至少 15 秒间隔以遵守 VirusTotal 免费 API 速率限制 (4次/分钟)
func (s *Scanner) vtRateLimit() {
	s.vtMu.Lock()
	defer s.vtMu.Unlock()

	if !s.vtLastCall.IsZero() {
		elapsed := time.Since(s.vtLastCall)
		if wait := 15*time.Second - elapsed; wait > 0 {
			time.Sleep(wait)
		}
	}
	s.vtLastCall = timeutil.Now()
}

// vtCheckDailyQuota 检查并更新每日配额
// 返回 true 表示可以继续调用，false 表示已超出配额
func (s *Scanner) vtCheckDailyQuota() bool {
	s.vtMu.Lock()
	defer s.vtMu.Unlock()

	today := timeutil.Now().Format("2006-01-02")

	// 新的一天，重置计数器
	if s.vtDailyResetDate != today {
		s.vtDailyResetDate = today
		s.vtDailyCount = 0
		fmt.Printf("[INFO] VirusTotal daily quota reset for %s\n", today)
	}

	// 检查是否超出每日限制
	if s.vtDailyCount >= 500 {
		return false
	}

	// 增加计数
	s.vtDailyCount++

	// 保存到数据库
	go s.saveQuotaToDB("virustotal", s.vtDailyCount, 500)

	return true
}

// gsbRateLimit 等待至少 1 秒间隔以遵守 Google Safe Browsing API 速率限制 (1次/秒)
func (s *Scanner) gsbRateLimit() {
	s.gsbMu.Lock()
	defer s.gsbMu.Unlock()

	if !s.gsbLastCall.IsZero() {
		elapsed := time.Since(s.gsbLastCall)
		if wait := time.Second - elapsed; wait > 0 {
			time.Sleep(wait)
		}
	}
	s.gsbLastCall = timeutil.Now()
}

// gsbCheckDailyQuota 检查并更新 Google Safe Browsing 每日配额
// 返回 true 表示可以继续调用，false 表示已超出配额
func (s *Scanner) gsbCheckDailyQuota() bool {
	s.gsbMu.Lock()
	defer s.gsbMu.Unlock()

	today := timeutil.Now().Format("2006-01-02")

	// 新的一天，重置计数器
	if s.gsbDailyResetDate != today {
		s.gsbDailyResetDate = today
		s.gsbDailyCount = 0
		fmt.Printf("[INFO] Google Safe Browsing daily quota reset for %s\n", today)
	}

	// 检查是否超出每日限制 (10000/day)
	if s.gsbDailyCount >= 10000 {
		return false
	}

	// 增加计数
	s.gsbDailyCount++

	// 保存到数据库
	go s.saveQuotaToDB("google_safe_browsing", s.gsbDailyCount, 10000)

	return true
}

// strPtr 返回字符串指针
func strPtr(s string) *string {
	return &s
}

// deleteAbuseRecordsForDomain 删除滥用域名的所有 DNS 记录和 NS/Zone 记录
// 同时清理 PowerDNS 中的 zone 或 NS 条目
// final=true 为域名最终删除（调上游 delete 释放名字）；false 为 abuse
// 即时处置（合作域名只停解析，可逆，不释放名字）。
func (s *Scanner) deleteAbuseRecordsForDomain(domain *models.Domain, final bool) error {
	// 确保加载了 RootDomain
	if domain.RootDomain == nil {
		var rd models.RootDomain
		if err := s.db.First(&rd, domain.RootDomainID).Error; err != nil {
			return fmt.Errorf("failed to load root domain: %w", err)
		}
		domain.RootDomain = &rd
	}

	if isPartnerProvider(domain.RootDomain.Provider) && !final {
		if err := s.db.Where("domain_id = ?", domain.ID).Delete(&models.DNSRecord{}).Error; err != nil {
			return fmt.Errorf("failed to delete DNS records from database: %w", err)
		}
		return s.setPartnerResolutionSuspended(domain, true)
	}

	subdomainFQDN := domain.FullDomain
	rootDomain := domain.RootDomain.Domain

	// 删除所有 DNS 记录（从 PowerDNS 和数据库）
	var records []models.DNSRecord
	if err := s.db.Where("domain_id = ?", domain.ID).Find(&records).Error; err != nil {
		return fmt.Errorf("failed to query DNS records: %w", err)
	}

	if len(records) > 0 {
		if err := s.db.Where("domain_id = ?", domain.ID).Delete(&models.DNSRecord{}).Error; err != nil {
			return fmt.Errorf("failed to delete DNS records from database: %w", err)
		}
		fmt.Printf("[INFO] Deleted %d DNS record(s) for abused domain %s\n", len(records), subdomainFQDN)
	}

	// Always remove DS and NS from the signed parent. A child zone is not a
	// replacement for an explicit parent delegation.
	// 合作方后缀：调上游 delete 释放名字（父区不在我们手里）。
	if isPartnerProvider(domain.RootDomain.Provider) {
		if err := s.deletePartnerUpstream(domain); err != nil {
			return err
		}
	} else {
		if err := s.pdns.RemoveDelegation(rootDomain, subdomainFQDN); err != nil {
			return fmt.Errorf("failed to remove delegation for abused domain: %w", err)
		}
	}

	// 清理 PowerDNS 中的 child zone（合作域名 suspend 时可能建过 zone，一并删）
	if domain.UseDefaultNameservers || isPartnerProvider(domain.RootDomain.Provider) {
		if err := s.pdns.DeleteZone(subdomainFQDN); err != nil {
			if !strings.Contains(err.Error(), "not found") && !strings.Contains(err.Error(), "Could not find") {
				fmt.Printf("[WARNING] Failed to delete zone for abused domain %s: %v\n", subdomainFQDN, err)
			}
		} else {
			fmt.Printf("[INFO] Deleted zone for abused domain %s\n", subdomainFQDN)
		}
	}

	return nil
}

// ScanAllDomains 扫描所有活跃域名（分批处理，遵守 API 速率限制）
func (s *Scanner) ScanAllDomains(ctx context.Context) error {
	var domains []models.Domain
	if err := s.db.Where("status IN ?", []string{"active", "suspended"}).Find(&domains).Error; err != nil {
		return fmt.Errorf("failed to fetch domains: %w", err)
	}

	totalDomains := len(domains)
	if totalDomains == 0 {
		fmt.Println("[INFO] No active/suspended domains to scan")
		return nil
	}

	fmt.Printf("[INFO] Starting scan for %d domains\n", totalDomains)
	fmt.Printf("[INFO] Google Safe Browsing quota used: %d/10000\n", s.gsbDailyCount)
	fmt.Printf("[INFO] VirusTotal quota used: %d/500\n", s.vtDailyCount)

	// 分批处理，每批处理完成后等待一段时间
	batchSize := 50 // 每批50个域名
	for i := 0; i < totalDomains; i += batchSize {
		end := i + batchSize
		if end > totalDomains {
			end = totalDomains
		}

		batch := domains[i:end]
		fmt.Printf("[INFO] Processing batch %d-%d of %d domains\n", i+1, end, totalDomains)

		for _, domain := range batch {
			if err := s.ScanDomain(ctx, &domain); err != nil {
				fmt.Printf("[ERROR] Failed to scan domain %s: %v\n", domain.FullDomain, err)
			}
		}

		// 批次之间等待，避免过快
		if end < totalDomains {
			fmt.Printf("[INFO] Batch complete. Waiting 5 seconds before next batch...\n")
			time.Sleep(5 * time.Second)
		}
	}

	fmt.Printf("[INFO] Scan complete. GSB used: %d/10000, VT used: %d/500\n",
		s.gsbDailyCount, s.vtDailyCount)
	return nil
}

// ScanAllPendingDomains 扫描所有待激活域名（分批处理，遵守 API 速率限制）
func (s *Scanner) ScanAllPendingDomains(ctx context.Context) error {
	var pendingDomains []models.PendingDomain
	if err := s.db.Where("deleted_at IS NULL").Find(&pendingDomains).Error; err != nil {
		return fmt.Errorf("failed to fetch pending domains: %w", err)
	}

	totalDomains := len(pendingDomains)
	if totalDomains == 0 {
		fmt.Println("[INFO] No pending domains to scan")
		return nil
	}

	fmt.Printf("[INFO] Starting scan for %d pending domains\n", totalDomains)

	// 分批处理
	batchSize := 50
	for i := 0; i < totalDomains; i += batchSize {
		end := i + batchSize
		if end > totalDomains {
			end = totalDomains
		}

		batch := pendingDomains[i:end]
		fmt.Printf("[INFO] Processing batch %d-%d of %d pending domains\n", i+1, end, totalDomains)

		for _, pending := range batch {
			if err := s.ScanPendingDomain(ctx, &pending); err != nil {
				fmt.Printf("[ERROR] Failed to scan pending domain %s: %v\n", pending.FullDomain, err)
			}
		}

		// 批次之间等待
		if end < totalDomains {
			fmt.Printf("[INFO] Batch complete. Waiting 5 seconds before next batch...\n")
			time.Sleep(5 * time.Second)
		}
	}

	fmt.Printf("[INFO] Pending domains scan complete\n")
	return nil
}

// ScanPendingDomain 扫描单个待激活域名
func (s *Scanner) ScanPendingDomain(ctx context.Context, pending *models.PendingDomain) error {
	// DNS 检查
	dnsStatus := s.checkDNS(pending.FullDomain)

	// HTTP 检查
	httpScan := s.checkHTTP(pending.FullDomain)
	httpStatus := httpScan.Status

	// 判断域名是否不可访问
	isDown := (dnsStatus == "failed" || httpStatus == "offline")

	now := timeutil.Now()
	telegram := services.NewTelegramService(s.cfg)

	if isDown {
		if pending.FirstFailedAt == nil {
			// 记录首次失败时间
			pending.FirstFailedAt = &now
			pending.Status = "unhealthy"
			s.db.Save(pending)

			// 发送通知
			telegram.SendHealthAlert(pending.FullDomain,
				[]string{fmt.Sprintf("DNS: %s", dnsStatus), fmt.Sprintf("HTTP: %s", httpStatus)},
				"Pending domain unhealthy - will be removed in 30 days if not resolved")
			fmt.Printf("[INFO] Pending domain %s marked as unhealthy\n", pending.FullDomain)
		} else {
			daysSinceFailure := int(now.Sub(*pending.FirstFailedAt).Hours() / 24)

			if daysSinceFailure >= 30 {
				// 删除待激活域名
				s.db.Delete(pending)
				telegram.SendHealthAlert(pending.FullDomain,
					[]string{"Pending domain down for 30+ days"},
					"Pending domain REMOVED - now available for registration")
				fmt.Printf("[INFO] Pending domain %s removed after 30 days of failure\n", pending.FullDomain)
			} else if daysSinceFailure >= 7 {
				// 7天后发送警告
				pending.Status = "unhealthy"
				s.db.Save(pending)
				telegram.SendDeletionWarning(pending.FullDomain, 30-daysSinceFailure)
				fmt.Printf("[WARNING] Pending domain %s unhealthy for %d days, will be removed in %d days\n",
					pending.FullDomain, daysSinceFailure, 30-daysSinceFailure)
			}
		}
	} else {
		// 域名恢复健康
		if pending.FirstFailedAt != nil {
			pending.FirstFailedAt = nil
			pending.Status = "pending"
			s.db.Save(pending)
			fmt.Printf("[INFO] Pending domain %s recovered\n", pending.FullDomain)
		}
	}

	return nil
}

// recordProfile 概括域名在数据库中的记录用途，用于判断健康检查该查什么。
// 健康原则：必须有能连上一个真实服务器的有效记录。
// 网站记录查 HTTP，邮件查 MX 目标连通，SRV 查目标端口；
// 纯 TXT/CAA 等验证类记录不算在用，按空置计时。
type srvTarget struct {
	host string
	port int
}

type recordProfile struct {
	hasAny      bool // 有任意启用中的记录
	hasSynced   bool // 有已同步到 PowerDNS 的记录
	hasWebApex  bool // @ 有 A/AAAA/CNAME/ALIAS
	hasWebWWW   bool // www 有 A/AAAA/CNAME/ALIAS
	subWebHosts []string
	mxTargets   []string
	srvTargets  []srvTarget
}

// parseMXTarget 从 MX 记录内容提取目标主机名（内容可能是纯主机名或 "10 host"）。
// Null MX（"."）表示拒收邮件，不算有效邮件服务器。
func parseMXTarget(content string) string {
	fields := strings.Fields(strings.TrimSpace(content))
	if len(fields) == 0 {
		return ""
	}
	host := strings.TrimSuffix(fields[len(fields)-1], ".")
	if host == "" || host == "." {
		return ""
	}
	return host
}

// parseSRVTarget 解析 SRV 内容，兼容 "priority weight port target" 与 "weight port target"。
func parseSRVTarget(content string) (srvTarget, bool) {
	fields := strings.Fields(strings.TrimSpace(content))
	var portStr, host string
	switch {
	case len(fields) >= 4:
		portStr, host = fields[2], fields[3]
	case len(fields) == 3:
		portStr, host = fields[1], fields[2]
	default:
		return srvTarget{}, false
	}
	var port int
	if _, err := fmt.Sscanf(portStr, "%d", &port); err != nil || port <= 0 || port > 65535 {
		return srvTarget{}, false
	}
	host = strings.TrimSuffix(host, ".")
	if host == "" || host == "." {
		return srvTarget{}, false
	}
	return srvTarget{host: host, port: port}, true
}

func classifyRecords(records []models.DNSRecord) recordProfile {
	var p recordProfile
	for _, r := range records {
		if !r.IsActive {
			continue
		}
		p.hasAny = true
		if r.SyncedToPowerDNS {
			p.hasSynced = true
		}
		name := strings.ToLower(strings.TrimSpace(r.Name))
		switch strings.ToUpper(r.Type) {
		case "A", "AAAA", "CNAME", "ALIAS":
			switch name {
			case "@", "":
				p.hasWebApex = true
			case "www":
				p.hasWebWWW = true
			default:
				// _domainkey 等下划线验证记录不算网站；普通子域 A/CNAME 算指向服务器
				if !strings.Contains(name, "._") && !strings.HasPrefix(name, "_") && r.SyncedToPowerDNS {
					p.subWebHosts = append(p.subWebHosts, name)
				}
			}
		case "MX":
			if r.SyncedToPowerDNS {
				if host := parseMXTarget(r.Content); host != "" {
					p.mxTargets = append(p.mxTargets, host)
				}
			}
		case "SRV":
			if r.SyncedToPowerDNS {
				if t, ok := parseSRVTarget(r.Content); ok {
					p.srvTargets = append(p.srvTargets, t)
				}
			}
		}
	}
	return p
}

func (s *Scanner) domainRecordProfile(domainID uint) recordProfile {
	var records []models.DNSRecord
	s.db.Where("domain_id = ? AND is_active = ?", domainID, true).Find(&records)
	return classifyRecords(records)
}

// publicMXTargets 公网查询 MX 目标（自定义 NS 域名数据库里没有记录时用）。
// 只认 MX——纯 TXT 不算在用。
func publicMXTargets(domain string) []string {
	mxs, err := net.LookupMX(domain)
	if err != nil {
		return nil
	}
	var targets []string
	for _, mx := range mxs {
		if host := parseMXTarget(mx.Host); host != "" {
			targets = append(targets, host)
		}
	}
	return targets
}

type dialTarget struct {
	host  string
	ports []int
}

// dialAnyGuarded 并行尝试连接任一目标的任一端口，连上一个即成功。
// 目标经 SSRF 过滤（不连内网/回环），单次超时 5 秒。
func dialAnyGuarded(targets []dialTarget) bool {
	type endpoint struct {
		ip   net.IP
		port int
	}
	var endpoints []endpoint
	for _, t := range targets {
		var ips []net.IP
		if ip := net.ParseIP(t.host); ip != nil {
			ips = []net.IP{ip}
		} else {
			resolved, err := net.LookupIP(t.host)
			if err != nil {
				continue
			}
			ips = resolved
		}
		for _, ip := range ips {
			if blockedIP(ip) {
				continue
			}
			for _, port := range t.ports {
				endpoints = append(endpoints, endpoint{ip, port})
			}
		}
	}
	if len(endpoints) == 0 {
		return false
	}
	if len(endpoints) > 24 {
		endpoints = endpoints[:24]
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	results := make(chan bool, len(endpoints))
	for _, ep := range endpoints {
		go func(ep endpoint) {
			d := net.Dialer{Timeout: 5 * time.Second}
			conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(ep.ip.String(), fmt.Sprint(ep.port)))
			if err == nil {
				conn.Close()
				results <- true
				return
			}
			results <- false
		}(ep)
	}
	for range endpoints {
		if <-results {
			return true
		}
	}
	return false
}

// checkMailConnectivity 邮件服务器连通性：MX 目标任一邮件端口连通即健康。
// ser916 出站 25 端口被云厂商封（实测），587 可通，故三端口任一即可。
func checkMailConnectivity(mxTargets []string) bool {
	var targets []dialTarget
	for _, host := range mxTargets {
		targets = append(targets, dialTarget{host: host, ports: []int{25, 587, 465}})
	}
	return dialAnyGuarded(targets)
}

func checkSRVConnectivity(srvTargets []srvTarget) bool {
	var targets []dialTarget
	for _, t := range srvTargets {
		targets = append(targets, dialTarget{host: t.host, ports: []int{t.port}})
	}
	return dialAnyGuarded(targets)
}

// ScanDomain 扫描单个域名
func (s *Scanner) ScanDomain(ctx context.Context, domain *models.Domain) error {
	profile := s.domainRecordProfile(domain.ID)

	// DNS 检查。挂起中的域名公网不可解析，改为根据数据库记录 / 用户自定义 NS
	// 找到目标 IP，后续 HTTP/SSL 检查直接连该 IP，这样用户修好后仍能自动恢复。
	dialIP := ""
	webHost := domain.FullDomain
	var dnsStatus string
	apexResolves := false
	mxTargets := profile.mxTargets
	if domain.Status == "suspended" {
		ips, err := s.resolveSuspended(domain)
		if err == nil && len(ips) > 0 {
			dnsStatus = "success"
			dialIP = ips[0]
			apexResolves = true
		} else if checkMailConnectivity(mxTargets) || checkSRVConnectivity(profile.srvTargets) {
			// 纯邮件/SRV 域名挂起期间解析被停，但目标服务器是外部的，
			// 连通即视为已修复，恢复后下一轮公网检查再确认。
			dnsStatus = "success"
		} else {
			dnsStatus = "failed"
		}
	} else {
		if _, err := net.LookupHost(domain.FullDomain); err == nil {
			apexResolves = true
		}
		// 自定义 NS 域名数据库里没有记录，靠公网 MX 判断邮件用途
		if len(mxTargets) == 0 {
			mxTargets = publicMXTargets(domain.FullDomain)
		}
	}

	// 健康原则：必须连上一个真实服务器。
	// 有网站记录（根域/www/子域）查 HTTP；否则查邮件/SRV 目标连通；
	// 只有 TXT/CAA 等验证记录或无记录，按空置判失败计时。
	needsWebCheck := profile.hasWebApex || profile.hasWebWWW || len(profile.subWebHosts) > 0 || apexResolves
	skipWebCheck := false
	if needsWebCheck {
		switch {
		case profile.hasWebApex || apexResolves:
			webHost = domain.FullDomain
		case profile.hasWebWWW:
			webHost = "www." + domain.FullDomain
		default:
			webHost = profile.subWebHosts[0] + "." + domain.FullDomain
		}
		if domain.Status != "suspended" {
			if _, err := net.LookupHost(webHost); err == nil {
				dnsStatus = "success"
			} else {
				dnsStatus = "failed"
			}
		}
	} else {
		skipWebCheck = true
		if domain.Status != "suspended" {
			if checkMailConnectivity(mxTargets) || checkSRVConnectivity(profile.srvTargets) {
				dnsStatus = "success"
			} else {
				dnsStatus = "failed"
			}
		}
	}

	dnsScan := &models.DomainScan{
		DomainID:  domain.ID,
		ScanType:  "dns",
		Status:    dnsStatus,
		ScannedAt: timeutil.Now(),
	}
	s.db.Create(dnsScan)

	// HTTP 检查
	var httpScan *models.DomainScan
	if skipWebCheck {
		httpScan = &models.DomainScan{ScanType: "http", Status: "skipped"}
	} else {
		httpScan = s.checkHTTPAt(webHost, dialIP)
	}
	httpScan.DomainID = domain.ID
	httpScan.ScannedAt = timeutil.Now()
	s.db.Create(httpScan)

	// SSL 检查
	var sslScan *models.DomainScan
	if skipWebCheck {
		sslScan = &models.DomainScan{ScanType: "ssl", Status: "skipped"}
	} else {
		sslScan = s.checkSSLAt(webHost, dialIP)
	}
	sslScan.DomainID = domain.ID
	sslScan.ScannedAt = timeutil.Now()
	s.db.Create(sslScan)

	// Google Safe Browsing 检查
	var safeBrowsingStatus string
	if sbScan := s.checkGoogleSafeBrowsing(domain.FullDomain); sbScan != nil {
		sbScan.DomainID = domain.ID
		sbScan.ScannedAt = timeutil.Now()
		s.db.Create(sbScan)
		if sbScan.Status == "success" {
			safeBrowsingStatus = "safe"
		} else if sbScan.Status == "threat_detected" {
			safeBrowsingStatus = "unsafe"
		} else {
			// API 调用失败（如超出额度或每日配额），保持原有状态不变
			// 使用特殊标记 "keep" 表示保持现状，不更新 summary 中的 SafeBrowsingStatus
			safeBrowsingStatus = "keep"
		}
	}

	// VirusTotal 检查：免费配额 500/天且限速 4 次/分钟，每域名每天最多查一次，
	// 其余健康检查保持每小时。未到期的域名保留上次 VT 状态。
	var virusTotalStatus string
	if !s.vtDue(domain.ID) {
		virusTotalStatus = "keep"
	} else if vtScan := s.checkVirusTotal(domain.FullDomain); vtScan != nil {
		vtScan.DomainID = domain.ID
		vtScan.ScannedAt = timeutil.Now()
		s.db.Create(vtScan)
		if vtScan.Status == "success" {
			virusTotalStatus = "clean"
		} else if vtScan.Status == "not_found" {
			virusTotalStatus = "clean"
		} else if vtScan.Status == "failed" || vtScan.Status == "quota_exceeded" {
			// API 调用失败（如超出额度或每日配额），保持原有状态不变
			// 使用特殊标记 "keep" 表示保持现状
			virusTotalStatus = "keep"
		} else {
			// 其他状态，检查扫描详情以区分恶意和可疑
			virusTotalStatus = "malicious"
			if vtScan.ScanDetails != nil {
				var details map[string]interface{}
				if json.Unmarshal([]byte(*vtScan.ScanDetails), &details) == nil {
					if mal, ok := details["malicious"].(float64); ok && mal == 0 {
						virusTotalStatus = "suspicious"
					}
				}
			}
		}
	}

	// 更新摘要
	s.updateSummary(domain.ID, dnsStatus, httpScan.Status, sslScan.Status, safeBrowsingStatus, virusTotalStatus)

	return nil
}

// checkDNS 检查 DNS 解析
func (s *Scanner) checkDNS(domain string) string {
	_, err := net.LookupHost(domain)
	if err != nil {
		return "failed"
	}
	return "success"
}

// checkHTTP 检查 HTTP 状态
func (s *Scanner) checkHTTP(domain string) *models.DomainScan {
	return s.checkHTTPAt(domain, "")
}

// checkHTTPAt 检查 HTTP 状态；dialIP 非空时直接连接该 IP（用于挂起中的域名）
// 连接统一走 guardedDialContext，避免被用户控制的记录指向内网/回环地址造成 SSRF。
func (s *Scanner) checkHTTPAt(domain, dialIP string) *models.DomainScan {
	scan := &models.DomainScan{
		ScanType: "http",
	}

	client := &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Transport: &http.Transport{DialContext: guardedDialContext(dialIP, 10*time.Second)},
	}

	start := timeutil.Now()
	resp, err := client.Get("http://" + domain)
	duration := int(time.Since(start).Milliseconds())
	scan.ResponseTime = &duration

	if err != nil {
		scan.Status = "failed"
		scan.ErrorMessage = err.Error()
		return scan
	}
	defer resp.Body.Close()

	scan.Status = "success"
	scan.HTTPStatusCode = &resp.StatusCode

	return scan
}

// checkSSL 检查 SSL 证书
func (s *Scanner) checkSSL(domain string) *models.DomainScan {
	return s.checkSSLAt(domain, "")
}

// checkSSLAt 检查 SSL 证书；dialIP 非空时直接连接该 IP，SNI 仍使用域名。
// 目标地址经 SSRF 过滤，避免探测内网/回环地址。
func (s *Scanner) checkSSLAt(domain, dialIP string) *models.DomainScan {
	scan := &models.DomainScan{
		ScanType: "ssl",
	}

	conn, err := dialTLSGuarded(domain, dialIP)
	if err != nil {
		scan.Status = "failed"
		scan.ErrorMessage = err.Error()
		sslValid := false
		scan.SSLValid = &sslValid
		return scan
	}
	defer conn.Close()

	certs := conn.ConnectionState().PeerCertificates
	if len(certs) > 0 {
		cert := certs[0]
		scan.SSLExpiryDate = &cert.NotAfter

		// 与浏览器同口径：证书链可信、域名匹配（SAN）、在有效期内。
		// 只查有效期会把 sss.feok.uk 这类证书名称不匹配的站点误报为 valid。
		if err := verifyPeerCertificate(domain, certs, nil, timeutil.Now()); err != nil {
			scan.Status = "failed"
			scan.ErrorMessage = err.Error()
			sslValid := false
			scan.SSLValid = &sslValid
		} else {
			scan.Status = "success"
			sslValid := true
			scan.SSLValid = &sslValid
		}
	} else {
		scan.Status = "failed"
		sslValid := false
		scan.SSLValid = &sslValid
	}

	return scan
}

// verifyPeerCertificate 按浏览器口径校验对端证书：链、域名、有效期。
// roots 为 nil 时用系统根证书池；测试可注入自建 CA。
func verifyPeerCertificate(domain string, certs []*x509.Certificate, roots *x509.CertPool, now time.Time) error {
	if len(certs) == 0 {
		return fmt.Errorf("no peer certificate")
	}
	intermediates := x509.NewCertPool()
	for _, c := range certs[1:] {
		intermediates.AddCert(c)
	}
	_, err := certs[0].Verify(x509.VerifyOptions{
		DNSName:       domain,
		Roots:         roots,
		Intermediates: intermediates,
		CurrentTime:   now,
		KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	})
	return err
}

// checkGoogleSafeBrowsing 通过 Google Safe Browsing API 检查域名安全性
func (s *Scanner) checkGoogleSafeBrowsing(domain string) *models.DomainScan {
	apiKey := s.cfg.Scanner.GoogleSafeBrowsingKey
	if apiKey == "" {
		return nil
	}

	scan := &models.DomainScan{
		ScanType: "safebrowsing",
	}

	// 检查每日配额
	if !s.gsbCheckDailyQuota() {
		scan.Status = "quota_exceeded"
		scan.ErrorMessage = fmt.Sprintf("Daily quota exceeded (10000/day). Count: %d", s.gsbDailyCount)
		fmt.Printf("[WARNING] Google Safe Browsing daily quota exceeded for domain %s (used: %d/10000)\n",
			domain, s.gsbDailyCount)
		return scan
	}

	// 速率限制：每秒最多1次请求
	s.gsbRateLimit()

	// 构建请求
	reqBody := map[string]interface{}{
		"client": map[string]string{
			"clientId":      "opendomain",
			"clientVersion": "1.0.0",
		},
		"threatInfo": map[string]interface{}{
			"threatTypes":      []string{"MALWARE", "SOCIAL_ENGINEERING", "UNWANTED_SOFTWARE", "POTENTIALLY_HARMFUL_APPLICATION"},
			"platformTypes":    []string{"ANY_PLATFORM"},
			"threatEntryTypes": []string{"URL"},
			"threatEntries": []map[string]string{
				{"url": "http://" + domain + "/"},
				{"url": "https://" + domain + "/"},
			},
		},
	}

	jsonBody, err := json.Marshal(reqBody)
	if err != nil {
		scan.Status = "failed"
		scan.ErrorMessage = "failed to marshal request: " + err.Error()
		return scan
	}

	client := &http.Client{Timeout: 15 * time.Second}
	start := timeutil.Now()
	resp, err := client.Post(
		"https://safebrowsing.googleapis.com/v4/threatMatches:find?key="+apiKey,
		"application/json",
		bytes.NewReader(jsonBody),
	)
	duration := int(time.Since(start).Milliseconds())
	scan.ResponseTime = &duration

	if err != nil {
		scan.Status = "failed"
		scan.ErrorMessage = "API request failed: " + err.Error()
		return scan
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		scan.Status = "failed"
		scan.ErrorMessage = "failed to read response: " + err.Error()
		return scan
	}

	if resp.StatusCode != http.StatusOK {
		scan.Status = "failed"
		scan.ErrorMessage = fmt.Sprintf("API returned status %d", resp.StatusCode)
		return scan
	}

	var result map[string]interface{}
	if err := json.Unmarshal(body, &result); err != nil {
		scan.Status = "failed"
		scan.ErrorMessage = "failed to parse response: " + err.Error()
		return scan
	}

	// 检查是否有威胁匹配
	if matches, ok := result["matches"]; ok && matches != nil {
		scan.Status = "threat_detected"
		details, _ := json.Marshal(map[string]interface{}{
			"safe":    false,
			"threats": matches,
		})
		scan.ScanDetails = strPtr(string(details))
		fmt.Printf("[SECURITY] Google Safe Browsing detected threat for domain %s: %v\n", domain, matches)
	} else {
		scan.Status = "success"
		details, _ := json.Marshal(map[string]interface{}{
			"safe": true,
		})
		scan.ScanDetails = strPtr(string(details))
	}

	return scan
}

// vtScanInterval 是同一域名两次 VirusTotal 检查的最小间隔。
const vtScanInterval = 24 * time.Hour

// vtScanDue 判断距上次 VT 检查是否已满一个间隔。
// quota_exceeded 没有真正调用 API，不算一次检查，配额恢复后应立即重试。
func vtScanDue(lastScannedAt *time.Time, lastStatus string, now time.Time) bool {
	if lastScannedAt == nil || lastStatus == "quota_exceeded" {
		return true
	}
	return !now.Before(lastScannedAt.Add(vtScanInterval))
}

// vtDue 查询该域名最近一次 VT 扫描记录，判断本次是否到期。
func (s *Scanner) vtDue(domainID uint) bool {
	var last models.DomainScan
	err := s.db.Where("domain_id = ? AND scan_type = ?", domainID, "virustotal").
		Order("scanned_at DESC").First(&last).Error
	if err == gorm.ErrRecordNotFound {
		return true
	}
	if err != nil {
		// 查询失败时宁可跳过，避免重复调用烧配额
		fmt.Printf("[WARNING] Failed to query last VirusTotal scan for domain %d: %v\n", domainID, err)
		return false
	}
	return vtScanDue(&last.ScannedAt, last.Status, timeutil.Now())
}

// checkVirusTotal 通过 VirusTotal API 检查域名安全性
func (s *Scanner) checkVirusTotal(domain string) *models.DomainScan {
	apiKey := s.cfg.Scanner.VirusTotalKey
	if apiKey == "" {
		return nil
	}

	scan := &models.DomainScan{
		ScanType: "virustotal",
	}

	// 检查每日配额
	if !s.vtCheckDailyQuota() {
		scan.Status = "quota_exceeded"
		scan.ErrorMessage = fmt.Sprintf("Daily quota exceeded (500/day). Count: %d", s.vtDailyCount)
		fmt.Printf("[WARNING] VirusTotal daily quota exceeded for domain %s (used: %d/500)\n",
			domain, s.vtDailyCount)
		return scan
	}

	// 遵守 VirusTotal 速率限制
	s.vtRateLimit()

	client := &http.Client{Timeout: 15 * time.Second}
	req, err := http.NewRequest("GET", "https://www.virustotal.com/api/v3/domains/"+domain, nil)
	if err != nil {
		scan.Status = "failed"
		scan.ErrorMessage = "failed to create request: " + err.Error()
		return scan
	}
	req.Header.Set("x-apikey", apiKey)

	start := timeutil.Now()
	resp, err := client.Do(req)
	duration := int(time.Since(start).Milliseconds())
	scan.ResponseTime = &duration

	if err != nil {
		scan.Status = "failed"
		scan.ErrorMessage = "API request failed: " + err.Error()
		return scan
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		scan.Status = "failed"
		scan.ErrorMessage = "failed to read response: " + err.Error()
		return scan
	}

	// 404 表示域名未被 VirusTotal 收录，视为安全
	if resp.StatusCode == http.StatusNotFound {
		scan.Status = "not_found"
		scan.ScanDetails = strPtr(`{"not_found":true}`)
		return scan
	}

	if resp.StatusCode != http.StatusOK {
		scan.Status = "failed"
		if resp.StatusCode == 429 {
			scan.ErrorMessage = "Rate limit exceeded (quota exhausted)"
		} else {
			scan.ErrorMessage = fmt.Sprintf("API returned status %d", resp.StatusCode)
		}
		return scan
	}

	var result struct {
		Data struct {
			Attributes struct {
				LastAnalysisStats struct {
					Malicious  int `json:"malicious"`
					Suspicious int `json:"suspicious"`
					Harmless   int `json:"harmless"`
					Undetected int `json:"undetected"`
				} `json:"last_analysis_stats"`
			} `json:"attributes"`
		} `json:"data"`
	}

	if err := json.Unmarshal(body, &result); err != nil {
		scan.Status = "failed"
		scan.ErrorMessage = "failed to parse response: " + err.Error()
		return scan
	}

	stats := result.Data.Attributes.LastAnalysisStats
	details, _ := json.Marshal(map[string]interface{}{
		"malicious":  stats.Malicious,
		"suspicious": stats.Suspicious,
		"harmless":   stats.Harmless,
		"undetected": stats.Undetected,
	})
	scan.ScanDetails = strPtr(string(details))

	if stats.Malicious > 0 {
		scan.Status = "failed"
		scan.ErrorMessage = fmt.Sprintf("%d engines detected as malicious", stats.Malicious)
	} else if stats.Suspicious > 0 {
		scan.Status = "failed"
		scan.ErrorMessage = fmt.Sprintf("%d engines detected as suspicious", stats.Suspicious)
	} else {
		scan.Status = "success"
	}

	return scan
}

// updateSummary 更新域名健康摘要
func (s *Scanner) updateSummary(domainID uint, dnsStatus, httpStatus, sslStatus, safeBrowsingStatus, virusTotalStatus string) {
	var summary models.DomainScanSummary
	result := s.db.Where("domain_id = ?", domainID).First(&summary)

	if result.Error == gorm.ErrRecordNotFound {
		summary = models.DomainScanSummary{
			DomainID: domainID,
		}
	}

	now := timeutil.Now()
	summary.LastScannedAt = &now
	summary.TotalScans++

	// 更新状态
	if dnsStatus == "success" {
		summary.DNSStatus = "resolved"
	} else {
		summary.DNSStatus = "failed"
	}

	if httpStatus == "success" {
		summary.HTTPStatus = "online"
		summary.SuccessfulScans++
	} else if httpStatus == "skipped" {
		// 纯邮件/仅子记录域名不做 HTTP 检查，不算离线
		summary.HTTPStatus = "skipped"
		summary.SuccessfulScans++
	} else {
		summary.HTTPStatus = "offline"
	}

	if sslStatus == "success" {
		summary.SSLStatus = "valid"
	} else if sslStatus == "failed" {
		summary.SSLStatus = "invalid"
	} else {
		summary.SSLStatus = "none"
	}

	// 更新安全扫描状态
	if safeBrowsingStatus != "" && safeBrowsingStatus != "keep" {
		summary.SafeBrowsingStatus = safeBrowsingStatus
	} else if safeBrowsingStatus == "" {
		// 首次扫描或无数据时设为 unknown
		if summary.SafeBrowsingStatus == "" {
			summary.SafeBrowsingStatus = "unknown"
		}
		// safeBrowsingStatus == "keep" 时保持原状，不修改
	}

	if virusTotalStatus != "" && virusTotalStatus != "keep" {
		summary.VirusTotalStatus = virusTotalStatus
	} else if virusTotalStatus == "" {
		// 首次扫描或无数据时设为 unknown
		if summary.VirusTotalStatus == "" {
			summary.VirusTotalStatus = "unknown"
		}
		// virusTotalStatus == "keep" 时保持原状，不修改
	}

	// 计算整体健康状态
	summary.OverallHealth = computeOverallHealth(summary.DNSStatus, summary.HTTPStatus, summary.SSLStatus, safeBrowsingStatus, virusTotalStatus)

	summary.UpdatedAt = now

	if result.Error == gorm.ErrRecordNotFound {
		s.db.Create(&summary)
	} else {
		s.db.Save(&summary)
	}

	// 处理自动 suspend/delete 逻辑
	s.handleAutoActions(domainID, safeBrowsingStatus, virusTotalStatus, summary)
}

// computeOverallHealth 计算整体健康状态。
// SSL 无效（证书链/域名/有效期任一不过）的网站域名降为 degraded，
// 并进入独立的 SSL 倒计时：满 30 天 suspend、满 90 天删除（见 handleAutoActions）。
// 纯邮件等跳过 Web 检查的域名 SSLStatus 为 none，不受影响。

// SSL 无效倒计时阈值（天）：与宕机 7 天 suspend / 30 天删除分开计时。
const (
	sslSuspendAfterDays = 30
	sslDeleteAfterDays  = 90
)

// sslCountdownAction 根据 SSL 无效持续天数决定动作：delete/suspend/warn/monitor。
func sslCountdownAction(days int, suspended bool) string {
	switch {
	case days >= sslDeleteAfterDays:
		return "delete"
	case days >= sslSuspendAfterDays && !suspended:
		return "suspend"
	case days == sslDeleteAfterDays-5 || days == sslDeleteAfterDays-2:
		return "warn"
	default:
		return "monitor"
	}
}

// isSSLSuspendReason 判断当前 suspend 是否由 SSL 无效引起（恢复时只解这类）。
func isSSLSuspendReason(reason *string) bool {
	return reason != nil && strings.HasPrefix(*reason, "SSL certificate invalid")
}
func computeOverallHealth(dnsStatus, httpStatus, sslStatus, safeBrowsingStatus, virusTotalStatus string) string {
	if safeBrowsingStatus == "unsafe" || virusTotalStatus == "malicious" {
		return "degraded"
	}
	if dnsStatus == "resolved" && (httpStatus == "online" || httpStatus == "skipped") {
		if sslStatus == "invalid" {
			return "degraded"
		}
		return "healthy"
	}
	if dnsStatus == "resolved" || httpStatus == "online" {
		return "degraded"
	}
	return "down"
}

// handleAutoActions 处理自动 suspend/delete 逻辑
func (s *Scanner) handleAutoActions(domainID uint, safeBrowsingStatus, virusTotalStatus string, summary models.DomainScanSummary) {
	var domain models.Domain
	if err := s.db.Preload("RootDomain").First(&domain, domainID).Error; err != nil {
		return
	}

	// 导入 Telegram 服务
	telegram := services.NewTelegramService(s.cfg)
	now := timeutil.Now()

	// 0. 已处于 abuse 状态：仅处理30天自动删除，不做其他任何操作
	if domain.Status == "abuse" {
		if domain.SuspendedAt != nil {
			daysSinceAbuse := int(now.Sub(*domain.SuspendedAt).Hours() / 24)
			if daysSinceAbuse >= 30 {
				if err := s.deleteAbuseRecordsForDomain(&domain, true); err != nil {
					fmt.Printf("[ERROR] Failed to clean PowerDNS for deleted abuse domain %s: %v\n", domain.FullDomain, err)
				}
				s.db.Delete(&domain)
				telegram.SendHealthAlert(domain.FullDomain,
					[]string{"Domain has been in abuse status for 30+ days"},
					"Domain DELETED - malicious content (auto-cleanup)")
				fmt.Printf("[INFO] Abuse domain %s deleted after %d days\n", domain.FullDomain, daysSinceAbuse)
			}
		}
		return
	}

	// 1. 检测恶意内容 - 立即标记为 abuse（比 suspended 更严重，用户不可操作）
	// 但需要确认是真正的威胁检测，而不是 API 错误
	if safeBrowsingStatus == "unsafe" || virusTotalStatus == "malicious" {
		// 获取最新的扫描记录以确认
		var latestScans []models.DomainScan
		s.db.Where("domain_id = ? AND scan_type IN (?, ?)", domainID, "safebrowsing", "virustotal").
			Order("scanned_at DESC").
			Limit(2).
			Find(&latestScans)

		// 检查是否真的是威胁检测，而不是 API 错误
		realThreat := false
		scanDetails := ""

		for _, scan := range latestScans {
			if scan.ScanType == "safebrowsing" && safeBrowsingStatus == "unsafe" {
				if scan.Status == "threat_detected" {
					realThreat = true
					scanDetails += fmt.Sprintf("SafeBrowsing: threat_detected")
					if scan.ScanDetails != nil {
						scanDetails += fmt.Sprintf(" %s", *scan.ScanDetails)
					}
				} else {
					scanDetails += fmt.Sprintf("SafeBrowsing: %s", scan.Status)
					if scan.ErrorMessage != "" {
						scanDetails += fmt.Sprintf(" (error: %s)", scan.ErrorMessage)
					}
				}
			}
			if scan.ScanType == "virustotal" && virusTotalStatus == "malicious" {
				if scan.Status == "threat_detected" {
					realThreat = true
					if scanDetails != "" {
						scanDetails += ", "
					}
					scanDetails += fmt.Sprintf("VirusTotal: threat_detected")
					if scan.ScanDetails != nil {
						scanDetails += fmt.Sprintf(" %s", *scan.ScanDetails)
					}
				} else {
					if scanDetails != "" {
						scanDetails += ", "
					}
					scanDetails += fmt.Sprintf("VirusTotal: %s", scan.Status)
					if scan.ErrorMessage != "" {
						scanDetails += fmt.Sprintf(" (error: %s)", scan.ErrorMessage)
					}
				}
			}
		}

		// 只有在确认是真正的威胁时才进行处理
		if !realThreat {
			fmt.Printf("[WARNING] Domain %s marked as unsafe/malicious but latest scan shows API error, not marking as abuse\n",
				domain.FullDomain)
			fmt.Printf("[DEBUG] Scan details: %s\n", scanDetails)
			return
		}

		if domain.Status != "abuse" {
			now := time.Now()
			domain.Status = "abuse"
			domain.SuspendedAt = &now // 记录 abuse 开始时间，用于30天自动删除倒计时
			reasonText := "Malicious content detected"
			domain.SuspendReason = &reasonText
			s.db.Save(&domain)

			// 立即删除所有 DNS 记录和 NS/Zone（合作域名只停解析）
			if err := s.deleteAbuseRecordsForDomain(&domain, false); err != nil {
				fmt.Printf("[ERROR] Failed to delete records for abused domain %s: %v\n", domain.FullDomain, err)
			}

			reason := fmt.Sprintf("Malicious content detected (Safe Browsing: %s, VirusTotal: %s)\nScan details: %s",
				safeBrowsingStatus, virusTotalStatus, scanDetails)

			// 记录 suspend 历史
			history := models.SuspendHistory{
				DomainID: domain.ID,
				Reason:   "Malicious content detected - domain marked as abuse",
				Details:  reason,
			}
			if err := s.db.Create(&history).Error; err != nil {
				fmt.Printf("[ERROR] Failed to create suspend history for domain %s: %v\n", domain.FullDomain, err)
			}

			telegram.SendAutoSuspendNotification(domain.FullDomain,
				fmt.Sprintf("[ABUSE] %s\nAll DNS records deleted. Domain will be automatically deleted in 30 days.", reason))
		}
		return
	}

	// 2. 检测不可访问 - 7天后 suspend, 30天后删除
	isDown := (summary.DNSStatus == "failed" || summary.HTTPStatus == "offline")
	// SSL 无效但网站在线：独立计时 30 天 suspend / 90 天删除。
	// 网站离线时由宕机计时管（更快），SSL 计时不启动也不清零。
	sslInvalid := summary.SSLStatus == "invalid" && summary.HTTPStatus == "online"

	if isDown {
		if domain.FirstFailedAt == nil {
			// 记录首次失败时间
			domain.FirstFailedAt = &now
			s.db.Save(&domain)

			issues := []string{}
			if summary.DNSStatus == "failed" {
				issues = append(issues, fmt.Sprintf("DNS: %s", summary.DNSStatus))
			}
			if summary.HTTPStatus == "offline" {
				issues = append(issues, fmt.Sprintf("HTTP: %s", summary.HTTPStatus))
			}
			telegram.SendHealthAlert(domain.FullDomain, issues,
				"Monitoring started - will suspend in 7 days if not resolved")
		} else {
			daysSinceFailure := int(now.Sub(*domain.FirstFailedAt).Hours() / 24)

			if daysSinceFailure >= 30 {
				// 删除域名（先清理 PowerDNS，避免留下孤儿 zone/委派）
				if err := s.deleteAbuseRecordsForDomain(&domain, true); err != nil {
					fmt.Printf("[ERROR] Failed to clean PowerDNS for deleted domain %s: %v\n", domain.FullDomain, err)
				}
				s.db.Delete(&domain)
				telegram.SendHealthAlert(domain.FullDomain,
					[]string{"Domain down for 30+ days"},
					"Domain DELETED")
			} else if daysSinceFailure >= 7 && domain.Status != "suspended" {
				// Suspend 域名
				domain.Status = "suspended"
				domain.SuspendedAt = &now
				reasonText := fmt.Sprintf("Domain down for %d days", daysSinceFailure)
				domain.SuspendReason = &reasonText
				s.db.Save(&domain)
				s.setResolutionSuspended(&domain, true)

				issues := []string{}
				if summary.DNSStatus == "failed" {
					issues = append(issues, fmt.Sprintf("DNS: %s", summary.DNSStatus))
				}
				if summary.HTTPStatus == "offline" {
					issues = append(issues, fmt.Sprintf("HTTP: %s", summary.HTTPStatus))
				}
				issuesText := ""
				if len(issues) > 0 {
					issuesText = " - " + fmt.Sprintf("Issues: %s", strings.Join(issues, ", "))
				}

				// 记录 suspend 历史
				history := models.SuspendHistory{
					DomainID: domain.ID,
					Reason:   fmt.Sprintf("Domain down for %d days", daysSinceFailure),
					Details:  fmt.Sprintf("DNS Status: %s, HTTP Status: %s%s", summary.DNSStatus, summary.HTTPStatus, issuesText),
				}
				if err := s.db.Create(&history).Error; err != nil {
					fmt.Printf("[ERROR] Failed to create suspend history for domain %s: %v\n", domain.FullDomain, err)
				}

				telegram.SendHealthAlert(domain.FullDomain,
					[]string{fmt.Sprintf("Domain down for %d days", daysSinceFailure)},
					"Domain SUSPENDED")
			} else if daysSinceFailure == 25 || daysSinceFailure == 28 {
				// 发送删除警告
				telegram.SendDeletionWarning(domain.FullDomain, 30-daysSinceFailure)
			}
		}
	} else if domain.FirstFailedAt != nil {
		// 域名恢复正常，清除宕机失败记录。SSL 仍无效且因 SSL 被挂起时不恢复解析。
		domain.FirstFailedAt = nil
		restored := false
		if domain.Status == "suspended" && !sslInvalid {
			domain.Status = "active"
			domain.SuspendedAt = nil
			domain.SuspendReason = nil
			restored = true
		}
		s.db.Save(&domain)
		if restored {
			s.setResolutionSuspended(&domain, false)
		}
		if domain.Status != "suspended" {
			telegram.SendHealthAlert(domain.FullDomain,
				[]string{"Domain is back online"},
				"Recovery detected")
		}
	}

	// 3. SSL 无效（网站在线）- 30天后 suspend, 90天后删除；证书恢复有效清零
	// 注册 24 小时内宽限：证书签发/部署未完成时扫到默认 vhost 证书不启动倒计时，
	// 避免新域名刚注册就被误报降级计时（摘要仍如实显示 invalid，快速复扫清零）。
	sslGrace := now.Sub(domain.CreatedAt) < 24*time.Hour
	if sslInvalid && !isDown && !sslGrace {
		if domain.FirstSSLFailedAt == nil {
			domain.FirstSSLFailedAt = &now
			s.db.Save(&domain)
			telegram.SendHealthAlert(domain.FullDomain,
				[]string{"SSL certificate invalid"},
				"Monitoring started - will suspend in 30 days if certificate is not fixed")
		} else {
			days := int(now.Sub(*domain.FirstSSLFailedAt).Hours() / 24)
			switch sslCountdownAction(days, domain.Status == "suspended") {
			case "delete":
				if err := s.deleteAbuseRecordsForDomain(&domain, true); err != nil {
					fmt.Printf("[ERROR] Failed to clean PowerDNS for deleted SSL-invalid domain %s: %v\n", domain.FullDomain, err)
				}
				s.db.Delete(&domain)
				telegram.SendHealthAlert(domain.FullDomain,
					[]string{"SSL certificate invalid for 90+ days"},
					"Domain DELETED")
			case "suspend":
				domain.Status = "suspended"
				domain.SuspendedAt = &now
				reasonText := fmt.Sprintf("SSL certificate invalid for %d days", days)
				domain.SuspendReason = &reasonText
				s.db.Save(&domain)
				s.setResolutionSuspended(&domain, true)
				history := models.SuspendHistory{
					DomainID: domain.ID,
					Reason:   reasonText,
					Details:  "SSL Status: invalid, HTTP Status: online",
				}
				if err := s.db.Create(&history).Error; err != nil {
					fmt.Printf("[ERROR] Failed to create suspend history for domain %s: %v\n", domain.FullDomain, err)
				}
				telegram.SendHealthAlert(domain.FullDomain,
					[]string{fmt.Sprintf("SSL certificate invalid for %d days", days)},
					"Domain SUSPENDED")
			case "warn":
				telegram.SendDeletionWarning(domain.FullDomain, sslDeleteAfterDays-days)
			}
		}
	} else if summary.SSLStatus == "valid" || summary.SSLStatus == "none" {
		// 证书恢复有效（或不再是网站域名）：清零 SSL 计时；
		// 因 SSL 被挂起且网站在线的，恢复解析。
		if domain.FirstSSLFailedAt != nil {
			domain.FirstSSLFailedAt = nil
			restored := false
			if domain.Status == "suspended" && isSSLSuspendReason(domain.SuspendReason) && !isDown {
				domain.Status = "active"
				domain.SuspendedAt = nil
				domain.SuspendReason = nil
				restored = true
			}
			s.db.Save(&domain)
			if restored {
				s.setResolutionSuspended(&domain, false)
				telegram.SendHealthAlert(domain.FullDomain,
					[]string{"SSL certificate is valid again"},
					"Recovery detected")
			}
		}
	}
}

// isPartnerProvider 合作方后缀（zerexa/noxc）：父区不在我们手里。
func isPartnerProvider(provider string) bool {
	return provider == "zerexa" || provider == "noxc"
}

func (s *Scanner) partnerClient() *zerexa.Client {
	return zerexa.New(s.cfg.Zerexa.BaseURL, s.cfg.Zerexa.PartnerID, s.cfg.Zerexa.APIKey)
}

func (s *Scanner) noxcClient() *noxc.Client {
	return noxc.New(s.cfg.Noxc.BaseURL, s.cfg.Noxc.APIKey)
}

// partnerUpdateNameservers 改上游委派（按 provider 分发）。
func (s *Scanner) partnerUpdateNameservers(domain *models.Domain, nameservers []string) error {
	if domain.RootDomain != nil && domain.RootDomain.Provider == "noxc" {
		return s.noxcClient().UpdateNameservers(context.Background(), domain.FullDomain, nameservers)
	}
	email, err := s.partnerOwnerEmail(domain)
	if err != nil {
		return err
	}
	return s.partnerClient().UpdateNameservers(context.Background(), email, domain.FullDomain, nameservers)
}

func (s *Scanner) partnerOwnerEmail(domain *models.Domain) (string, error) {
	var owner models.User
	if err := s.db.First(&owner, domain.UserID).Error; err != nil {
		return "", err
	}
	return owner.Email, nil
}

// deletePartnerUpstream 删除上游域名：Zerexa 调 delete 释放名字；
// Noxc 无 delete，变通委派切回 feok 默认 NS（child zone 随后删除即
// 停解析），名字仍占服务账号名下，失败只告警不阻塞。
func (s *Scanner) deletePartnerUpstream(domain *models.Domain) error {
	if domain.RootDomain != nil && domain.RootDomain.Provider == "noxc" {
		if err := s.noxcClient().UpdateNameservers(context.Background(),
			domain.FullDomain, s.cfg.DNS.DefaultNameservers()); err != nil {
			fmt.Printf("[WARNING] noxc delete workaround (reset NS) failed for %s: %v\n", domain.FullDomain, err)
		}
		return nil
	}
	email, err := s.partnerOwnerEmail(domain)
	if err != nil {
		return fmt.Errorf("zerexa delete %s: load owner: %w", domain.FullDomain, err)
	}
	if err := s.partnerClient().Delete(context.Background(), email, domain.FullDomain); err != nil {
		return fmt.Errorf("zerexa delete %s: %w", domain.FullDomain, err)
	}
	fmt.Printf("[INFO] Deleted partner domain %s upstream\n", domain.FullDomain)
	return nil
}

// setPartnerResolutionSuspended 合作域名真停解析/恢复（与 handler 同逻辑）：
// 默认 NS 停 child zone 记录；自定义 NS suspend 时上游委派切回 feok
// 默认 NS 并停 zone，恢复时切回本地保存的自定义列表。
func (s *Scanner) setPartnerResolutionSuspended(domain *models.Domain, suspended bool) error {
	defaultNS := s.cfg.DNS.DefaultNameservers()
	if domain.UseDefaultNameservers {
		if err := s.pdns.EnsureZone(domain.FullDomain, defaultNS); err != nil {
			return err
		}
		return s.pdns.SetChildZoneSuspended(domain.FullDomain, suspended)
	}
	if suspended {
		if err := s.pdns.EnsureZone(domain.FullDomain, defaultNS); err != nil {
			return err
		}
		if err := s.pdns.SetChildZoneSuspended(domain.FullDomain, true); err != nil {
			return err
		}
		return s.partnerUpdateNameservers(domain, defaultNS)
	}
	var custom []string
	if err := json.Unmarshal([]byte(domain.Nameservers), &custom); err != nil || len(custom) == 0 {
		custom = defaultNS
	}
	if err := s.partnerUpdateNameservers(domain, custom); err != nil {
		return err
	}
	return s.pdns.SetChildZoneSuspended(domain.FullDomain, false)
}

// setResolutionSuspended 在 PowerDNS 中停止/恢复域名解析
func (s *Scanner) setResolutionSuspended(domain *models.Domain, suspended bool) {
	if domain.RootDomain == nil {
		fmt.Printf("[WARNING] Cannot update resolution for %s: root domain not loaded\n", domain.FullDomain)
		return
	}
	if isPartnerProvider(domain.RootDomain.Provider) {
		if err := s.setPartnerResolutionSuspended(domain, suspended); err != nil {
			fmt.Printf("[ERROR] Failed to %s partner resolution for %s: %v\n",
				map[bool]string{true: "suspend", false: "restore"}[suspended], domain.FullDomain, err)
			return
		}
		fmt.Printf("[INFO] Partner resolution %s for %s\n", map[bool]string{true: "suspended", false: "restored"}[suspended], domain.FullDomain)
		return
	}
	if err := s.pdns.SetDomainSuspended(domain.RootDomain.Domain, domain.FullDomain, suspended); err != nil {
		fmt.Printf("[ERROR] Failed to %s resolution for %s: %v\n",
			map[bool]string{true: "suspend", false: "restore"}[suspended], domain.FullDomain, err)
		return
	}
	fmt.Printf("[INFO] Resolution %s for %s\n", map[bool]string{true: "suspended", false: "restored"}[suspended], domain.FullDomain)
}

// resolveSuspended 为挂起中的域名找出它"本应"指向的 IP：
// 默认 NS 时读取数据库中的 apex/www 记录，自定义 NS 时直接向用户的 NS 查询。
func (s *Scanner) resolveSuspended(domain *models.Domain) ([]string, error) {
	if !domain.UseDefaultNameservers {
		var nameservers []string
		_ = json.Unmarshal([]byte(domain.Nameservers), &nameservers)
		for _, ns := range nameservers {
			ns = strings.TrimSuffix(strings.TrimSpace(ns), ".")
			if ns == "" {
				continue
			}
			resolver := &net.Resolver{
				PreferGo: true,
				Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
					d := net.Dialer{Timeout: 5 * time.Second}
					return d.DialContext(ctx, network, net.JoinHostPort(ns, "53"))
				},
			}
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			ips, err := resolver.LookupHost(ctx, domain.FullDomain)
			cancel()
			if err == nil && len(ips) > 0 {
				return ips, nil
			}
		}
		return nil, fmt.Errorf("custom nameservers returned no address for %s", domain.FullDomain)
	}

	types := []string{"A", "AAAA", "CNAME", "ALIAS"}
	var records []models.DNSRecord
	s.db.Where("domain_id = ? AND is_active = ? AND name IN ? AND type IN ?",
		domain.ID, true, []string{"@", ""}, types).Find(&records)
	if len(records) == 0 {
		s.db.Where("domain_id = ? AND is_active = ? AND name = ? AND type IN ?",
			domain.ID, true, "www", types).Find(&records)
	}
	var ips []string
	for _, r := range records {
		switch r.Type {
		case "A", "AAAA":
			ips = append(ips, strings.TrimSpace(r.Content))
		default:
			target := strings.TrimSuffix(strings.Trim(strings.TrimSpace(r.Content), "'\"`"), ".")
			if resolved, err := net.LookupHost(target); err == nil {
				ips = append(ips, resolved...)
			}
		}
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("no resolvable records stored for %s", domain.FullDomain)
	}
	return ips, nil
}

// StartPeriodicScanning 启动定期扫描 (可选功能)
// ScanSSLInvalidDomains 快速复扫 SSL 无效域名：证书刚部署好时摘要最长滞后
// 一个整点扫描周期（1 小时），面板会误报降级。10 分钟复扫让恢复尽快清零。
func (s *Scanner) ScanSSLInvalidDomains(ctx context.Context) {
	var summaries []models.DomainScanSummary
	if err := s.db.Where("ssl_status = ?", "invalid").Find(&summaries).Error; err != nil {
		return
	}
	for _, sum := range summaries {
		var domain models.Domain
		if err := s.db.Where("id = ? AND status IN ?", sum.DomainID, []string{"active", "suspended"}).First(&domain).Error; err != nil {
			continue
		}
		if err := s.ScanDomain(ctx, &domain); err != nil {
			fmt.Printf("[ERROR] SSL fast rescan %s: %v\n", domain.FullDomain, err)
		}
	}
}

func (s *Scanner) StartPeriodicScanning(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	fastTicker := time.NewTicker(10 * time.Minute)
	defer fastTicker.Stop()

	// 立即执行一次
	s.ScanAllDomains(ctx)
	s.ScanAllPendingDomains(ctx)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.ScanAllDomains(ctx)
			s.ScanAllPendingDomains(ctx)
		case <-fastTicker.C:
			s.ScanSSLInvalidDomains(ctx)
		}
	}
}
