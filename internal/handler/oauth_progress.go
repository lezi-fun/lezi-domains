package handler

import (
	_ "embed"
	"html/template"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

//go:embed oauth_progress.html
var oauthProgressHTML string

var oauthProgressPage = template.Must(template.New("progress").Parse(oauthProgressHTML))

// Send the first frame before contacting NodeLoc. Non-browser clients retain
// the original 302 response. Only the final fragment contains a destination.
func beginOAuthProgress(c *gin.Context, frontend string) func(string) {
	return beginProviderProgress(c, frontend, "NodeLoc")
}
func beginProviderProgress(c *gin.Context, frontend, name string) func(string) {
	if !strings.Contains(c.GetHeader("Accept"), "text/html") {
		return func(target string) { c.Redirect(http.StatusFound, target) }
	}

	c.Header("Content-Type", "text/html; charset=utf-8")
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("X-Accel-Buffering", "no")
	if err := oauthProgressPage.ExecuteTemplate(c.Writer, "start", gin.H{"Name": name, "Retry": frontend + "/login"}); err != nil {
		_ = c.Error(err)
	}
	c.Writer.Flush()
	return func(target string) {
		if err := oauthProgressPage.ExecuteTemplate(c.Writer, "finish", target); err != nil {
			_ = c.Error(err)
		}
	}
}
