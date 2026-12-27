package service

import "github.com/Wei-Shaw/sub2api/internal/pkg/localcaptcha"

const (
	CaptchaLogin          = "login"
	CaptchaRegister       = "register"
	CaptchaSendCode       = "send_code"
	CaptchaForgotPassword = "forgot_password"
	CaptchaOAuthStart     = "oauth_start"
	CaptchaPasskeyLogin   = "passkey_login"
	CaptchaOAuthSendCode  = "oauth_send_code"
	CaptchaOAuthRegister  = "oauth_register"
)

// LocalCaptchaScope is constructed on the server. Browser is a digest of a
// signed first-party cookie. Network is used only for request budgets.
type LocalCaptchaScope struct {
	Browser string
	Network string
}

type LocalCaptchaRequest struct {
	Action      string                   `json:"action"`
	Target      string                   `json:"target"`
	Kind        string                   `json:"kind"`
	ID          string                   `json:"id"`
	Answer      localcaptcha.Answer      `json:"answer"`
	Input       string                   `json:"input"`
	Trace       []LocalCaptchaPoint      `json:"trace"`
	Environment *LocalCaptchaEnvironment `json:"environment"`
}

type LocalCaptchaResult struct {
	*localcaptcha.Puzzle
	ID        string `json:"id,omitempty"`
	Token     string `json:"token,omitempty"`
	Status    string `json:"status,omitempty"`
	ExpiresIn int    `json:"expires_in"`
}
