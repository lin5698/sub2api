package service

import (
	"encoding/json/v2"
	"errors"
	"strconv"

	"github.com/shopspring/decimal"
)

// A plain float64 decoder rounds excess precision and can silently turn a tiny
// number into zero. Check the original JSON number before validating the scale.
type cachePlanNumber float64

func (n *cachePlanNumber) UnmarshalJSON(data []byte) error {
	raw := string(data)
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return errors.New("expected a finite JSON number")
	}
	exact, err := decimal.NewFromString(raw)
	if err != nil || (value == 0 && !exact.IsZero()) || (value != 0 && !exact.Equal(decimal.NewFromFloat(value))) {
		return errors.New("invalid cache plan number precision")
	}
	*n = cachePlanNumber(value)
	return nil
}

// PUT is a complete replacement. Require every field so nulls or omitted
// switches cannot accidentally reset an existing group. JSON v2 also rejects
// duplicate keys, including identical model IDs, before decoding into a map.
func (p *CachePlan) UnmarshalJSON(data []byte) error {
	var input struct {
		Mode               string                     `json:"mode"`
		TargetPct          *cachePlanNumber           `json:"target_pct"`
		ModelTargets       map[string]cachePlanNumber `json:"model_targets"`
		DynamicEnabled     *bool                      `json:"dynamic_enabled"`
		WindowHours        int                        `json:"window_hours"`
		LossPct            *cachePlanNumber           `json:"loss_pct"`
		IncludeWrites      *bool                      `json:"include_writes"`
		ShowToUsers        *bool                      `json:"show_to_users"`
		UpstreamMultiplier *cachePlanNumber           `json:"upstream_multiplier"`
		MarginPct          *cachePlanNumber           `json:"margin_pct"`
	}
	if err := json.Unmarshal(data, &input, json.RejectUnknownMembers(true)); err != nil {
		return err
	}
	if input.Mode == "" || input.TargetPct == nil || input.ModelTargets == nil ||
		input.DynamicEnabled == nil || input.WindowHours == 0 || input.LossPct == nil ||
		input.IncludeWrites == nil || input.ShowToUsers == nil ||
		input.UpstreamMultiplier == nil || input.MarginPct == nil {
		return errors.New("a complete cache plan is required")
	}
	targets := make(map[string]float64, len(input.ModelTargets))
	for id, target := range input.ModelTargets {
		targets[id] = float64(target)
	}
	*p = CachePlan{
		Mode: input.Mode, TargetPct: float64(*input.TargetPct), ModelTargets: targets,
		DynamicEnabled: *input.DynamicEnabled, WindowHours: input.WindowHours, LossPct: float64(*input.LossPct),
		IncludeWrites: *input.IncludeWrites, ShowToUsers: *input.ShowToUsers,
		UpstreamMultiplier: float64(*input.UpstreamMultiplier), MarginPct: float64(*input.MarginPct),
	}
	return nil
}
