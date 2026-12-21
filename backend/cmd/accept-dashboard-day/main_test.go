package main

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestParseArgs(t *testing.T) {
	args := []string{"--date", "2026-10-12", "--timezone", "America/New_York"}
	day, expected, err := parseArgs(args)
	require.NoError(t, err)
	require.Nil(t, expected)
	require.Equal(t, "America/New_York", day.Location().String())
	require.Equal(t, "2026-10-12T00:00:00-04:00", day.Format(time.RFC3339))

	const cost = "123456789.012345678900"
	_, expected, err = parseArgs(append(args, "--execute", "--expected-requests=010", "--expected-tokens=0", "--expected-actual-cost="+cost))
	require.NoError(t, err)
	require.NotNil(t, expected)
	require.Equal(t, int64(10), expected.Requests)
	require.Zero(t, expected.Tokens)
	require.Equal(t, cost, expected.ActualCost)
}

func TestParseArgsRejectsInvalidInput(t *testing.T) {
	const day = "--date 2026-10-12 --timezone UTC "
	const execute = day + "--execute "
	for _, args := range []string{
		"--timezone UTC",
		"--date 2026-10-12",
		"--date 2026-10-12 --timezone Local",
		"--date 2026-10-12 --timezone Unknown/Zone",
		"--date 2026-02-29 --timezone UTC",
		day + "extra",
		execute + "--expected-tokens=0 --expected-actual-cost=0",
		execute + "--expected-requests=1 --expected-actual-cost=0",
		execute + "--expected-requests=1 --expected-tokens=0",
		execute + "--expected-requests=0 --expected-tokens=0 --expected-actual-cost=0",
		execute + "--expected-requests=1 --expected-tokens=-1 --expected-actual-cost=0",
		execute + "--expected-requests=1 --expected-tokens=0 --expected-actual-cost=NaN",
	} {
		_, _, err := parseArgs(strings.Fields(args))
		require.Error(t, err, args)
	}
}
