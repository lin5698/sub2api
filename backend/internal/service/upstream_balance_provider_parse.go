package service

import (
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tidwall/gjson"
)

func invalidUpstreamBalance() (*UpstreamBalanceReading, error) {
	return nil, &UpstreamBalanceProbeError{Code: "invalid_response"}
}

func upstreamBalanceNumber(value gjson.Result) (float64, bool) {
	return cnParseF64(value.Value())
}

func upstreamBalanceUnit(value gjson.Result) string {
	if !value.Exists() {
		return "USD"
	}
	switch strings.ToUpper(strings.TrimSpace(value.String())) {
	case "USD", "$":
		return "USD"
	case "CNY", "RMB", "¥", "￥":
		return "CNY"
	}
	return ""
}

func parseUpstreamBalance(data gjson.Result, platform string, cfg UpstreamBalanceSettings, chatGPTAccountID string) (*UpstreamBalanceReading, error) {
	switch cfg.Template {
	case "sub2api":
		return parseSub2APIBalance(data)
	case "newapi":
		// New API's default quota is 500,000 internal units per displayed unit.
		// A missing user, a different user or a missing quota isn't a zero balance.
		if data.Get("success").Type != gjson.True || data.Get("data.id").String() != strconv.FormatInt(cfg.UserID, 10) {
			return invalidUpstreamBalance()
		}
		quota, ok := upstreamBalanceNumber(data.Get("data.quota"))
		if !ok {
			return invalidUpstreamBalance()
		}
		amount := quota / 500000
		return &UpstreamBalanceReading{Kind: "wallet", Amount: &amount, Unit: "quota"}, nil
	}
	switch platform {
	case PlatformKimi:
		code, codeOK := upstreamBalanceNumber(data.Get("code"))
		amount, ok := upstreamBalanceNumber(data.Get("data.available_balance"))
		if !codeOK || code != 0 || !ok {
			return invalidUpstreamBalance()
		}
		return &UpstreamBalanceReading{Kind: "wallet", Amount: &amount, Unit: "CNY"}, nil
	case PlatformDeepseek:
		infos := data.Get("balance_infos")
		if !infos.IsArray() || len(infos.Array()) == 0 {
			return invalidUpstreamBalance()
		}
		var total float64
		var unit string
		for _, entry := range infos.Array() {
			current := upstreamBalanceUnit(entry.Get("currency"))
			value, ok := upstreamBalanceNumber(entry.Get("total_balance"))
			if !ok || !entry.Get("currency").Exists() || current == "" {
				return invalidUpstreamBalance()
			}
			// USD and CNY quotas are equal in the account pool. Only sum the
			// per-currency entries; the first entry isn't a separate wallet.
			if unit == "" {
				unit = current
			} else if unit != current {
				unit = "quota"
			}
			total += value
		}
		if math.IsInf(total, 0) || math.IsNaN(total) {
			return invalidUpstreamBalance()
		}
		return &UpstreamBalanceReading{Kind: "wallet", Amount: &total, Unit: unit}, nil
	case PlatformOpenAI, PlatformAnthropic:
		return parseUpstreamBalanceOAuth(data, platform, chatGPTAccountID)
	}
	return invalidUpstreamBalance()
}

func parseSub2APIBalance(data gjson.Result) (*UpstreamBalanceReading, error) {
	if valid := data.Get("isValid"); valid.Exists() && valid.Type != gjson.True {
		return nil, &UpstreamBalanceProbeError{Code: "unauthorized"}
	}
	switch data.Get("mode").String() {
	case "unrestricted":
		unit := upstreamBalanceUnit(data.Get("unit"))
		if unit == "" {
			return invalidUpstreamBalance()
		}
		if data.Get("subscription").IsObject() {
			remaining, ok := upstreamBalanceNumber(data.Get("remaining"))
			if !ok || remaining < 0 && remaining != -1 {
				return invalidUpstreamBalance()
			}
			if remaining == -1 {
				return &UpstreamBalanceReading{Kind: "subscription", Unit: unit, Unlimited: true}, nil
			}
			return &UpstreamBalanceReading{Kind: "subscription", Amount: &remaining, Unit: unit}, nil
		}
		amount, ok := upstreamBalanceNumber(data.Get("balance"))
		if !ok {
			return invalidUpstreamBalance()
		}
		return &UpstreamBalanceReading{Kind: "wallet", Amount: &amount, Unit: unit}, nil
	case "quota_limited":
		// The lifetime key quota and rolling windows are separate upstream
		// limits. Prefer the key quota; only use windows if it isn't present.
		if quota := data.Get("quota"); quota.Exists() {
			return parseUpstreamBalanceKey(quota, "")
		}
		var tightest *UpstreamBalanceReading
		if !data.Get("rate_limits").IsArray() {
			return invalidUpstreamBalance()
		}
		for _, entry := range data.Get("rate_limits").Array() {
			window := entry.Get("window").String()
			switch window {
			case "5h", "1d", "7d":
			default:
				continue
			}
			reading, err := parseUpstreamBalanceKey(entry, window)
			if err != nil {
				return nil, err
			}
			if tightest == nil || *reading.Amount < *tightest.Amount {
				tightest = reading
			}
		}
		if tightest != nil {
			return tightest, nil
		}
	}
	return invalidUpstreamBalance()
}

func parseUpstreamBalanceKey(entry gjson.Result, window string) (*UpstreamBalanceReading, error) {
	limit, limitOK := upstreamBalanceNumber(entry.Get("limit"))
	remaining, ok := upstreamBalanceNumber(entry.Get("remaining"))
	unit := upstreamBalanceUnit(entry.Get("unit"))
	if !ok || !limitOK || limit <= 0 || remaining < 0 || remaining > limit || unit == "" {
		return invalidUpstreamBalance()
	}
	reading := &UpstreamBalanceReading{Kind: "key", Amount: &remaining, Limit: &limit, Unit: unit, Window: window}
	if at, err := time.Parse(time.RFC3339, entry.Get("reset_at").String()); err == nil {
		reading.ResetAt = &at
	}
	return reading, nil
}

func parseUpstreamBalanceOAuth(data gjson.Result, platform, accountID string) (*UpstreamBalanceReading, error) {
	windows := [2]string{"five_hour", "seven_day"}
	percentKey := "utilization"
	if platform == PlatformOpenAI {
		if id := data.Get("account_id"); id.Exists() && id.String() != accountID {
			return invalidUpstreamBalance()
		}
		windows = [2]string{"rate_limit.primary_window", "rate_limit.secondary_window"}
		percentKey = "used_percent"
	}
	var tightest *UpstreamBalanceReading
	for i, key := range windows {
		entry := data.Get(key)
		if entry.Type == gjson.Null {
			continue
		}
		used, ok := upstreamBalanceNumber(entry.Get(percentKey))
		if !ok || used < 0 || used > 100 {
			return invalidUpstreamBalance()
		}
		remaining, limit := 100-used, 100.0
		reading := &UpstreamBalanceReading{Kind: "subscription", Amount: &remaining, Limit: &limit, Unit: "%"}
		if platform == PlatformOpenAI {
			switch entry.Get("limit_window_seconds").Int() {
			case 18000:
				reading.Window = "5h"
			case 86400:
				reading.Window = "1d"
			case 604800:
				reading.Window = "7d"
			case 2592000:
				reading.Window = "30d"
			}
			if seconds := entry.Get("reset_at").Int(); seconds > 0 && seconds <= 253402300799 {
				at := time.Unix(seconds, 0).UTC()
				reading.ResetAt = &at
			}
		} else {
			reading.Window = [2]string{"5h", "7d"}[i]
			if at, err := time.Parse(time.RFC3339, entry.Get("resets_at").String()); err == nil {
				reading.ResetAt = &at
			}
		}
		if tightest == nil || *reading.Amount < *tightest.Amount {
			tightest = reading
		}
	}
	if tightest == nil {
		return invalidUpstreamBalance()
	}
	return tightest, nil
}

func upstreamBalanceCredits(platform, base string, get func(string) (gjson.Result, error)) (*UpstreamBalanceReading, error) {
	var amount float64
	if platform == PlatformCline {
		me, err := get(base + "/api/v1/users/me")
		if err != nil {
			return nil, err
		}
		if me.Get("success").Exists() {
			me = me.Get("data")
		}
		id := strings.TrimSpace(me.Get("id").String())
		if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/\\?#%") || me.Get("id").Type != gjson.String {
			return invalidUpstreamBalance()
		}
		reply, err := get(base + "/api/v1/users/" + url.PathEscape(id) + "/balance")
		if err != nil {
			return nil, err
		}
		if reply.Get("success").Exists() {
			reply = reply.Get("data")
		}
		if user := reply.Get("userId"); user.Exists() && user.String() != id {
			return invalidUpstreamBalance()
		}
		micro, ok := upstreamBalanceNumber(reply.Get("balance"))
		if !ok {
			return invalidUpstreamBalance()
		}
		amount = math.Round(micro/100) / 10000
	} else {
		me, err := get(base + "/alpha/whoami")
		if err != nil {
			return nil, err
		}
		path := base + "/alpha/billing/credits"
		org := me.Get("org")
		if !org.Exists() && !me.Get("user").IsObject() {
			return invalidUpstreamBalance()
		}
		if org.Type != gjson.Null {
			id := strings.TrimSpace(org.Get("id").String())
			if id == "" || org.Get("id").Type != gjson.String {
				return invalidUpstreamBalance()
			}
			path += "?orgId=" + url.QueryEscape(id)
		}
		reply, err := get(path)
		if err != nil {
			return nil, err
		}
		for _, k := range []string{"monthlyCredits", "purchasedCredits", "freeCredits"} {
			value, ok := upstreamBalanceNumber(reply.Get("credits." + k))
			if !ok {
				return invalidUpstreamBalance()
			}
			amount += value
		}
		amount = math.Round(amount*10000) / 10000
	}
	if math.IsInf(amount, 0) || math.IsNaN(amount) {
		return invalidUpstreamBalance()
	}
	return &UpstreamBalanceReading{Kind: "credits", Amount: &amount, Unit: "credits"}, nil
}
