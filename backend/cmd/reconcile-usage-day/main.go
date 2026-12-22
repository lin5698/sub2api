// reconcile-usage-day operates on a closed local day with a billing_usage_gap.
package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	_ "github.com/lib/pq"
)

type options struct {
	repository.UsageDayRequest
	day                  time.Time
	planPath, outputPath string
}

func main() {
	opt, err := parseArgs(os.Args[1:])
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		log.Fatal(err)
	}
	db, err := sql.Open("postgres", "")
	if err != nil {
		log.Fatal(err)
	}
	err = run(context.Background(), db, opt, os.Stdout)
	if err := errors.Join(err, db.Close()); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, db *sql.DB, opt options, out io.Writer) error {
	if opt.planPath != "" {
		plan, err := readPlan(opt.planPath)
		if err != nil {
			return err
		}
		opt.Plan = plan
	}
	report, err := repository.ReconcileUsageDay(ctx, db, opt.day, opt.UsageDayRequest)
	if err != nil {
		return err
	}
	if opt.Mode == "audit" {
		if err := writeTemplate(opt.outputPath, report.Plan); err != nil {
			return err
		}
	}
	// Only the private decision file should carry request identifiers.
	report.Plan = nil
	return json.NewEncoder(out).Encode(report)
}

func parseArgs(args []string) (options, error) {
	var opt options
	if len(args) == 0 {
		return opt, errors.New("choose audit, preview, apply, verify or rollback")
	}
	opt.Mode = args[0]
	flags := flag.NewFlagSet("reconcile-usage-day "+opt.Mode, flag.ContinueOnError)
	date := flags.String("date", "", "required local date (YYYY-MM-DD)")
	zone := flags.String("timezone", "", "required configured IANA time zone")
	if opt.Mode == "apply" || opt.Mode == "rollback" {
		flags.BoolVar(&opt.Execute, "execute", false, "authorize this write")
		flags.StringVar(&opt.Operator, "operator", "", "name of the operator responsible for this write")
	}
	switch opt.Mode {
	case "apply":
		flags.StringVar(&opt.ExpectedFingerprint, "expected-fingerprint", "", "reviewed preview fingerprint")
		fallthrough
	case "preview":
		flags.StringVar(&opt.planPath, "plan", "", "reviewed JSON decision file")
	case "rollback":
		flags.Int64Var(&opt.AuditID, "audit-id", 0, "apply audit ID to undo")
	case "audit":
		flags.StringVar(&opt.outputPath, "output", "", "new JSON decision template file")
	case "verify":
		flags.TextVar(&opt.WindowStart, "start-time", time.Time{}, "check an additional dashboard interval starting at this RFC3339 timestamp")
		flags.TextVar(&opt.WindowEnd, "end-time", time.Time{}, "exclusive end of the additional dashboard interval (RFC3339)")
	default:
		return opt, errors.New("choose audit, preview, apply, verify or rollback")
	}
	if err := flags.Parse(args[1:]); err != nil {
		return opt, err
	}
	if flags.NArg() != 0 {
		return opt, errors.New("unexpected positional arguments")
	}
	if *date == "" || *zone == "" || *zone == "Local" {
		return opt, errors.New("--date YYYY-MM-DD and --timezone IANA are required")
	}
	opt.Operator = strings.TrimSpace(opt.Operator)
	if (opt.Mode == "apply" || opt.Mode == "rollback") && (!opt.Execute || opt.Operator == "") {
		return opt, errors.New("writes require --execute and --operator")
	}
	if opt.Mode == "audit" && opt.outputPath == "" {
		return opt, errors.New("audit requires --output for a new decision template")
	}
	if (opt.Mode == "preview" || opt.Mode == "apply") && opt.planPath == "" {
		return opt, errors.New("--plan is required")
	}
	if opt.Mode == "apply" && !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(opt.ExpectedFingerprint) {
		return opt, errors.New("apply requires the exact --expected-fingerprint from preview")
	}
	if opt.Mode == "rollback" && opt.AuditID <= 0 {
		return opt, errors.New("rollback requires a positive --audit-id")
	}
	if err := timezone.Init(*zone); err != nil {
		return opt, err
	}
	day, err := timezone.ParseDayBoundary(*date, timezone.Location(), 0)
	if err != nil {
		return opt, fmt.Errorf("invalid --date: %w", err)
	}
	opt.day = day
	if start, end := opt.WindowStart, opt.WindowEnd; !start.IsZero() || !end.IsZero() {
		if !start.Before(end) || end.Sub(start) > 168*time.Hour || !start.Before(timezone.CalendarDayStart(day, 1)) || !end.After(day) {
			return opt, errors.New("the dashboard window must overlap the selected day and be at most 168 hours long")
		}
		opt.WindowStart, opt.WindowEnd = start.In(day.Location()), end.In(day.Location())
	}
	return opt, nil
}

func readPlan(path string) (*repository.UsageDayPlan, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var plan *repository.UsageDayPlan
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&plan); err != nil {
		return nil, fmt.Errorf("invalid decision file: %w", err)
	}
	if plan == nil || dec.Decode(&struct{}{}) != io.EOF {
		return nil, errors.New("expected exactly one JSON decision object")
	}
	return plan, nil
}

func writeTemplate(path string, plan *repository.UsageDayPlan) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	if err := errors.Join(enc.Encode(plan), f.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}
