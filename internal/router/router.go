package router

import (
	"net/http"
	"strings"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"gorm.io/gorm"

	"opendomain/internal/config"
	"opendomain/internal/handler"
	"opendomain/internal/middleware"
	"opendomain/internal/services"
)

// Setup 设置路由
func Setup(db *gorm.DB, rdb *redis.Client, cfg *config.Config) *gin.Engine {
	r := gin.New()

	// 全局中间件
	// Never record a mistakenly pasted DNS key via URL or query in application access logs.
	r.Use(gin.LoggerWithConfig(gin.LoggerConfig{Skip: func(c *gin.Context) bool {
		return strings.HasPrefix(c.Request.URL.Path, "/api/member/v1/") || strings.HasPrefix(c.Request.URL.Path, "/api/user/dns-keys") || strings.HasPrefix(c.Request.URL.Path, "/api/oauth/") || strings.HasPrefix(c.Request.URL.Path, "/api/admin/oauth-applications") || strings.HasPrefix(c.Request.URL.Path, "/api/activity") || strings.HasPrefix(c.Request.URL.Path, "/api/admin/activity")
	}}))
	r.Use(gin.Recovery())
	r.Use(middleware.I18nMiddleware())

	// CORS 配置
	r.Use(cors.New(cors.Config{
		AllowOrigins:     []string{cfg.FrontendURL},
		AllowMethods:     []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowHeaders:     []string{"Origin", "Content-Type", "Accept", "Authorization"},
		ExposeHeaders:    []string{"Content-Length"},
		AllowCredentials: true,
		MaxAge:           12 * 3600,
	}))

	// 健康检查
	r.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"status":  "ok",
			"message": "LeziDomain API is running",
		})
	})

	// API 路由组
	api := r.Group("/api")
	{
		// 初始化处理器
		mailer := services.NewMailer(services.NewSMTPMailer(cfg))
		userHandler := handler.NewUserHandler(db, rdb, cfg, mailer)
		domainHandler := handler.NewDomainHandler(db, cfg)
		dnsHandler := handler.NewDNSHandler(db, cfg)
		couponHandler := handler.NewCouponHandler(db, cfg)
		activityHandler := handler.NewActivityHandler(db, cfg)
		activityGitHub := handler.NewActivityGitHubHandler(db, cfg)
		invitationHandler := handler.NewInvitationHandler(db, cfg)
		announcementHandler := handler.NewAnnouncementHandler(db, cfg)
		domainScanHandler := handler.NewDomainScanHandler(db, cfg)
		orderHandler := handler.NewOrderHandler(db, cfg)
		paymentHandler := handler.NewPaymentHandler(db, cfg)
		pageHandler := handler.NewPageHandler(db, cfg)
		settingHandler := handler.NewSettingHandlerWithRedis(db, rdb, cfg)
		fossBillingSyncHandler := handler.NewFOSSBillingSyncHandler(db, cfg)
		cyberPanelHandler := handler.NewCyberPanelHandler(db, cfg)
		domainHandler.SetCyberPanelHandler(cyberPanelHandler)
		abuseReportHandler := handler.NewAbuseReportHandler(db, rdb, cfg, mailer)
		statusHandler := handler.NewStatusHandler(db, rdb, cfg)
		sponsorHandler := handler.NewSponsorHandler(db, cfg)
		partnerApplicationHandler := handler.NewPartnerApplicationHandler(db, rdb, cfg, mailer)
		partnerAPIHandler := handler.NewPartnerAPIHandler(db, cfg, domainHandler)

		// 公开路由
		public := api.Group("/public")
		{
			// 站点配置
			public.GET("/site-config", settingHandler.GetPublicSiteConfig)
			// 站点统计 (公开)
			public.GET("/stats", settingHandler.GetPublicStats)
			// 根域名列表
			public.GET("/root-domains", domainHandler.ListRootDomains)
			// 公告列表
			public.GET("/announcements", announcementHandler.ListPublicAnnouncements)
			public.GET("/announcements/:id", announcementHandler.GetPublicAnnouncement)
			// 域名健康检查
			public.GET("/domain-health", domainScanHandler.ListDomainHealth)
			public.GET("/domain-health/:domainId", domainScanHandler.GetDomainHealth)
			public.GET("/domain-health/:domainId/scans", domainScanHandler.GetDomainScans)
			public.GET("/health-statistics", domainScanHandler.GetHealthStatistics)
			// 页面
			public.GET("/pages", pageHandler.GetPublicPages)
			public.GET("/search-entries", pageHandler.ListSearchEntries)
			public.GET("/pages/:slug", pageHandler.GetPublicPageBySlug)
			// 待激活域名列表(公开)
			public.GET("/pending-domains", fossBillingSyncHandler.GetPublicPendingDomains)
			// WHOIS 查询
			public.GET("/whois/:domain", domainHandler.WhoisDomain)
			// 系统状态
			public.GET("/status", statusHandler.GetPublicStatus)
			// 滥用举报
			public.POST("/abuse-reports", abuseReportHandler.CreateAbuseReport)
			// 赞助商
			public.GET("/sponsors", sponsorHandler.ListPublicSponsors)
			public.POST("/partner-applications", partnerApplicationHandler.CreatePartnerApplication)
		}

		// 合作方 API（方向 B，Noxc 合作方协议 v2；partnerId=lezidomains）
		partner := api.Group("/partner/v1")
		partner.Use(partnerAPIHandler.PartnerAuthMiddleware())
		{
			partner.GET("/roots", partnerAPIHandler.Roots)
			partner.GET("/check", partnerAPIHandler.Check)
			partner.GET("/domains", partnerAPIHandler.ListDomains)
			partner.POST("/domains", partnerAPIHandler.Register)
			partner.GET("/nameservers", partnerAPIHandler.GetNameservers)
			partner.POST("/nameservers", partnerAPIHandler.SetNameservers)
		}

		// 支付回调路由（公开，通过签名验证）
		api.POST("/plugins/:id/payment/callback", paymentHandler.AdapterCallback)
		api.GET("/payments/callback", paymentHandler.HandleCallback)
		api.GET("/payments/return", paymentHandler.HandleReturn)

		// 认证路由
		auth := api.Group("/auth")
		{
			auth.POST("/register", userHandler.Register)
			auth.POST("/login", userHandler.Login)
			auth.POST("/forgot-password", userHandler.ForgotPassword)
			auth.POST("/reset-password", userHandler.ResetPassword)
			auth.POST("/verify-email", userHandler.VerifyEmail)

			// OAuth 路由
			oauthHandler := handler.NewOAuthHandlerWithMailer(db, cfg, mailer)
			auth.GET("/plugins/:id", oauthHandler.PluginLogin)
			auth.GET("/plugins/:id/callback", oauthHandler.PluginCallback)
			auth.POST("/plugins/:id/email-code", oauthHandler.PluginEmailCode)
			auth.POST("/plugins/:id/email-code/resend", oauthHandler.PluginEmailCodeResend)
			auth.GET("/github", oauthHandler.GithubLogin)
			auth.GET("/github/callback", oauthHandler.GithubCallback)
			auth.GET("/google", oauthHandler.GoogleLogin)
			auth.GET("/google/callback", oauthHandler.GoogleCallback)
			auth.GET("/nodeloc", oauthHandler.NodelocLogin)
			auth.GET("/nodeloc/callback", oauthHandler.NodelocCallback)
		}

		// feok.uk 作为 OAuth 提供方（乐子Mail「通过乐子Domain登录」）
		oauthProviderHandler := handler.NewOAuthProviderHandler(db, cfg)
		api.GET("/oauth/authorize", oauthProviderHandler.Authorize)
		api.GET("/oauth/request", oauthProviderHandler.RequestInfo)
		api.POST("/oauth/token", oauthProviderHandler.Token)
		api.GET("/oauth/userinfo", oauthProviderHandler.Userinfo)

		// 需要认证的路由
		protected := api.Group("")
		protected.Use(middleware.AuthMiddleware(db, cfg))
		externalDNS := handler.NewExternalDomainHandler(db, cfg)
		handler.RegisterMemberDNSKeyRoutes(api, protected, db, dnsHandler, &handler.MemberDNSRecordRoutes{
			List: externalDNS.ListRecords, Create: externalDNS.CreateRRset,
			Update: externalDNS.UpdateRRset, Delete: externalDNS.DeleteRRset,
		})
		{
			// OAuth 授权确认（同意页以用户 JWT 提交决定）
			protected.POST("/oauth/authorize", oauthProviderHandler.AuthorizeApprove)

			// 用户相关
			user := protected.Group("/user")
			{
				handler.RegisterUserPluginRoutes(user, db, cfg)
				handler.RegisterUserWasmRoutes(user, db, cfg)
				user.GET("/profile", userHandler.GetProfile)
				user.PUT("/profile", userHandler.UpdateProfile)
				user.PUT("/change-password", userHandler.ChangePassword)
				user.POST("/resend-verification", userHandler.ResendVerification)
				// FOSSBilling 同步
				user.POST("/sync-from-fossbilling", fossBillingSyncHandler.SyncFromFOSSBilling)
				user.GET("/sync-status", fossBillingSyncHandler.GetSyncStatus)
			}

			// 域名相关
			domains := protected.Group("/domains")
			{
				domains.GET("/search", domainHandler.SearchDomain)
				domains.POST("", domainHandler.RegisterDomain)
				domains.GET("", domainHandler.ListMyDomains)
				domains.GET("/:id", domainHandler.GetDomain)
				domains.DELETE("/:id", domainHandler.DeleteDomain)
				domains.PUT("/:id/nameservers", domainHandler.ModifyNameservers)
				domains.POST("/:id/renew", domainHandler.RenewDomain)
				domains.POST("/:id/transfer", domainHandler.TransferDomain)
				domains.GET("/:id/dnssec", domainHandler.GetDomainDNSSEC)
				domains.POST("/:id/dnssec/enable", domainHandler.EnableDomainDNSSEC)
				domains.POST("/:id/dnssec/disable", domainHandler.DisableDomainDNSSEC)
			}

			externalDNS.Register(protected)

			activity := protected.Group("/activity", activityPrivacy)
			activity.GET("", activityHandler.Summary)
			activity.POST("/checkin", activityHandler.Checkin)
			activity.GET("/github", activityGitHub.Summary)
			activity.POST("/github/start", activityGitHub.Start)
			activity.POST("/github/finish", activityGitHub.Finish)

			// 域名扫描记录
			protected.GET("/domain-scans/:id", domainScanHandler.GetDomainScanRecords)

			// DNS 记录管理
			dns := protected.Group("/dns/:domainId/records")
			{
				dns.GET("", dnsHandler.ListRecords)
				dns.POST("", dnsHandler.CreateRecord)
				dns.POST("/sync-from-powerdns", dnsHandler.SyncFromPowerDNS)
				dns.GET("/:recordId", dnsHandler.GetRecord)
				dns.PUT("/:recordId", dnsHandler.UpdateRecord)
				dns.DELETE("/:recordId", dnsHandler.DeleteRecord)
			}

			// 优惠券
			coupons := protected.Group("/coupons")
			{
				coupons.POST("/apply", couponHandler.Redeem) // same wallet operation for older clients
				coupons.POST("/redeem", couponHandler.Redeem)
				coupons.GET("/wallet", couponHandler.Wallet)
				coupons.GET("/my-usage", couponHandler.GetMyCouponUsage)
			}

			// 邀请
			invitations := protected.Group("/invitations")
			{
				invitations.GET("/my", invitationHandler.GetMyInvitations)
				invitations.GET("/stats", invitationHandler.GetInvitationStats)
			}

			// 订单
			orders := protected.Group("/orders")
			{
				orders.POST("/calculate", orderHandler.CalculatePrice)
				orders.POST("", orderHandler.CreateOrder)
				orders.GET("", orderHandler.ListMyOrders)
				orders.GET("/:id", orderHandler.GetOrder)
				orders.POST("/:id/cancel", orderHandler.CancelOrder)
			}

			// 支付
			payments := protected.Group("/payments")
			{
				payments.GET("/:orderId/methods", paymentHandler.AdapterMethods)
				payments.POST("/:orderId/adapter", paymentHandler.AdapterInitiate)
				payments.POST("/:orderId/adapter/query", paymentHandler.AdapterQuery)
				payments.GET("/:orderId/adapter/qr", paymentHandler.AdapterQRCode)
				payments.POST("/:orderId/initiate", paymentHandler.InitiatePayment)
				payments.POST("/:orderId/complete-free", paymentHandler.CompleteFreeOrder)
				payments.GET("/:orderId/status", paymentHandler.QueryPaymentStatus)
			}

			// CyberPanel 主机账号（用户）
			cp := protected.Group("/cyberpanel")
			{
				cp.GET("/servers", cyberPanelHandler.ListPublicServers)
				cp.GET("/accounts", cyberPanelHandler.ListMyAccounts)
				cp.POST("/accounts", cyberPanelHandler.CreateAccount)
				cp.GET("/accounts/:id/credentials", cyberPanelHandler.GetAccountCredentials)
				cp.GET("/accounts/:id/autologin", cyberPanelHandler.AutoLogin)
				cp.DELETE("/accounts/:id", cyberPanelHandler.DeleteMyAccount)
			}
		}

		// 管理员路由
		admin := api.Group("/admin")
		admin.Use(middleware.AuthMiddleware(db, cfg))
		admin.Use(middleware.AdminMiddleware())
		activityAdmin := admin.Group("/activity", activityPrivacy)
		activityAdmin.GET("", activityHandler.AdminGet)
		activityAdmin.PUT("", activityHandler.AdminPut)
		activityAdmin.GET("/github", activityGitHub.AdminGet)
		activityAdmin.PUT("/github", activityGitHub.AdminPut)
		admin.GET("/oauth-applications", oauthProviderHandler.AdminApplications)
		admin.POST("/oauth-applications", oauthProviderHandler.AdminCreateApplication)
		admin.PUT("/oauth-applications/:id", oauthProviderHandler.AdminEditApplication)
		admin.POST("/oauth-applications/:id/rotate", oauthProviderHandler.AdminRotateApplication)
		admin.GET("/payment-adapters", paymentHandler.AdapterAdminList)
		admin.POST("/payment-adapters", paymentHandler.AdapterAdminSave)
		admin.POST("/payment-adapters/:id/disable", paymentHandler.AdapterAdminDisable)
		{
			handler.RegisterPluginRoutes(admin, db, cfg)
			handler.RegisterAdminWasmRoutes(admin, db, cfg)

			// 系统设置
			admin.GET("/settings", settingHandler.GetSettings)
			admin.PUT("/settings/:key", settingHandler.UpdateSetting)
			admin.GET("/system-info", settingHandler.GetSystemInfo)
			admin.GET("/dashboard-stats", settingHandler.GetDashboardStats)
			admin.POST("/clear-cache", settingHandler.ClearCache)

			// 扫描管理
			admin.GET("/api-quota", domainScanHandler.GetAPIQuotaStatus)
			admin.GET("/scan-summaries", domainScanHandler.GetDomainScanSummaries)
			admin.GET("/scan-records", domainScanHandler.ListDomainScans)
			admin.GET("/suspend-history", domainScanHandler.GetSuspendHistory)

			admin.GET("/users", userHandler.ListUsers)
			admin.PUT("/users/:id", userHandler.AdminUpdateUser)
			admin.PUT("/users/:id/status", userHandler.AdminUpdateUserStatus)
			admin.DELETE("/users/:id", userHandler.AdminDeleteUser)
			admin.GET("/domains", domainHandler.ListAllDomains)
			admin.GET("/domains/stats", domainHandler.GetDomainStatusStats)
			admin.POST("/domains", domainHandler.AdminCreateDomainForUser)
			admin.PUT("/domains/:id/status", domainHandler.AdminUpdateDomainStatus)
			admin.DELETE("/domains/:id", domainHandler.AdminDeleteDomain)
			admin.POST("/sync-fossbilling-domains", fossBillingSyncHandler.AdminSyncAllDomains)
			admin.GET("/pending-domains", fossBillingSyncHandler.ListPendingDomains)
			admin.DELETE("/pending-domains/:id", fossBillingSyncHandler.DeletePendingDomain)
			admin.GET("/orders", orderHandler.ListAllOrders)

			// 根域名管理
			admin.GET("/root-domains", domainHandler.ListAllRootDomains)
			admin.POST("/root-domains", domainHandler.CreateRootDomain)
			admin.PUT("/root-domains/:id", domainHandler.UpdateRootDomain)
			admin.DELETE("/root-domains/:id", domainHandler.DeleteRootDomain)
			admin.GET("/root-domains/:id/domains", domainHandler.ListDomainsByRootDomain)
			admin.GET("/root-domains/:id/dnssec", domainHandler.GetRootDomainDNSSEC)
			admin.POST("/root-domains/:id/dnssec/enable", domainHandler.EnableRootDomainDNSSEC)
			admin.POST("/root-domains/:id/dnssec/disable", domainHandler.DisableRootDomainDNSSEC)
			admin.POST("/root-domains/:id/dnssec/repair", domainHandler.RepairRootDomainDelegations)
			admin.GET("/root-domains/:id/orphan-zones", domainHandler.ListOrphanZones)
			admin.POST("/root-domains/:id/orphan-zones/cleanup", domainHandler.CleanupOrphanZones)

			// 优惠券管理
			admin.GET("/coupons", couponHandler.ListCoupons)
			admin.POST("/coupons", couponHandler.CreateCoupon)
			admin.GET("/coupons/:id", couponHandler.GetCoupon)
			admin.PUT("/coupons/:id", couponHandler.UpdateCoupon)
			admin.DELETE("/coupons/:id", couponHandler.DeleteCoupon)

			// 公告管理
			admin.GET("/announcements", announcementHandler.ListAllAnnouncements)
			admin.POST("/announcements", announcementHandler.CreateAnnouncement)
			admin.GET("/announcements/:id", announcementHandler.GetAnnouncement)
			admin.PUT("/announcements/:id", announcementHandler.UpdateAnnouncement)
			admin.DELETE("/announcements/:id", announcementHandler.DeleteAnnouncement)

			// 页面管理
			admin.GET("/pages", pageHandler.GetAllPages)
			admin.POST("/pages", pageHandler.CreatePage)
			admin.PUT("/pages/:id", pageHandler.UpdatePage)
			admin.DELETE("/pages/:id", pageHandler.DeletePage)

			// 滥用举报管理
			admin.GET("/abuse-reports", abuseReportHandler.ListAbuseReports)
			admin.PUT("/abuse-reports/:id", abuseReportHandler.UpdateAbuseReport)
			admin.DELETE("/abuse-reports/:id", abuseReportHandler.DeleteAbuseReport)

			// 赞助商管理
			admin.GET("/sponsors", sponsorHandler.AdminListSponsors)
			admin.POST("/sponsors", sponsorHandler.AdminCreateSponsor)
			admin.PUT("/sponsors/:id", sponsorHandler.AdminUpdateSponsor)
			admin.DELETE("/sponsors/:id", sponsorHandler.AdminDeleteSponsor)
			admin.GET("/sponsor-settings", sponsorHandler.AdminGetSponsorSettings)
			admin.PUT("/sponsor-settings", sponsorHandler.AdminUpdateSponsorSettings)

			admin.GET("/partner-api", partnerAPIHandler.AdminStatus)
			admin.PUT("/partner-api", partnerAPIHandler.AdminSetEnabled)
			admin.POST("/partner-api/keys", partnerAPIHandler.AdminCreateKey)
			admin.DELETE("/partner-api/keys/:id", partnerAPIHandler.AdminRevokeKey)

			admin.GET("/partner-applications", partnerApplicationHandler.ListPartnerApplications)
			admin.PUT("/partner-applications/:id", partnerApplicationHandler.UpdatePartnerApplication)
			admin.DELETE("/partner-applications/:id", partnerApplicationHandler.DeletePartnerApplication)

			// CyberPanel 服务器管理
			cpAdmin := admin.Group("/cyberpanel")
			{
				cpAdmin.GET("/servers", cyberPanelHandler.AdminListServers)
				cpAdmin.POST("/servers", cyberPanelHandler.AdminCreateServer)
				cpAdmin.PUT("/servers/:id", cyberPanelHandler.AdminUpdateServer)
				cpAdmin.DELETE("/servers/:id", cyberPanelHandler.AdminDeleteServer)
				cpAdmin.POST("/servers/:id/test", cyberPanelHandler.AdminTestServer)
				cpAdmin.GET("/servers/:id/autologin", cyberPanelHandler.AdminAutoLogin)
				cpAdmin.GET("/accounts", cyberPanelHandler.AdminListAccounts)
				cpAdmin.POST("/accounts/:id/suspend", cyberPanelHandler.AdminSuspendAccount)
				cpAdmin.POST("/accounts/:id/unsuspend", cyberPanelHandler.AdminUnsuspendAccount)
				cpAdmin.DELETE("/accounts/:id", cyberPanelHandler.AdminTerminateAccount)
			}
		}
	}

	return r
}

// Activity state and OAuth responses are private. All operations use the ordinary
// member/admin auth groups; these request bodies have no need for a large payload.
func activityPrivacy(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	c.Header("Referrer-Policy", "no-referrer")
	if c.Request.Body != nil {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	}
	c.Next()
}
