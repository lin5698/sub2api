package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/setting"
)

const SettingKeyInviteGuardPolicy = "invite_guard_policy"

// GuardPolicy keeps disabled, observe-only and enforcing behavior explicit. Nil
// limits mean unlimited; zero is intentional for monetary review thresholds.
type GuardPolicy struct {
	Mode                string   `json:"mode"`
	RegisterLimit       *int     `json:"register_limit"`
	LoginLimit          *int     `json:"login_limit"`
	WindowDays          int      `json:"window_days"`
	RegisterAction      string   `json:"register_action"`
	ReviewSharedDevice  bool     `json:"review_shared_device"`
	ReviewRefundCluster bool     `json:"review_refund_cluster"`
	ReviewFirst         bool     `json:"review_first"`
	InviterLimit7d      *float64 `json:"inviter_limit_7d"`
	SiteLimit24h        *float64 `json:"site_limit_24h"`
	AllowRedeem         bool     `json:"allow_redeem"`
	AllowAdminCredit    bool     `json:"allow_admin_credit"`
}

func DefaultGuardPolicy() GuardPolicy {
	return GuardPolicy{Mode: "off", WindowDays: 30, RegisterAction: "review", ReviewSharedDevice: true, ReviewRefundCluster: true, ReviewFirst: true}
}

func (p GuardPolicy) Validate() error {
	switch p.Mode {
	case "off", "observe", "enforce":
	default:
		return errors.New("invalid guard mode")
	}
	if p.RegisterAction != "review" && p.RegisterAction != "block" {
		return errors.New("invalid registration action")
	}
	if p.WindowDays < 1 || p.WindowDays > 90 {
		return errors.New("window_days must be between 1 and 90")
	}
	for _, v := range []*int{p.RegisterLimit, p.LoginLimit} {
		if v != nil && (*v < 1 || *v > 100000) {
			return errors.New("device limits must be null or between 1 and 100000")
		}
	}
	for _, v := range []*float64{p.InviterLimit7d, p.SiteLimit24h} {
		if v != nil && (math.IsNaN(*v) || *v < 0 || *v > 1e8 || math.Round(*v*1e8)/1e8 != *v) {
			return errors.New("credit limits must be null or between 0 and 100000000 with at most 8 decimal places")
		}
	}
	return nil
}

// ParseGuardPolicy applies the same complete-document contract on write and
// read. An incomplete policy must never silently disable a review or a limit.
func ParseGuardPolicy(data []byte) (GuardPolicy, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return GuardPolicy{}, errors.New("invalid guard policy document")
	}
	required := []string{"mode", "window_days", "register_action", "review_shared_device", "review_refund_cluster", "review_first", "allow_redeem", "allow_admin_credit"}
	nullable := []string{"register_limit", "login_limit", "inviter_limit_7d", "site_limit_24h"}
	for _, key := range required {
		if v, ok := fields[key]; !ok || string(v) == "null" {
			return GuardPolicy{}, fmt.Errorf("%s is required", key)
		}
	}
	for _, key := range nullable {
		if _, ok := fields[key]; !ok {
			return GuardPolicy{}, fmt.Errorf("%s must be specified or null", key)
		}
	}
	if len(fields) != len(required)+len(nullable) {
		return GuardPolicy{}, errors.New("unexpected guard policy field")
	}
	var p GuardPolicy
	if err := json.Unmarshal(data, &p); err != nil {
		return GuardPolicy{}, errors.New("invalid guard policy fields")
	}
	if err := p.Validate(); err != nil {
		return GuardPolicy{}, err
	}
	return p, nil
}

// LoadGuardPolicy reads with the caller's transaction. A failed read must never
// silently turn off the guard on an incoming payment or mature rebate.
func LoadGuardPolicy(ctx context.Context, client *dbent.Client) (GuardPolicy, error) {
	if client == nil {
		return DefaultGuardPolicy(), nil
	}
	rec, err := client.Setting.Query().Where(setting.KeyEQ(SettingKeyInviteGuardPolicy)).Only(ctx)
	if dbent.IsNotFound(err) {
		return DefaultGuardPolicy(), nil
	}
	if err != nil {
		return GuardPolicy{}, fmt.Errorf("load invite guard policy: %w", err)
	}
	return ParseGuardPolicy([]byte(rec.Value))
}

func (s *SettingService) GetGuardPolicy(ctx context.Context) (GuardPolicy, error) {
	if s == nil || s.settingRepo == nil {
		return DefaultGuardPolicy(), nil
	}
	value, err := s.settingRepo.GetValue(ctx, SettingKeyInviteGuardPolicy)
	if errors.Is(err, ErrSettingNotFound) {
		return DefaultGuardPolicy(), nil
	}
	if err != nil {
		return GuardPolicy{}, fmt.Errorf("read invite guard policy: %w", err)
	}
	return ParseGuardPolicy([]byte(value))
}

func (s *SettingService) SetGuardPolicy(ctx context.Context, p GuardPolicy) error {
	if err := p.Validate(); err != nil {
		return err
	}
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return s.settingRepo.Set(ctx, SettingKeyInviteGuardPolicy, string(data))
}

// GuardContext exists only for interactive authentication. Payment callbacks,
// admin-created users and API traffic must not be attributed to a browser.
type GuardContext struct {
	Policy               GuardPolicy
	DeviceHash           string
	CandidateDeviceHash  string
	FlowHash             string
	deviceRegistrationID int64
}
type guardContextKey struct{}

func WithGuardContext(ctx context.Context, g *GuardContext) context.Context {
	return context.WithValue(ctx, guardContextKey{}, g)
}
func GuardFromContext(ctx context.Context) *GuardContext {
	g, _ := ctx.Value(guardContextKey{}).(*GuardContext)
	return g
}
