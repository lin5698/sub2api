package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"regexp"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	_ "github.com/lib/pq"
)

func main() {
	day, expected, err := parseArgs(os.Args[1:])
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
	summary, err := repository.AcceptDashboardDay(context.Background(), db, day, expected)
	if err := errors.Join(err, db.Close()); err != nil {
		log.Fatal(err)
	}

	mode := "preview"
	if expected != nil {
		mode = "accepted"
	}
	fmt.Printf("mode=%s date=%s timezone=%s requests=%d tokens=%d actual_cost=%s\n",
		mode, day.Format(time.DateOnly), day.Location(), summary.Requests, summary.Tokens, summary.ActualCost)
}

func parseArgs(args []string) (time.Time, *repository.DashboardDaySummary, error) {
	flags := flag.NewFlagSet("accept-dashboard-day", flag.ContinueOnError)
	date := flags.String("date", "", "required local date (YYYY-MM-DD)")
	zone := flags.String("timezone", "", "required IANA time zone")
	execute := flags.Bool("execute", false, "accept the day using the three expected totals (default is read-only preview)")
	requests := flags.String("expected-requests", "", "positive request count from preview")
	tokens := flags.String("expected-tokens", "", "non-negative token count from preview")
	cost := flags.String("expected-actual-cost", "", "exact decimal actual_cost from preview")
	if err := flags.Parse(args); err != nil {
		return time.Time{}, nil, err
	}
	if flags.NArg() != 0 {
		return time.Time{}, nil, errors.New("unexpected positional arguments")
	}
	if *date == "" || *zone == "" || *zone == "Local" {
		return time.Time{}, nil, errors.New("--date YYYY-MM-DD and --timezone IANA are required")
	}
	if err := timezone.Init(*zone); err != nil {
		return time.Time{}, nil, err
	}
	day, err := timezone.ParseInLocation(time.DateOnly, *date)
	if err != nil {
		return time.Time{}, nil, fmt.Errorf("invalid --date: %w", err)
	}
	if !*execute {
		return day, nil, nil
	}

	n, err := strconv.ParseInt(*requests, 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}, nil, errors.New("--execute requires a positive integer --expected-requests")
	}
	total, err := strconv.ParseInt(*tokens, 10, 64)
	if err != nil || total < 0 {
		return time.Time{}, nil, errors.New("--execute requires a non-negative integer --expected-tokens")
	}
	if !regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`).MatchString(*cost) {
		return time.Time{}, nil, errors.New("--execute requires a decimal --expected-actual-cost")
	}
	return day, &repository.DashboardDaySummary{Requests: n, Tokens: total, ActualCost: *cost}, nil
}
