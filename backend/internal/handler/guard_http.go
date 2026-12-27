package handler

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const (
	guardDeviceCookie   = "colink_browser"
	guardFlowCookie     = "colink_review_flow"
	guardDeviceLifetime = 90 * 24 * time.Hour
	guardFlowLifetime   = 7 * 24 * time.Hour
)

// Scope both the signature and the stored pseudonym to the cookie purpose.
// No raw cookie, IP address or user agent is persisted in a device record.
func guardMAC(key []byte, purpose, value string) string {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte("colink/guard/v1/" + purpose + "/" + value)) // hash.Hash.Write never returns an error.
	return hex.EncodeToString(mac.Sum(nil))
}

func guardCookie(c *gin.Context, key []byte, name, binding string, lifetime time.Duration, now time.Time) (string, bool) {
	digest, valid, cookie := prepareGuardCookie(c, key, name, binding, lifetime, now)
	if cookie != nil {
		http.SetCookie(c.Writer, cookie)
	}
	return digest, valid
}

// Let optional flows defer issuing or renewing the cookie until they succeed.
func prepareGuardCookie(c *gin.Context, key []byte, name, binding string, lifetime time.Duration, now time.Time) (string, bool, *http.Cookie) {
	raw, _ := c.Cookie(name)
	payload, sig, found := strings.Cut(raw, ".")
	token, deadline, _ := strings.Cut(payload, ":")
	expiry, err := strconv.ParseInt(deadline, 10, 64)
	purpose := name + "/" + binding
	valid := found && err == nil && len(token) == 32 && expiry > now.Unix() && hmac.Equal([]byte(sig), []byte(guardMAC(key, purpose, payload)))
	if !valid {
		nonce := make([]byte, 24)
		_, _ = rand.Read(nonce) // crypto/rand.Read always fills the buffer or terminates the process.
		token = base64.RawURLEncoding.EncodeToString(nonce)
	}
	// Renew in place, keeping an in-progress approval bound to the same browser.
	var cookie *http.Cookie
	if !valid || expiry <= now.Add(lifetime/2).Unix() {
		payload = token + ":" + strconv.FormatInt(now.Add(lifetime).Unix(), 10)
		cookie = &http.Cookie{Name: name, Value: payload + "." + guardMAC(key, purpose, payload), Path: "/api/v1/auth", HttpOnly: true, Secure: isRequestHTTPS(c), SameSite: http.SameSiteLaxMode, MaxAge: int(lifetime / time.Second)}
	}
	return guardMAC(key, "record/"+purpose, token), valid, cookie
}

// GuardBrowser runs after the route's rate limiter. It is not mounted on
// refresh, logout, payment authorization, or API-key routes.
func (h *AuthHandler) GuardBrowser(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	p, err := h.settingSvc.GetGuardPolicy(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, service.ErrDeviceReviewUnavailable.WithCause(err))
		c.Abort()
		return
	}
	if p.Mode == "off" {
		c.Next()
		return
	}
	if h.cfg == nil || h.cfg.JWT.Secret == "" {
		response.ErrorFrom(c, service.ErrDeviceReviewUnavailable)
		c.Abort()
		return
	}
	key := []byte(h.cfg.JWT.Secret)
	now := time.Now()
	digest, confirmed := guardCookie(c, key, guardDeviceCookie, "", guardDeviceLifetime, now)
	flow, _ := guardCookie(c, key, guardFlowCookie, digest, guardFlowLifetime, now)
	g := &service.GuardContext{Policy: p, FlowHash: flow}
	if confirmed {
		g.DeviceHash = digest
	} else {
		g.CandidateDeviceHash = digest
	}
	c.Request = c.Request.WithContext(service.WithGuardContext(c.Request.Context(), g))
	c.Next()
}

func (h *AuthHandler) DeviceContext(c *gin.Context) {
	response.Success(c, gin.H{"enabled": service.GuardFromContext(c.Request.Context()) != nil})
}
