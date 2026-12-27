package handler

import (
	"net/http"
	"net/netip"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const captchaBrowserCookie = "colink_verification"

// Only a challenge flow can initiate this cookie. No device policy or external
// provider has to be enabled, and raw network addresses never leave this layer.
func (h *AuthHandler) localCaptchaScope(c *gin.Context) (service.LocalCaptchaScope, *http.Cookie, error) {
	key := h.authService.LocalCaptchaCookieKey()
	if len(key) == 0 {
		return service.LocalCaptchaScope{}, nil, service.ErrLocalCaptchaUnavailable
	}
	browser, _, cookie := prepareGuardCookie(c, key, captchaBrowserCookie, "", 7*24*time.Hour, time.Now())
	network := ip.GetSecurityClientIP(c, false)
	if addr, err := netip.ParseAddr(network); err == nil && addr.Is6() && !addr.Is4In6() {
		network = netip.PrefixFrom(addr, 64).Masked().String()
	}
	return service.LocalCaptchaScope{Browser: browser, Network: guardMAC(key, "network", network)}, cookie, nil
}

func existingCaptchaScope(c *gin.Context, auth *service.AuthService) service.LocalCaptchaScope {
	if _, err := c.Cookie(captchaBrowserCookie); err != nil {
		return service.LocalCaptchaScope{}
	}
	key := auth.LocalCaptchaCookieKey()
	if len(key) == 0 {
		return service.LocalCaptchaScope{}
	}
	browser, valid, _ := prepareGuardCookie(c, key, captchaBrowserCookie, "", 7*24*time.Hour, time.Now())
	if !valid {
		return service.LocalCaptchaScope{}
	}
	return service.LocalCaptchaScope{Browser: browser}
}

func localAttempt(c *gin.Context, auth *service.AuthService, action, target string) *service.LocalCaptchaAttempt {
	return &service.LocalCaptchaAttempt{Scope: existingCaptchaScope(c, auth), Action: action, Target: target}
}
