package handler

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"opendomain/internal/models"
	"opendomain/plugins"
)

var emailCodePattern = regexp.MustCompile(`验证码: (\d{6})`)

func TestNoxcUnverifiedEmailCodeFlow(t *testing.T) {
	r, db, cfg := pluginTest(t)
	installExamples(t, r)
	mailer, fake := syncMailer()
	h := NewOAuthHandlerWithMailer(db, cfg, mailer)
	r.POST("/api/auth/plugins/:id/email-code", h.PluginEmailCode)
	r.POST("/api/auth/plugins/:id/email-code/resend", h.PluginEmailCodeResend)
	s := plugins.Settings{ClientSecret: "oauth-secret", Options: plugins.Options{
		ClientID: "client-test", AuthorizeURL: "https://id.site.test/start",
		TokenURL: "https://id.site.test/token", UserInfoURL: "https://id.site.test/profile",
	}}
	if err := plugins.Configure(db, cfg, "noxc-login", s); err != nil {
		t.Fatal(err)
	}
	if err := plugins.SetEnabled(db, cfg, "noxc-login", true); err != nil {
		t.Fatal(err)
	}
	p, err := plugins.Get(db, cfg, "noxc-login")
	if err != nil {
		t.Fatal(err)
	}
	codeFromMail := func() string {
		t.Helper()
		sent := fake.all()
		if len(sent) == 0 {
			t.Fatal("no mail sent")
		}
		m := emailCodePattern.FindStringSubmatch(sent[len(sent)-1].Text)
		if m == nil {
			t.Fatalf("no code in mail: %s", sent[len(sent)-1].Text)
		}
		return m[1]
	}
	wrongCode := func(code string) string {
		if code == "000000" {
			return "000001"
		}
		return "000000"
	}

	// Same-email existing account: no binding until the code is redeemed,
	// then the Noxc identity auto-binds without replacing the old provider.
	existing := createTestUser(t, db, "owner@site.test", false, func(u *models.User) {
		u.Provider = "nodeloc"
		oid := "nodeloc-1"
		u.OAuthID = &oid
	})
	identity := plugins.Identity{
		Subject: "noxc-1", Email: "OWNER@site.test", Username: "owner", Unverified: true,
	}
	user, challenge, err := h.pluginAccountOrChallenge(t.Context(), p, identity, "127.0.0.1", "zh-CN")
	if err != nil || user != nil || challenge == "" {
		t.Fatalf("challenge: user=%v challenge=%q err=%v", user, challenge, err)
	}
	if sent := fake.all(); len(sent) != 1 || sent[0].To != "owner@site.test" ||
		!strings.Contains(sent[0].Subject, "验证码") {
		t.Fatalf("code mail: %+v", sent)
	}
	var bindings int64
	if err := db.Model(&models.OAuthIdentity{}).Count(&bindings).Error; err != nil || bindings != 0 {
		t.Fatalf("bound before verification: %d %v", bindings, err)
	}
	// A second first-login attempt inside a minute is rate limited.
	if _, _, err := h.pluginAccountOrChallenge(t.Context(), p, identity, "127.0.0.1", "zh-CN"); err != errEmailCodeRateLimited {
		t.Fatalf("repeat challenge err = %v", err)
	}
	code := codeFromMail()
	if status, body := doJSON(r, "POST", "/api/auth/plugins/noxc-login/email-code",
		gin.H{"challenge": challenge, "code": wrongCode(code)}); status != 400 || body["code"] != "invalid_code" {
		t.Fatalf("wrong code: %d %v", status, body)
	}
	status, body := doJSON(r, "POST", "/api/auth/plugins/noxc-login/email-code",
		gin.H{"challenge": challenge, "code": code})
	if status != 200 || body["token"] == "" || body["token"] == nil {
		t.Fatalf("redeem code: %d %v", status, body)
	}
	var bound models.OAuthIdentity
	if err := db.Where("provider = ? AND subject = ?", "noxc-login", "noxc-1").Take(&bound).Error; err != nil ||
		bound.UserID != existing.ID {
		t.Fatalf("binding: %+v %v", bound, err)
	}
	var reloaded models.User
	if err := db.First(&reloaded, existing.ID).Error; err != nil ||
		!reloaded.EmailVerified || reloaded.Provider != "nodeloc" {
		t.Fatalf("existing account after bind: %+v %v", reloaded, err)
	}
	// Already bound: later logins sign straight in, no new code mail, even
	// while Noxc still reports the email unverified.
	user, challenge, err = h.pluginAccountOrChallenge(t.Context(), p, identity, "127.0.0.1", "zh-CN")
	if err != nil || user == nil || user.ID != existing.ID || challenge != "" || len(fake.all()) != 1 {
		t.Fatalf("bound login: user=%v challenge=%q err=%v mails=%d", user, challenge, err, len(fake.all()))
	}

	// Brand-new email: verify, then an account is created already verified.
	fresh := plugins.Identity{
		Subject: "noxc-2", Email: "fresh@site.test", Username: "fresh", Unverified: true,
	}
	_, challenge, err = h.pluginAccountOrChallenge(t.Context(), p, fresh, "127.0.0.1", "zh-CN")
	if err != nil || challenge == "" {
		t.Fatalf("fresh challenge: %q %v", challenge, err)
	}
	// Resend is cooled down for a minute.
	if status, body := doJSON(r, "POST", "/api/auth/plugins/noxc-login/email-code/resend",
		gin.H{"challenge": challenge}); status != 429 || body["code"] != "rate_limited" {
		t.Fatalf("resend cooldown: %d %v", status, body)
	}
	oldCode := codeFromMail()
	if err := db.Model(&models.OAuthEmailChallenge{}).
		Where("provider = ? AND subject = ?", "noxc-login", "noxc-2").
		Update("last_sent_at", time.Now().Add(-2*time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	if status, _ := doJSON(r, "POST", "/api/auth/plugins/noxc-login/email-code/resend",
		gin.H{"challenge": challenge}); status != 200 {
		t.Fatalf("resend: %d", status)
	}
	newCode := codeFromMail()
	if newCode != oldCode {
		if status, _ := doJSON(r, "POST", "/api/auth/plugins/noxc-login/email-code",
			gin.H{"challenge": challenge, "code": oldCode}); status != 400 {
			t.Fatalf("old code still works: %d", status)
		}
	}
	status, body = doJSON(r, "POST", "/api/auth/plugins/noxc-login/email-code",
		gin.H{"challenge": challenge, "code": newCode})
	if status != 200 || body["token"] == nil {
		t.Fatalf("fresh redeem: %d %v", status, body)
	}
	var created models.User
	if err := db.Where("email = ?", "fresh@site.test").Take(&created).Error; err != nil ||
		!created.EmailVerified || created.Provider != "noxc-login" {
		t.Fatalf("created account: %+v %v", created, err)
	}
	// The challenge is single-use.
	if status, _ := doJSON(r, "POST", "/api/auth/plugins/noxc-login/email-code",
		gin.H{"challenge": challenge, "code": newCode}); status != 400 {
		t.Fatalf("challenge replay: %d", status)
	}
}
